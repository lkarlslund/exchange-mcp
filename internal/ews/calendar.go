package ews

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

type CalendarEvent struct {
	ID                string      `json:"id"`
	ChangeKey         string      `json:"change_key,omitempty"`
	Subject           string      `json:"subject"`
	Start             string      `json:"start"`
	End               string      `json:"end"`
	Location          string      `json:"location,omitempty"`
	Body              string      `json:"body,omitempty"`
	Organizer         string      `json:"organizer,omitempty"`
	RequiredAttendees []string    `json:"required_attendees,omitempty"`
	OptionalAttendees []string    `json:"optional_attendees,omitempty"`
	IsAllDay          bool        `json:"is_all_day"`
	IsRecurring       bool        `json:"is_recurring,omitempty"`
	IsOccurrence      bool        `json:"is_occurrence,omitempty"`
	IsSeriesMaster    bool        `json:"is_series_master,omitempty"`
	Recurrence        *Recurrence `json:"recurrence,omitempty"`
	ReminderIsSet     bool        `json:"reminder_is_set"`
	ReminderMinutes   int         `json:"reminder_minutes_before_start,omitempty"`
	ReminderSpecified bool        `json:"-"`
	// DeletedOccurrences lists the original start times of occurrences
	// removed from a recurring series; Exchange keeps nothing else of them.
	DeletedOccurrences []string `json:"deleted_occurrences,omitempty"`
}

// Recurrence is the pattern of a recurring series. A CalendarView search
// returns expanded occurrences, so is_recurring and is_occurrence say what a
// row is, and Recurrence is present for a series master and absent for an
// occurrence, which has no pattern of its own.
type Recurrence struct {
	Frequency           string   `json:"frequency"` // daily, weekly, monthly_absolute, monthly_relative, yearly_absolute, yearly_relative
	Interval            int      `json:"interval,omitempty"`
	DaysOfWeek          []string `json:"days_of_week,omitempty"`
	DayOfMonth          int      `json:"day_of_month,omitempty"`
	DayOfWeek           string   `json:"day_of_week,omitempty"`
	WeekNumber          string   `json:"week_number,omitempty"` // first, second, third, fourth, last
	Month               string   `json:"month,omitempty"`
	StartDate           string   `json:"start_date,omitempty"`
	EndDate             string   `json:"end_date,omitempty"`
	RangeType           string   `json:"range_type,omitempty"` // no_end, dated_end, numbered
	NumberOfOccurrences int      `json:"number_of_occurrences,omitempty"`
	RecurrenceTimeZone  string   `json:"recurrence_timezone,omitempty"` // Windows name, e.g. W. Europe Standard Time
}

// recurrenceXML mirrors the elements Exchange may put inside a CalendarItem
// Recurrence element. Occurrence responses name the patterns with a Pattern
// suffix, so both spellings are decoded and an unknown shape leaves Recurrence
// nil rather than reporting a pattern that was not there.
type recurrenceXML struct {
	Daily              *recurrencePatternXML `xml:"Daily"`
	DailyPattern       *recurrencePatternXML `xml:"DailyPattern"`
	Weekly             *recurrencePatternXML `xml:"Weekly"`
	WeeklyPattern      *recurrencePatternXML `xml:"WeeklyPattern"`
	AbsoluteMonthly    *recurrencePatternXML `xml:"AbsoluteMonthly"`
	AbsoluteMonthlyPat *recurrencePatternXML `xml:"AbsoluteMonthlyPattern"`
	RelativeMonthly    *recurrencePatternXML `xml:"RelativeMonthly"`
	RelativeMonthlyPat *recurrencePatternXML `xml:"RelativeMonthlyPattern"`
	AbsoluteYearly     *recurrencePatternXML `xml:"AbsoluteYearly"`
	AbsoluteYearlyPat  *recurrencePatternXML `xml:"AbsoluteYearlyPattern"`
	RelativeYearly     *recurrencePatternXML `xml:"RelativeYearly"`
	RelativeYearlyPat  *recurrencePatternXML `xml:"RelativeYearlyPattern"`
}

type recurrencePatternXML struct {
	Interval   int    `xml:"Interval"`
	DaysOfWeek string `xml:"DaysOfWeek"`
	DayOfMonth int    `xml:"DayOfMonth"`
	DayOfWeek  string `xml:"DayOfWeek"`
	WeekNumber string `xml:"WeekNumber"`
	Month      string `xml:"Month"`
	Range      struct {
		RecurrenceTimeZone  string `xml:"RecurrenceTimeZone"`
		StartDate           string `xml:"StartDate"`
		EndDate             string `xml:"EndDate"`
		NumberOfOccurrences int    `xml:"NumberOfOccurrences"`
		RecurrenceRangeType string `xml:"RecurrenceRangeType"`
	} `xml:"Range"`
}

