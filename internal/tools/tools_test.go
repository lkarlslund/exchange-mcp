package tools

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"example.com/exchange-mcp/internal/ews"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRegisterExposesVerbTools(t *testing.T) {
	read := []string{"exchange_accounts", "exchange_search", "exchange_get", "exchange_download", "exchange_rules"}
	write := []string{"exchange_create", "exchange_update", "exchange_delete", "exchange_move"}
	tests := []struct {
		name    string
		mutable MutableScopes
		want    []string
	}{
		{name: "read only", want: read},
		{name: "calendar only", mutable: MutableScopes{Calendar: true}, want: append(append(slices.Clone(read), write...), "exchange_respond")},
		{name: "everything", mutable: MutableScopes{Mailbox: true, Calendar: true, Contacts: true, Rules: true}, want: append(append(slices.Clone(read), write...), "exchange_send", "exchange_respond")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tools := listTools(t, tt.mutable)
			var names []string
			for _, tool := range tools {
				names = append(names, tool.Name)
				readOnly := slices.Contains(read, tool.Name) && tool.Name != "exchange_rules"
				if tool.Annotations == nil || (readOnly && !tool.Annotations.ReadOnlyHint) {
					t.Errorf("%s annotations = %#v", tool.Name, tool.Annotations)
				}
				if slices.Contains(write, tool.Name) || tool.Name == "exchange_send" || tool.Name == "exchange_respond" {
					if tool.Annotations.ReadOnlyHint || !strings.Contains(tool.Description, "must only be used when the user explicitly requests") {
						t.Errorf("%s is not marked as a mutation: %#v %q", tool.Name, tool.Annotations, tool.Description)
					}
				}
				if tool.Annotations.OpenWorldHint == nil || !*tool.Annotations.OpenWorldHint {
					t.Errorf("%s does not declare its external-system interaction", tool.Name)
				}
			}
			slices.Sort(names)
			want := slices.Clone(tt.want)
			slices.Sort(want)
			if !slices.Equal(names, want) {
				t.Fatalf("tools = %v, want %v", names, want)
			}
		})
	}
}

func TestToolSchemasRestrictTypeAndDeleted(t *testing.T) {
	tools := listTools(t, MutableScopes{Mailbox: true, Calendar: true, Contacts: true})
	byName := map[string]map[string]any{}
	for _, tool := range tools {
		if properties, ok := tool.InputSchema.(map[string]any)["properties"].(map[string]any); ok {
			byName[tool.Name] = properties
		}
	}
	search := byName["exchange_search"]
	if got := stringValues(search["type"].(map[string]any)["enum"].([]any)); !slices.Equal(got, itemTypes) {
		t.Fatalf("search type enum = %v", got)
	}
	if got := stringValues(search["deleted"].(map[string]any)["enum"].([]any)); !slices.Equal(got, []string{"no", "yes", "both"}) {
		t.Fatalf("search deleted enum = %v", got)
	}
	for _, field := range []string{"subject", "start", "recurrence", "display_name", "email", "photo_path", "name", "parent"} {
		if _, ok := byName["exchange_create"][field]; !ok {
			t.Errorf("exchange_create lacks %s", field)
		}
	}
	for _, field := range []string{"is_read", "location", "send_meeting_updates", "all_occurrences", "mobile_phone", "remove_photo", "name"} {
		if _, ok := byName["exchange_update"][field]; !ok {
			t.Errorf("exchange_update lacks %s", field)
		}
	}
	if attachments := byName["exchange_send"]["attachments"].(map[string]any); attachments["type"] == "string" {
		t.Fatal("exchange_send attachments is not an array")
	}
	schema, err := jsonschema.For[UpdateInput](nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(schema.Required, []string{"ref"}) {
		t.Fatalf("update requires %v; a patch must not force unchanged fields", schema.Required)
	}
}

func listTools(t *testing.T, mutable MutableScopes) []*mcp.Tool {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	Register(server, nil, "", mutable)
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
	return listed.Tools
}

func stringValues(values []any) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, value.(string))
	}
	return out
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

func TestSummarizeMessageKeepsSearchResultsCompact(t *testing.T) {
	references := newReferenceStore()
	got := summarizeMessage(references, "work", ews.Message{ID: "id", Subject: "subject", Preview: "  " + strings.Repeat("ø", 200) + "  ", Body: "full body"}, deletedItems)
	if !strings.HasPrefix(got.Reference, "msg_") || got.Subject != "subject" || got.DeletedIn != deletedItems {
		t.Fatalf("summarizeMessage() = %+v", got)
	}
	if resolved, err := references.resolveObject("message", "work", got.Reference); err != nil || resolved != "id" {
		t.Fatalf("resolveObject() = %q, %v", resolved, err)
	}
	if runes := []rune(got.Preview); len(runes) != 161 || runes[160] != '…' {
		t.Fatalf("preview length/content = %d/%q", len(runes), got.Preview)
	}
}

