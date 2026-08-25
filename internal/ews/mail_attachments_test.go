package ews

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSendMailWithMultipleAttachmentsUsesDraftAttachSendFlow(t *testing.T) {
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
		}
		requests = append(requests, string(body))
		w.Header().Set("Content-Type", "text/xml")
		switch len(requests) {
		case 1:
			_, _ = io.WriteString(w, createDraftSuccessResponse())
		case 2:
			_, _ = io.WriteString(w, createAttachmentsSuccessResponse())
		case 3:
			_, _ = io.WriteString(w, sendItemSuccessResponse())
		default:
			t.Errorf("unexpected request %d", len(requests))
		}
	}))
	defer server.Close()

	client := New(server.URL, "user", "password", "", false)
	_, err := client.SendMail(context.Background(), []string{"to@example.com"}, []string{"cc@example.com"}, "Two files", "See attached.", []OutboundAttachment{
		{Name: "one&two.pdf", ContentType: "application/pdf", Content: []byte("pdf")},
		{Name: "notes.txt", ContentType: "text/plain", Content: []byte("notes")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 3 {
		t.Fatalf("request count = %d, want 3", len(requests))
	}
	for _, fragment := range []string{`MessageDisposition="SaveOnly"`, `Id="drafts"`, `<t:Subject>Two files</t:Subject>`} {
		if !strings.Contains(requests[0], fragment) {
			t.Fatalf("draft request missing %q:\n%s", fragment, requests[0])
		}
	}
	for _, fragment := range []string{
		`<m:ParentItemId Id="draft-id" ChangeKey="draft-key"/>`,
		`<t:Name>one&amp;two.pdf</t:Name>`,
		base64.StdEncoding.EncodeToString([]byte("pdf")),
		`<t:Name>notes.txt</t:Name>`,
		base64.StdEncoding.EncodeToString([]byte("notes")),
	} {
		if !strings.Contains(requests[1], fragment) {
			t.Fatalf("attachment request missing %q:\n%s", fragment, requests[1])
		}
	}
	if count := strings.Count(requests[1], "<t:FileAttachment>"); count != 2 {
		t.Fatalf("file attachment count = %d, want 2", count)
	}
	for _, fragment := range []string{`<m:SendItem SaveItemToFolder="true">`, `<t:ItemId Id="root-id" ChangeKey="final-root-key"/>`, `Id="sentitems"`} {
		if !strings.Contains(requests[2], fragment) {
			t.Fatalf("send request missing %q:\n%s", fragment, requests[2])
		}
	}
}

func createDraftSuccessResponse() string {
	return `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages" xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"><s:Body><m:CreateItemResponse><m:ResponseMessages><m:CreateItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items><t:Message><t:ItemId Id="draft-id" ChangeKey="draft-key"/></t:Message></m:Items></m:CreateItemResponseMessage></m:ResponseMessages></m:CreateItemResponse></s:Body></s:Envelope>`
}

func createAttachmentsSuccessResponse() string {
	return `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages" xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"><s:Body><m:CreateAttachmentResponse><m:ResponseMessages><m:CreateAttachmentResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Attachments><t:FileAttachment><t:AttachmentId Id="attachment-one" RootItemId="root-id" RootItemChangeKey="root-key"/></t:FileAttachment></m:Attachments></m:CreateAttachmentResponseMessage><m:CreateAttachmentResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Attachments><t:FileAttachment><t:AttachmentId Id="attachment-two" RootItemId="root-id" RootItemChangeKey="final-root-key"/></t:FileAttachment></m:Attachments></m:CreateAttachmentResponseMessage></m:ResponseMessages></m:CreateAttachmentResponse></s:Body></s:Envelope>`
}

func sendItemSuccessResponse() string {
	return `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"><s:Body><m:SendItemResponse><m:ResponseMessages><m:SendItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode></m:SendItemResponseMessage></m:ResponseMessages></m:SendItemResponse></s:Body></s:Envelope>`
}
