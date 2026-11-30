package tools

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"example.com/exchange-mcp/internal/ews"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Item types as callers name them. Every tool that takes a type defaults to
// mail.
const (
	typeMail     = "mail"
	typeEvent    = "event"
	typeContact  = "contact"
	typeFolder   = "folder"
	typeCalendar = "calendar"
)

var itemTypes = []string{typeMail, typeEvent, typeContact, typeFolder, typeCalendar}

// referenceKinds maps a type to the kind its references are stored under.
var referenceKinds = map[string]string{
	typeMail: "message", typeEvent: "event", typeContact: "contact", typeFolder: "folder", typeCalendar: "calendar",
}

func typeForKind(kind string) string {
	for itemType, referenceKind := range referenceKinds {
		if referenceKind == kind {
			return itemType
		}
	}
	return ""
}

type MailSummary struct {
	Reference string `json:"ref"`
	Subject   string `json:"subject"`
	Sender    string `json:"sender,omitempty"`
	Received  string `json:"received,omitempty"`
	Preview   string `json:"preview,omitempty"`
	IsRead    bool   `json:"is_read"`
	HasAttach bool   `json:"has_attachments"`
	DeletedIn string `json:"deleted_in,omitempty"`
	// Meeting is set on meeting invitations, responses, and cancellations.
	Meeting *MeetingSummary `json:"meeting,omitempty"`
}

// MeetingSummary is the meeting a meeting message is about.
type MeetingSummary struct {
	Kind       string `json:"kind" jsonschema:"request, response, cancellation, or notification"`
	Response   string `json:"response,omitempty" jsonschema:"On a response: accepted, tentative, or declined"`
	Start      string `json:"start,omitempty"`
	End        string `json:"end,omitempty"`
	StartLocal string `json:"start_local,omitempty"`
	EndLocal   string `json:"end_local,omitempty"`
	Location   string `json:"location,omitempty"`
	IsAllDay   bool   `json:"is_all_day,omitempty"`
	Recurrence string `json:"recurrence,omitempty" jsonschema:"iCalendar RRULE of a recurring meeting read from calendar data"`
	Source     string `json:"source,omitempty" jsonschema:"icalendar when read from the invitation's calendar data, because the server stores it as plain mail with no calendar entry"`
	// EventRef names the calendar entry; exchange_get only.
	EventRef string `json:"event_ref,omitempty"`
}

type MailMessage struct {
	MailSummary
	Body        string              `json:"body,omitempty"`
	BodyType    string              `json:"body_type,omitempty"`
	Attachments []AttachmentSummary `json:"attachments,omitempty"`
}

type AttachmentSummary struct {
	Reference   string `json:"attachment_ref"`
	Name        string `json:"name"`
	ContentType string `json:"content_type,omitempty"`
	Size        int    `json:"size,omitempty"`
	// Kind is file, or item for an attached email, event, or contact,
	// which downloads as an .eml, .ics, or .vcf file.
	Kind     string `json:"kind,omitempty"`
	IsInline bool   `json:"is_inline,omitempty"`
}

type DownloadedAttachment struct {
	AttachmentSummary
	Path string `json:"path"`
}

type MailFolderSummary struct {
	Reference   string `json:"ref"`
	DisplayName string `json:"display_name"`
	ChildCount  int    `json:"child_count"`
	TotalCount  int    `json:"total_count"`
	UnreadCount int    `json:"unread_count"`
}

type AccountInfo struct {
	Name    string `json:"name"`
	Default bool   `json:"default"`
}

type AccountsInput struct{}

type AccountsOutput struct {
	Accounts []AccountInfo `json:"accounts"`
}

type MutableScopes struct{ Mailbox, Calendar, Contacts, Rules bool }

// allows reports whether a type may be changed.
func (m MutableScopes) allows(itemType string) bool {
	switch itemType {
	case typeMail, typeFolder:
		return m.Mailbox
	case typeEvent, typeCalendar:
		return m.Calendar
	case typeContact:
		return m.Contacts
	}
	return false
}

func (m MutableScopes) anyItems() bool { return m.Mailbox || m.Calendar || m.Contacts }

const mutationWarning = " These changes alter external mailbox state and must only be used when the user explicitly requests that change."