func TestResolveTargetInfersTypeAndAccount(t *testing.T) {
	s := &server{clients: map[string]*ews.Client{"work": {}, "home": {}}, defaultAccount: "work", references: newReferenceStore()}
	ref := s.references.rememberObject("event", "home", "event-id")
	got, err := s.resolveTarget("", ref, "")
	if err != nil || got.typ != typeEvent || got.account != "home" || got.id != "event-id" {
		t.Fatalf("resolveTarget(event ref) = %+v, %v", got, err)
	}
	if _, err := s.resolveTarget("", ref, "contact"); err == nil {
		t.Fatal("a type contradicting the ref was accepted")
	}
	if _, err := s.resolveTarget("work", ref, ""); err == nil {
		t.Fatal("an account contradicting the ref was accepted")
	}
	if _, err := s.resolveTarget("", "evt_expired", ""); err == nil || !strings.Contains(err.Error(), "unknown or expired") {
		t.Fatalf("expired ref error = %v", err)
	}
	raw, err := s.resolveTarget("", "AAMkRaw=", "")
	if err != nil || raw.typ != typeMail || raw.account != "work" || raw.id != "AAMkRaw=" {
		t.Fatalf("raw ID = %+v, %v; want mail on the default account", raw, err)
	}
	attachment := s.references.rememberObject("attachment", "work", "attachment-id")
	if _, err := s.resolveTarget("", attachment, ""); err == nil {
		t.Fatal("an attachment ref was accepted as an item")
	}
}

func TestSearchRefusesFieldsOfOtherTypes(t *testing.T) {
	s := testServer(&ews.Client{}, MutableScopes{})
	for _, in := range []SearchInput{
		{Sender: "a@example.com", Type: "event", Start: "2026-11-01", End: "2026-11-02"},
		{Type: "contact", Start: "2026-11-01"},
		{Type: "folder", Query: "x"},
		{Type: "calendar", Folder: "inbox"},
		{Timezone: "Europe/Copenhagen"},
		{Recursive: true},
		{Type: "event"},
		{Type: "event", Start: "2026-11-01"},
		{Deleted: "yes", Folder: "inbox"},
		{Deleted: "maybe"},
		{Type: "task"},
		{Type: "event", Start: "2026-11-03", End: "2026-11-02", Deleted: "yes"},
	} {
		if _, err := s.search(context.Background(), in); err == nil {
			t.Errorf("search(%+v) unexpectedly succeeded", in)
		}
	}
}

func TestEventRangeReadsDatesAsWholeDays(t *testing.T) {
	location, _ := loadTimezone("Europe/Copenhagen")
	start, end, err := eventRange("2026-11-09", "2026-11-09", location)
	if err != nil {
		t.Fatal(err)
	}
	if formatBound(start) != "2026-11-08T23:00:00Z" || formatBound(end) != "2026-11-09T23:00:00Z" {
		t.Fatalf("range = %s .. %s", formatBound(start), formatBound(end))
	}
	start, end, err = eventRange("2026-11-09T08:00:00Z", "", nil)
	if err != nil || formatBound(start) != "2026-11-09T08:00:00Z" || !end.IsZero() {
		t.Fatalf("range = %v .. %v, %v", start, end, err)
	}
}

func TestOverlaps(t *testing.T) {
	item := ews.FoundItem{Start: "2026-11-02T14:00:00Z", End: "2026-11-02T15:00:00Z"}
	tests := []struct {
		start, end string
		want       bool
	}{
		{"", "", true},
		{"2026-11-02T00:00:00Z", "2026-11-03T00:00:00Z", true},
		{"2026-11-02T15:00:00Z", "", false},
		{"", "2026-11-02T14:00:00Z", false},
		{"2026-11-01T00:00:00Z", "2026-11-02T14:30:00Z", true},
	}
	for _, test := range tests {
		if got := overlaps(item, test.start, test.end); got != test.want {
			t.Errorf("overlaps(%s, %s) = %v, want %v", test.start, test.end, got, test.want)
		}
	}
	master := ews.FoundItem{Start: "2025-01-06T09:00:00Z", End: "2025-01-06T10:00:00Z", CalendarItemType: "RecurringMaster"}
	if !overlaps(master, "2026-11-02T00:00:00Z", "2026-11-03T00:00:00Z") {
		t.Fatal("a series that started before the range was dropped")
	}
}