// recurrence picks the one pattern element Exchange sent, if any.
func (r recurrenceXML) recurrence() *Recurrence {
	for _, choice := range []struct {
		frequency string
		pattern   *recurrencePatternXML
	}{
		{"daily", r.Daily}, {"daily", r.DailyPattern},
		{"weekly", r.Weekly}, {"weekly", r.WeeklyPattern},
		{"monthly_absolute", r.AbsoluteMonthly}, {"monthly_absolute", r.AbsoluteMonthlyPat},
		{"monthly_relative", r.RelativeMonthly}, {"monthly_relative", r.RelativeMonthlyPat},
		{"yearly_absolute", r.AbsoluteYearly}, {"yearly_absolute", r.AbsoluteYearlyPat},
		{"yearly_relative", r.RelativeYearly}, {"yearly_relative", r.RelativeYearlyPat},
	} {
		if choice.pattern == nil {
			continue
		}
		out := &Recurrence{
			Frequency: choice.frequency, Interval: choice.pattern.Interval,
			DayOfMonth: choice.pattern.DayOfMonth, DayOfWeek: choice.pattern.DayOfWeek,
			WeekNumber: choice.pattern.WeekNumber, Month: choice.pattern.Month,
			StartDate: choice.pattern.Range.StartDate, EndDate: choice.pattern.Range.EndDate,
			NumberOfOccurrences: choice.pattern.Range.NumberOfOccurrences,
			RangeType:           choice.pattern.Range.RecurrenceRangeType,
		}
		if name, ok := recurrenceRangeNames[out.RangeType]; ok {
			out.RangeType = name
		}
		if out.RangeType == "" {
			switch {
			case out.NumberOfOccurrences > 0:
				out.RangeType = "numbered"
			case out.EndDate != "":
				out.RangeType = "dated_end"
			default:
				out.RangeType = "no_end"
			}
		}
		if days := strings.Fields(choice.pattern.DaysOfWeek); len(days) > 0 {
			out.DaysOfWeek = days
		}
		if out.Interval == 0 {
			out.Interval = 1
		}
		if out.RecurrenceTimeZone == "" {
			out.RecurrenceTimeZone = choice.pattern.Range.RecurrenceTimeZone
		}
		return out
	}
	return nil
}

type CalendarFolder struct {
	ID        string `json:"id"`
	ChangeKey string `json:"change_key,omitempty"`
	Name      string `json:"name"`
	Primary   bool   `json:"primary"`
	Deleted   bool   `json:"deleted"`
}

func (c *Client) ListCalendars(ctx context.Context, includeDeleted bool) ([]CalendarFolder, error) {
	primary, err := c.getPrimaryCalendar(ctx)
	if err != nil {
		return nil, err
	}
	all, err := c.findCalendars(ctx, "msgfolderroot")
	if err != nil {
		return nil, err
	}
	deleted, err := c.findCalendars(ctx, "deleteditems")
	if err != nil {
		return nil, err
	}
	deletedIDs := make(map[string]bool, len(deleted))
	for _, folder := range deleted {
		deletedIDs[folder.ID] = true
	}
	out := make([]CalendarFolder, 0, len(all))
	for _, folder := range all {
		folder.Primary = folder.ID == primary.ID
		folder.Deleted = deletedIDs[folder.ID]
		if !folder.Deleted || includeDeleted {
			out = append(out, folder)
		}
	}
	return out, nil
}

func (c *Client) findCalendars(ctx context.Context, parent string) ([]CalendarFolder, error) {
	body := `<m:FindFolder Traversal="Deep"><m:FolderShape><t:BaseShape>Default</t:BaseShape><t:AdditionalProperties><t:FieldURI FieldURI="folder:FolderClass"/></t:AdditionalProperties></m:FolderShape><m:ParentFolderIds>` + folderXML(parent, parent) + `</m:ParentFolderIds></m:FindFolder>`
	var result findCalendarsEnvelope
	if err := c.do(ctx, "FindFolder", body, &result); err != nil {
		return nil, err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return nil, err
	}
	out := make([]CalendarFolder, 0, len(rm.RootFolder.Folders.Calendars))
	for _, f := range rm.RootFolder.Folders.Calendars {
		out = append(out, CalendarFolder{ID: f.ID.ID, ChangeKey: f.ID.ChangeKey, Name: f.Name})
	}
	return out, nil
}

func (c *Client) getPrimaryCalendar(ctx context.Context) (CalendarFolder, error) {
	body := `<m:GetFolder><m:FolderShape><t:BaseShape>Default</t:BaseShape></m:FolderShape><m:FolderIds><t:DistinguishedFolderId Id="calendar"/></m:FolderIds></m:GetFolder>`
	var result getCalendarFolderEnvelope
	if err := c.do(ctx, "GetFolder", body, &result); err != nil {
		return CalendarFolder{}, err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return CalendarFolder{}, err
	}
	if len(rm.Folders.Calendars) == 0 {
		return CalendarFolder{}, errors.New("primary calendar not found")
	}
	f := rm.Folders.Calendars[0]
	return CalendarFolder{ID: f.ID.ID, ChangeKey: f.ID.ChangeKey, Name: f.Name, Primary: true}, nil
}

