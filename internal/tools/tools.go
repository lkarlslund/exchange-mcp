package tools

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"example.com/exchange-mcp/internal/ews"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type ExchangeMailInput struct {
	SortBy         string   `json:"sort_by,omitempty" jsonschema:"Search ordering: received (default) or subject"`
	SortOrder      string   `json:"sort_order,omitempty" jsonschema:"Search direction: descending (default, newest first for received) or ascending"`
	Action         string   `json:"action" jsonschema:"Operation to perform"`
	Account        string   `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	Query          string   `json:"query,omitempty" jsonschema:"Exchange AQS search terms, such as an exact phrase or subject:invoice"`
	Sender         string   `json:"sender,omitempty" jsonschema:"Sender name or email address"`
	After          string   `json:"after,omitempty" jsonschema:"Earliest received date as YYYY-MM-DD, or an RFC3339 timestamp such as 2026-10-28T08:00:00Z for time-of-day precision"`
	Before         string   `json:"before,omitempty" jsonschema:"Latest received date, inclusive of that whole day, as YYYY-MM-DD, or an RFC3339 timestamp"`
	Folder         string   `json:"folder,omitempty" jsonschema:"For search: canonical name, compact folder_ref, or mailbox-relative display-name path such as Archives/2020; for rename_folder, move_folder, and delete_folder, the folder_ref of the folder to change"`
	Name           string   `json:"name,omitempty" jsonschema:"Folder display name; required by create_folder and rename_folder"`
	Limit          int      `json:"limit,omitempty" jsonschema:"Maximum results; search defaults to 10 and caps at 25; folders defaults to 25 and caps at 100"`
	PageToken      string   `json:"page_token,omitempty" jsonschema:"Opaque next_page_token from the preceding matching call; when set, other paging filters are ignored"`
	MessageRef     string   `json:"message_ref,omitempty" jsonschema:"Compact message_ref returned by the search action"`
	AttachmentRefs []string `json:"attachment_refs,omitempty" jsonschema:"Compact attachment_ref values returned by get; used by download to select attachments"`
	Attachments    []string `json:"attachments,omitempty" jsonschema:"Absolute local file paths to attach; send accepts multiple paths and reads the files directly without passing their contents through model tokens"`
	Destination    string   `json:"destination,omitempty" jsonschema:"For download, an absolute existing local directory where attachments are saved; for move and move_folder, a canonical folder name or compact folder_ref"`
	Parent         string   `json:"parent,omitempty" jsonschema:"Canonical folder name or compact folder_ref; also accepted by search as an alias for folder; used by the folders action and by create_folder, which defaults to the top of the mailbox"`
	Recursive      bool     `json:"recursive,omitempty" jsonschema:"List all folder descendants; used by the folders action"`
	To             []string `json:"to,omitempty" jsonschema:"Email recipients; required by the send action"`
	CC             []string `json:"cc,omitempty" jsonschema:"Email addresses to copy"`
	Subject        string   `json:"subject,omitempty" jsonschema:"Message subject; required by the send action"`
	Body           string   `json:"body,omitempty" jsonschema:"Plain-text message body; required by the send action"`
	IsRead         *bool    `json:"is_read,omitempty" jsonschema:"Read state; required by the set_read action"`
}

type SearchMailInput struct {
	Parent    string
	SortBy    string
	SortOrder string
	Account   string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	Query     string `json:"query,omitempty" jsonschema:"Exchange AQS search terms, such as an exact phrase or subject:invoice"`
	Sender    string `json:"sender,omitempty" jsonschema:"Sender name or email address"`
	After     string `json:"after,omitempty" jsonschema:"Earliest received date as YYYY-MM-DD, or an RFC3339 timestamp such as 2026-10-28T08:00:00Z for time-of-day precision"`
	Before    string `json:"before,omitempty" jsonschema:"Latest received date, inclusive of that whole day, as YYYY-MM-DD, or an RFC3339 timestamp"`
	Folder    string `json:"folder,omitempty" jsonschema:"Canonical EWS folder name such as inbox or junkemail, or a compact folder_ref from list_mail_folders; display names are not accepted"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Maximum results from 1 to 25; defaults to 10"`
	Page      string `json:"page_token,omitempty" jsonschema:"Opaque next_page_token from a previous search_mail call; when set, other search fields are ignored"`
}

