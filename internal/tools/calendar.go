package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"example.com/exchange-mcp/internal/ews"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type ExchangeEventsInput struct {
	Action             string   `json:"action" jsonschema:"Operation to perform"`
	Account            string   `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	Calendar           string   `json:"calendar,omitempty" jsonschema:"Calendar folder ID; defaults to the primary calendar"`
	IncludeDeleted     bool     `json:"include_deleted,omitempty" jsonschema:"Include recoverable calendars from Deleted Items; used by the calendars action"`
	Query              string   `json:"query,omitempty" jsonschema:"Text search over occurrences in the range, used by search. Terms are ANDed and case-insensitive; a quoted value may contain spaces, and a subject:, location:, body:, organizer:, attendee:, or all: prefix restricts a term. Example: subject:pizza hygge"`
	ID                 string   `json:"id,omitempty" jsonschema:"Opaque EWS calendar item or calendar folder ID"`
	ChangeKey          string   `json:"change_key,omitempty" jsonschema:"Optional EWS change key returned by get"`
	Subject            *string  `json:"subject,omitempty" jsonschema:"Event subject; required by create, and on update only changed when supplied"`
	Start              *string  `json:"start,omitempty" jsonschema:"RFC3339 range start for search, event start for create and update; required by search and create"`
	End                *string  `json:"end,omitempty" jsonschema:"RFC3339 range end for search, event end for create and update; required by search and create"`
	Limit              int      `json:"limit,omitempty" jsonschema:"Maximum events from 1 to 200; defaults to 50"`
	PageToken          string   `json:"page_token,omitempty" jsonschema:"Opaque next_page_token from a preceding search; when set, other search fields are ignored"`
	Location           *string  `json:"location,omitempty" jsonschema:"Event location; on update only changed when supplied, and an empty string clears it"`
	Body               *string  `json:"body,omitempty" jsonschema:"Plain-text event body; on update only changed when supplied"`
	RequiredAttendees  []string `json:"required_attendees,omitempty" jsonschema:"Required attendee addresses; create sets them, update replaces both attendee lists only when supplied"`
	OptionalAttendees  []string `json:"optional_attendees,omitempty" jsonschema:"Optional attendee addresses"`
	IsAllDay           *bool    `json:"is_all_day,omitempty" jsonschema:"All-day event; on update only changed when supplied"`
	ReminderMinutes    *int     `json:"reminder_minutes_before_start,omitempty" jsonschema:"Reminder lead time in minutes; zero disables reminders; omission preserves it during updates"`
	SendMeetingUpdates *bool    `json:"send_meeting_updates,omitempty" jsonschema:"Send meeting invitations on update; omitted sends them only when the event has attendees, and false never sends them"`
	Response           string   `json:"response,omitempty" jsonschema:"Invitation response: accept, tentative, or decline"`
	Destination        string   `json:"destination,omitempty" jsonschema:"Destination calendar folder ID; required by move"`
	Name               string   `json:"name,omitempty" jsonschema:"Display name; required by create_calendar"`
}

type CalendarsOutput struct {
	Account   string               `json:"account"`
	Calendars []ews.CalendarFolder `json:"calendars"`
}
type EventsOutput struct {
	Account       string              `json:"account"`
	Events        []ews.CalendarEvent `json:"events"`
	Scanned       int                 `json:"scanned"`
	MoreItems     bool                `json:"more_items"`
	NextPageToken string              `json:"next_page_token,omitempty"`
}
type EventOutput struct {
	Account string            `json:"account"`
	Event   ews.CalendarEvent `json:"event"`
}

// EventMutationOutput reports what changed and how far the change propagated,
// so a caller can state the blast radius without reading the event again.
type EventMutationOutput struct {
	Account        string             `json:"account"`
	Success        bool               `json:"success"`
	ID             string             `json:"id,omitempty"`
	Changed        []string           `json:"changed,omitempty"`
	Attendees      int                `json:"attendees"`
	MeetingUpdates string             `json:"meeting_updates,omitempty"`
	Event          *ews.CalendarEvent `json:"event,omitempty"`
}

func registerCalendarTools(server *mcp.Server, clients map[string]*ews.Client, defaultAccount string, mutable bool, references *referenceStore) {
	actions := []string{"calendars", "search", "get"}
	if mutable {
		actions = append(actions, "create", "update", "delete", "respond", "move", "create_calendar", "delete_calendar")
	}
	mcp.AddTool(server, actionTool[ExchangeEventsInput](
		"exchange_events",
		"Work with Exchange calendars and events. Read actions: calendars, search, get. search filters occurrences with query and reports scanned, the occurrences read from Exchange, so a narrow result set is evidence, not a truncated list; when more_items is true, continue with page_token. get returns attendees, so a mutation can report who a change notifies before it is sent. Mutation actions, when available: create, update, delete, respond, move, create_calendar, delete_calendar. update is a patch: it writes only the fields supplied, so a location change cannot blank the subject, times, body, or attendees, and it returns the stored event for verification. Mutation actions change external calendar state, may notify attendees, and must only be used when the user explicitly requests that change.",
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
			return nil, CalendarsOutput{Account: account, Calendars: items}, err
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
			if in.PageToken == "" {
				if err := requireStrings(map[string]string{"start": derefString(in.Start), "end": derefString(in.End)}); err != nil {
					return nil, nil, err
				}
				page = eventPageState{Account: account, Calendar: in.Calendar, Start: derefString(in.Start), End: derefString(in.End), Query: in.Query, Limit: clampLimit(in.Limit, 50, 200)}
			}
			result, err := client.SearchEventPage(ctx, ews.EventSearchPage{
				CalendarID: page.Calendar, Start: page.Start, End: page.End, Query: page.Query,
				Limit: page.Limit, ResumeAt: page.ResumeAt, Seen: page.Seen,
			})
			if err != nil {
				return nil, nil, err
			}
			out := EventsOutput{Account: account, Events: result.Events, Scanned: result.Scanned, MoreItems: result.More}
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
			item, err := client.GetEvent(ctx, in.ID)
			return nil, EventOutput{Account: account, Event: item}, err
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
				existing, getErr := client.GetEvent(ctx, in.ID)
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
				id, err = client.UpdateEvent(ctx, event, changed, out.MeetingUpdates)
			}
			out.ID, out.Success = id, err == nil
			if err == nil {
				// Return the stored event so the caller can verify without a second call.
				if fresh, getErr := client.GetEvent(ctx, id); getErr == nil {
					out.Event = &fresh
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
			err = client.DeleteEvent(ctx, in.ID)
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
			err = client.RespondToInvitation(ctx, in.ID, in.Response)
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
			id, err := client.MoveEvent(ctx, in.ID, in.Destination)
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
			err = client.DeleteCalendar(ctx, in.ID)
			return nil, MutationOutput{Account: account, Success: err == nil}, err
		default:
			return nil, nil, fmt.Errorf("unsupported exchange_events action %q", in.Action)
		}
	})
}

// eventFromResourceInput maps the resource-style input to an event plus the list
// of fields the caller actually supplied, which is what makes update a patch.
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