const (
	// calendarPageEntries is the CalendarView page size used when scanning a range.
	calendarPageEntries = 200
	// calendarMaxPages bounds the CalendarView requests one search call may make.
	calendarMaxPages = 10
)

// EventSearchPage is a resumable calendar search. EWS CalendarView has no offset
// attribute, so a page resumes at the start time of the last examined occurrence
// and skips the IDs already examined at that exact start time. CalendarView
// returns occurrences chronologically and includes occurrences that overlap the
// requested range, so the two rules together keep results free of duplicates.
type EventSearchPage struct {
	CalendarID string
	Start      string
	End        string
	Query      string
	Limit      int
	ResumeAt   string   `json:",omitempty"`
	Seen       []string `json:",omitempty"`
}

type EventSearchResult struct {
	Events  []CalendarEvent
	Scanned int  // occurrences read from Exchange, which exceeds len(Events) when a query filters them out
	More    bool // more matching occurrences may exist in the range; continue with Next
	Next    EventSearchPage
}

// SearchEventPage returns up to Limit occurrences in the range, keeping only
// those matching page.Query. It never truncates silently: unless the range is
// proven exhausted, More is true and Next resumes the scan.
func (c *Client) SearchEventPage(ctx context.Context, page EventSearchPage) (EventSearchResult, error) {
	if page.Start == "" || page.End == "" {
		return EventSearchResult{}, errors.New("start and end are required")
	}
	terms, err := parseEventQuery(page.Query)
	if err != nil {
		return EventSearchResult{}, err
	}
	limit := clampEventLimit(page.Limit)
	result := EventSearchResult{Events: make([]CalendarEvent, 0, limit)}
	resumeAt, seen := page.ResumeAt, idSet(page.Seen)
	from := page.Start
	if resumeAt != "" {
		from = resumeAt
	}
	exhausted := false
	for request := 0; request < calendarMaxPages; request++ {
		events, err := c.findCalendarView(ctx, page.CalendarID, from, page.End, calendarPageEntries)
		if err != nil {
			return EventSearchResult{}, err
		}
		if len(events) == 0 {
			exhausted = true
			break
		}
		// pageFrom tracks the last examined occurrence so the next CalendarView
		// request always moves forward, even when a whole page fails the query.
		pageFrom, progressed := from, false
		stop := false
		for _, event := range events {
			result.Scanned++
			if resumeAt != "" {
				if cmp, ok := compareEventTimes(event.Start, resumeAt); ok && (cmp < 0 || (cmp == 0 && seen[event.ID])) {
					continue
				}
			}
			if cmp, ok := compareEventTimes(event.Start, pageFrom); !ok || cmp > 0 {
				pageFrom, progressed = event.Start, true
			}
			if !matchesEventQuery(event, terms) {
				continue
			}
			if len(result.Events) >= limit {
				result.More = true
				stop = true
				break
			}
			result.Events = append(result.Events, event)
			// The resume marker advances only over returned events, so an
			// occurrence that was examined but not returned is kept next page.
			if cmp, ok := compareEventTimes(event.Start, resumeAt); !ok || cmp != 0 {
				resumeAt, seen = event.Start, map[string]bool{}
			}
			seen[event.ID] = true
		}
		if stop {
			break
		}
		if len(events) < calendarPageEntries {
			exhausted = true
			break
		}
		if !progressed {
			// Every occurrence on the page shares one start time; report More so
			// the next call continues from the returned events.
			break
		}
		from = pageFrom
	}
	result.More = !exhausted
	result.Next = page
	result.Next.Limit = limit
	result.Next.ResumeAt = resumeAt
	result.Next.Seen = sortedKeys(seen)
	return result, nil
}

// SearchEvents reads every occurrence in the range, paging past the CalendarView
// page size so callers cannot silently lose events.
func (c *Client) SearchEvents(ctx context.Context, calendarID, start, end string, limit int) ([]CalendarEvent, error) {
	page := EventSearchPage{CalendarID: calendarID, Start: start, End: end, Limit: clampEventLimit(limit)}
	var out []CalendarEvent
	for request := 0; request < 40; request++ {
		result, err := c.SearchEventPage(ctx, page)
		if err != nil {
			return nil, err
		}
		out = append(out, result.Events...)
		if !result.More {
			return out, nil
		}
		page = result.Next
	}
	return nil, errors.New("event search exceeded the paging limit; narrow the date range")
}

