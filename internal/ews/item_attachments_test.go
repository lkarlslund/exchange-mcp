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

const soapPrefix = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages" xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"><s:Body>`

func respondWith(t *testing.T, responses ...string) (*Client, *[]string) {
	t.Helper()
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests = append(requests, string(body))
		w.Header().Set("Content-Type", "text/xml")
		if len(requests) > len(responses) {
			t.Errorf("unexpected request %d", len(requests))
			return
		}
		_, _ = io.WriteString(w, soapPrefix+responses[len(requests)-1]+`</s:Body></s:Envelope>`)
	}))
	t.Cleanup(server.Close)
	return New(server.URL, "user", "password", "", false), &requests
}

func TestListAttachmentsIncludesAttachedItems(t *testing.T) {
	client, _ := respondWith(t, `<m:GetItemResponse><m:ResponseMessages><m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items><t:Message><t:Attachments>`+
		`<t:FileAttachment><t:AttachmentId Id="file-1"/><t:Name>photo.jpg</t:Name><t:ContentType>image/jpeg</t:ContentType><t:Size>10</t:Size><t:IsInline>true</t:IsInline></t:FileAttachment>`+
		`<t:ItemAttachment><t:AttachmentId Id="item-1"/><t:Name>Quarterly numbers</t:Name><t:Size>2048</t:Size><t:IsInline>false</t:IsInline></t:ItemAttachment>`+
		`</t:Attachments></t:Message></m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`)
	attachments, err := client.ListAttachments(context.Background(), "message-id")
	if err != nil {
		t.Fatal(err)
	}
	if len(attachments) != 2 {
		t.Fatalf("attachments = %+v, want two", attachments)
	}
	if got := attachments[0]; got.Kind != AttachmentFile || !got.IsInline || got.Name != "photo.jpg" {
		t.Fatalf("file attachment = %+v", got)
	}
	if got := attachments[1]; got.Kind != AttachmentItem || got.Name != "Quarterly numbers.eml" || got.ContentType != "message/rfc822" || got.Size != 2048 {
		t.Fatalf("item attachment = %+v", got)
	}
}

func TestGetAttachmentReturnsAttachedItemAsMIME(t *testing.T) {
	mime := "From: ada@example.com\r\nSubject: Agenda\r\n\r\nHello\r\n"
	encoded := base64.StdEncoding.EncodeToString([]byte(mime))
	cases := []struct{ element, name, wantName, wantType string }{
		{"Message", "Agenda", "Agenda.eml", "message/rfc822"},
		{"CalendarItem", "Planning", "Planning.ics", "text/calendar"},
		{"Contact", "Ada Example.vcf", "Ada Example.vcf", "text/vcard"},
	}
	for _, c := range cases {
		client, requests := respondWith(t, `<m:GetAttachmentResponse><m:ResponseMessages><m:GetAttachmentResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Attachments>`+
			`<t:ItemAttachment><t:AttachmentId Id="item-1"/><t:Name>`+c.name+`</t:Name><t:Size>99</t:Size><t:LastModifiedTime>2026-01-01T00:00:00</t:LastModifiedTime><t:IsInline>false</t:IsInline>`+
			`<t:`+c.element+`><t:MimeContent CharacterSet="UTF-8">`+encoded[:10]+"\n"+encoded[10:]+`</t:MimeContent><t:ItemId Id="x"/></t:`+c.element+`></t:ItemAttachment>`+
			`</m:Attachments></m:GetAttachmentResponseMessage></m:ResponseMessages></m:GetAttachmentResponse>`)
		attachment, err := client.GetAttachment(context.Background(), "item-1")
		if err != nil {
			t.Fatalf("%s: %v", c.element, err)
		}
		if attachment.Name != c.wantName || attachment.ContentType != c.wantType || string(attachment.Content) != mime {
			t.Fatalf("%s: attachment = %+v content %q", c.element, attachment, attachment.Content)
		}
		if !strings.Contains((*requests)[0], `<t:IncludeMimeContent>true</t:IncludeMimeContent>`) {
			t.Fatalf("request does not ask for MIME content:\n%s", (*requests)[0])
		}
	}
}

func TestGetAttachmentWithoutMIMEContentFails(t *testing.T) {
	client, _ := respondWith(t, `<m:GetAttachmentResponse><m:ResponseMessages><m:GetAttachmentResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Attachments>`+
		`<t:ItemAttachment><t:AttachmentId Id="item-1"/><t:Name>Task</t:Name><t:Task><t:Subject>Task</t:Subject></t:Task></t:ItemAttachment>`+
		`</m:Attachments></m:GetAttachmentResponseMessage></m:ResponseMessages></m:GetAttachmentResponse>`)
	if _, err := client.GetAttachment(context.Background(), "item-1"); err == nil || !strings.Contains(err.Error(), "no MIME content") {
		t.Fatalf("err = %v, want a missing MIME content error", err)
	}
}
