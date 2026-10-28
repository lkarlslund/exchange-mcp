package ews

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSearchEventPageQueryFiltersAndCountsScanned(t *testing.T) {
	items := calendarItemXML("a", "2026-11-05T15:00:00Z", "Pizza-hygge hos Ada Example") +
		calendarItemXML("b", "2026-11-06T15:00:00Z", "Grisefest på Lærkevej") +
		calendarItemXML("c", "2026-11-12T15:00:00Z", "Pizza med kolleger")
	client, requests := calendarViewServer(t, items)

	result, err := client.SearchEventPage(context.Background(), EventSearchPage{
		Start: "2026-11-01T00:00:00Z", End: "2026-12-01T00:00:00Z", Query: "pizza", Limit: 50,
	})
	if err != nil {
		t.Fatalf("SearchEventPage() error = %v", err)
	}
	if len(result.Events) != 2 {
		t.Fatalf("got %d events, want 2: %+v", len(result.Events), result.Events)
	}
	if result.Scanned != 3 {
		t.Fatalf("Scanned = %d, want 3", result.Scanned)
	}
	if result.More {
		t.Fatal("More = true, want false for an exhausted range")
	}
	if *requests != 1 {
		t.Fatalf("server requests = %d, want 1", *requests)
	}
}

func TestSearchEventPageResumesWithoutDuplicates(t *testing.T) {
	const total = 250
	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	var builder strings.Builder
	for i := 0; i < total; i++ {
		start := base.Add(time.Duration(i) * time.Minute).Format(time.RFC3339)
		end := base.Add(time.Duration(i+1) * time.Minute).Format(time.RFC3339)
		fmt.Fprintf(&builder, `<t:CalendarItem><t:ItemId Id="e%03d"/><t:Subject>Slot %d</t:Subject><t:Start>%s</t:Start><t:End>%s</t:End></t:CalendarItem>`, i, i, start, end)
	}
	client, requests := calendarViewServer(t, builder.String())

	page := EventSearchPage{Start: "2026-10-01T00:00:00Z", End: "2027-01-01T00:00:00Z", Limit: 5}
	seen := map[string]bool{}
	var ids []string
	exhausted := false
	for call := 0; call < total/5+5; call++ {
		result, err := client.SearchEventPage(context.Background(), page)
		if err != nil {
			t.Fatalf("call %d: SearchEventPage() error = %v", call, err)
		}
		if !exhausted && len(result.Events) != 5 && result.More {
			t.Fatalf("call %d: got %d events with More = true, want 5", call, len(result.Events))
		}
		for _, event := range result.Events {
			if seen[event.ID] {
				t.Fatalf("call %d: duplicate event %s across pages", call, event.ID)
			}
			seen[event.ID] = true
			ids = append(ids, event.ID)
		}
		if !result.More {
			exhausted = true
			break
		}
		page = result.Next
	}
	if !exhausted {
		t.Fatal("the range never reported exhaustion")
	}
	if len(ids) != total {
		t.Fatalf("read %d events, want %d", len(ids), total)
	}
	for i, id := range ids {
		if want := fmt.Sprintf("e%03d", i); id != want {
			t.Fatalf("event %d = %s, want %s", i, id, want)
		}
	}
	if *requests < 2 {
		t.Fatalf("server requests = %d, want paging over multiple CalendarView calls", *requests)
	}
}

func TestSearchEventPageAttendeeField(t *testing.T) {
	item := `<t:CalendarItem><t:ItemId Id="a"/><t:Subject>Pizza-hygge</t:Subject>` +
		`<t:Start>2026-11-05T15:00:00Z</t:Start><t:End>2026-11-05T21:00:00Z</t:End>` +
		`<t:RequiredAttendees><t:Attendees><t:Attendee><t:Mailbox><t:Name>Ada Example</t:Name><t:EmailAddress>ada@example.com</t:EmailAddress></t:Mailbox></t:Attendee></t:Attendees></t:RequiredAttendees>` +
		`</t:CalendarItem>` +
		calendarItemXML("b", "2026-11-06T15:00:00Z", "Pizza med kolleger")
	client, _ := calendarViewServer(t, item)

	result, err := client.SearchEventPage(context.Background(), EventSearchPage{
		Start: "2026-11-01T00:00:00Z", End: "2026-12-01T00:00:00Z", Query: "attendee:ada@example.com", Limit: 50,
	})
	if err != nil {
		t.Fatalf("SearchEventPage() error = %v", err)
	}
	if len(result.Events) != 1 || result.Events[0].ID != "a" {
		t.Fatalf("attendee query matched %+v, want only event a", result.Events)
	}
}

