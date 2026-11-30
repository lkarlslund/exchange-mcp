package ews

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

const romanceZone = "BEGIN:VTIMEZONE\r\nTZID:Romance Standard Time\r\nBEGIN:STANDARD\r\nDTSTART:16010101T030000\r\nTZOFFSETFROM:+0200\r\nTZOFFSETTO:+0100\r\n" +
	"RRULE:FREQ=YEARLY;INTERVAL=1;BYDAY=-1SU;BYMONTH=10\r\nEND:STANDARD\r\nBEGIN:DAYLIGHT\r\nDTSTART:16010101T020000\r\nTZOFFSETFROM:+0100\r\nTZOFFSETTO:+0200\r\n" +
	"RRULE:FREQ=YEARLY;INTERVAL=1;BYDAY=-1SU;BYMONTH=3\r\nEND:DAYLIGHT\r\nEND:VTIMEZONE\r\n"

func invitation(method, event string) string {
	return "BEGIN:VCALENDAR\r\nMETHOD:" + method + "\r\nPRODID:Microsoft Exchange Server 2010\r\nVERSION:2.0\r\n" + romanceZone +
		"BEGIN:VEVENT\r\n" + event + "END:VEVENT\r\nEND:VCALENDAR\r\n"
}

func TestParseICalendarMeetingConvertsWindowsZones(t *testing.T) {
	cases := map[string]struct{ event, start, end string }{
		"summer": {"DTSTART;TZID=Romance Standard Time:20260929T150000\r\nDTEND;TZID=Romance Standard Time:20260929T152500\r\n", "2026-09-29T13:00:00Z", "2026-09-29T13:25:00Z"},
		"winter": {"DTSTART;TZID=Romance Standard Time:20250220T133000\r\nDTEND;TZID=Romance Standard Time:20250220T143000\r\n", "2025-02-20T12:30:00Z", "2025-02-20T13:30:00Z"},
		"utc":    {"DTSTART:20260101T090000Z\r\nDURATION:PT1H30M\r\n", "2026-01-01T09:00:00Z", "2026-01-01T10:30:00Z"},
		"iana":   {"DTSTART;TZID=Europe/Copenhagen:20260701T100000\r\nDTEND;TZID=Europe/Copenhagen:20260701T110000\r\n", "2026-07-01T08:00:00Z", "2026-07-01T09:00:00Z"},
	}
	for name, c := range cases {
		m, err := parseICalendarMeeting(invitation("REQUEST", c.event+"LOCATION:Room 1\\, Eksempelvej 1\r\n"))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if m.Kind != MeetingRequest || m.Source != MeetingSourceICalendar || m.Start != c.start || m.End != c.end || m.Location != "Room 1, Eksempelvej 1" {
			t.Fatalf("%s: meeting = %+v", name, m)
		}
	}
}

func TestParseICalendarMeetingUsesVTimezoneForUnknownNames(t *testing.T) {
	text := strings.ReplaceAll(invitation("REQUEST", "DTSTART;TZID=Romance Standard Time:20260929T150000\r\n"), "Romance Standard Time", "Custom Zone")
	m, err := parseICalendarMeeting(text)
	if err != nil {
		t.Fatal(err)
	}
	if m.Start != "2026-09-29T13:00:00Z" {
		t.Fatalf("start = %s, want 13:00Z from the VTIMEZONE rules", m.Start)
	}
	winter := strings.ReplaceAll(text, "20260929T150000", "20261215T150000")
	if m, _ := parseICalendarMeeting(winter); m.Start != "2026-12-15T14:00:00Z" {
		t.Fatalf("winter start = %s, want 14:00Z", m.Start)
	}
}

func TestParseICalendarMeetingKinds(t *testing.T) {
	reply, err := parseICalendarMeeting(invitation("REPLY", "DTSTART:20260101T090000Z\r\nATTENDEE;PARTSTAT=ACCEPTED;CN=Ada Example:mailto:ada@example.com\r\n"))
	if err != nil || reply.Kind != MeetingResponse || reply.Response != "accepted" {
		t.Fatalf("reply = %+v, %v", reply, err)
	}
	cancel, _ := parseICalendarMeeting(invitation("CANCEL", "DTSTART:20260101T090000Z\r\nSTATUS:CANCELLED\r\n"))
	if cancel.Kind != MeetingCancellation {
		t.Fatalf("cancel = %+v", cancel)
	}
	allDay, _ := parseICalendarMeeting(invitation("PUBLISH", "DTSTART;VALUE=DATE:20260301\r\nDTEND;VALUE=DATE:20260302\r\nRRULE:FREQ=WEEKLY;COUNT=4\r\n"))
	if allDay.Kind != MeetingNotification || !allDay.IsAllDay || allDay.Start != "2026-03-01" || allDay.End != "2026-03-02" || allDay.Recurrence != "FREQ=WEEKLY;COUNT=4" {
		t.Fatalf("all-day = %+v", allDay)
	}
	// An exception to a series comes after the master and is skipped.
	series, _ := parseICalendarMeeting(invitation("REQUEST", "RECURRENCE-ID:20260108T090000Z\r\nDTSTART:20260108T100000Z\r\nEND:VEVENT\r\nBEGIN:VEVENT\r\nDTSTART:20260101T090000Z\r\n"))
	if series.Start != "2026-01-01T09:00:00Z" {
		t.Fatalf("series start = %s", series.Start)
	}
}

func TestParseICalendarUnfoldsLines(t *testing.T) {
	m, err := parseICalendarMeeting(invitation("REQUEST", "DTSTART:20260101T090000Z\r\nLOCATION:Eksempelvej 1\\, 8000 \r\n Aarhus C\r\n"))
	if err != nil || m.Location != "Eksempelvej 1, 8000 Aarhus C" {
		t.Fatalf("location = %q, %v", m.Location, err)
	}
}

