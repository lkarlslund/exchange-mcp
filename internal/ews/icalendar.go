package ews

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"net/textproto"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// MeetingSourceICalendar marks a meeting read from a message's iCalendar
// data rather than from Exchange's own meeting properties. Some servers store
// an invitation as a plain message with the calendar data inside it.
const MeetingSourceICalendar = "icalendar"

// MaxMeetingMIMEBytes bounds the messages whose MIME content is read to look
// for calendar data.
const MaxMeetingMIMEBytes = 10 << 20

// MessageMeeting reads a message's MIME content and returns the meeting its
// calendar part or .ics attachment describes, or nil when it has none.
func (c *Client) MessageMeeting(ctx context.Context, id string) (*Meeting, error) {
	content, err := c.messageMIME(ctx, id, `<t:BaseShape>IdOnly</t:BaseShape><t:IncludeMimeContent>true</t:IncludeMimeContent>`)
	if err == nil && content == nil {
		// A server that ignores IncludeMimeContent still includes the MIME
		// content in all properties.
		content, err = c.messageMIME(ctx, id, `<t:BaseShape>AllProperties</t:BaseShape>`)
	}
	if err != nil || content == nil {
		return nil, err
	}
	calendar, err := findCalendarPart(content)
	if err != nil || calendar == nil {
		return nil, err
	}
	return parseICalendarMeeting(string(calendar))
}

func (c *Client) messageMIME(ctx context.Context, id, shape string) ([]byte, error) {
	body := `<m:GetItem><m:ItemShape>` + shape + `</m:ItemShape><m:ItemIds><t:ItemId Id="` + escape(id) + `"/></m:ItemIds></m:GetItem>`
	var result struct {
		Message struct {
			ResponseClass string `xml:"ResponseClass,attr"`
			MessageText   string `xml:"MessageText"`
			ResponseCode  string `xml:"ResponseCode"`
			Items         struct {
				Items []struct {
					MimeContent *string `xml:"MimeContent"`
				} `xml:",any"`
			} `xml:"Items"`
		} `xml:"Body>GetItemResponse>ResponseMessages>GetItemResponseMessage"`
	}
	if err := c.doWithLimit(ctx, "GetItem", body, &result, MaxMeetingMIMEBytes*2); err != nil {
		return nil, err
	}
	rm := result.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return nil, err
	}
	if len(rm.Items.Items) == 0 || rm.Items.Items[0].MimeContent == nil {
		return nil, nil
	}
	content, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(*rm.Items.Items[0].MimeContent), ""))
	if err != nil {
		return nil, fmt.Errorf("decode MIME content: %w", err)
	}
	return content, nil
}

// findCalendarPart returns the first text/calendar part or .ics file of a
// MIME message, decoded, or nil.
func findCalendarPart(message []byte) ([]byte, error) {
	parsed, err := mail.ReadMessage(bytes.NewReader(message))
	if err != nil {
		return nil, fmt.Errorf("read MIME message: %w", err)
	}
	return calendarIn(textproto.MIMEHeader(parsed.Header), parsed.Body, 0)
}

func calendarIn(header textproto.MIMEHeader, body io.Reader, depth int) ([]byte, error) {
	mediaType, params, _ := mime.ParseMediaType(header.Get("Content-Type"))
	if strings.HasPrefix(mediaType, "multipart/") && depth < 10 {
		reader := multipart.NewReader(body, params["boundary"])
		for {
			part, err := reader.NextPart()
			if err == io.EOF {
				return nil, nil
			}
			if err != nil {
				return nil, fmt.Errorf("read MIME part: %w", err)
			}
			found, err := calendarIn(part.Header, part, depth+1)
			if found != nil || err != nil {
				return found, err
			}
		}
	}
	_, disposition, _ := mime.ParseMediaType(header.Get("Content-Disposition"))
	filename := strings.ToLower(disposition["filename"] + params["name"])
	if mediaType != "text/calendar" && mediaType != "application/ics" && !strings.HasSuffix(filename, ".ics") {
		return nil, nil
	}
	content, err := io.ReadAll(io.LimitReader(body, MaxMeetingMIMEBytes))
	if err != nil {
		return nil, err
	}
	// multipart decodes quoted-printable itself; base64 is left to us.
	if strings.EqualFold(strings.TrimSpace(header.Get("Content-Transfer-Encoding")), "base64") {
		if content, err = base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(content)), "")); err != nil {
			return nil, fmt.Errorf("decode calendar part: %w", err)
		}
	}
	return content, nil
}

type icsProperty struct {
	name   string
	params map[string]string
	value  string
}

type icsComponent struct {
	name       string
	properties []icsProperty
	children   []*icsComponent
}