func TestGetEventDecodesAttendees(t *testing.T) {
	item := `<t:CalendarItem><t:ItemId Id="a" ChangeKey="ck"/><t:Subject>Pizza-hygge</t:Subject>` +
		`<t:Start>2026-11-05T15:00:00Z</t:Start><t:End>2026-11-05T21:00:00Z</t:End>` +
		`<t:Organizer><t:Mailbox><t:Name>Lars</t:Name><t:EmailAddress>lars@example.com</t:EmailAddress></t:Mailbox></t:Organizer>` +
		`<t:RequiredAttendees><t:Attendees><t:Attendee><t:Mailbox><t:EmailAddress>ada@example.com</t:EmailAddress></t:Mailbox></t:Attendee></t:Attendees></t:RequiredAttendees>` +
		`<t:OptionalAttendees><t:Attendees><t:Attendee><t:Mailbox><t:EmailAddress>bo@example.com</t:EmailAddress></t:Mailbox></t:Attendee></t:Attendees></t:OptionalAttendees>` +
		`</t:CalendarItem>`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/xml")
		_, _ = io.WriteString(w, soapEnvelope(`<m:GetItemResponse><m:ResponseMessages><m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>`+item+`</m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`))
	}))
	defer server.Close()

	event, err := New(server.URL, "user", "password", "", false).GetEvent(context.Background(), "a")
	if err != nil {
		t.Fatalf("GetEvent() error = %v", err)
	}
	if len(event.RequiredAttendees) != 1 || event.RequiredAttendees[0] != "ada@example.com" {
		t.Fatalf("RequiredAttendees = %v, want [ada@example.com]", event.RequiredAttendees)
	}
	if len(event.OptionalAttendees) != 1 || event.OptionalAttendees[0] != "bo@example.com" {
		t.Fatalf("OptionalAttendees = %v, want [bo@example.com]", event.OptionalAttendees)
	}
}

func TestUpdateEventWritesOnlySuppliedFields(t *testing.T) {
	var requestBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		requestBody = string(data)
		w.Header().Set("Content-Type", "text/xml")
		_, _ = io.WriteString(w, soapEnvelope(updateItemResponse()))
	}))
	defer server.Close()

	client := New(server.URL, "user", "password", "", false)
	id, err := client.UpdateEvent(context.Background(), CalendarEvent{ID: "a", Location: "Eksempelvej 1, 8000 Aarhus C"}, []string{"location"}, MeetingUpdatesNone)
	if err != nil {
		t.Fatalf("UpdateEvent() error = %v", err)
	}
	if id != "a" {
		t.Fatalf("UpdateEvent() id = %q, want a", id)
	}
	if want := `<t:FieldURI FieldURI="calendar:Location"/>`; !strings.Contains(requestBody, want) {
		t.Fatalf("update did not write location:\n%s", requestBody)
	}
	for _, fragment := range []string{"item:Subject", "calendar:Start", "calendar:End", "item:Body", "item:RequiredAttendees", "item:ReminderIsSet"} {
		if strings.Contains(requestBody, fragment) {
			t.Fatalf("update touched unsupplied field %q:\n%s", fragment, requestBody)
		}
	}
	if !strings.Contains(requestBody, `SendMeetingInvitationsOrCancellations="SendNoneAndSaveCopy"`) {
		t.Fatalf("update did not honour the meeting update mode:\n%s", requestBody)
	}
}