// mixedFolder answers FindItem with the same five items of mixed kinds in any
// folder, with subjects prefixed by the folder, and GetItem with an event.
func mixedFolder(t *testing.T) *ews.Client {
	t.Helper()
	offsetPattern := regexp.MustCompile(`Offset="(\d+)"`)
	maxPattern := regexp.MustCompile(`MaxEntriesReturned="(\d+)"`)
	folderPattern := regexp.MustCompile(`DistinguishedFolderId Id="([a-z]+)"`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request, _ := io.ReadAll(r.Body)
		body := string(request)
		var response string
		switch {
		case strings.Contains(r.Header.Get("SOAPAction"), "FindItem"):
			folder := folderPattern.FindStringSubmatch(body)[1]
			offset, _ := strconv.Atoi(offsetPattern.FindStringSubmatch(body)[1])
			limit, _ := strconv.Atoi(maxPattern.FindStringSubmatch(body)[1])
			items := []string{
				`<Message><ItemId Id="` + folder + `-m1"/><Subject>` + folder + `:m1</Subject></Message>`,
				`<CalendarItem><ItemId Id="` + folder + `-e1"/><Subject>` + folder + `:e1</Subject><Start>2026-11-02T14:00:00Z</Start><End>2026-11-02T15:00:00Z</End><CalendarItemType>Single</CalendarItemType></CalendarItem>`,
				`<MeetingCancellation><ItemId Id="` + folder + `-m2"/><Subject>` + folder + `:m2</Subject></MeetingCancellation>`,
				`<Contact><ItemId Id="` + folder + `-c1"/><Subject>` + folder + `:c1</Subject></Contact>`,
				`<Message><ItemId Id="` + folder + `-m3"/><Subject>` + folder + `:m3</Subject></Message>`,
			}
			end := min(offset+limit, len(items))
			page := ""
			if offset < len(items) {
				page = strings.Join(items[offset:end], "")
			}
			response = fmt.Sprintf(`<FindItemResponse><ResponseMessages><FindItemResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode><RootFolder IncludesLastItemInRange="%t"><Items>%s</Items></RootFolder></FindItemResponseMessage></ResponseMessages></FindItemResponse>`, end >= len(items), page)
		case strings.Contains(r.Header.Get("SOAPAction"), "GetItem"):
			response = `<GetItemResponse><ResponseMessages><GetItemResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode><Items><CalendarItem><ItemId Id="e1"/><Subject>Canceled: Møde</Subject><Start>2026-11-02T14:00:00Z</Start><End>2026-11-02T15:00:00Z</End></CalendarItem></Items></GetItemResponseMessage></ResponseMessages></GetItemResponse>`
		default:
			t.Errorf("unexpected request %s", r.Header.Get("SOAPAction"))
		}
		_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>`+response+`</s:Body></s:Envelope>`)
	}))
	t.Cleanup(server.Close)
	return ews.New(server.URL, "user", "password", "", false)
}

func TestDeletedMailSearchPagesAcrossBothFoldersByKind(t *testing.T) {
	s := testServer(mixedFolder(t), MutableScopes{})
	ctx := context.Background()
	first, err := s.search(ctx, SearchInput{Deleted: "yes", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := messageSubjects(first); !slices.Equal(got, []string{"deleteditems:m1/deleted_items", "deleteditems:m2/deleted_items"}) || !first.MoreItems {
		t.Fatalf("first page = %v, more = %v", got, first.MoreItems)
	}
	second, err := s.search(ctx, SearchInput{PageToken: first.NextPageToken})
	if err != nil {
		t.Fatal(err)
	}
	if got := messageSubjects(second); !slices.Equal(got, []string{"deleteditems:m3/deleted_items", "recoverableitemsdeletions:m1/recoverable_items"}) || !second.MoreItems {
		t.Fatalf("second page = %v, more = %v", got, second.MoreItems)
	}
	third, err := s.search(ctx, SearchInput{PageToken: second.NextPageToken, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := messageSubjects(third); !slices.Equal(got, []string{"recoverableitemsdeletions:m2/recoverable_items", "recoverableitemsdeletions:m3/recoverable_items"}) {
		t.Fatalf("third page = %v, more = %v", got, third.MoreItems)
	}
	if third.MoreItems {
		// The page filled exactly at the end of the last folder; a final
		// call must come back empty rather than repeat anything.
		last, err := s.search(ctx, SearchInput{PageToken: third.NextPageToken})
		if err != nil || last.Count != 0 || last.MoreItems {
			t.Fatalf("last page = %+v, %v", last, err)
		}
	}
}

func TestDeletedEventSearchFiltersByRangeAndQuery(t *testing.T) {
	s := testServer(mixedFolder(t), MutableScopes{})
	ctx := context.Background()
	out, err := s.search(ctx, SearchInput{Type: "event", Deleted: "yes", Query: "møde", Start: "2026-11-02", End: "2026-11-02"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Count != 2 || out.Events[0].DeletedIn != deletedItems || out.Events[1].DeletedIn != recoverableItems || !strings.HasPrefix(out.Events[0].Reference, "evt_") {
		t.Fatalf("events = %+v", out.Events)
	}
	out, err = s.search(ctx, SearchInput{Type: "event", Deleted: "yes", Start: "2026-11-03", End: "2026-11-04"})
	if err != nil || out.Count != 0 {
		t.Fatalf("out-of-range search = %+v, %v", out, err)
	}
	out, err = s.search(ctx, SearchInput{Type: "event", Deleted: "yes", Query: "subject:pizza"})
	if err != nil || out.Count != 0 {
		t.Fatalf("non-matching query = %+v, %v", out, err)
	}
}

func messageSubjects(out SearchOutput) []string {
	var subjects []string
	for _, message := range out.Messages {
		subjects = append(subjects, message.Subject+"/"+message.DeletedIn)
	}
	return subjects
}

func TestSearchPageTokensAreOpaqueAndAccountBound(t *testing.T) {
	references := newReferenceStore()
	want := searchPageState{Account: "work", Type: typeMail, Query: "subject:invoice", Limit: 10, Offset: 10, Phases: []searchPhase{{Folder: "inbox"}}}
	token := references.rememberSearchPage(want)
	if !strings.HasPrefix(token, "page_") || strings.Contains(token, want.Query) {
		t.Fatalf("page token %q is not compact and opaque", token)
	}
	got, err := references.resolveSearchPage("", token)
	if err != nil || got.Query != want.Query || got.Offset != 10 || len(got.Phases) != 1 {
		t.Fatalf("resolveSearchPage() = %+v, %v", got, err)
	}
	if _, err := references.resolveSearchPage("other", token); err == nil {
		t.Fatal("cross-account page token unexpectedly resolved")
	}
}

func TestSendRefusesInconsistentModes(t *testing.T) {
	s := testServer(&ews.Client{}, MutableScopes{Mailbox: true})
	event := s.references.rememberObject("event", "work", "event-id")
	for name, in := range map[string]SendInput{
		"new without to":         {Subject: "x", Body: "b"},
		"new without subject":    {To: []string{"a@example.com"}, Body: "b"},
		"new with ref":           {Mode: "new", Ref: "msg_x", To: []string{"a@example.com"}, Subject: "x", Body: "b"},
		"reply without ref":      {Mode: "reply", Body: "b"},
		"reply with subject":     {Ref: "AAMkRaw=", Subject: "RE: x", Body: "b"},
		"reply without body":     {Ref: "AAMkRaw="},
		"forward without to":     {Mode: "forward", Ref: "AAMkRaw="},
		"reply to an event":      {Ref: event, Body: "b"},
		"reply with expired ref": {Ref: "msg_expired", Body: "b"},
		"unknown mode":           {Mode: "bounce", Ref: "AAMkRaw=", Body: "b"},
		"scaling without files":  {To: []string{"a@example.com"}, Subject: "x", Body: "b", ScaleImages: true},
		"image size too small":   {To: []string{"a@example.com"}, Subject: "x", Body: "b", Attachments: []string{"/tmp/a.jpg"}, MaxImagePx: 50},
	} {
		if _, err := s.send(context.Background(), in); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestSummarizeMessageCarriesMeeting(t *testing.T) {
	references := newReferenceStore()
	got := summarizeMessage(references, "work", ews.Message{ID: "id", Subject: "Planning",
		Meeting: &ews.Meeting{Kind: ews.MeetingRequest, Start: "2026-01-12T09:00:00Z", End: "2026-01-12T10:00:00Z", EventID: "event-id"}}, "")
	if got.Meeting == nil || got.Meeting.Kind != "request" || got.Meeting.Start != "2026-01-12T09:00:00Z" || !strings.HasPrefix(got.Meeting.EventRef, "evt_") {
		t.Fatalf("meeting = %+v", got.Meeting)
	}
	if id, err := references.resolveObject("event", "work", got.Meeting.EventRef); err != nil || id != "event-id" {
		t.Fatalf("event_ref resolves to %q, %v", id, err)
	}
}

func TestWithArticle(t *testing.T) {
	if withArticle("event") != "an event" || withArticle("mail") != "a mail" {
		t.Fatal(withArticle("event"), withArticle("mail"))
	}
}