func (c *icsComponent) get(name string) (icsProperty, bool) {
	for _, p := range c.properties {
		if p.name == name {
			return p, true
		}
	}
	return icsProperty{}, false
}

func (c *icsComponent) all(name string) []*icsComponent {
	var out []*icsComponent
	for _, child := range c.children {
		if child.name == name {
			out = append(out, child)
		}
	}
	return out
}

// parseICalendar reads iCalendar text into its component tree.
func parseICalendar(text string) (*icsComponent, error) {
	text = strings.NewReplacer("\r\n ", "", "\r\n\t", "", "\n ", "", "\n\t", "").Replace(text)
	root := &icsComponent{}
	stack := []*icsComponent{root}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		property, ok := parseICSLine(line)
		if !ok {
			continue
		}
		current := stack[len(stack)-1]
		switch property.name {
		case "BEGIN":
			child := &icsComponent{name: strings.ToUpper(property.value)}
			current.children = append(current.children, child)
			stack = append(stack, child)
		case "END":
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		default:
			current.properties = append(current.properties, property)
		}
	}
	if len(root.children) == 0 {
		return nil, errors.New("no calendar in the iCalendar data")
	}
	return root.children[0], nil
}

func parseICSLine(line string) (icsProperty, bool) {
	// The value starts at the first colon outside a quoted parameter.
	quoted, colon := false, -1
	for i, r := range line {
		if r == '"' {
			quoted = !quoted
		} else if r == ':' && !quoted {
			colon = i
			break
		}
	}
	if colon < 0 {
		return icsProperty{}, false
	}
	parts := strings.Split(line[:colon], ";")
	property := icsProperty{name: strings.ToUpper(parts[0]), params: map[string]string{}, value: line[colon+1:]}
	for _, param := range parts[1:] {
		if key, value, ok := strings.Cut(param, "="); ok {
			property.params[strings.ToUpper(key)] = strings.Trim(value, `"`)
		}
	}
	return property, true
}

var icsMethods = map[string]string{"REQUEST": MeetingRequest, "CANCEL": MeetingCancellation, "REPLY": MeetingResponse}

var icsAnswers = map[string]string{"ACCEPTED": "accepted", "TENTATIVE": "tentative", "DECLINED": "declined"}

// parseICalendarMeeting returns the meeting of the first main event in
// iCalendar data.
func parseICalendarMeeting(text string) (*Meeting, error) {
	calendar, err := parseICalendar(text)
	if err != nil {
		return nil, err
	}
	var event *icsComponent
	for _, candidate := range calendar.all("VEVENT") {
		if _, exception := candidate.get("RECURRENCE-ID"); !exception {
			event = candidate
			break
		}
	}
	if event == nil {
		return nil, nil
	}
	zones := map[string]*icsComponent{}
	for _, zone := range calendar.all("VTIMEZONE") {
		if id, ok := zone.get("TZID"); ok {
			zones[id.value] = zone
		}
	}
	m := &Meeting{Kind: MeetingNotification, Source: MeetingSourceICalendar}
	if method, ok := calendar.get("METHOD"); ok {
		if kind, known := icsMethods[strings.ToUpper(strings.TrimSpace(method.value))]; known {
			m.Kind = kind
		}
	}
	if status, ok := event.get("STATUS"); ok && strings.EqualFold(status.value, "CANCELLED") {
		m.Kind = MeetingCancellation
	}
	if m.Kind == MeetingResponse {
		if attendee, ok := event.get("ATTENDEE"); ok {
			m.Response = icsAnswers[strings.ToUpper(attendee.params["PARTSTAT"])]
		}
	}
	start, startIsDate, err := icsTime(event, "DTSTART", zones)
	if err != nil {
		return nil, err
	}
	end, endIsDate, err := icsTime(event, "DTEND", zones)
	if err != nil {
		return nil, err
	}
	if end.IsZero() && !start.IsZero() {
		if duration, ok := event.get("DURATION"); ok {
			if d, err := parseICSDuration(duration.value); err == nil {
				end, endIsDate = start.Add(d), startIsDate
			}
		}
	}
	allDay, _ := event.get("X-MICROSOFT-CDO-ALLDAYEVENT")
	m.IsAllDay = startIsDate || strings.EqualFold(allDay.value, "TRUE")
	m.Start, m.End = formatICSTime(start, startIsDate), formatICSTime(end, endIsDate)
	if location, ok := event.get("LOCATION"); ok {
		m.Location = icsText(location.value)
	}
	if rule, ok := event.get("RRULE"); ok {
		m.Recurrence = rule.value
	}
	return m, nil
}

func formatICSTime(t time.Time, isDate bool) string {
	switch {
	case t.IsZero():
		return ""
	case isDate:
		return t.Format(time.DateOnly)
	}
	return t.UTC().Format(time.RFC3339)
}

