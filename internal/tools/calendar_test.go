package tools

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"example.com/exchange-mcp/internal/ews"
)

func TestSummarizeEventOffersReferenceAndLocalTime(t *testing.T) {
	references := newReferenceStore()
	location, err := loadTimezone("Europe/Copenhagen")
	if err != nil {
		t.Fatalf("loadTimezone() error = %v", err)
	}
	event := ews.CalendarEvent{ID: longEWSID, Subject: "Pizza-hygge", Start: "2026-11-05T15:00:00Z", End: "2026-11-05T21:00:00Z"}

	summary := summarizeEvent(references, "karlslund", event, "Europe/Copenhagen", location)
	if !strings.HasPrefix(summary.Reference, "evt_") {
		t.Fatalf("event_ref = %q, want an evt_ reference", summary.Reference)
	}
	if summary.ID != longEWSID {
		t.Fatal("the raw ID must stay available, since references expire with the process")
	}
	// Danish summer time ends on the last Sunday of October, so 5 November is CET.
	if summary.StartLocal != "Thu 2026-11-05 16:00 CET" {
		t.Fatalf("start_local = %q, want %q", summary.StartLocal, "Thu 2026-11-05 16:00 CET")
	}
	if summary.EndLocal != "Thu 2026-11-05 22:00 CET" {
		t.Fatalf("end_local = %q, want %q", summary.EndLocal, "Thu 2026-11-05 22:00 CET")
	}

	resolved, err := references.resolveObject("event", "karlslund", summary.Reference)
	if err != nil || resolved != longEWSID {
		t.Fatalf("resolveObject() = %q, %v, want the raw ID", resolved, err)
	}
}

func TestSummarizeCalendarsOffersReference(t *testing.T) {
	references := newReferenceStore()
	summaries := summarizeCalendars(references, "karlslund", []ews.CalendarFolder{{ID: longEWSID, Name: "Calendar", Primary: true}})
	if len(summaries) != 1 || !strings.HasPrefix(summaries[0].Reference, "cal_") {
		t.Fatalf("summaries = %+v, want one with a cal_ reference", summaries)
	}
	resolved, err := references.resolveObject("calendar", "karlslund", summaries[0].Reference)
	if err != nil || resolved != longEWSID {
		t.Fatalf("resolveObject() = %q, %v", resolved, err)
	}
}

func TestLoadTimezone(t *testing.T) {
	location, err := loadTimezone("  ")
	if err != nil || location != nil {
		t.Fatalf("loadTimezone(blank) = %v, %v; want no location and no error", location, err)
	}
	if _, err := loadTimezone("Mars/Phobos"); err == nil || !strings.Contains(err.Error(), "IANA name") {
		t.Fatalf("loadTimezone() error = %v, want guidance on the accepted form", err)
	}
}

func TestLocalTimeIgnoresUnparseableTimestamps(t *testing.T) {
	location, err := loadTimezone("Europe/Copenhagen")
	if err != nil {
		t.Fatalf("loadTimezone() error = %v", err)
	}
	if got := localTime("not-a-time", location); got != "" {
		t.Fatalf("localTime() = %q, want empty", got)
	}
	if got := localTime("2026-11-05T15:00:00Z", nil); got != "" {
		t.Fatalf("localTime() without a location = %q, want empty", got)
	}
}

const longEWSID = "AAMkAGY5YzA5NmE3LTJkMDktNDM2Mi04MTlmLWRkMzQxM2U3N2MwNABGAAAAAADhNLC4YRwRS4qBbAPWn7u3BwBuIJTK18FPT6ko5Mp3uEevAAAAAAENAAAjQK8j6SlDSqjanaGRFNFJAAHDdcloAAA="