func (c *Client) findCalendarView(ctx context.Context, calendarID, start, end string, entries int) ([]CalendarEvent, error) {
	body := `<m:FindItem Traversal="Shallow"><m:ItemShape><t:BaseShape>AllProperties</t:BaseShape><t:BodyType>Text</t:BodyType></m:ItemShape>` +
		`<m:CalendarView MaxEntriesReturned="` + strconv.Itoa(entries) + `" StartDate="` + escape(start) + `" EndDate="` + escape(end) + `"/><m:ParentFolderIds>` + folderXML(calendarID, "calendar") + `</m:ParentFolderIds></m:FindItem>`
	var result calendarItemsEnvelope
	if err := c.do(ctx, "FindItem", body, &result); err != nil {
		return nil, err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return nil, err
	}
	return convertEvents(rm.RootFolder.Items.Events), nil
}

func clampEventLimit(limit int) int {
	if limit <= 0 {
		return 50
	}
	if limit > 200 {
		return 200
	}
	return limit
}

func idSet(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// compareEventTimes orders two EWS timestamps. The boolean is false when either
// value is unparseable, which makes callers keep the occurrence rather than drop it.
func compareEventTimes(a, b string) (int, bool) {
	left, err := time.Parse(time.RFC3339, a)
	if err != nil {
		return 0, false
	}
	right, err := time.Parse(time.RFC3339, b)
	if err != nil {
		return 0, false
	}
	switch {
	case left.Before(right):
		return -1, true
	case left.After(right):
		return 1, true
	default:
		return 0, true
	}
}

func (c *Client) GetEvent(ctx context.Context, id string) (CalendarEvent, error) {
	body := `<m:GetItem><m:ItemShape><t:BaseShape>AllProperties</t:BaseShape><t:BodyType>Text</t:BodyType></m:ItemShape><m:ItemIds><t:ItemId Id="` + escape(id) + `"/></m:ItemIds></m:GetItem>`
	var result getCalendarItemEnvelope
	if err := c.do(ctx, "GetItem", body, &result); err != nil {
		return CalendarEvent{}, err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return CalendarEvent{}, err
	}
	events := convertEvents(rm.Items.Events)
	if len(events) == 0 {
		return CalendarEvent{}, errors.New("event not found")
	}
	return events[0], nil
}

func (c *Client) CreateEvent(ctx context.Context, e CalendarEvent) (string, error) {
	if e.Subject == "" || e.Start == "" || e.End == "" {
		return "", errors.New("subject, start, and end are required")
	}
	send := "SendToNone"
	if len(e.RequiredAttendees)+len(e.OptionalAttendees) > 0 {
		send = "SendToAllAndSaveCopy"
	}
	body := `<m:CreateItem SendMeetingInvitations="` + send + `"><m:Items><t:CalendarItem>` + eventFieldsXML(e) + `</t:CalendarItem></m:Items></m:CreateItem>`
	var result createCalendarItemEnvelope
	if err := c.do(ctx, "CreateItem", body, &result); err != nil {
		return "", err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return "", err
	}
	if len(rm.Items.Events) > 0 {
		return rm.Items.Events[0].ID.ID, nil
	}
	return "", nil
}

// Meeting update modes for UpdateEvent, mapped to EWS SendMeetingInvitationsOrCancellations.
const (
	MeetingUpdatesNone    = "SendNoneAndSaveCopy"
	MeetingUpdatesChanged = "SendToChangedAndSaveCopy"
	MeetingUpdatesAll     = "SendToAllAndSaveCopy"
)

// updateFieldURIs maps an update field name to the EWS field URIs it writes.
var updateFieldURIs = map[string][]string{
	"subject":    {"item:Subject"},
	"start":      {"calendar:Start"},
	"end":        {"calendar:End"},
	"location":   {"calendar:Location"},
	"allday":     {"calendar:IsAllDayEvent"},
	"recurrence": {"calendar:Recurrence"},
	"body":       {"item:Body"},
	"attendees":  {"item:RequiredAttendees", "item:OptionalAttendees"},
	"reminder":   {"item:ReminderIsSet"},
}

// UpdateEventNames lists the patchable field names, for tool descriptions and errors.
func UpdateEventNames() []string {
	names := make([]string, 0, len(updateFieldURIs))
	for name := range updateFieldURIs {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// UpdateOptions selects what an update writes and how far it reaches.
type UpdateOptions struct {
	// Fields names the properties to write; every other property is untouched.
	Fields []string
	// MeetingUpdates is one of the MeetingUpdates constants; empty means Changed.
	MeetingUpdates string
	// AllOccurrences applies the change to the whole series. EWS only accepts it
	// on a series master, so an occurrence ID with this set is an Exchange error.
	AllOccurrences bool
}

// UpdateEvent writes only the named fields, leaving every other property
// untouched on the server, so changing a location cannot blank the subject,
// times, body, or attendees.
func (c *Client) UpdateEvent(ctx context.Context, e CalendarEvent, opts UpdateOptions) (string, error) {
	if e.ID == "" {
		return "", errors.New("event ID is required")
	}
	fields := opts.Fields
	if len(fields) == 0 {
		return "", fmt.Errorf("update requires at least one field to change; choose from %s", strings.Join(UpdateEventNames(), ", "))
	}
	meetingUpdates := opts.MeetingUpdates
	if meetingUpdates == "" {
		meetingUpdates = MeetingUpdatesChanged
	}
	switch meetingUpdates {
	case MeetingUpdatesNone, MeetingUpdatesChanged, MeetingUpdatesAll:
	default:
		return "", fmt.Errorf("meeting updates must be %s, %s, or %s", MeetingUpdatesNone, MeetingUpdatesChanged, MeetingUpdatesAll)
	}
	var updates strings.Builder
	seen := map[string]bool{}
	for _, name := range fields {
		_, ok := updateFieldURIs[name]
		if !ok {
			return "", fmt.Errorf("unknown update field %q; choose from %s", name, strings.Join(UpdateEventNames(), ", "))
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		switch name {
		case "subject":
			if err := requireEventValue(name, e.Subject); err != nil {
				return "", err
			}
			updates.WriteString(setItemField("item:Subject", "<t:Subject>"+escape(e.Subject)+"</t:Subject>"))
		case "start":
			if err := requireEventValue(name, e.Start); err != nil {
				return "", err
			}
			updates.WriteString(setItemField("calendar:Start", "<t:Start>"+escape(e.Start)+"</t:Start>"))
		case "end":
			if err := requireEventValue(name, e.End); err != nil {
				return "", err
			}
			updates.WriteString(setItemField("calendar:End", "<t:End>"+escape(e.End)+"</t:End>"))
		case "location":
			updates.WriteString(setItemField("calendar:Location", "<t:Location>"+escape(e.Location)+"</t:Location>"))
		case "allday":
			updates.WriteString(setItemField("calendar:IsAllDayEvent", fmt.Sprintf("<t:IsAllDayEvent>%t</t:IsAllDayEvent>", e.IsAllDay)))
		case "recurrence":
			text := recurrenceXMLText(e.Recurrence, e.Start)
			if text == "" {
				return "", errors.New("recurrence requires a frequency of daily, weekly, monthly_absolute, monthly_relative, yearly_absolute, or yearly_relative")
			}
			updates.WriteString(setItemField("calendar:Recurrence", text))
		case "body":
			updates.WriteString(setItemField("item:Body", `<t:Body BodyType="Text">`+escape(e.Body)+`</t:Body>`))
		case "attendees":
			updates.WriteString(setItemField("item:RequiredAttendees", attendeesXML("RequiredAttendees", e.RequiredAttendees)))
			updates.WriteString(setItemField("item:OptionalAttendees", attendeesXML("OptionalAttendees", e.OptionalAttendees)))
		case "reminder":
			if !e.ReminderSpecified {
				return "", errors.New("reminder requires reminder_minutes_before_start; use a positive value to set and zero to disable")
			}
			updates.WriteString(setItemField("item:ReminderIsSet", fmt.Sprintf("<t:ReminderIsSet>%t</t:ReminderIsSet>", e.ReminderMinutes > 0)))
			if e.ReminderMinutes > 0 {
				updates.WriteString(setItemField("item:ReminderMinutesBeforeStart", "<t:ReminderMinutesBeforeStart>"+strconv.Itoa(e.ReminderMinutes)+"</t:ReminderMinutesBeforeStart>"))
			}
		}
	}
	if e.ChangeKey == "" {
		key, err := c.currentChangeKey(ctx, e.ID)
		if err != nil {
			return "", err
		}
		e.ChangeKey = key
	}
	changeKey := ` ChangeKey="` + escape(e.ChangeKey) + `"`
	affected := ""
	if opts.AllOccurrences {
		affected = ` AffectedEventInstances="AllOccurrences"`
	}
	body := `<m:UpdateItem ConflictResolution="AutoResolve"` + affected + ` SendMeetingInvitationsOrCancellations="` + meetingUpdates + `"><m:ItemChanges><t:ItemChange><t:ItemId Id="` + escape(e.ID) + `"` + changeKey + `/><t:Updates>` + updates.String() + `</t:Updates></t:ItemChange></m:ItemChanges></m:UpdateItem>`
	var result updateCalendarItemEnvelope
	if err := c.do(ctx, "UpdateItem", body, &result); err != nil {
		return "", err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return "", err
	}
	if len(rm.Items.Events) > 0 {
		return rm.Items.Events[0].ID.ID, nil
	}
	return e.ID, nil
}

func setItemField(uri, value string) string {
	if value == "" {
		return ""
	}
	return `<t:SetItemField><t:FieldURI FieldURI="` + uri + `"/><t:CalendarItem>` + value + `</t:CalendarItem></t:SetItemField>`
}

func requireEventValue(name, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s is required when updating %s", name, name)
	}
	return nil
}

func (c *Client) DeleteEvent(ctx context.Context, id string) error {
	return c.deleteCalendarItem(ctx, id, "SendToAllAndSaveCopy")
}

func (c *Client) MoveEvent(ctx context.Context, id, calendarID string) (string, error) {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(calendarID) == "" {
		return "", errors.New("event ID and destination calendar are required")
	}
	body := `<m:MoveItem><m:ToFolderId>` + folderXML(calendarID, "calendar") + `</m:ToFolderId><m:ItemIds><t:ItemId Id="` + escape(id) + `"/></m:ItemIds></m:MoveItem>`
	var result moveCalendarItemEnvelope
	if err := c.do(ctx, "MoveItem", body, &result); err != nil {
		return "", err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return "", err
	}
	if len(rm.Items.Events) == 0 {
		return "", nil
	}
	return rm.Items.Events[0].ID.ID, nil
}

func (c *Client) CreateCalendar(ctx context.Context, name string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", errors.New("calendar name is required")
	}
	body := `<m:CreateFolder><m:ParentFolderId><t:DistinguishedFolderId Id="msgfolderroot"/></m:ParentFolderId><m:Folders><t:CalendarFolder><t:DisplayName>` + escape(name) + `</t:DisplayName></t:CalendarFolder></m:Folders></m:CreateFolder>`
	var result createCalendarFolderEnvelope
	if err := c.do(ctx, "CreateFolder", body, &result); err != nil {
		return "", err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return "", err
	}
	if len(rm.Folders.Calendars) == 0 {
		return "", nil
	}
	return rm.Folders.Calendars[0].ID.ID, nil
}

func (c *Client) DeleteCalendar(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" || id == "calendar" {
		return errors.New("a non-default calendar folder ID is required")
	}
	body := `<m:DeleteFolder DeleteType="MoveToDeletedItems"><m:FolderIds><t:FolderId Id="` + escape(id) + `"/></m:FolderIds></m:DeleteFolder>`
	var result deleteCalendarFolderEnvelope
	if err := c.do(ctx, "DeleteFolder", body, &result); err != nil {
		return err
	}
	rm := result.Body.Response.ResponseMessages.Message
	return responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText)
}
func (c *Client) deleteCalendarItem(ctx context.Context, id, send string) error {
	if id == "" {
		return errors.New("event ID is required")
	}
	body := `<m:DeleteItem DeleteType="MoveToDeletedItems" SendMeetingCancellations="` + send + `"><m:ItemIds><t:ItemId Id="` + escape(id) + `"/></m:ItemIds></m:DeleteItem>`
	var result deleteItemEnvelope
	if err := c.do(ctx, "DeleteItem", body, &result); err != nil {
		return err
	}
	rm := result.Body.Response.ResponseMessages.Message
	return responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText)
}

