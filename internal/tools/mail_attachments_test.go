package tools

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"example.com/exchange-mcp/internal/ews"
)

func TestResolveAttachmentsForDownloadListsAndFetchesMessageFiles(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
		}
		w.Header().Set("Content-Type", "text/xml")
		switch {
		case strings.Contains(string(body), "<m:GetItem>"):
			_, _ = io.WriteString(w, attachmentListResponse())
		case strings.Contains(string(body), `Id="attachment-one"`):
			_, _ = io.WriteString(w, getAttachmentResponse("attachment-one", "one.pdf", "application/pdf", []byte("one")))
		case strings.Contains(string(body), `Id="attachment-two"`):
			_, _ = io.WriteString(w, getAttachmentResponse("attachment-two", "two.txt", "text/plain", []byte("two")))
		default:
			t.Errorf("unexpected EWS request: %s", body)
		}
	}))
	defer server.Close()

	references := newReferenceStore()
	messageReference := references.rememberObject("message", "work", "message-id")
	client := ews.New(server.URL, "user", "password", "", false)
	got, err := resolveAttachmentsForDownload(context.Background(), client, references, "work", messageReference, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || string(got[0].File.Content) != "one" || string(got[1].File.Content) != "two" {
		t.Fatalf("resolved attachments = %#v", got)
	}
	if !strings.HasPrefix(got[0].Reference, "attachment_") || !strings.HasPrefix(got[1].Reference, "attachment_") {
		t.Fatalf("attachment references = %q, %q", got[0].Reference, got[1].Reference)
	}
}

func attachmentListResponse() string {
	return `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages" xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"><s:Body><m:GetItemResponse><m:ResponseMessages><m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items><t:Message><t:Attachments><t:FileAttachment><t:AttachmentId Id="attachment-one"/><t:Name>one.pdf</t:Name><t:ContentType>application/pdf</t:ContentType><t:Size>3</t:Size></t:FileAttachment><t:FileAttachment><t:AttachmentId Id="attachment-two"/><t:Name>two.txt</t:Name><t:ContentType>text/plain</t:ContentType><t:Size>3</t:Size></t:FileAttachment></t:Attachments></t:Message></m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse></s:Body></s:Envelope>`
}

func getAttachmentResponse(id, name, contentType string, content []byte) string {
	return `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages" xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"><s:Body><m:GetAttachmentResponse><m:ResponseMessages><m:GetAttachmentResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Attachments><t:FileAttachment><t:AttachmentId Id="` + id + `"/><t:Name>` + name + `</t:Name><t:ContentType>` + contentType + `</t:ContentType><t:Size>` + strconv.Itoa(len(content)) + `</t:Size><t:Content>` + base64.StdEncoding.EncodeToString(content) + `</t:Content></t:FileAttachment></m:Attachments></m:GetAttachmentResponseMessage></m:ResponseMessages></m:GetAttachmentResponse></s:Body></s:Envelope>`
}

func TestReadMailAttachmentsReadsMultipleAbsolutePaths(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "invoice.pdf")
	second := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(first, []byte("%PDF-content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, _, err := readMailAttachments([]string{first, second}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "invoice.pdf" || got[1].Name != "notes.txt" {
		t.Fatalf("readMailAttachments() = %#v", got)
	}
	if string(got[0].Content) != "%PDF-content" || !strings.HasPrefix(got[0].ContentType, "application/pdf") {
		t.Fatalf("first attachment = %#v", got[0])
	}
}

func TestReadMailAttachmentsRejectsRelativeAndOversizedFiles(t *testing.T) {
	if _, _, err := readMailAttachments([]string{"invoice.pdf"}, 0); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("relative path error = %v", err)
	}

	path := filepath.Join(t.TempDir(), "large.bin")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(ews.MaxMailAttachmentBytes + 1); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readMailAttachments([]string{path}, 0); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("oversized path error = %v", err)
	}
}

func TestSaveAttachmentsUsesSafeUniqueNames(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "invoice.pdf"), []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := saveAttachments(dir, []resolvedAttachment{
		{Reference: "attachment_one", File: ews.Attachment{Name: "../invoice.pdf", ContentType: "application/pdf", Content: []byte("one")}},
		{Reference: "attachment_two", File: ews.Attachment{Name: `..\notes.txt`, ContentType: "text/plain", Content: []byte("two")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || filepath.Base(got[0].Path) != "invoice (2).pdf" || filepath.Dir(got[0].Path) != dir {
		t.Fatalf("downloaded attachments = %#v", got)
	}
	for _, attachment := range got {
		if info, err := os.Stat(attachment.Path); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("saved attachment %q info = %#v, %v", attachment.Path, info, err)
		}
	}
}

func TestAttachmentReferencesAreCompactAndResolvable(t *testing.T) {
	references := newReferenceStore()
	got := summarizeAttachments(references, "work", []ews.Attachment{{ID: "ews-attachment-id", Name: "invoice.pdf"}})
	if len(got) != 1 || !strings.HasPrefix(got[0].Reference, "attachment_") || strings.Contains(got[0].Reference, "ews-attachment-id") {
		t.Fatalf("summarizeAttachments() = %#v", got)
	}
	resolved, err := references.resolveObject("attachment", "work", got[0].Reference)
	if err != nil || resolved != "ews-attachment-id" {
		t.Fatalf("resolveObject() = %q, %v", resolved, err)
	}
}

func TestReadMailAttachmentsScalesImagesOnlyWhenAsked(t *testing.T) {
	dir := t.TempDir()
	photo := filepath.Join(dir, "photo.jpg")
	img := image.NewRGBA(image.Rect(0, 0, 3000, 2000))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 7)
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	notes := filepath.Join(dir, "notes.txt")
	for path, content := range map[string][]byte{photo: encoded.Bytes(), notes: []byte("hello")} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	unchanged, report, err := readMailAttachments([]string{photo, notes}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if report != nil || !bytes.Equal(unchanged[0].Content, encoded.Bytes()) {
		t.Fatalf("photo changed without scaling: report %+v", report)
	}

	scaled, report, err := readMailAttachments([]string{photo, notes}, 600)
	if err != nil {
		t.Fatal(err)
	}
	if len(report) != 1 || !report[0].Scaled || report[0].Name != "photo.jpg" || report[0].OriginalSize != "3000x2000" || report[0].Size != "600x400" || report[0].Bytes >= report[0].OriginalBytes {
		t.Fatalf("report = %+v", report)
	}
	if scaled[0].Name != "photo.jpg" || len(scaled[0].Content) != report[0].Bytes || string(scaled[1].Content) != "hello" {
		t.Fatalf("attachments = %s %d bytes, %s %q", scaled[0].Name, len(scaled[0].Content), scaled[1].Name, scaled[1].Content)
	}
}