type MailSummary struct {
	Reference string `json:"message_ref"`
	Subject   string `json:"subject"`
	Sender    string `json:"sender,omitempty"`
	Received  string `json:"received,omitempty"`
	Preview   string `json:"preview,omitempty"`
	IsRead    bool   `json:"is_read"`
	HasAttach bool   `json:"has_attachments"`
}

type SearchMailOutput struct {
	Account       string        `json:"account"`
	Messages      []MailSummary `json:"messages"`
	MoreItems     bool          `json:"more_items"`
	NextPageToken string        `json:"next_page_token,omitempty"`
}

type GetMessageInput struct {
	Account   string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	Reference string `json:"message_ref" jsonschema:"Compact message_ref returned by search_mail"`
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
}

type DownloadedAttachment struct {
	AttachmentSummary
	Path string `json:"path"`
}

type DownloadAttachmentsOutput struct {
	Account     string                 `json:"account"`
	Attachments []DownloadedAttachment `json:"attachments"`
}

type GetMessageOutput struct {
	Account string      `json:"account"`
	Message MailMessage `json:"message"`
}

type ListFoldersInput struct {
	Account   string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	Parent    string `json:"parent,omitempty" jsonschema:"Canonical EWS folder name or compact folder_ref; defaults to the message folder root"`
	Recursive bool   `json:"recursive,omitempty" jsonschema:"List all descendants instead of immediate children; defaults to false"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Maximum folders from 1 to 100; defaults to 25"`
	Page      string `json:"page_token,omitempty" jsonschema:"Opaque next_page_token from a previous list_mail_folders call; when set, other listing fields are ignored"`
}

type MailFolderSummary struct {
	Reference   string `json:"folder_ref"`
	DisplayName string `json:"display_name"`
	ChildCount  int    `json:"child_count"`
	TotalCount  int    `json:"total_count"`
	UnreadCount int    `json:"unread_count"`
}

type ListFoldersOutput struct {
	Account       string              `json:"account"`
	Folders       []MailFolderSummary `json:"folders"`
	MoreItems     bool                `json:"more_items"`
	NextPageToken string              `json:"next_page_token,omitempty"`
}