func (c *Client) RespondToInvitation(ctx context.Context, id, response string) error {
	types := map[string]string{"accept": "AcceptItem", "tentative": "TentativelyAcceptItem", "decline": "DeclineItem"}
	typ, ok := types[response]
	if !ok {
		return fmt.Errorf("response must be accept, tentative, or decline")
	}
	body := `<m:CreateItem MessageDisposition="SendAndSaveCopy"><m:Items><t:` + typ + `><t:ReferenceItemId Id="` + escape(id) + `"/></t:` + typ + `></m:Items></m:CreateItem>`
	var result createCalendarItemEnvelope
	if err := c.do(ctx, "CreateItem", body, &result); err != nil {
		return err
	}
	rm := result.Body.Response.ResponseMessages.Message
	return responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText)
}

func eventFieldsXML(e CalendarEvent) string {
	reminder := `<t:ReminderIsSet>false</t:ReminderIsSet>`
	if e.ReminderSpecified && e.ReminderMinutes > 0 {
		reminder = `<t:ReminderIsSet>true</t:ReminderIsSet><t:ReminderMinutesBeforeStart>` + strconv.Itoa(e.ReminderMinutes) + `</t:ReminderMinutesBeforeStart>`
	}
	return `<t:Subject>` + escape(e.Subject) + `</t:Subject><t:Body BodyType="Text">` + escape(e.Body) + `</t:Body>` + reminder + `<t:Start>` + escape(e.Start) + `</t:Start><t:End>` + escape(e.End) + `</t:End><t:IsAllDayEvent>` + fmt.Sprintf("%t", e.IsAllDay) + `</t:IsAllDayEvent>` + recurrenceXMLText(e.Recurrence, e.Start) + `<t:Location>` + escape(e.Location) + `</t:Location>` + attendeesXML("RequiredAttendees", e.RequiredAttendees) + attendeesXML("OptionalAttendees", e.OptionalAttendees)
}

