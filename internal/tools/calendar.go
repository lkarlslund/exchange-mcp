package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"example.com/exchange-mcp/internal/ews"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type ExchangeEventsInput struct {
	Action             string           `json:"action" jsonschema:"Operation to perform"`
	Account            string           `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	Calendar           string           `json:"calendar,omitempty" jsonschema:"Calendar folder ID; defaults to the primary calendar"`
	IncludeDeleted     bool             `json:"include_deleted,omitempty" jsonschema:"Include recoverable calendars from Deleted Items; used by the calendars action"`
	Timezone           string           `json:"timezone,omitempty" jsonschema:"IANA timezone name such as Europe/Copenhagen; search, get, create, and update also report start_local and end_local rendered in it"`
	Query              string           `json:"query,omitempty" jsonschema:"Text search over occurrences in the range, used by search. Terms are ANDed and case-insensitive; a quoted value may contain spaces, and a subject:, location:, body:, organizer:, attendee:, or all: prefix restricts a term. Example: subject:pizza hygge"`
	ID                 string           `json:"id,omitempty" jsonschema:"Opaque EWS calendar item or calendar folder ID"`
	ChangeKey          string           `json:"change_key,omitempty" jsonschema:"Optional EWS change key returned by get"`
	Subject            *string          `json:"subject,omitempty" jsonschema:"Event subject; required by create, and on update only changed when supplied"`
	Start              *string          `json:"start,omitempty" jsonschema:"RFC3339 range start for search, event start for create and update; required by search and create"`
	End                *string          `json:"end,omitempty" jsonschema:"RFC3339 range end for search, event end for create and update; required by search and create"`
	Limit              int              `json:"limit,omitempty" jsonschema:"Maximum events from 1 to 200; defaults to 50"`
	PageToken          string           `json:"page_token,omitempty" jsonschema:"Opaque next_page_token from a preceding search; when set, other search fields are ignored"`
	Location           *string          `json:"location,omitempty" jsonschema:"Event location; on update only changed when supplied, and an empty string clears it"`
	Body               *string          `json:"body,omitempty" jsonschema:"Plain-text event body; on update only changed when supplied"`
	RequiredAttendees  []string         `json:"required_attendees,omitempty" jsonschema:"Required attendee addresses; create sets them, update replaces both attendee lists only when supplied"`
	OptionalAttendees  []string         `json:"optional_attendees,omitempty" jsonschema:"Optional attendee addresses"`
	IsAllDay           *bool            `json:"is_all_day,omitempty" jsonschema:"All-day event; on update only changed when supplied"`
	ReminderMinutes    *int             `json:"reminder_minutes_before_start,omitempty" jsonschema:"Reminder lead time in minutes; zero disables reminders; omission preserves it during updates"`
	SendMeetingUpdates *bool            `json:"send_meeting_updates,omitempty" jsonschema:"Send meeting invitations on update; omitted sends them only when the event has attendees, and false never sends them"`
	AllOccurrences     *bool            `json:"all_occurrences,omitempty" jsonschema:"Apply an update to the whole series; requires the id of a series master, which search results are not, as they list expanded occurrences"`
	Recurrence         *RecurrenceInput `json:"recurrence,omitempty" jsonschema:"Recurring series pattern; create sets it and update replaces it when supplied"`
	Response           string           `json:"response,omitempty" jsonschema:"Invitation response: accept, tentative, or decline"`
	Destination        string           `json:"destination,omitempty" jsonschema:"Destination calendar folder ID; required by move"`
	Name               string           `json:"name,omitempty" jsonschema:"Display name; required by create_calendar"`
}

type CalendarsOutput struct {
	Account   string            `json:"account"`
	Calendars []CalendarSummary `json:"calendars"`
}
type EventsOutput struct {
	Account       string         `json:"account"`
	Events        []EventSummary `json:"events"`
	Scanned       int            `json:"scanned"`
	MoreItems     bool           `json:"more_items"`
	NextPageToken string         `json:"next_page_token,omitempty"`
}
type EventOutput struct {
	Account string       `json:"account"`
	Event   EventSummary `json:"event"`
}

// EventMutationOutput reports what changed and how far the change propagated,
// so a caller can state the blast radius without reading the event again.
type EventMutationOutput struct {
	Account        string        `json:"account"`
	Success        bool          `json:"success"`
	ID             string        `json:"id,omitempty"`
	Reference      string        `json:"event_ref,omitempty"`
	Changed        []string      `json:"changed,omitempty"`
	Attendees      int           `json:"attendees"`
	AllOccurrences bool          `json:"all_occurrences,omitempty"`
	MeetingUpdates string        `json:"meeting_updates,omitempty"`
	Event          *EventSummary `json:"event,omitempty"`
}

// validateAllOccurrences fails before the write: EWS only accepts
// AffectedEventInstances on a series master, and a CalendarView search returns
// expanded occurrences, so an occurrence ID with all_occurrences set would
// otherwise reach Exchange as an opaque error.
func validateAllOccurrences(event ews.CalendarEvent, allOccurrences bool) error {
	if !allOccurrences || event.IsSeriesMaster {
		return nil
	}
	return fmt.Errorf("all_occurrences needs the series master of the series, and the event %q is %s", event.ID, eventKind(event))
}

// eventKind names an event the way a caller has to reason about it, which
// matters because a recurring series can be edited as a whole only through its
// series master.
func eventKind(event ews.CalendarEvent) string {
	switch {
	case event.IsSeriesMaster:
		return "a series master"
	case event.IsOccurrence:
		return "a single occurrence"
	case event.IsRecurring:
		return "a recurring series"
	default:
		return "a single event"
	}
}

// EventSummary is the tool-facing view of an event. EWS IDs are long opaque
// strings, so a compact event_ref is offered alongside the raw ID for
// follow-up calls, and the same times are rendered in the requested timezone.
type EventSummary struct {
	ews.CalendarEvent
	Reference  string `json:"event_ref"`
	StartLocal string `json:"start_local,omitempty"`
	EndLocal   string `json:"end_local,omitempty"`
	Timezone   string `json:"timezone,omitempty"`
}

// CalendarSummary pairs a calendar with a compact calendar_ref.
type CalendarSummary struct {
	ews.CalendarFolder
	Reference string `json:"calendar_ref"`
}

// summarizeEvent records a reference and renders local times when a timezone
// was requested.
func summarizeEvent(references *referenceStore, account string, event ews.CalendarEvent, timezone string, location *time.Location) EventSummary {
	summary := EventSummary{CalendarEvent: event, Reference: references.rememberObject("event", account, event.ID), Timezone: timezone}
	if location != nil {
		summary.StartLocal = localTime(event.Start, location)
		summary.EndLocal = localTime(event.End, location)
	}
	return summary
}

func summarizeEvents(references *referenceStore, account string, events []ews.CalendarEvent, timezone string, location *time.Location) []EventSummary {
	out := make([]EventSummary, 0, len(events))
	for _, event := range events {
		out = append(out, summarizeEvent(references, account, event, timezone, location))
	}
	return out
}

func summarizeCalendars(references *referenceStore, account string, folders []ews.CalendarFolder) []CalendarSummary {
	out := make([]CalendarSummary, 0, len(folders))
	for _, folder := range folders {
		out = append(out, CalendarSummary{CalendarFolder: folder, Reference: references.rememberObject("calendar", account, folder.ID)})
	}
	return out
}

// loadTimezone accepts an IANA zone name, which is what callers know about their
// own calendar; an empty value leaves the UTC wire format untouched.
func loadTimezone(name string) (*time.Location, error) {
	if strings.TrimSpace(name) == "" {
		return nil, nil
	}
	location, err := time.LoadLocation(strings.TrimSpace(name))
	if err != nil {
		return nil, fmt.Errorf("timezone must be an IANA name such as Europe/Copenhagen: %w", err)
	}
	return location, nil
}

func localTime(value string, location *time.Location) string {
	if location == nil {
		return ""
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return ""
	}
	return parsed.In(location).Format("Mon 2006-01-02 15:04 MST")
}

// resolveEventID accepts a raw EWS item ID or the compact event_ref returned by
// search and get. A reference is scoped to the account and to the lifetime of
// this server process, so an expired reference is reported, not passed on.
func resolveEventID(references *referenceStore, account, value string) (string, error) {
	if !strings.HasPrefix(value, "evt_") {
		return value, nil
	}
	id, err := references.resolveObject("event", account, value)
	if err != nil {
		return "", fmt.Errorf("event %w", err)
	}
	return id, nil
}

// resolveCalendarID accepts a raw folder ID, a distinguished name such as
// calendar, or the compact calendar_ref returned by the calendars action.
func resolveCalendarID(references *referenceStore, account, value string) (string, error) {
	if !strings.HasPrefix(value, "cal_") {
		return value, nil
	}
	id, err := references.resolveObject("calendar", account, value)
	if err != nil {
		return "", fmt.Errorf("calendar %w", err)
	}
	return id, nil
}

func registerCalendarTools(server *mcp.Server, clients map[string]*ews.Client, defaultAccount string, mutable bool, references *referenceStore) {
	actions := []string{"calendars", "search", "get"}
	if mutable {
		actions = append(actions, "create", "update", "delete", "respond", "move", "create_calendar", "delete_calendar")
	}
	mcp.AddTool(server, actionTool[ExchangeEventsInput](
		"exchange_events",
		"Work with Exchange calendars and events. Read actions: calendars, search, get. search filters occurrences with query and reports scanned, the occurrences read from Exchange, so a narrow result set is evidence, not a truncated list; when more_items is true, continue with page_token. Rows report is_recurring, is_occurrence, and is_series_master, and a series master also reports its recurrence pattern; search lists expanded occurrences, not masters. get returns attendees, so a mutation can report who a change notifies before it is sent. Results carry a compact event_ref and calendar_ref alongside the raw EWS IDs, and both are accepted wherever an event or calendar ID is taken; references expire with the server process. Pass timezone (an IANA name such as Europe/Copenhagen) to read the same times as start_local and end_local. Mutation actions, when available: create, update, delete, respond, move, create_calendar, delete_calendar. create can start a recurring series with recurrence, update can replace the pattern, and all_occurrences edits the whole series through a series master. update is a patch: it writes only the fields supplied, so a location change cannot blank the subject, times, body, or attendees, and it returns the stored event for verification. Mutation actions change external calendar state, may notify attendees, and must only be used when the user explicitly requests that change.",
		actions,
		mutable,
	), func(ctx context.Context, _ *mcp.CallToolRequest, in ExchangeEventsInput) (*mcp.CallToolResult, any, error) {
		switch in.Action {
		case "calendars":
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			items, err := client.ListCalendars(ctx, in.IncludeDeleted)
			if err != nil {
				return nil, nil, err
			}
			return nil, CalendarsOutput{Account: account, Calendars: summarizeCalendars(references, account, items)}, nil
		case "search":
			var page eventPageState
			var err error
			requestedAccount := in.Account
			if in.PageToken != "" {
				page, err = references.resolveEventPage(requestedAccount, in.PageToken)
				if err != nil {
					return nil, nil, err
				}
				requestedAccount = page.Account
			}
			client, account, err := clientFor(clients, defaultAccount, requestedAccount)
			if err != nil {
				return nil, nil, err
			}
			location, err := loadTimezone(in.Timezone)
			if err != nil {
				return nil, nil, err
			}
			if in.PageToken == "" {
				if err := requireStrings(map[string]string{"start": derefString(in.Start), "end": derefString(in.End)}); err != nil {
					return nil, nil, err
				}
				calendarID, err := resolveCalendarID(references, account, in.Calendar)
				if err != nil {
					return nil, nil, err
				}
				page = eventPageState{Account: account, Calendar: calendarID, Start: derefString(in.Start), End: derefString(in.End), Query: in.Query, Limit: clampLimit(in.Limit, 50, 200)}
			}
			result, err := client.SearchEventPage(ctx, ews.EventSearchPage{
				CalendarID: page.Calendar, Start: page.Start, End: page.End, Query: page.Query,
				Limit: page.Limit, ResumeAt: page.ResumeAt, Seen: page.Seen,
			})
			if err != nil {
				return nil, nil, err
			}
			out := EventsOutput{
				Account:   account,
				Events:    summarizeEvents(references, account, result.Events, in.Timezone, location),
				Scanned:   result.Scanned,
				MoreItems: result.More,
			}
			if result.More {
				next := eventPageState{
					Account: page.Account, Calendar: result.Next.CalendarID, Start: result.Next.Start, End: result.Next.End,
					Query: result.Next.Query, Limit: result.Next.Limit, ResumeAt: result.Next.ResumeAt, Seen: result.Next.Seen,
				}
				out.NextPageToken = references.rememberEventPage(next)
			}
			return nil, out, nil
		case "get":
			if err := requireString("id", in.ID); err != nil {
				return nil, nil, err
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			location, err := loadTimezone(in.Timezone)
			if err != nil {
				return nil, nil, err
			}
			id, err := resolveEventID(references, account, in.ID)
			if err != nil {
				return nil, nil, err
			}
			item, err := client.GetEvent(ctx, id)
			if err != nil {
				return nil, nil, err
			}
			return nil, EventOutput{Account: account, Event: summarizeEvent(references, account, item, in.Timezone, location)}, nil
		case "create", "update":
			if !mutable {
				return nil, nil, fmt.Errorf("exchange_events action %s is disabled", in.Action)
			}
			event, changed := eventFromResourceInput(in)
			if in.Action == "create" {
				if err := requireStrings(map[string]string{"subject": event.Subject, "start": event.Start, "end": event.End}); err != nil {
					return nil, nil, err
				}
			} else {
				if err := requireString("id", in.ID); err != nil {
					return nil, nil, err
				}
				if len(changed) == 0 {
					return nil, nil, errors.New("update requires at least one field to change: subject, start, end, location, body, is_all_day, required_attendees, optional_attendees, or reminder_minutes_before_start")
				}
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			location, err := loadTimezone(in.Timezone)
			if err != nil {
				return nil, nil, err
			}
			if in.Action == "update" {
				event.ID, err = resolveEventID(references, account, in.ID)
				if err != nil {
					return nil, nil, err
				}
			}
			out := EventMutationOutput{Account: account, Changed: changed}
			var id string
			if in.Action == "create" {
				out.Attendees = len(event.RequiredAttendees) + len(event.OptionalAttendees)
				if out.Attendees > 0 {
					out.MeetingUpdates = ews.MeetingUpdatesAll
				} else {
					out.MeetingUpdates = "SendToNone"
				}
				id, err = client.CreateEvent(ctx, event)
			} else {
				// Read the event first so the caller learns how many attendees a
				// change would notify before the write happens.
				existing, getErr := client.GetEvent(ctx, event.ID)
				if getErr != nil {
					return nil, nil, fmt.Errorf("read event before updating: %w", getErr)
				}
				out.Attendees = len(existing.RequiredAttendees) + len(existing.OptionalAttendees)
				switch {
				case in.SendMeetingUpdates != nil && !*in.SendMeetingUpdates:
					out.MeetingUpdates = ews.MeetingUpdatesNone
				case in.SendMeetingUpdates != nil || out.Attendees > 0:
					out.MeetingUpdates = ews.MeetingUpdatesChanged
				default:
					out.MeetingUpdates = ews.MeetingUpdatesNone
				}
				if err := validateAllOccurrences(existing, in.AllOccurrences != nil && *in.AllOccurrences); err != nil {
					return nil, nil, err
				}
				out.AllOccurrences = in.AllOccurrences != nil && *in.AllOccurrences
				id, err = client.UpdateEvent(ctx, event, ews.UpdateOptions{Fields: changed, MeetingUpdates: out.MeetingUpdates, AllOccurrences: out.AllOccurrences})
			}
			out.ID, out.Success = id, err == nil
			if err == nil {
				out.Reference = references.rememberObject("event", account, id)
				// Return the stored event so the caller can verify without a second call.
				if fresh, getErr := client.GetEvent(ctx, id); getErr == nil {
					summary := summarizeEvent(references, account, fresh, in.Timezone, location)
					out.Event = &summary
				}
			}
			return nil, out, err
		case "delete":
			if !mutable {
				return nil, nil, errors.New("exchange_events action delete is disabled")
			}
			if err := requireString("id", in.ID); err != nil {
				return nil, nil, err
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			id, err := resolveEventID(references, account, in.ID)
			if err != nil {
				return nil, nil, err
			}
			err = client.DeleteEvent(ctx, id)
			return nil, MutationOutput{Account: account, Success: err == nil}, err
		case "respond":
			if !mutable {
				return nil, nil, errors.New("exchange_events action respond is disabled")
			}
			if err := requireStrings(map[string]string{"id": in.ID, "response": in.Response}); err != nil {
				return nil, nil, err
			}
			switch strings.TrimSpace(in.Response) {
			case "accept", "tentative", "decline":
			default:
				return nil, nil, errors.New("response must be accept, tentative, or decline")
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			id, err := resolveEventID(references, account, in.ID)
			if err != nil {
				return nil, nil, err
			}
			err = client.RespondToInvitation(ctx, id, in.Response)
			return nil, MutationOutput{Account: account, Success: err == nil}, err
		case "move":
			if !mutable {
				return nil, nil, errors.New("exchange_events action move is disabled")
			}
			if err := requireStrings(map[string]string{"id": in.ID, "destination": in.Destination}); err != nil {
				return nil, nil, err
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			id, err := resolveEventID(references, account, in.ID)
			if err != nil {
				return nil, nil, err
			}
			destination, err := resolveCalendarID(references, account, in.Destination)
			if err != nil {
				return nil, nil, err
			}
			id, err = client.MoveEvent(ctx, id, destination)
			return nil, MutationOutput{Account: account, Success: err == nil, ID: id}, err
		case "create_calendar":
			if !mutable {
				return nil, nil, errors.New("exchange_events action create_calendar is disabled")
			}
			if err := requireString("name", in.Name); err != nil {
				return nil, nil, err
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			id, err := client.CreateCalendar(ctx, in.Name)
			return nil, MutationOutput{Account: account, Success: err == nil, ID: id}, err
		case "delete_calendar":
			if !mutable {
				return nil, nil, errors.New("exchange_events action delete_calendar is disabled")
			}
			if err := requireString("id", in.ID); err != nil {
				return nil, nil, err
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			id, err := resolveCalendarID(references, account, in.ID)
			if err != nil {
				return nil, nil, err
			}
			err = client.DeleteCalendar(ctx, id)
			return nil, MutationOutput{Account: account, Success: err == nil}, err
		default:
			return nil, nil, fmt.Errorf("unsupported exchange_events action %q", in.Action)
		}
	})
}

// eventFromResourceInput maps the resource-style input to an event plus the list
// of fields the caller actually supplied, which is what makes update a patch.
// RecurrenceInput is the caller-facing recurrence shape; it mirrors
// ews.Recurrence with jsonschema descriptions.
type RecurrenceInput struct {
	Frequency           string   `json:"frequency" jsonschema:"Pattern type: daily, weekly, monthly_absolute, monthly_relative, yearly_absolute, or yearly_relative"`
	Interval            int      `json:"interval,omitempty" jsonschema:"Repeat every N days or weeks; only valid for daily and weekly"`
	DaysOfWeek          []string `json:"days_of_week,omitempty" jsonschema:"Day names for a weekly pattern, for example [Thursday]"`
	DayOfMonth          int      `json:"day_of_month,omitempty" jsonschema:"1 to 31 for absolute monthly and yearly patterns"`
	DayOfWeek           string   `json:"day_of_week,omitempty" jsonschema:"Day name for relative patterns, for example Thursday"`
	WeekNumber          string   `json:"week_number,omitempty" jsonschema:"first, second, third, fourth, or last for relative patterns"`
	Month               string   `json:"month,omitempty" jsonschema:"Month name for yearly patterns, for example November"`
	StartDate           string   `json:"start_date,omitempty" jsonschema:"YYYY-MM-DD the pattern starts; defaults to the event start date"`
	EndDate             string   `json:"end_date,omitempty" jsonschema:"YYYY-MM-DD the pattern ends; omit for a series with no end"`
	NumberOfOccurrences int      `json:"number_of_occurrences,omitempty" jsonschema:"Stop after this many occurrences; takes precedence over end_date"`
	RecurrenceTimeZone  string   `json:"recurrence_timezone,omitempty" jsonschema:"Windows timezone name such as W. Europe Standard Time; omitted uses the mailbox default"`
}

func (r *RecurrenceInput) recurrence() *ews.Recurrence {
	if r == nil {
		return nil
	}
	return &ews.Recurrence{
		Frequency: r.Frequency, Interval: r.Interval, DaysOfWeek: r.DaysOfWeek,
		DayOfMonth: r.DayOfMonth, DayOfWeek: r.DayOfWeek, WeekNumber: r.WeekNumber, Month: r.Month,
		StartDate: r.StartDate, EndDate: r.EndDate, NumberOfOccurrences: r.NumberOfOccurrences,
		RecurrenceTimeZone: r.RecurrenceTimeZone,
	}
}

func eventFromResourceInput(in ExchangeEventsInput) (ews.CalendarEvent, []string) {
	event := ews.CalendarEvent{ID: in.ID, ChangeKey: in.ChangeKey, RequiredAttendees: in.RequiredAttendees, OptionalAttendees: in.OptionalAttendees}
	var changed []string
	add := func(field string) { changed = append(changed, field) }
	if in.Subject != nil {
		event.Subject = *in.Subject
		add("subject")
	}
	if in.Start != nil {
		event.Start = *in.Start
		add("start")
	}
	if in.End != nil {
		event.End = *in.End
		add("end")
	}
	if in.Location != nil {
		event.Location = *in.Location
		add("location")
	}
	if in.Body != nil {
		event.Body = *in.Body
		add("body")
	}
	if in.Recurrence != nil {
		event.Recurrence = in.Recurrence.recurrence()
		add("recurrence")
	}
	if in.IsAllDay != nil {
		event.IsAllDay = *in.IsAllDay
		add("allday")
	}
	if in.RequiredAttendees != nil || in.OptionalAttendees != nil {
		add("attendees")
	}
	if in.ReminderMinutes != nil {
		event.ReminderSpecified = true
		event.ReminderMinutes = *in.ReminderMinutes
		add("reminder")
	}
	return event, changed
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
