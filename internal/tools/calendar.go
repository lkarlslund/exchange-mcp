package tools

import (
	"fmt"
	"strings"
	"time"

	"example.com/exchange-mcp/internal/ews"
)

// EventMutationOutput reports what changed and how far the change propagated,
// so a caller can state the blast radius without reading the event again.
type EventMutationOutput struct {
	Account        string        `json:"account"`
	Success        bool          `json:"success"`
	ID             string        `json:"id,omitempty"`
	Reference      string        `json:"ref,omitempty"`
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
// strings, so a compact ref is offered alongside the raw ID for
// follow-up calls, and the same times are rendered in the requested timezone.
type EventSummary struct {
	ews.CalendarEvent
	Reference  string `json:"ref"`
	StartLocal string `json:"start_local,omitempty"`
	EndLocal   string `json:"end_local,omitempty"`
	Timezone   string `json:"timezone,omitempty"`
	DeletedIn  string `json:"deleted_in,omitempty"`
}

// CalendarSummary pairs a calendar with a compact calendar_ref.
type CalendarSummary struct {
	ews.CalendarFolder
	Reference string `json:"ref"`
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

// EventFields are the event properties create sets and update patches.
type EventFields struct {
	Subject           *string          `json:"subject,omitempty" jsonschema:"event: subject; required by create"`
	Start             *string          `json:"start,omitempty" jsonschema:"event: RFC3339 start time; required by create"`
	End               *string          `json:"end,omitempty" jsonschema:"event: RFC3339 end time; required by create"`
	Location          *string          `json:"location,omitempty" jsonschema:"event: location; on update an empty string clears it"`
	Body              *string          `json:"body,omitempty" jsonschema:"event: plain-text description"`
	RequiredAttendees []string         `json:"required_attendees,omitempty" jsonschema:"event: required attendee addresses; update replaces both attendee lists when either is supplied"`
	OptionalAttendees []string         `json:"optional_attendees,omitempty" jsonschema:"event: optional attendee addresses"`
	IsAllDay          *bool            `json:"is_all_day,omitempty" jsonschema:"event: all-day event"`
	ReminderMinutes   *int             `json:"reminder_minutes_before_start,omitempty" jsonschema:"event: reminder lead time in minutes; zero disables the reminder"`
	Recurrence        *RecurrenceInput `json:"recurrence,omitempty" jsonschema:"event: recurring series pattern; create starts a series and update replaces the pattern"`
}

func (f EventFields) supplied() bool {
	_, changed := eventFromFields(f, "", "")
	return len(changed) > 0
}

// eventFromFields maps the input to an event plus the fields the caller
// actually supplied, which is what makes update a patch.
func eventFromFields(in EventFields, id, changeKey string) (ews.CalendarEvent, []string) {
	event := ews.CalendarEvent{ID: id, ChangeKey: changeKey, RequiredAttendees: in.RequiredAttendees, OptionalAttendees: in.OptionalAttendees}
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