// recurrenceRangeNames maps EWS RecurrenceRangeType values to the lowercase
// names this package accepts on the way in, so a pattern read from Exchange can
// be sent back unchanged.
var recurrenceRangeNames = map[string]string{"NoEnd": "no_end", "Endated": "dated_end", "Numbered": "numbered"}

// recurrencePatternElements names the EWS pattern element for each frequency.
var recurrencePatternElements = map[string]string{
	"daily": "Daily", "weekly": "Weekly",
	"monthly_absolute": "AbsoluteMonthly", "monthly_relative": "RelativeMonthly",
	"yearly_absolute": "AbsoluteYearly", "yearly_relative": "RelativeYearly",
}

// recurrenceXMLText writes a recurrence pattern for CreateItem. Range.StartDate
// is required by EWS, so a pattern without one inherits the appointment start
// date. interval is only written for the patterns that define it; sending it on
// a monthly or yearly pattern fails schema validation.
func recurrenceXMLText(recurrence *Recurrence, eventStart string) string {
	if recurrence == nil {
		return ""
	}
	pattern, ok := recurrencePatternElements[recurrence.Frequency]
	if !ok {
		return ""
	}
	interval := recurrence.Interval
	if interval <= 0 {
		interval = 1
	}
	var b strings.Builder
	b.WriteString("<t:Recurrence><t:" + pattern + ">")
	if pattern == "Daily" || pattern == "Weekly" {
		b.WriteString("<t:Interval>" + strconv.Itoa(interval) + "</t:Interval>")
	}
	if len(recurrence.DaysOfWeek) > 0 {
		b.WriteString("<t:DaysOfWeek>" + escape(strings.Join(recurrence.DaysOfWeek, " ")) + "</t:DaysOfWeek>")
	}
	if recurrence.DayOfMonth > 0 {
		b.WriteString("<t:DayOfMonth>" + strconv.Itoa(recurrence.DayOfMonth) + "</t:DayOfMonth>")
	}
	if recurrence.DayOfWeek != "" {
		b.WriteString("<t:DayOfWeek>" + escape(recurrence.DayOfWeek) + "</t:DayOfWeek>")
	}
	if recurrence.WeekNumber != "" {
		b.WriteString("<t:WeekNumber>" + escape(recurrence.WeekNumber) + "</t:WeekNumber>")
	}
	if recurrence.Month != "" {
		b.WriteString("<t:Month>" + escape(recurrence.Month) + "</t:Month>")
	}
	startDate := recurrence.StartDate
	if startDate == "" {
		startDate = eventStart
		if date, _, found := strings.Cut(startDate, "T"); found {
			startDate = date
		}
	}
	b.WriteString("<t:Range><t:StartDate>" + escape(startDate) + "</t:StartDate>")
	switch {
	case recurrence.NumberOfOccurrences > 0:
		b.WriteString("<t:NumberOfOccurrences>" + strconv.Itoa(recurrence.NumberOfOccurrences) + "</t:NumberOfOccurrences>")
	case recurrence.EndDate != "":
		b.WriteString("<t:EndDate>" + escape(recurrence.EndDate) + "</t:EndDate>")
	}
	if recurrence.RecurrenceTimeZone != "" {
		b.WriteString("<t:RecurrenceTimeZone>" + escape(recurrence.RecurrenceTimeZone) + "</t:RecurrenceTimeZone>")
	}
	switch {
	case recurrence.NumberOfOccurrences > 0:
		b.WriteString("<t:RecurrenceRangeType>Numbered</t:RecurrenceRangeType>")
	case recurrence.EndDate != "":
		b.WriteString("<t:RecurrenceRangeType>Endated</t:RecurrenceRangeType>")
	default:
		b.WriteString("<t:RecurrenceRangeType>NoEnd</t:RecurrenceRangeType>")
	}
	b.WriteString("</t:Range></t:" + pattern + "></t:Recurrence>")
	return b.String()
}
func attendeesXML(kind string, values []string) string {
	var addresses []string
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			addresses = append(addresses, value)
		}
	}
	if len(addresses) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<t:" + kind + "><t:Attendees>")
	for _, v := range addresses {
		b.WriteString("<t:Attendee><t:Mailbox><t:EmailAddress>" + escape(v) + "</t:EmailAddress></t:Mailbox></t:Attendee>")
	}
	b.WriteString("</t:Attendees></t:" + kind + ">")
	return b.String()
}

