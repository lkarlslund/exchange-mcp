package ews

import (
	"context"
	"strings"
	"testing"
)

func TestNewMeetingReadsItemClass(t *testing.T) {
	cases := map[string]*Meeting{
		"IPM.Note":                           nil,
		"IPM.Schedule.Meeting.Request":       {Kind: MeetingRequest},
		"IPM.Schedule.Meeting.Canceled":      {Kind: MeetingCancellation},
		"IPM.Schedule.Meeting.Resp.Pos":      {Kind: MeetingResponse, Response: "accepted"},
		"ipm.schedule.meeting.resp.tent":     {Kind: MeetingResponse, Response: "tentative"},
		"IPM.Schedule.Meeting.Resp.Neg.Tidy": {Kind: MeetingResponse, Response: "declined"},
		"IPM.Schedule.Meeting.Notification":  {Kind: MeetingNotification},
	}
	for class, want := range cases {
		got := newMeeting(class, "", "", "", false, "")
		if (got == nil) != (want == nil) || (got != nil && (got.Kind != want.Kind || got.Response != want.Response)) {
			t.Errorf("%s: got %+v, want %+v", class, got, want)
		}
	}
}

func TestGetMessageReadsMeetingRequest(t *testing.T) {
	client, requests := respondWith(t, `<m:GetItemResponse><m:ResponseMessages><m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>`+
		`<t:MeetingRequest><t:ItemId Id="request-id" ChangeKey="k"/><t:ItemClass>IPM.Schedule.Meeting.Request</t:ItemClass><t:Subject>Planning</t:Subject>`+
		`<t:Body BodyType="Text">Agenda</t:Body><t:DateTimeReceived>2026-01-05T08:00:00Z</t:DateTimeReceived>`+
		`<t:From><t:Mailbox><t:Name>Ada Example</t:Name><t:EmailAddress>ada@example.com</t:EmailAddress></t:Mailbox></t:From><t:IsRead>false</t:IsRead>`+
		`<t:AssociatedCalendarItemId Id="event-id" ChangeKey="e"/><t:Start>2026-01-12T09:00:00Z</t:Start><t:End>2026-01-12T10:00:00Z</t:End>`+
		`<t:IsAllDayEvent>false</t:IsAllDayEvent><t:Location>Room 1</t:Location></t:MeetingRequest>`+
		`</m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`)
	message, err := client.GetMessage(context.Background(), "request-id")
	if err != nil {
		t.Fatal(err)
	}
	if message.Subject != "Planning" || message.Body != "Agenda" || message.Sender != "Ada Example <ada@example.com>" {
		t.Fatalf("message = %+v", message)
	}
	want := Meeting{Kind: MeetingRequest, Start: "2026-01-12T09:00:00Z", End: "2026-01-12T10:00:00Z", Location: "Room 1", EventID: "event-id"}
	if message.Meeting == nil || *message.Meeting != want {
		t.Fatalf("meeting = %+v, want %+v", message.Meeting, want)
	}
	for _, field := range []string{"calendar:Start", "meeting:AssociatedCalendarItemId", "item:ItemClass"} {
		if !strings.Contains((*requests)[0], field) {
			t.Fatalf("request does not ask for %s", field)
		}
	}
}

func TestGetMessageLeavesPlainMailWithoutMeeting(t *testing.T) {
	client, _ := respondWith(t, `<m:GetItemResponse><m:ResponseMessages><m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>`+
		`<t:Message><t:ItemId Id="mail-id"/><t:ItemClass>IPM.Note</t:ItemClass><t:Subject>Hello</t:Subject></t:Message>`+
		`</m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`)
	message, err := client.GetMessage(context.Background(), "mail-id")
	if err != nil {
		t.Fatal(err)
	}
	if message.Subject != "Hello" || message.Meeting != nil {
		t.Fatalf("message = %+v", message)
	}
}
