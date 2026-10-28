package tools

import (
	"reflect"
	"testing"
)

func TestEventFromResourceInputIsAPatch(t *testing.T) {
	location := "Eksempelvej 1, 8000 Aarhus C"
	event, changed := eventFromResourceInput(ExchangeEventsInput{ID: "a", Location: &location})
	if !reflect.DeepEqual(changed, []string{"location"}) {
		t.Fatalf("changed = %v, want [location]", changed)
	}
	if event.Location != location || event.Subject != "" || event.Start != "" || event.End != "" {
		t.Fatalf("unsupplied fields were populated: %+v", event)
	}
}

func TestEventFromResourceInputNothingSupplied(t *testing.T) {
	if _, changed := eventFromResourceInput(ExchangeEventsInput{ID: "a"}); len(changed) != 0 {
		t.Fatalf("changed = %v, want empty", changed)
	}
}

func TestEventFromResourceInputTracksEveryField(t *testing.T) {
	subject, start, end, body := "Pizza", "2026-11-05T15:00:00Z", "2026-11-05T21:00:00Z", "notes"
	allDay := true
	reminder := 60
	_, changed := eventFromResourceInput(ExchangeEventsInput{
		Subject: &subject, Start: &start, End: &end, Body: &body, IsAllDay: &allDay,
		ReminderMinutes: &reminder, RequiredAttendees: []string{"ada@example.com"},
	})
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
