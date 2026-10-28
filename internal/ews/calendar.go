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
	ID                string   `json:"id"`
	ChangeKey         string   `json:"change_key,omitempty"`
	Subject           string   `json:"subject"`
	Start             string   `json:"start"`
	End               string   `json:"end"`
	Location          string   `json:"location,omitempty"`
	Body              string   `json:"body,omitempty"`
	Organizer         string   `json:"organizer,omitempty"`
	RequiredAttendees []string `json:"required_attendees,omitempty"`
	OptionalAttendees []string `json:"optional_attendees,omitempty"`
	IsAllDay          bool     `json:"is_all_day"`
	ReminderIsSet     bool     `json:"reminder_is_set"`
	ReminderMinutes   int      `json:"reminder_minutes_before_start,omitempty"`
	ReminderSpecified bool     `json:"-"`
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
	"subject":   {"item:Subject"},
	"start":     {"calendar:Start"},
	"end":       {"calendar:End"},
	"location":  {"calendar:Location"},
	"allday":    {"calendar:IsAllDayEvent"},
	"body":      {"item:Body"},
	"attendees": {"item:RequiredAttendees", "item:OptionalAttendees"},
	"reminder":  {"item:ReminderIsSet"},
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

// UpdateEvent writes only the named fields, leaving every other property
// untouched on the server, so changing a location cannot blank the subject,
// times, body, or attendees. meetingUpdates selects the EWS meeting-update mode;
// an empty value means MeetingUpdatesChanged.
func (c *Client) UpdateEvent(ctx context.Context, e CalendarEvent, fields []string, meetingUpdates string) (string, error) {
	if e.ID == "" {
		return "", errors.New("event ID is required")
	}
	if len(fields) == 0 {
		return "", fmt.Errorf("update requires at least one field to change; choose from %s", strings.Join(UpdateEventNames(), ", "))
	}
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
	changeKey := ""
	if e.ChangeKey != "" {
		changeKey = ` ChangeKey="` + escape(e.ChangeKey) + `"`
	}
	body := `<m:UpdateItem ConflictResolution="AutoResolve" SendMeetingInvitationsOrCancellations="` + meetingUpdates + `"><m:ItemChanges><t:ItemChange><t:ItemId Id="` + escape(e.ID) + `"` + changeKey + `/><t:Updates>` + updates.String() + `</t:Updates></t:ItemChange></m:ItemChanges></m:UpdateItem>`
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
	return `<t:Subject>` + escape(e.Subject) + `</t:Subject><t:Body BodyType="Text">` + escape(e.Body) + `</t:Body>` + reminder + `<t:Start>` + escape(e.Start) + `</t:Start><t:End>` + escape(e.End) + `</t:End><t:IsAllDayEvent>` + fmt.Sprintf("%t", e.IsAllDay) + `</t:IsAllDayEvent><t:Location>` + escape(e.Location) + `</t:Location>` + attendeesXML("RequiredAttendees", e.RequiredAttendees) + attendeesXML("OptionalAttendees", e.OptionalAttendees)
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
	ReminderIsSet   bool          `xml:"ReminderIsSet"`
	ReminderMinutes int           `xml:"ReminderMinutesBeforeStart"`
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
		e := CalendarEvent{ID: x.ID.ID, ChangeKey: x.ID.ChangeKey, Subject: x.Subject, Start: x.Start, End: x.End, Location: x.Location, Body: x.Body.Value, IsAllDay: x.IsAllDay, ReminderIsSet: x.ReminderIsSet, ReminderMinutes: x.ReminderMinutes}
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
