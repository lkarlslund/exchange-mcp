package ews

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReplySendsInOneCallReferencingTheOriginal(t *testing.T) {
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests = append(requests, string(body))
		_, _ = io.WriteString(w, createDraftSuccessResponse())
	}))
	defer server.Close()
	client := New(server.URL, "user", "password", "", false)
	if _, err := client.ComposeMail(context.Background(), Compose{Mode: ComposeReplyAll, ReferenceID: "orig&id", ReferenceChangeKey: "ck", CC: []string{"extra@example.com"}, Body: "Thanks <3"}); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 1 {
		t.Fatalf("requests = %d, want 1", len(requests))
	}
	want := `<t:ReplyAllToItem><t:CcRecipients><t:Mailbox><t:EmailAddress>extra@example.com</t:EmailAddress></t:Mailbox></t:CcRecipients>` +
		`<t:ReferenceItemId Id="orig&amp;id" ChangeKey="ck"/><t:NewBodyContent BodyType="Text">Thanks &lt;3</t:NewBodyContent></t:ReplyAllToItem>`
	for _, fragment := range []string{want, `MessageDisposition="SendAndSaveCopy"`, `Id="sentitems"`} {
		if !strings.Contains(requests[0], fragment) {
			t.Fatalf("request lacks %s:\n%s", fragment, requests[0])
		}
	}
	if strings.Contains(requests[0], "<t:Subject>") {
		t.Fatal("a reply must not carry its own subject")
	}
}

func TestDraftForwardWithAttachmentIsSavedNotSent(t *testing.T) {
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests = append(requests, string(body))
		if len(requests) == 1 {
			_, _ = io.WriteString(w, createDraftSuccessResponse())
			return
		}
		_, _ = io.WriteString(w, createAttachmentsSuccessResponse())
	}))
	defer server.Close()
	client := New(server.URL, "user", "password", "", false)
	id, err := client.ComposeMail(context.Background(), Compose{Mode: ComposeForward, ReferenceID: "orig", ReferenceChangeKey: "ck", To: []string{"to@example.com"}, Body: "FYI", Draft: true,
		Attachments: []OutboundAttachment{{Name: "a.txt", Content: []byte("a")}}})
	if err != nil {
		t.Fatal(err)
	}
	if id != "root-id" || len(requests) != 2 {
		t.Fatalf("id = %q after %d requests, want the attached draft and no send", id, len(requests))
	}
	if !strings.Contains(requests[0], `<t:ForwardItem><t:ToRecipients>`) || !strings.Contains(requests[0], `MessageDisposition="SaveOnly"`) || !strings.Contains(requests[0], `Id="drafts"`) {
		t.Fatalf("draft request = %s", requests[0])
	}
}

func TestComposeValidation(t *testing.T) {
	for _, m := range []Compose{
		{Mode: ComposeNew, Subject: "x"},
		{Mode: ComposeNew, To: []string{"a@example.com"}},
		{Mode: ComposeReply},
		{Mode: ComposeReply, ReferenceID: "r", Subject: "RE: x"},
		{Mode: ComposeForward, ReferenceID: "r"},
		{Mode: "bounce", ReferenceID: "r"},
	} {
		if err := m.validate(); err == nil {
			t.Errorf("%+v was accepted", m)
		}
	}
}