func icsText(value string) string {
	return strings.NewReplacer(`\n`, "\n", `\N`, "\n", `\,`, ",", `\;`, ";", `\\`, `\`).Replace(value)
}

// icsTime reads a date or date-time property as an instant; a date comes
// back as midnight UTC with isDate set.
func icsTime(event *icsComponent, name string, zones map[string]*icsComponent) (time.Time, bool, error) {
	property, ok := event.get(name)
	if !ok {
		return time.Time{}, false, nil
	}
	value := strings.TrimSpace(property.value)
	if property.params["VALUE"] == "DATE" || len(value) == 8 {
		t, err := time.Parse("20060102", value)
		if err != nil {
			return time.Time{}, false, fmt.Errorf("read %s %q: %w", name, value, err)
		}
		return t, true, nil
	}
	if strings.HasSuffix(value, "Z") {
		t, err := time.Parse("20060102T150405Z", value)
		if err != nil {
			return time.Time{}, false, fmt.Errorf("read %s %q: %w", name, value, err)
		}
		return t, false, nil
	}
	wall, err := time.Parse("20060102T150405", value)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("read %s %q: %w", name, value, err)
	}
	tzid := property.params["TZID"]
	if tzid == "" {
		return wall, false, nil // floating time; nothing better is known
	}
	if location := icsLocation(tzid); location != nil {
		return time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), wall.Second(), 0, location), false, nil
	}
	if zone, ok := zones[tzid]; ok {
		if offset, ok := vtimezoneOffset(zone, wall); ok {
			return wall.Add(-time.Duration(offset) * time.Second), false, nil
		}
	}
	return time.Time{}, false, fmt.Errorf("unknown time zone %q in %s", tzid, name)
}

// windowsZones maps the Windows time zone names Outlook and Exchange write
// in TZID to IANA zones.
var windowsZones = map[string]string{
	"Romance Standard Time": "Europe/Paris", "W. Europe Standard Time": "Europe/Berlin",
	"Central Europe Standard Time": "Europe/Budapest", "Central European Standard Time": "Europe/Warsaw",
	"GMT Standard Time": "Europe/London", "Greenwich Standard Time": "Atlantic/Reykjavik",
	"UTC": "UTC", "Coordinated Universal Time": "UTC",
	"E. Europe Standard Time": "Europe/Chisinau", "FLE Standard Time": "Europe/Kiev", "GTB Standard Time": "Europe/Bucharest",
	"Russian Standard Time": "Europe/Moscow", "Turkey Standard Time": "Europe/Istanbul",
	"Eastern Standard Time": "America/New_York", "Central Standard Time": "America/Chicago",
	"Mountain Standard Time": "America/Denver", "Pacific Standard Time": "America/Los_Angeles",
	"US Mountain Standard Time": "America/Phoenix", "Atlantic Standard Time": "America/Halifax",
	"India Standard Time": "Asia/Kolkata", "China Standard Time": "Asia/Shanghai", "Tokyo Standard Time": "Asia/Tokyo",
	"Singapore Standard Time": "Asia/Singapore", "AUS Eastern Standard Time": "Australia/Sydney",
	"Arabian Standard Time": "Asia/Dubai", "Israel Standard Time": "Asia/Jerusalem", "South Africa Standard Time": "Africa/Johannesburg",
}

func icsLocation(tzid string) *time.Location {
	name := strings.Trim(tzid, `"`)
	if mapped, ok := windowsZones[name]; ok {
		name = mapped
	}
	if !strings.Contains(name, "/") && name != "UTC" {
		return nil
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return nil
	}
	return location
}

type zoneTransition struct {
	at     time.Time // instant, UTC
	offset int       // seconds east of UTC from then on
}

var byDayPattern = regexp.MustCompile(`^([+-]?\d{0,2})(MO|TU|WE|TH|FR|SA|SU)$`)

var icsWeekdays = map[string]time.Weekday{"SU": time.Sunday, "MO": time.Monday, "TU": time.Tuesday, "WE": time.Wednesday, "TH": time.Thursday, "FR": time.Friday, "SA": time.Saturday}

// vtimezoneOffset returns the UTC offset in seconds a VTIMEZONE gives a wall
// clock time, from its STANDARD and DAYLIGHT rules.
func vtimezoneOffset(zone *icsComponent, wall time.Time) (int, bool) {
	var transitions []zoneTransition
	var offsets []int
	for _, rule := range zone.children {
		if rule.name != "STANDARD" && rule.name != "DAYLIGHT" {
			continue
		}
		from, okFrom := ruleOffset(rule, "TZOFFSETFROM")
		to, okTo := ruleOffset(rule, "TZOFFSETTO")
		startProperty, okStart := rule.get("DTSTART")
		if !okFrom || !okTo || !okStart {
			continue
		}
		first, err := time.Parse("20060102T150405", strings.TrimSpace(startProperty.value))
		if err != nil {
			continue
		}
		offsets = append(offsets, to)
		for year := wall.Year() - 1; year <= wall.Year()+1; year++ {
			local, ok := ruleOnset(rule, first, year)
			if ok && !local.Before(first) {
				transitions = append(transitions, zoneTransition{at: local.Add(-time.Duration(from) * time.Second), offset: to})
			}
		}
	}
	if len(offsets) == 0 {
		return 0, false
	}
	sort.Slice(transitions, func(i, j int) bool { return transitions[i].at.Before(transitions[j].at) })
	active := func(instant time.Time) (int, bool) {
		found, offset := false, 0
		for _, t := range transitions {
			if t.at.After(instant) {
				break
			}
			found, offset = true, t.offset
		}
		return offset, found
	}
	// The right offset is one under which the wall time maps to an instant
	// where that same offset is in force.
	for _, offset := range offsets {
		if inForce, ok := active(wall.Add(-time.Duration(offset) * time.Second)); ok && inForce == offset {
			return offset, true
		}
	}
	if offset, ok := active(wall); ok {
		return offset, true
	}
	return offsets[0], true
}

func ruleOffset(rule *icsComponent, name string) (int, bool) {
	property, ok := rule.get(name)
	if !ok {
		return 0, false
	}
	value := strings.TrimSpace(property.value)
	if len(value) < 5 {
		return 0, false
	}
	sign := 1
	if value[0] == '-' {
		sign = -1
	}
	hours, errH := strconv.Atoi(value[1:3])
	minutes, errM := strconv.Atoi(value[3:5])
	if errH != nil || errM != nil {
		return 0, false
	}
	return sign * (hours*3600 + minutes*60), true
}

// ruleOnset returns the wall time a STANDARD or DAYLIGHT rule starts in a
// year: from its yearly RRULE, or its DTSTART when it has no rule.
func ruleOnset(rule *icsComponent, first time.Time, year int) (time.Time, bool) {
	rrule, ok := rule.get("RRULE")
	if !ok {
		return first, first.Year() == year
	}
	fields := map[string]string{}
	for _, part := range strings.Split(rrule.value, ";") {
		if key, value, ok := strings.Cut(part, "="); ok {
			fields[strings.ToUpper(key)] = strings.ToUpper(value)
		}
	}
	if fields["FREQ"] != "YEARLY" {
		return time.Time{}, false
	}
	month, err := strconv.Atoi(fields["BYMONTH"])
	if err != nil || month < 1 || month > 12 {
		month = int(first.Month())
	}
	day := first.Day()
	if byDay := fields["BYDAY"]; byDay != "" {
		match := byDayPattern.FindStringSubmatch(byDay)
		if match == nil {
			return time.Time{}, false
		}
		nth := 1
		if match[1] != "" && match[1] != "+" {
			if nth, err = strconv.Atoi(match[1]); err != nil || nth == 0 {
				return time.Time{}, false
			}
		}
		day = nthWeekday(year, time.Month(month), icsWeekdays[match[2]], nth)
	}
	return time.Date(year, time.Month(month), day, first.Hour(), first.Minute(), first.Second(), 0, time.UTC), true
}

// nthWeekday returns the day of the month of the nth weekday, counting from
// the end when nth is negative.
func nthWeekday(year int, month time.Month, weekday time.Weekday, nth int) int {
	if nth > 0 {
		first := time.Date(year, month, 1, 0, 0, 0, 0, time.UTC)
		return 1 + (int(weekday)-int(first.Weekday())+7)%7 + (nth-1)*7
	}
	last := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC)
	return last.Day() - (int(last.Weekday())-int(weekday)+7)%7 + (nth+1)*7
}

var durationPattern = regexp.MustCompile(`^([+-])?P(?:(\d+)W)?(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$`)

func parseICSDuration(value string) (time.Duration, error) {
	match := durationPattern.FindStringSubmatch(strings.TrimSpace(value))
	if match == nil {
		return 0, fmt.Errorf("invalid duration %q", value)
	}
	units := []time.Duration{7 * 24 * time.Hour, 24 * time.Hour, time.Hour, time.Minute, time.Second}
	var total time.Duration
	for i, unit := range units {
		if match[i+2] != "" {
			n, _ := strconv.Atoi(match[i+2])
			total += time.Duration(n) * unit
		}
	}
	if match[1] == "-" {
		total = -total
	}
	return total, nil
}
