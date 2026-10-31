package tools

import (
	"context"
	"slices"
	"strings"
	"testing"

	"example.com/exchange-mcp/internal/ews"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestExchangeEventsSchemaExposesSearchAndPatchFields(t *testing.T) {
	schema, err := jsonschema.For[ExchangeEventsInput](nil)
	if err != nil {
		t.Fatalf("build schema: %v", err)
	}
	for _, name := range []string{"query", "page_token", "limit", "send_meeting_updates", "location", "is_all_day"} {
		if _, ok := schema.Properties[name]; !ok {
			t.Fatalf("schema is missing property %q", name)
		}
	}
	// update is a patch, so no per-event field may be schema-required; the
	// handler enforces what each individual action needs.
	for _, name := range []string{"subject", "start", "end", "location", "body", "is_all_day", "reminder_minutes_before_start"} {
		if slices.Contains(schema.Required, name) {
			t.Errorf("%s is schema-required, which would force callers to resupply unchanged values", name)
		}
	}
	for _, name := range []string{"action"} {
		if !slices.Contains(schema.Required, name) {
			t.Errorf("%s should be schema-required", name)
		}
	}
}

func TestRegisterExposesResourceActionTools(t *testing.T) {
	tests := []struct {
		name    string
		mutable MutableScopes
		want    map[string][]string
	}{
		{
			name: "read only",
			want: map[string][]string{
				"exchange_mail":     {"accounts", "search", "get", "folders", "download"},
				"exchange_events":   {"calendars", "search", "get"},
				"exchange_contacts": {"search", "get", "get_photo"},
				"exchange_rules":    {"list", "get", "preview"},
			},
		},
		{
			name:    "mutable",
			mutable: MutableScopes{Mailbox: true, Calendar: true, Contacts: true, Rules: true},
			want: map[string][]string{
				"exchange_mail":     {"accounts", "search", "get", "folders", "download", "send", "set_read", "move", "delete", "create_folder", "rename_folder", "move_folder", "delete_folder"},
				"exchange_events":   {"calendars", "search", "get", "create", "update", "delete", "respond", "move", "create_calendar", "delete_calendar"},
				"exchange_contacts": {"search", "get", "get_photo", "create", "update", "delete", "set_photo", "delete_photo"},
				"exchange_rules":    {"list", "get", "preview", "create", "update", "delete", "apply"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
			Register(server, nil, "", tt.mutable)
			ctx := context.Background()
			serverTransport, clientTransport := mcp.NewInMemoryTransports()
			serverSession, err := server.Connect(ctx, serverTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = serverSession.Close() })
			client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil)
			clientSession, err := client.Connect(ctx, clientTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = clientSession.Close() })
			listed, err := clientSession.ListTools(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(listed.Tools) != len(tt.want) {
				t.Fatalf("registered %d tools, want %d: %#v", len(listed.Tools), len(tt.want), listed.Tools)
			}
			for _, tool := range listed.Tools {
				wantActions, ok := tt.want[tool.Name]
				if !ok {
					t.Fatalf("unexpected operation-shaped tool %q", tool.Name)
				}
				if !strings.Contains(tool.Description, "must only be used when the user explicitly requests") {
					t.Fatalf("%s description lacks mutation warning: %q", tool.Name, tool.Description)
				}
				properties := tool.InputSchema.(map[string]any)["properties"].(map[string]any)
				action := properties["action"].(map[string]any)
				gotActions := stringValues(action["enum"].([]any))
				if !slices.Equal(gotActions, wantActions) {
					t.Fatalf("%s actions = %v, want %v", tool.Name, gotActions, wantActions)
				}
				if tool.Annotations == nil || tool.Annotations.ReadOnlyHint == anyMutable(tt.mutable) {
					t.Fatalf("%s annotations = %#v for mutable=%v", tool.Name, tool.Annotations, tt.mutable)
				}
				if tool.Annotations.OpenWorldHint == nil || !*tool.Annotations.OpenWorldHint {
					t.Fatalf("%s does not declare its external-system interaction", tool.Name)
				}
				if tool.Name == "exchange_contacts" {
					if _, ok := properties["content_base64"]; ok {
						t.Fatal("exchange_contacts still exposes token-unsafe content_base64")
					}
					if _, ok := properties["path"]; !ok {
						t.Fatal("exchange_contacts does not expose set_photo path")
					}
				}
				if tool.Name == "exchange_mail" {
					attachments := properties["attachments"].(map[string]any)
					if attachments["type"] == "string" {
						t.Fatal("exchange_mail attachments is not an array")
					}
					if _, ok := properties["attachment_refs"]; !ok {
						t.Fatal("exchange_mail does not expose attachment_refs")
					}
				}
			}
		})
	}
}

func stringValues(values []any) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, value.(string))
	}
	return out
}

func anyMutable(scopes MutableScopes) bool {
	return scopes.Mailbox || scopes.Calendar || scopes.Contacts || scopes.Rules
}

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

func TestMailSearchParentScopeAndSortSurvivePaging(t *testing.T) {
	refs := newReferenceStore()
	ref := refs.rememberObject("folder", "work", ruleFolderID)
	page, err := mailPageForInput(refs, "work", SearchMailInput{Parent: ref, SortBy: "subject", SortOrder: "ascending", Query: "invoice", Limit: 7})
	if err != nil {
		t.Fatal(err)
	}
	if page.Folder != ruleFolderID || page.SortBy != "subject" || page.SortOrder != "ascending" {
		t.Fatalf("page=%+v", page)
	}
	page.Offset = 7
	restored, err := refs.resolveMailPage("work", refs.rememberMailPage(page))
	if err != nil || restored != page {
		t.Fatalf("restored=%+v err=%v", restored, err)
	}
	for _, in := range []SearchMailInput{{Parent: "inbox", Folder: "sentitems"}, {SortBy: "invalid"}, {SortOrder: "invalid"}} {
		if _, err := mailPageForInput(refs, "work", in); err == nil {
			t.Fatalf("accepted invalid input: %+v", in)
		}
	}
}