// server bundles what every tool handler needs.
type server struct {
	clients        map[string]*ews.Client
	defaultAccount string
	mutable        MutableScopes
	references     *referenceStore
	folderIDsMu    sync.Mutex
	folderIDs      map[string]string
}

func Register(mcpServer *mcp.Server, clients map[string]*ews.Client, defaultAccount string, mutable MutableScopes) {
	s := &server{clients: clients, defaultAccount: defaultAccount, mutable: mutable, references: newReferenceStore()}
	mcp.AddTool(mcpServer, newTool[AccountsInput]("exchange_accounts",
		"List the configured Exchange accounts and which one is the default. Every other tool takes an optional account.", true),
		func(context.Context, *mcp.CallToolRequest, AccountsInput) (*mcp.CallToolResult, AccountsOutput, error) {
			return nil, s.accounts(), nil
		})
	s.registerReadTools(mcpServer)
	s.registerWriteTools(mcpServer)
	registerRuleTools(mcpServer, clients, defaultAccount, mutable.Rules, s.references)
}

func (s *server) accounts() AccountsOutput {
	names := make([]string, 0, len(s.clients))
	for name := range s.clients {
		names = append(names, name)
	}
	sort.Strings(names)
	out := AccountsOutput{Accounts: make([]AccountInfo, 0, len(names))}
	for _, name := range names {
		out.Accounts = append(out.Accounts, AccountInfo{Name: name, Default: name == s.defaultAccount})
	}
	return out
}

// newTool builds a tool whose input schema comes from Input, with the
// type and deleted properties restricted to their allowed values.
func newTool[Input any](name, description string, readOnly bool) *mcp.Tool {
	schema, err := jsonschema.For[Input](nil)
	if err != nil {
		panic(fmt.Sprintf("build %s input schema: %v", name, err))
	}
	setEnum(schema, "type", itemTypes...)
	setEnum(schema, "deleted", "no", "yes", "both")
	destructive := !readOnly
	openWorld := true
	return &mcp.Tool{
		Name:        name,
		Description: description,
		InputSchema: schema,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly, DestructiveHint: &destructive, OpenWorldHint: &openWorld},
	}
}

func setEnum(schema *jsonschema.Schema, property string, values ...string) {
	field, ok := schema.Properties[property]
	if !ok {
		return
	}
	field.Enum = make([]any, 0, len(values))
	for _, value := range values {
		field.Enum = append(field.Enum, value)
	}
}

// actionTool builds a tool whose action property lists the allowed actions.
func actionTool[Input any](name, description string, actions []string, mutable bool) *mcp.Tool {
	tool := newTool[Input](name, description, !mutable)
	setEnum(tool.InputSchema.(*jsonschema.Schema), "action", actions...)
	return tool
}

// itemType validates a type, defaulting to mail.
func itemType(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return typeMail, nil
	}
	for _, known := range itemTypes {
		if value == known {
			return value, nil
		}
	}
	return "", fmt.Errorf("type must be one of %s", strings.Join(itemTypes, ", "))
}

// target is the object a ref names.
type target struct {
	client  *ews.Client
	account string
	typ     string
	id      string
	ref     string
}

// resolveTarget turns a ref into the object it names. A ref from this server
// carries its own type and account; anything else is taken as a raw EWS ID
// of the given type, which defaults to mail.
func (s *server) resolveTarget(account, ref, typ string) (target, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return target{}, fmt.Errorf("ref is required")
	}
	requested := ""
	if typ != "" {
		var err error
		if requested, err = itemType(typ); err != nil {
			return target{}, err
		}
	}
	if entry, ok := s.references.lookup(ref); ok {
		found := typeForKind(entry.Kind)
		if found == "" {
			return target{}, fmt.Errorf("ref %q names %s, which this tool does not take", ref, withArticle(entry.Kind))
		}
		if requested != "" && requested != found {
			return target{}, fmt.Errorf("ref %q names %s, not %s", ref, withArticle(found), withArticle(requested))
		}
		if account != "" && account != entry.Account {
			return target{}, fmt.Errorf("ref %q belongs to account %q, not %q", ref, entry.Account, account)
		}
		client, resolvedAccount, err := clientFor(s.clients, s.defaultAccount, entry.Account)
		if err != nil {
			return target{}, err
		}
		return target{client: client, account: resolvedAccount, typ: found, id: entry.ExchangeID, ref: ref}, nil
	}
	if isReference(ref) {
		return target{}, fmt.Errorf("ref %q is unknown or expired; references last as long as the server process, so search again", ref)
	}
	if requested == "" {
		requested = typeMail
	}
	client, resolvedAccount, err := clientFor(s.clients, s.defaultAccount, account)
	if err != nil {
		return target{}, err
	}
	return target{client: client, account: resolvedAccount, typ: requested, id: ref, ref: s.references.rememberObject(referenceKinds[requested], resolvedAccount, ref)}, nil
}