func TestEventFromFieldsCarriesRecurrence(t *testing.T) {
	_, changed := eventFromFields(EventFields{
		Subject:    ptr("Netværksmøde"),
		Recurrence: &RecurrenceInput{Frequency: "weekly", Interval: 2, DaysOfWeek: []string{"Thursday"}},
	}, "m", "")
	if !slices.Contains(changed, "recurrence") {
		t.Fatalf("changed = %v, want it to include recurrence", changed)
	}
	event, _ := eventFromFields(EventFields{Recurrence: &RecurrenceInput{Frequency: "weekly", DaysOfWeek: []string{"Thursday"}}}, "", "")
	if event.Recurrence == nil || event.Recurrence.Frequency != "weekly" || len(event.Recurrence.DaysOfWeek) != 1 {
		t.Fatalf("recurrence was not mapped: %+v", event.Recurrence)
	}
	if event, _ := eventFromFields(EventFields{Subject: ptr("x")}, "", ""); event.Recurrence != nil {
		t.Fatalf("recurrence = %+v, want nil when not supplied", event.Recurrence)
	}
}

func TestValidateAllOccurrences(t *testing.T) {
	if err := validateAllOccurrences(ews.CalendarEvent{ID: "m", IsSeriesMaster: true}, true); err != nil {
		t.Fatalf("series master error = %v, want nil", err)
	}
	if err := validateAllOccurrences(ews.CalendarEvent{ID: "o", IsOccurrence: true}, false); err != nil {
		t.Fatalf("single occurrence error = %v, want nil when all_occurrences is not set", err)
	}
	err := validateAllOccurrences(ews.CalendarEvent{ID: "o", IsOccurrence: true}, true)
	if err == nil || !strings.Contains(err.Error(), "series master") || !strings.Contains(err.Error(), "single occurrence") {
		t.Fatalf("error = %v, want it to name the requirement and what the event is", err)
	}
}

func TestEventKind(t *testing.T) {
	tests := []struct {
		event ews.CalendarEvent
		want  string
	}{
		{ews.CalendarEvent{IsSeriesMaster: true}, "a series master"},
		{ews.CalendarEvent{IsRecurring: true, IsOccurrence: true}, "a single occurrence"},
		{ews.CalendarEvent{IsRecurring: true}, "a recurring series"},
		{ews.CalendarEvent{}, "a single event"},
	}
	for _, test := range tests {
		if got := eventKind(test.event); got != test.want {
			t.Errorf("eventKind(%+v) = %q, want %q", test.event, got, test.want)
		}
	}
}

func ptr(value string) *string { return &value }

func TestEventFromFieldsIsAPatch(t *testing.T) {
	location := "Eksempelvej 1, 8000 Aarhus C"
	event, changed := eventFromFields(EventFields{Location: &location}, "a", "")
	if !reflect.DeepEqual(changed, []string{"location"}) {
		t.Fatalf("changed = %v, want [location]", changed)
	}
	if event.Location != location || event.Subject != "" || event.Start != "" || event.End != "" {
		t.Fatalf("unsupplied fields were populated: %+v", event)
	}
}

func TestEventFromFieldsNothingSupplied(t *testing.T) {
	if _, changed := eventFromFields(EventFields{}, "a", ""); len(changed) != 0 {
		t.Fatalf("changed = %v, want empty", changed)
	}
}

func TestEventFromFieldsTracksEveryField(t *testing.T) {
	subject, start, end, body := "Pizza", "2026-11-05T15:00:00Z", "2026-11-05T21:00:00Z", "notes"
	allDay := true
	reminder := 60
	_, changed := eventFromFields(EventFields{
		Subject: &subject, Start: &start, End: &end, Body: &body, IsAllDay: &allDay,
		ReminderMinutes: &reminder, RequiredAttendees: []string{"ada@example.com"},
	}, "", "")
	want := []string{"subject", "start", "end", "body", "allday", "attendees", "reminder"}
	if !reflect.DeepEqual(changed, want) {
		t.Fatalf("changed = %v, want %v", changed, want)
	}
}

func TestDerefString(t *testing.T) {
	if got := derefString(nil); got != "" {
		t.Fatalf("derefString(nil) = %q, want empty", got)
	}
	value := "x"
	if got := derefString(&value); got != "x" {
		t.Fatalf("derefString(&value) = %q, want x", got)
	}
}