type SendMailInput struct {
	Account     string   `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	To          []string `json:"to" jsonschema:"Email addresses of the recipients"`
	CC          []string `json:"cc,omitempty" jsonschema:"Email addresses to copy"`
	Subject     string   `json:"subject" jsonschema:"Message subject"`
	Body        string   `json:"body" jsonschema:"Plain-text message body"`
	Attachments []string `json:"attachments,omitempty" jsonschema:"Absolute local file paths to attach"`
}

type MessageIDInput struct {
	Account   string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	Reference string `json:"message_ref" jsonschema:"Compact message_ref returned by search_mail"`
}

type SetReadInput struct {
	Account   string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	Reference string `json:"message_ref" jsonschema:"Compact message_ref returned by search_mail"`
	IsRead    bool   `json:"is_read" jsonschema:"True to mark read; false to mark unread"`
}

type MoveMessageInput struct {
	Account     string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	Reference   string `json:"message_ref" jsonschema:"Compact message_ref returned by search_mail"`
	Destination string `json:"destination" jsonschema:"Destination canonical EWS folder name or compact folder_ref; display names are not accepted"`
}

type MailMutationOutput struct {
	Account         string `json:"account"`
	Success         bool   `json:"success"`
	Reference       string `json:"message_ref,omitempty"`
	AttachmentCount int    `json:"attachment_count,omitempty"`
}

type MutationOutput struct {
	Account string `json:"account"`
	Success bool   `json:"success"`
	ID      string `json:"id,omitempty"`
}

type ListAccountsInput struct{}
type AccountInfo struct {
	Name    string `json:"name"`
	Default bool   `json:"default"`
}
type ListAccountsOutput struct {
	Accounts []AccountInfo `json:"accounts"`
}

type MutableScopes struct{ Mailbox, Calendar, Contacts, Rules bool }

func Register(server *mcp.Server, clients map[string]*ews.Client, defaultAccount string, mutable MutableScopes) {
	references := newReferenceStore()
	mailActions := []string{"accounts", "search", "get", "folders", "download"}
	if mutable.Mailbox {
		mailActions = append(mailActions, "send", "set_read", "move", "delete")
		mailActions = append(mailActions, folderActions...)
	}
	mcp.AddTool(server, actionTool[ExchangeMailInput](
		"exchange_mail",
		"Work with Exchange mail. Read/export actions: accounts, search, get, folders, download. get returns attachment metadata and compact attachment_ref values. download saves every attachment from message_ref or selected attachment_refs into an absolute local destination directory. Mutation actions, when available: send, set_read, move, delete, create_folder, rename_folder, move_folder, delete_folder. Folder actions take folder_ref values from folders; built-in folders such as inbox cannot be renamed, moved, or deleted; delete_folder moves the folder and everything in it to Deleted Items, and is refused while an Inbox rule files mail into it or a subfolder. send accepts multiple absolute local attachment paths. Local file contents stay outside model tokens. Mutation actions change external mailbox state and must only be used when the user explicitly requests that change.",
		mailActions,
		mutable.Mailbox,
	), func(ctx context.Context, _ *mcp.CallToolRequest, in ExchangeMailInput) (*mcp.CallToolResult, any, error) {
		switch in.Action {
		case "accounts":
			names := make([]string, 0, len(clients))
			for name := range clients {
				names = append(names, name)
			}
			sort.Strings(names)
			out := ListAccountsOutput{Accounts: make([]AccountInfo, 0, len(names))}
			for _, name := range names {
				out.Accounts = append(out.Accounts, AccountInfo{Name: name, Default: name == defaultAccount})
			}
			return nil, out, nil
		case "search":
			search := SearchMailInput{Parent: in.Parent, SortBy: in.SortBy, SortOrder: in.SortOrder, Account: in.Account, Query: in.Query, Sender: in.Sender, After: in.After, Before: in.Before, Folder: in.Folder, Limit: in.Limit, Page: in.PageToken}
			var page mailPageState
			var err error
			requestedAccount := search.Account
			if search.Page != "" {
				page, err = references.resolveMailPage(requestedAccount, search.Page)
				if err != nil {
					return nil, nil, err
				}
				requestedAccount = page.Account
			}
			client, account, err := clientFor(clients, defaultAccount, requestedAccount)
			if err != nil {
				return nil, nil, err
			}
			if search.Page == "" {
				page, err = mailPageForInput(references, account, search)
				if err != nil {
					return nil, nil, err
				}
				page.Folder, err = client.ResolveMailSearchFolder(ctx, page.Folder)
				if err != nil {
					return nil, nil, err
				}
			}
			messages, more, err := client.Search(ctx, ews.SearchOptions{SortBy: page.SortBy, SortOrder: page.SortOrder, Query: page.Query, Sender: page.Sender, After: page.After, Before: page.Before, Folder: page.Folder, Limit: page.Limit, Offset: page.Offset})
			out := SearchMailOutput{Account: account, Messages: summarizeMessages(references, account, messages), MoreItems: more}
			if more && len(messages) > 0 {
				page.Offset += len(messages)
				out.NextPageToken = references.rememberMailPage(page)
			}
			return nil, out, err
		case "get":
			if err := requireString("message_ref", in.MessageRef); err != nil {
				return nil, nil, err
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			id, err := references.resolveObject("message", account, in.MessageRef)
			if err != nil {
				return nil, nil, err
			}
			message, err := client.GetMessage(ctx, id)
			if err != nil {
				return nil, nil, err
			}
			detailed := detailedMessage(references, account, message)
			if message.HasAttach {
				attachments, err := client.ListAttachments(ctx, id)
				if err != nil {
					return nil, nil, err
				}
				detailed.Attachments = summarizeAttachments(references, account, attachments)
			}
			return nil, GetMessageOutput{Account: account, Message: detailed}, nil
		case "download":
			destination, err := attachmentDestination(in.Destination)
			if err != nil {
				return nil, nil, err
			}
			if (strings.TrimSpace(in.MessageRef) == "") == (len(in.AttachmentRefs) == 0) {
				return nil, nil, errors.New("download requires exactly one of message_ref or attachment_refs")
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			attachments, err := resolveAttachmentsForDownload(ctx, client, references, account, in.MessageRef, in.AttachmentRefs)
			if err != nil {
				return nil, nil, err
			}
			downloaded, err := saveAttachments(destination, attachments)
			return nil, DownloadAttachmentsOutput{Account: account, Attachments: downloaded}, err
		case "folders":
			list := ListFoldersInput{Account: in.Account, Parent: in.Parent, Recursive: in.Recursive, Limit: in.Limit, Page: in.PageToken}
			var page folderPageState
			var err error
			requestedAccount := list.Account
			if list.Page != "" {
				page, err = references.resolveFolderPage(requestedAccount, list.Page)
				if err != nil {
					return nil, nil, err
				}
				requestedAccount = page.Account
			}
			client, account, err := clientFor(clients, defaultAccount, requestedAccount)
			if err != nil {
				return nil, nil, err
			}
			if list.Page == "" {
				page, err = folderPageForInput(references, account, list)
				if err != nil {
					return nil, nil, err
				}
			}
			folders, more, err := client.ListFolders(ctx, ews.ListFolderOptions{Parent: page.Parent, Recursive: page.Recursive, Limit: page.Limit, Offset: page.Offset})
			out := ListFoldersOutput{Account: account, Folders: summarizeFolders(references, account, folders), MoreItems: more}
			if more && len(folders) > 0 {
				page.Offset += len(folders)
				out.NextPageToken = references.rememberFolderPage(page)
			}
			return nil, out, err
		case "create_folder", "rename_folder", "move_folder", "delete_folder":
			if !mutable.Mailbox {
				return nil, nil, fmt.Errorf("exchange_mail action %s is disabled", in.Action)
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			out, err := mailFolderAction(ctx, client, references, account, in)
			return nil, out, err
		case "send":
			if !mutable.Mailbox {
				return nil, nil, errors.New("exchange_mail action send is disabled")
			}
			if len(in.To) == 0 || strings.TrimSpace(in.Subject) == "" || strings.TrimSpace(in.Body) == "" {
				return nil, nil, errors.New("send requires to, subject, and body")
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			attachments, err := readMailAttachments(in.Attachments)
			if err != nil {
				return nil, nil, err
			}
			id, err := client.SendMail(ctx, in.To, in.CC, in.Subject, in.Body, attachments)
			reference := ""
			if id != "" {
				reference = references.rememberObject("message", account, id)
			}
			return nil, MailMutationOutput{Account: account, Success: err == nil, Reference: reference, AttachmentCount: len(attachments)}, err
		case "set_read":
			if !mutable.Mailbox {
				return nil, nil, errors.New("exchange_mail action set_read is disabled")
			}
			if err := requireString("message_ref", in.MessageRef); err != nil || in.IsRead == nil {
				return nil, nil, errors.New("set_read requires message_ref and is_read")
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			id, err := references.resolveObject("message", account, in.MessageRef)
			if err != nil {
				return nil, nil, err
			}
			err = client.SetMessageRead(ctx, id, *in.IsRead)
			return nil, MailMutationOutput{Account: account, Success: err == nil, Reference: in.MessageRef}, err
		case "move":
			if !mutable.Mailbox {
				return nil, nil, errors.New("exchange_mail action move is disabled")
			}
			if err := requireStrings(map[string]string{"message_ref": in.MessageRef, "destination": in.Destination}); err != nil {
				return nil, nil, err
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			id, err := references.resolveObject("message", account, in.MessageRef)
			if err != nil {
				return nil, nil, err
			}
			destination, err := resolveFolderReference(references, account, in.Destination)
			if err != nil {
				return nil, MailMutationOutput{}, err
			}
			movedID, err := client.MoveMessage(ctx, id, destination)
			reference := ""
			if movedID != "" {
				reference = references.rememberObject("message", account, movedID)
			}
			return nil, MailMutationOutput{Account: account, Success: err == nil, Reference: reference}, err
		case "delete":
			if !mutable.Mailbox {
				return nil, nil, errors.New("exchange_mail action delete is disabled")
			}
			if err := requireString("message_ref", in.MessageRef); err != nil {
				return nil, nil, err
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			id, err := references.resolveObject("message", account, in.MessageRef)
			if err != nil {
				return nil, nil, err
			}
			err = client.DeleteMessage(ctx, id)
			return nil, MailMutationOutput{Account: account, Success: err == nil}, err
		default:
			return nil, nil, fmt.Errorf("unsupported exchange_mail action %q", in.Action)
		}
	})
	registerCalendarTools(server, clients, defaultAccount, mutable.Calendar, references)
	registerContactTools(server, clients, defaultAccount, mutable.Contacts)
	registerRuleTools(server, clients, defaultAccount, mutable.Rules, references)
}

func actionTool[Input any](name, description string, actions []string, mutable bool) *mcp.Tool {
	schema, err := jsonschema.For[Input](nil)
	if err != nil {
		panic(fmt.Sprintf("build %s input schema: %v", name, err))
	}
	action := schema.Properties["action"]
	action.Enum = make([]any, 0, len(actions))
	for _, value := range actions {
		action.Enum = append(action.Enum, value)
	}
	destructive := mutable
	openWorld := true
	return &mcp.Tool{
		Name:        name,
		Description: description,
		InputSchema: schema,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: !mutable, DestructiveHint: &destructive, OpenWorldHint: &openWorld},
	}
}

func requireString(name, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s is required", name)
	}
	return nil
}

func requireStrings(values map[string]string) error {
	for name, value := range values {
		if err := requireString(name, value); err != nil {
			return err
		}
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

func mailPageForInput(references *referenceStore, account string, in SearchMailInput) (mailPageState, error) {
	if in.Parent != "" && in.Folder != "" && in.Parent != in.Folder {
		return mailPageState{}, errors.New("search accepts folder or parent; conflicting values are not allowed")
	}
	folderInput := in.Folder
	if folderInput == "" {
		folderInput = in.Parent
	}
	if _, _, err := ews.MailSearchSort(in.SortBy, in.SortOrder); err != nil {
		return mailPageState{}, err
	}
	folder, err := resolveFolderReference(references, account, folderInput)
	if err != nil {
		return mailPageState{}, err
	}
	return mailPageState{
		Account: account, Query: in.Query, Sender: in.Sender, After: in.After, Before: in.Before,
		Folder: folder, SortBy: in.SortBy, SortOrder: in.SortOrder, Limit: clampLimit(in.Limit, 10, 25),
	}, nil
}

func folderPageForInput(references *referenceStore, account string, in ListFoldersInput) (folderPageState, error) {
	parent, err := resolveFolderReference(references, account, in.Parent)
	if err != nil {
		return folderPageState{}, err
	}
	return folderPageState{
		Account: account, Parent: parent, Recursive: in.Recursive, Limit: clampLimit(in.Limit, 25, 100),
	}, nil
}

func resolveFolderReference(references *referenceStore, account, folder string) (string, error) {
	if strings.HasPrefix(folder, "folder_") {
		return references.resolveObject("folder", account, folder)
	}
	return folder, nil
}

func summarizeMessages(references *referenceStore, account string, messages []ews.Message) []MailSummary {
	out := make([]MailSummary, 0, len(messages))
	for _, message := range messages {
		out = append(out, MailSummary{
			Reference: references.rememberObject("message", account, message.ID), Subject: message.Subject, Sender: message.Sender, Received: message.Received,
			Preview: truncateRunes(strings.TrimSpace(message.Preview), 160), IsRead: message.IsRead, HasAttach: message.HasAttach,
		})
	}
	return out
}

func detailedMessage(references *referenceStore, account string, message ews.Message) MailMessage {
	return MailMessage{
		MailSummary: MailSummary{
			Reference: references.rememberObject("message", account, message.ID), Subject: message.Subject,
			Sender: message.Sender, Received: message.Received, Preview: truncateRunes(strings.TrimSpace(message.Preview), 160),
			IsRead: message.IsRead, HasAttach: message.HasAttach,
		},
		Body: message.Body, BodyType: message.BodyType,
	}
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