// withArticle puts a or an before a word.
func withArticle(word string) string {
	if word != "" && strings.ContainsRune("aeiou", rune(word[0])) {
		return "an " + word
	}
	return "a " + word
}

// isReference reports whether a value has the shape of a reference this
// server hands out, as opposed to a raw EWS ID.
func isReference(value string) bool {
	for _, prefix := range []string{"msg_", "evt_", "con_", "folder_", "cal_", "attachment_", "page_", "plan_"} {
		if strings.HasPrefix(value, prefix) {
			return true
		}
	}
	return false
}

// resolveFolderValue accepts a folder or calendar ref, a canonical folder
// name, an opaque ID, or a path, and returns what EWS should be sent.
func (s *server) resolveFolderValue(account, value string) (string, error) {
	value = strings.TrimSpace(value)
	switch {
	case strings.HasPrefix(value, "folder_"):
		return s.references.resolveObject("folder", account, value)
	case strings.HasPrefix(value, "cal_"):
		return s.references.resolveObject("calendar", account, value)
	}
	return value, nil
}

func requireString(name, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s is required", name)
	}
	return nil
}

func clampLimit(value, defaultValue, maximum int) int {
	if value <= 0 {
		return defaultValue
	}
	if value > maximum {
		return maximum
	}
	return value
}

func resolveFolderReference(references *referenceStore, account, folder string) (string, error) {
	if strings.HasPrefix(folder, "folder_") {
		return references.resolveObject("folder", account, folder)
	}
	return folder, nil
}

func summarizeMessage(references *referenceStore, account string, message ews.Message, deletedIn string) MailSummary {
	summary := MailSummary{
		Reference: references.rememberObject("message", account, message.ID), Subject: message.Subject, Sender: message.Sender, Received: message.Received,
		Preview: truncateRunes(strings.TrimSpace(message.Preview), 160), IsRead: message.IsRead, HasAttach: message.HasAttach, DeletedIn: deletedIn,
	}
	if m := message.Meeting; m != nil {
		summary.Meeting = &MeetingSummary{Kind: m.Kind, Response: m.Response, Start: m.Start, End: m.End, Location: m.Location, IsAllDay: m.IsAllDay,
			Recurrence: m.Recurrence, Source: m.Source}
		if m.EventID != "" {
			summary.Meeting.EventRef = references.rememberObject("event", account, m.EventID)
		}
	}
	return summary
}

func summarizeFolders(references *referenceStore, account string, folders []ews.Folder) []MailFolderSummary {
	out := make([]MailFolderSummary, 0, len(folders))
	for _, folder := range folders {
		out = append(out, MailFolderSummary{
			Reference: references.rememberObject("folder", account, folder.ID), DisplayName: folder.DisplayName, ChildCount: folder.ChildCount,
			TotalCount: folder.TotalCount, UnreadCount: folder.UnreadCount,
		})
	}
	return out
}

func truncateRunes(value string, maximum int) string {
	runes := []rune(value)
	if len(runes) <= maximum {
		return value
	}
	return strings.TrimSpace(string(runes[:maximum])) + "…"
}

func clientFor(clients map[string]*ews.Client, defaultAccount, requested string) (*ews.Client, string, error) {
	if requested == "" {
		requested = defaultAccount
	}
	client, ok := clients[requested]
	if !ok {
		return nil, "", fmt.Errorf("unknown Exchange account %q", requested)
	}
	return client, requested, nil
}