type calendarEventXML struct {
	ID struct {
		ID        string `xml:"Id,attr"`
		ChangeKey string `xml:"ChangeKey,attr"`
	} `xml:"ItemId"`
	Subject  string `xml:"Subject"`
	Start    string `xml:"Start"`
	End      string `xml:"End"`
	Location string `xml:"Location"`
	Body     struct {
		Value string `xml:",chardata"`
	} `xml:"Body"`
	Organizer struct {
		Mailbox struct {
			Name  string `xml:"Name"`
			Email string `xml:"EmailAddress"`
		} `xml:"Mailbox"`
	} `xml:"Organizer"`
	// EWS nests each attendee group in an extra Attendees element:
	// RequiredAttendees > Attendees > Attendee > Mailbox.
	Required        []attendeeXML `xml:"RequiredAttendees>Attendees>Attendee"`
	Optional        []attendeeXML `xml:"OptionalAttendees>Attendees>Attendee"`
	IsAllDay        bool          `xml:"IsAllDayEvent"`
	IsRecurring     bool          `xml:"IsRecurring"`
	IsOccurrence    bool          `xml:"IsOccurrence"`
	IsSeriesMaster  bool          `xml:"IsSeriesMaster"`
	Recurrence      recurrenceXML `xml:"Recurrence"`
	ReminderIsSet   bool          `xml:"ReminderIsSet"`
	ReminderMinutes int           `xml:"ReminderMinutesBeforeStart"`
	Deleted         []struct {
		Start string `xml:"Start"`
	} `xml:"DeletedOccurrences>DeletedOccurrence"`
}
type attendeeXML struct {
	Mailbox struct {
		Name  string `xml:"Name"`
		Email string `xml:"EmailAddress"`
	} `xml:"Mailbox"`
}