func TestNthWeekday(t *testing.T) {
	cases := []struct {
		year  int
		month time.Month
		nth   int
		want  int
	}{{2026, time.March, -1, 29}, {2026, time.October, -1, 25}, {2025, time.March, -1, 30}, {2026, time.March, 2, 8}, {2026, time.November, 1, 1}}
	for _, c := range cases {
		if got := nthWeekday(c.year, c.month, time.Sunday, c.nth); got != c.want {
			t.Errorf("%d %s nth %d Sunday = %d, want %d", c.year, c.month, c.nth, got, c.want)
		}
	}
}

func TestFindCalendarPartReadsAlternativesAndFiles(t *testing.T) {
	ics := invitation("REQUEST", "DTSTART:20260101T090000Z\r\n")
	encoded := base64.StdEncoding.EncodeToString([]byte(ics))
	alternative := "From: ada@example.com\r\nSubject: Planning\r\nMIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=b1\r\n\r\n" +
		"--b1\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nSee you\r\n" +
		"--b1\r\nContent-Type: text/calendar; charset=utf-8; method=REQUEST\r\nContent-Transfer-Encoding: base64\r\n\r\n" + encoded[:40] + "\r\n" + encoded[40:] + "\r\n--b1--\r\n"
	attached := "From: ada@example.com\r\nSubject: Planning\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=b2\r\n\r\n" +
		"--b2\r\nContent-Type: text/plain\r\n\r\nInvitation attached\r\n" +
		"--b2\r\nContent-Type: application/octet-stream; name=\"invite.ics\"\r\nContent-Disposition: attachment; filename=\"invite.ics\"\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n" + ics + "\r\n--b2--\r\n"
	plain := "From: ada@example.com\r\nSubject: Hello\r\nContent-Type: text/plain\r\n\r\nNo meeting\r\n"
	for name, message := range map[string]string{"alternative": alternative, "attached": attached} {
		found, err := findCalendarPart([]byte(message))
		if err != nil || !strings.Contains(string(found), "BEGIN:VEVENT") {
			t.Fatalf("%s: found %q, %v", name, found, err)
		}
	}
	if found, err := findCalendarPart([]byte(plain)); err != nil || found != nil {
		t.Fatalf("plain: found %q, %v", found, err)
	}
}

func TestMessageMeetingFallsBackToAllProperties(t *testing.T) {
	mime := "Content-Type: text/calendar; method=REQUEST\r\n\r\n" + invitation("REQUEST", "DTSTART:20260101T090000Z\r\nDTEND:20260101T100000Z\r\n")
	items := func(inner string) string {
		return `<m:GetItemResponse><m:ResponseMessages><m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items><t:Message><t:ItemId Id="m"/>` +
			inner + `</t:Message></m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`
	}
	client, requests := respondWith(t, items(`<t:Subject>ignored shape</t:Subject>`),
		items(`<t:MimeContent CharacterSet="UTF-8">`+base64.StdEncoding.EncodeToString([]byte(mime))+`</t:MimeContent>`))
	m, err := client.MessageMeeting(context.Background(), "m")
	if err != nil || m == nil || m.Start != "2026-01-01T09:00:00Z" || m.End != "2026-01-01T10:00:00Z" {
		t.Fatalf("meeting = %+v, %v", m, err)
	}
	if !strings.Contains((*requests)[0], "IncludeMimeContent") || !strings.Contains((*requests)[1], "AllProperties") {
		t.Fatalf("requests did not fall back:\n%s\n%s", (*requests)[0], (*requests)[1])
	}
}

func TestListAttachmentsFallsBackWhenServerOmitsThem(t *testing.T) {
	items := func(inner string) string {
		return `<m:GetItemResponse><m:ResponseMessages><m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items><t:Message>` +
			inner + `</t:Message></m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`
	}
	client, requests := respondWith(t, items(`<t:HasAttachments>true</t:HasAttachments>`),
		items(`<t:Attachments><t:FileAttachment><t:AttachmentId Id="a1"/><t:Name>logo.png</t:Name><t:ContentType>image/png</t:ContentType></t:FileAttachment></t:Attachments><t:HasAttachments>true</t:HasAttachments>`))
	attachments, err := client.ListAttachments(context.Background(), "m")
	if err != nil || len(attachments) != 1 || attachments[0].Name != "logo.png" {
		t.Fatalf("attachments = %+v, %v", attachments, err)
	}
	if len(*requests) != 2 || !strings.Contains((*requests)[1], "AllProperties") {
		t.Fatalf("expected a fallback request, got %d", len(*requests))
	}
}

func TestListAttachmentsDoesNotRetryWithoutAttachments(t *testing.T) {
	client, requests := respondWith(t, `<m:GetItemResponse><m:ResponseMessages><m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>`+
		`<t:MeetingRequest><t:HasAttachments>false</t:HasAttachments></t:MeetingRequest></m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`)
	if attachments, err := client.ListAttachments(context.Background(), "m"); err != nil || len(attachments) != 0 || len(*requests) != 1 {
		t.Fatalf("attachments = %+v, %v, requests %d", attachments, err, len(*requests))
	}
}

func TestIsFolderNotFound(t *testing.T) {
	if !IsFolderNotFound(responseError("Error", "ErrorFolderNotFound", "gone")) || IsFolderNotFound(responseError("Error", "ErrorItemNotFound", "gone")) {
		t.Fatal("IsFolderNotFound misreads response codes")
	}
}