func TestUpdateEventValidatesFields(t *testing.T) {
	client := New("http://127.0.0.1:1", "user", "password", "", false)
	if _, err := client.UpdateEvent(context.Background(), CalendarEvent{ID: "a"}, nil, ""); err == nil || !strings.Contains(err.Error(), "at least one field") {
		t.Fatalf("empty field list error = %v", err)
	}
	if _, err := client.UpdateEvent(context.Background(), CalendarEvent{ID: "a"}, []string{"nonsense"}, ""); err == nil || !strings.Contains(err.Error(), "unknown update field") {
		t.Fatalf("unknown field error = %v", err)
	}
	if _, err := client.UpdateEvent(context.Background(), CalendarEvent{ID: "a"}, []string{"subject"}, ""); err == nil || !strings.Contains(err.Error(), "subject is required") {
		t.Fatalf("blank subject error = %v", err)
	}
	if _, err := client.UpdateEvent(context.Background(), CalendarEvent{ID: "a"}, []string{"reminder"}, ""); err == nil || !strings.Contains(err.Error(), "reminder_minutes_before_start") {
		t.Fatalf("reminder without minutes error = %v", err)
	}
}

func TestAttendeesXMLNestsAttendeesGroup(t *testing.T) {
	got := attendeesXML("RequiredAttendees", []string{"one@example.com", "two&three@example.com"})
	want := `<t:RequiredAttendees><t:Attendees>` +
		`<t:Attendee><t:Mailbox><t:EmailAddress>one@example.com</t:EmailAddress></t:Mailbox></t:Attendee>` +
		`<t:Attendee><t:Mailbox><t:EmailAddress>two&amp;three@example.com</t:EmailAddress></t:Mailbox></t:Attendee>` +
		`</t:Attendees></t:RequiredAttendees>`
	if got != want {
		t.Fatalf("attendeesXML() = %q, want %q", got, want)
	}
	if got := attendeesXML("RequiredAttendees", []string{" ", ""}); got != "" {
		t.Fatalf("attendeesXML(blank) = %q, want empty", got)
	}
}

// calendarViewServer serves a CalendarView over items, honouring StartDate so
// paging behaves like Exchange: chronological, capped, overlapping included.
func calendarViewServer(t *testing.T, items string) (*Client, *int) {
	t.Helper()
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		data, _ := io.ReadAll(r.Body)
		start := extractAttribute(string(data), "StartDate=\"")
		body := filterCalendarItems(items, start, calendarPageEntries)
		w.Header().Set("Content-Type", "text/xml")
		_, _ = io.WriteString(w, soapEnvelope(`<m:FindItemResponse><m:ResponseMessages><m:FindItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:RootFolder IncludesLastItemInRange="true"><m:Items>`+body+`</m:Items></m:RootFolder></m:FindItemResponseMessage></m:ResponseMessages></m:FindItemResponse>`))
	}))
	t.Cleanup(server.Close)
	return New(server.URL, "user", "password", "", false), &requests
}

func filterCalendarItems(items, start string, limit int) string {
	var out strings.Builder
	count := 0
	for _, item := range splitCalendarItems(items) {
		itemStart := extractAttribute(item, "<t:Start>")
		if start != "" && itemStart < start {
			continue
		}
		if count >= limit {
			break
		}
		out.WriteString(item)
		count++
	}
	return out.String()
}

func splitCalendarItems(items string) []string {
	var out []string
	for _, chunk := range strings.Split(items, "<t:CalendarItem>") {
		if trimmed := strings.TrimSpace(chunk); trimmed != "" {
			out = append(out, "<t:CalendarItem>"+trimmed)
		}
	}
	return out
}

func extractAttribute(text, prefix string) string {
	_, after, found := strings.Cut(text, prefix)
	if !found {
		return ""
	}
	value, _, _ := strings.Cut(after, "\"")
	return value
}

func calendarItemXML(id, start, subject string) string {
	return `<t:CalendarItem><t:ItemId Id="` + id + `"/><t:Subject>` + subject +
		`</t:Subject><t:Start>` + start + `</t:Start><t:End>2026-11-05T21:00:00Z</t:End></t:CalendarItem>`
}

func updateItemResponse() string {
	return `<m:UpdateItemResponse><m:ResponseMessages><m:UpdateItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items><t:CalendarItem><t:ItemId Id="a" ChangeKey="ck2"/></t:CalendarItem></m:Items></m:UpdateItemResponseMessage></m:ResponseMessages></m:UpdateItemResponse>`
}

func soapEnvelope(body string) string {
	return `<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages" xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"><s:Body>` + body + `</s:Body></s:Envelope>`
}
