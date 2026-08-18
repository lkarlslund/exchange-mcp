package tools

import (
	"context"

	"example.com/exchange-mcp/internal/ews"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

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
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true}
	mcp.AddTool(server, &mcp.Tool{Name: "list_calendars", Description: "List active Exchange calendars, optionally including recoverable calendars from Deleted Items", Annotations: readOnly},
		func(ctx context.Context, _ *mcp.CallToolRequest, in CalendarAccountInput) (*mcp.CallToolResult, CalendarsOutput, error) {
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, CalendarsOutput{}, err
			}
			items, err := client.ListCalendars(ctx, in.IncludeDeleted)
			return nil, CalendarsOutput{Account: account, Calendars: items}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "search_events", Description: "List events in a time range", Annotations: readOnly},
		func(ctx context.Context, _ *mcp.CallToolRequest, in SearchEventsInput) (*mcp.CallToolResult, EventsOutput, error) {
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, EventsOutput{}, err
			}
			items, err := client.SearchEvents(ctx, in.Calendar, in.Start, in.End, in.Limit)
			return nil, EventsOutput{Account: account, Events: items}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "get_event", Description: "Read one calendar event", Annotations: readOnly},
		func(ctx context.Context, _ *mcp.CallToolRequest, in EventIDInput) (*mcp.CallToolResult, EventOutput, error) {
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, EventOutput{}, err
			}
			item, err := client.GetEvent(ctx, in.ID)
			return nil, EventOutput{Account: account, Event: item}, err
		})
	if !mutable {
		return
	}
	nondestructive, destructive := false, true
	mcp.AddTool(server, &mcp.Tool{Name: "create_event", Description: "Create a calendar event; attendees receive invitations", Annotations: &mcp.ToolAnnotations{DestructiveHint: &nondestructive}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in EventInput) (*mcp.CallToolResult, MutationOutput, error) {
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, MutationOutput{}, err
			}
			id, err := client.CreateEvent(ctx, eventFromInput(in))
			return nil, MutationOutput{Account: account, Success: err == nil, ID: id}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "update_event", Description: "Update a calendar event; changed attendees may receive notifications", Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in EventInput) (*mcp.CallToolResult, MutationOutput, error) {
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, MutationOutput{}, err
			}
			id, err := client.UpdateEvent(ctx, eventFromInput(in))
			return nil, MutationOutput{Account: account, Success: err == nil, ID: id}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "delete_event", Description: "Move a calendar event to Deleted Items and send cancellations when applicable", Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in EventIDInput) (*mcp.CallToolResult, MutationOutput, error) {
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, MutationOutput{}, err
			}
			err = client.DeleteEvent(ctx, in.ID)
			return nil, MutationOutput{Account: account, Success: err == nil}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "respond_to_invitation", Description: "Accept, tentatively accept, or decline a meeting invitation", Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in RespondInvitationInput) (*mcp.CallToolResult, MutationOutput, error) {
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, MutationOutput{}, err
			}
			err = client.RespondToInvitation(ctx, in.ID, in.Response)
			return nil, MutationOutput{Account: account, Success: err == nil}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "move_event", Description: "Move an event to another calendar; the returned item ID may change", Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in MoveEventInput) (*mcp.CallToolResult, MutationOutput, error) {
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, MutationOutput{}, err
			}
			id, err := client.MoveEvent(ctx, in.ID, in.Destination)
			return nil, MutationOutput{Account: account, Success: err == nil, ID: id}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "create_calendar", Description: "Create a secondary calendar", Annotations: &mcp.ToolAnnotations{DestructiveHint: &nondestructive}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in CreateCalendarInput) (*mcp.CallToolResult, MutationOutput, error) {
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, MutationOutput{}, err
			}
			id, err := client.CreateCalendar(ctx, in.Name)
			return nil, MutationOutput{Account: account, Success: err == nil, ID: id}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "delete_calendar", Description: "Move a secondary calendar and its contents to Deleted Items; the default calendar is rejected", Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in EventIDInput) (*mcp.CallToolResult, MutationOutput, error) {
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, MutationOutput{}, err
			}
			err = client.DeleteCalendar(ctx, in.ID)
			return nil, MutationOutput{Account: account, Success: err == nil}, err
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