func convertEvents(items []calendarEventXML) []CalendarEvent {
	out := make([]CalendarEvent, 0, len(items))
	for _, x := range items {
		e := CalendarEvent{ID: x.ID.ID, ChangeKey: x.ID.ChangeKey, Subject: x.Subject, Start: x.Start, End: x.End, Location: x.Location, Body: x.Body.Value, IsAllDay: x.IsAllDay, IsRecurring: x.IsRecurring, IsOccurrence: x.IsOccurrence, IsSeriesMaster: x.IsSeriesMaster, ReminderIsSet: x.ReminderIsSet, ReminderMinutes: x.ReminderMinutes}
		if recurrence := x.Recurrence.recurrence(); recurrence != nil {
			e.Recurrence = recurrence
		}
		e.Organizer = x.Organizer.Mailbox.Email
		if x.Organizer.Mailbox.Name != "" {
			e.Organizer = x.Organizer.Mailbox.Name + " <" + e.Organizer + ">"
		}
		for _, a := range x.Required {
			e.RequiredAttendees = append(e.RequiredAttendees, a.Mailbox.Email)
		}
		for _, a := range x.Optional {
			e.OptionalAttendees = append(e.OptionalAttendees, a.Mailbox.Email)
		}
		for _, d := range x.Deleted {
			e.DeletedOccurrences = append(e.DeletedOccurrences, d.Start)
		}
		out = append(out, e)
	}
	return out
}

type calendarResponse struct {
	ResponseClass string `xml:"ResponseClass,attr"`
	MessageText   string `xml:"MessageText"`
	ResponseCode  string `xml:"ResponseCode"`
	RootFolder    struct {
		Items struct {
			Events []calendarEventXML `xml:"CalendarItem"`
		} `xml:"Items"`
	} `xml:"RootFolder"`
	Items struct {
		Events []calendarEventXML `xml:"CalendarItem"`
	} `xml:"Items"`
}
type calendarItemsEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message calendarResponse `xml:"FindItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"FindItemResponse"`
	} `xml:"Body"`
}
type getCalendarItemEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message calendarResponse `xml:"GetItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"GetItemResponse"`
	} `xml:"Body"`
}
type createCalendarItemEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message calendarResponse `xml:"CreateItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"CreateItemResponse"`
	} `xml:"Body"`
}
type updateCalendarItemEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message calendarResponse `xml:"UpdateItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"UpdateItemResponse"`
	} `xml:"Body"`
}
type moveCalendarItemEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message calendarResponse `xml:"MoveItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"MoveItemResponse"`
	} `xml:"Body"`
}
type calendarFolderResponse struct {
	ResponseClass string `xml:"ResponseClass,attr"`
	MessageText   string `xml:"MessageText"`
	ResponseCode  string `xml:"ResponseCode"`
	Folders       struct {
		Calendars []struct {
			ID struct {
				ID        string `xml:"Id,attr"`
				ChangeKey string `xml:"ChangeKey,attr"`
			} `xml:"FolderId"`
			Name string `xml:"DisplayName"`
		} `xml:"CalendarFolder"`
	} `xml:"Folders"`
}
type createCalendarFolderEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message calendarFolderResponse `xml:"CreateFolderResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"CreateFolderResponse"`
	} `xml:"Body"`
}
type deleteCalendarFolderEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message calendarFolderResponse `xml:"DeleteFolderResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"DeleteFolderResponse"`
	} `xml:"Body"`
}
type findCalendarsEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message struct {
					ResponseClass string `xml:"ResponseClass,attr"`
					MessageText   string `xml:"MessageText"`
					ResponseCode  string `xml:"ResponseCode"`
					RootFolder    struct {
						Folders struct {
							Calendars []struct {
								ID struct {
									ID        string `xml:"Id,attr"`
									ChangeKey string `xml:"ChangeKey,attr"`
								} `xml:"FolderId"`
								Name string `xml:"DisplayName"`
							} `xml:"CalendarFolder"`
						} `xml:"Folders"`
					} `xml:"RootFolder"`
				} `xml:"FindFolderResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"FindFolderResponse"`
	} `xml:"Body"`
}
type getCalendarFolderEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message calendarFolderResponse `xml:"GetFolderResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"GetFolderResponse"`
	} `xml:"Body"`
}
