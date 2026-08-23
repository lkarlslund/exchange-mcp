package tools

import (
	"strings"
	"testing"

	"example.com/exchange-mcp/internal/ews"
)

func TestClampLimit(t *testing.T) {
	tests := []struct {
		value int
		want  int
	}{{0, 10}, {-1, 10}, {7, 7}, {100, 25}}
	for _, test := range tests {
		if got := clampLimit(test.value, 10, 25); got != test.want {
			t.Errorf("clampLimit(%d, 10, 25) = %d, want %d", test.value, got, test.want)
		}
	}
}

func TestSummarizeMessagesKeepsSearchResultsCompact(t *testing.T) {
	preview := strings.Repeat("ø", 200)
	references := newReferenceStore()
	got := summarizeMessages(references, "work", []ews.Message{{
		ID: "id", ChangeKey: "unused-change-key", Subject: "subject", Preview: "  " + preview + "  ", Body: "full body",
	}})
	if len(got) != 1 {
		t.Fatalf("summarizeMessages() returned %d messages, want 1", len(got))
	}
	if !strings.HasPrefix(got[0].Reference, "msg_") || got[0].Subject != "subject" {
		t.Fatalf("summarizeMessages() = %+v", got[0])
	}
	if resolved, err := references.resolveObject("message", "work", got[0].Reference); err != nil || resolved != "id" {
		t.Fatalf("resolveObject() = %q, %v", resolved, err)
	}
	if runes := []rune(got[0].Preview); len(runes) != 161 || runes[160] != '…' {
		t.Fatalf("preview length/content = %d/%q", len(runes), got[0].Preview)
	}
}

func TestSummarizeFoldersOmitsChangeKey(t *testing.T) {
	references := newReferenceStore()
	got := summarizeFolders(references, "work", []ews.Folder{{ID: "id", ChangeKey: "unused-change-key", DisplayName: "Inbox", TotalCount: 4}})
	if len(got) != 1 || !strings.HasPrefix(got[0].Reference, "folder_") || got[0].DisplayName != "Inbox" || got[0].TotalCount != 4 {
		t.Fatalf("summarizeFolders() = %+v", got)
	}
}

func TestPageTokensRestoreServerSidePagingState(t *testing.T) {
	references := newReferenceStore()
	want := mailPageState{Account: "work", Query: "subject:invoice", Folder: "inbox", Limit: 10, Offset: 10}
	token := references.rememberMailPage(want)
	if !strings.HasPrefix(token, "page_") || strings.Contains(token, want.Query) {
		t.Fatalf("page token %q is not compact and opaque", token)
	}
	got, err := references.resolveMailPage("work", token)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("resolveMailPage() = %+v, want %+v", got, want)
	}
	if got, err := references.resolveMailPage("", token); err != nil || got != want {
		t.Fatalf("resolveMailPage() without repeated account = %+v, %v", got, err)
	}
	if _, err := references.resolveMailPage("other", token); err == nil {
		t.Fatal("cross-account page token unexpectedly resolved")
	}
}
