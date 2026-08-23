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
	Action            string   `json:"action" jsonschema:"Operation to perform"`
	Account           string   `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	Calendar          string   `json:"calendar,omitempty" jsonschema:"Calendar folder ID; defaults to the primary calendar"`
	IncludeDeleted    bool     `json:"include_deleted,omitempty" jsonschema:"Include recoverable calendars from Deleted Items; used by the calendars action"`
	ID                string   `json:"id,omitempty" jsonschema:"Opaque EWS calendar item or calendar folder ID"`
	ChangeKey         string   `json:"change_key,omitempty" jsonschema:"Optional EWS change key returned by get"`
	Subject           string   `json:"subject,omitempty" jsonschema:"Event subject; required by create and update"`
	Start             string   `json:"start,omitempty" jsonschema:"RFC3339 range or event start; required by search, create, and update"`
	End               string   `json:"end,omitempty" jsonschema:"RFC3339 range or event end; required by search, create, and update"`
	Limit             int      `json:"limit,omitempty" jsonschema:"Maximum events from 1 to 200; defaults to 50"`
	Location          string   `json:"location,omitempty"`
	Body              string   `json:"body,omitempty" jsonschema:"Plain-text event body"`
	RequiredAttendees []string `json:"required_attendees,omitempty"`
	OptionalAttendees []string `json:"optional_attendees,omitempty"`
	IsAllDay          bool     `json:"is_all_day,omitempty"`
	ReminderMinutes   *int     `json:"reminder_minutes_before_start,omitempty" jsonschema:"Reminder lead time in minutes; zero disables reminders; omission preserves it during updates"`
	Response          string   `json:"response,omitempty" jsonschema:"Invitation response: accept, tentative, or decline"`
	Destination       string   `json:"destination,omitempty" jsonschema:"Destination calendar folder ID; required by move"`
	Name              string   `json:"name,omitempty" jsonschema:"Display name; required by create_calendar"`
}

type CalendarAccountInput struct {
	Account        string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	IncludeDeleted bool   `json:"include_deleted,omitempty" jsonschema:"Include recoverable calendars from Deleted Items; defaults to false"`
}

type SearchEventsInput struct {
	Account  string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	Calendar string `json:"calendar,omitempty" jsonschema:"Calendar folder ID; defaults to the primary calendar"`
	Start    string `json:"start" jsonschema:"Range start as an RFC3339 timestamp"`
	End      string `json:"end" jsonschema:"Range end as an RFC3339 timestamp"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Maximum events from 1 to 200; defaults to 50"`
}

type EventIDInput struct {
	Account string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	ID      string `json:"id" jsonschema:"Opaque EWS calendar item ID"`
}

type EventInput struct {
	Account           string   `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	ID                string   `json:"id,omitempty" jsonschema:"Opaque EWS calendar item ID; required for update_event"`
	ChangeKey         string   `json:"change_key,omitempty" jsonschema:"Optional EWS change key returned by get_event"`
	Subject           string   `json:"subject"`
	Start             string   `json:"start" jsonschema:"Start as an RFC3339 timestamp"`
	End               string   `json:"end" jsonschema:"End as an RFC3339 timestamp"`
	Location          string   `json:"location,omitempty"`
	Body              string   `json:"body,omitempty" jsonschema:"Plain-text event body"`
	RequiredAttendees []string `json:"required_attendees,omitempty"`
	OptionalAttendees []string `json:"optional_attendees,omitempty"`
	IsAllDay          bool     `json:"is_all_day,omitempty"`
	ReminderMinutes   *int     `json:"reminder_minutes_before_start,omitempty" jsonschema:"Reminder lead time in minutes; zero disables reminders; omission preserves it during updates"`
}

type RespondInvitationInput struct {
	Account  string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	ID       string `json:"id" jsonschema:"Opaque EWS meeting request or calendar item ID"`
	Response string `json:"response" jsonschema:"One of accept, tentative, or decline"`
}

type CreateCalendarInput struct {
	Account string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	Name    string `json:"name" jsonschema:"Display name for the new calendar"`
}

type MoveEventInput struct {
	Account     string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	ID          string `json:"id" jsonschema:"Opaque EWS calendar item ID"`
	Destination string `json:"destination" jsonschema:"Destination calendar folder ID returned by list_calendars"`
}

type CalendarsOutput struct {
	Account   string               `json:"account"`
	Calendars []ews.CalendarFolder `json:"calendars"`
}
type EventsOutput struct {
	Account string              `json:"account"`
	Events  []ews.CalendarEvent `json:"events"`
}
type EventOutput struct {
	Account string            `json:"account"`
	Event   ews.CalendarEvent `json:"event"`
}

func registerCalendarTools(server *mcp.Server, clients map[string]*ews.Client, defaultAccount string, mutable bool) {
	actions := []string{"calendars", "search", "get"}
	if mutable {
		actions = append(actions, "create", "update", "delete", "respond", "move", "create_calendar", "delete_calendar")
	}
	mcp.AddTool(server, actionTool[ExchangeEventsInput](
		"exchange_events",
		"Work with Exchange calendars and events. Read actions: calendars, search, get. Mutation actions, when available: create, update, delete, respond, move, create_calendar, delete_calendar. Mutation actions change external calendar state, may notify attendees, and must only be used when the user explicitly requests that change.",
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
			if err := requireStrings(map[string]string{"start": in.Start, "end": in.End}); err != nil {
				return nil, nil, err
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			items, err := client.SearchEvents(ctx, in.Calendar, in.Start, in.End, in.Limit)
			return nil, EventsOutput{Account: account, Events: items}, err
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
			values := map[string]string{"subject": in.Subject, "start": in.Start, "end": in.End}
			if in.Action == "update" {
				values["id"] = in.ID
			}
			if err := requireStrings(values); err != nil {
				return nil, nil, err
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			event := eventFromResourceInput(in)
			var id string
			if in.Action == "create" {
				id, err = client.CreateEvent(ctx, event)
			} else {
				id, err = client.UpdateEvent(ctx, event)
			}
			return nil, MutationOutput{Account: account, Success: err == nil, ID: id}, err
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

func eventFromResourceInput(in ExchangeEventsInput) ews.CalendarEvent {
	return eventFromInput(EventInput{
		Account: in.Account, ID: in.ID, ChangeKey: in.ChangeKey, Subject: in.Subject, Start: in.Start, End: in.End,
		Location: in.Location, Body: in.Body, RequiredAttendees: in.RequiredAttendees, OptionalAttendees: in.OptionalAttendees,
		IsAllDay: in.IsAllDay, ReminderMinutes: in.ReminderMinutes,
	})
}

func eventFromInput(in EventInput) ews.CalendarEvent {
	event := ews.CalendarEvent{ID: in.ID, ChangeKey: in.ChangeKey, Subject: in.Subject, Start: in.Start, End: in.End, Location: in.Location, Body: in.Body, RequiredAttendees: in.RequiredAttendees, OptionalAttendees: in.OptionalAttendees, IsAllDay: in.IsAllDay}
	if in.ReminderMinutes != nil {
		event.ReminderSpecified = true
		event.ReminderMinutes = *in.ReminderMinutes
	}
	return event
}
