package tools

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"example.com/exchange-mcp/internal/ews"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type SearchMailInput struct {
	Account string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	Query   string `json:"query,omitempty" jsonschema:"Exchange AQS search terms, such as an exact phrase or subject:invoice"`
	Sender  string `json:"sender,omitempty" jsonschema:"Sender name or email address"`
	After   string `json:"after,omitempty" jsonschema:"Earliest received date in YYYY-MM-DD format"`
	Before  string `json:"before,omitempty" jsonschema:"Latest received date, inclusive, in YYYY-MM-DD format"`
	Folder  string `json:"folder,omitempty" jsonschema:"Canonical EWS folder name such as inbox or junkemail, or a compact folder_ref from list_mail_folders; display names are not accepted"`
	Limit   int    `json:"limit,omitempty" jsonschema:"Maximum results from 1 to 25; defaults to 10"`
	Page    string `json:"page_token,omitempty" jsonschema:"Opaque next_page_token from a previous search_mail call; when set, other search fields are ignored"`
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
	Body     string `json:"body,omitempty"`
	BodyType string `json:"body_type,omitempty"`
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
	Account string   `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	To      []string `json:"to" jsonschema:"Email addresses of the recipients"`
	CC      []string `json:"cc,omitempty" jsonschema:"Email addresses to copy"`
	Subject string   `json:"subject" jsonschema:"Message subject"`
	Body    string   `json:"body" jsonschema:"Plain-text message body"`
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
	Account   string `json:"account"`
	Success   bool   `json:"success"`
	Reference string `json:"message_ref,omitempty"`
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

type MutableScopes struct{ Mailbox, Calendar, Contacts bool }

func Register(server *mcp.Server, clients map[string]*ews.Client, defaultAccount string, mutable MutableScopes) {
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true}
	references := newReferenceStore()
	mcp.AddTool(server, &mcp.Tool{Name: "list_accounts", Description: "List configured Exchange account names", Annotations: readOnly},
		func(context.Context, *mcp.CallToolRequest, ListAccountsInput) (*mcp.CallToolResult, ListAccountsOutput, error) {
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
		})
	mcp.AddTool(server, &mcp.Tool{Name: "search_mail", Description: "Search an Exchange mailbox without modifying it", Annotations: readOnly},
		func(ctx context.Context, _ *mcp.CallToolRequest, in SearchMailInput) (*mcp.CallToolResult, SearchMailOutput, error) {
			var page mailPageState
			var err error
			requestedAccount := in.Account
			if in.Page != "" {
				page, err = references.resolveMailPage(requestedAccount, in.Page)
				if err != nil {
					return nil, SearchMailOutput{}, err
				}
				requestedAccount = page.Account
			}
			client, account, err := clientFor(clients, defaultAccount, requestedAccount)
			if err != nil {
				return nil, SearchMailOutput{}, err
			}
			if in.Page == "" {
				page, err = mailPageForInput(references, account, in)
				if err != nil {
					return nil, SearchMailOutput{}, err
				}
			}
			messages, more, err := client.Search(ctx, ews.SearchOptions{Query: page.Query, Sender: page.Sender, After: page.After, Before: page.Before, Folder: page.Folder, Limit: page.Limit, Offset: page.Offset})
			out := SearchMailOutput{Account: account, Messages: summarizeMessages(references, account, messages), MoreItems: more}
			if more && len(messages) > 0 {
				page.Offset += len(messages)
				out.NextPageToken = references.rememberMailPage(page)
			}
			return nil, out, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "get_message", Description: "Read one Exchange message by its compact message reference", Annotations: readOnly},
		func(ctx context.Context, _ *mcp.CallToolRequest, in GetMessageInput) (*mcp.CallToolResult, GetMessageOutput, error) {
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, GetMessageOutput{}, err
			}
			id, err := references.resolveObject("message", account, in.Reference)
			if err != nil {
				return nil, GetMessageOutput{}, err
			}
			message, err := client.GetMessage(ctx, id)
			if err != nil {
				return nil, GetMessageOutput{}, err
			}
			return nil, GetMessageOutput{Account: account, Message: detailedMessage(references, account, message)}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "list_mail_folders", Description: "List Exchange mail folders without modifying them", Annotations: readOnly},
		func(ctx context.Context, _ *mcp.CallToolRequest, in ListFoldersInput) (*mcp.CallToolResult, ListFoldersOutput, error) {
			var page folderPageState
			var err error
			requestedAccount := in.Account
			if in.Page != "" {
				page, err = references.resolveFolderPage(requestedAccount, in.Page)
				if err != nil {
					return nil, ListFoldersOutput{}, err
				}
				requestedAccount = page.Account
			}
			client, account, err := clientFor(clients, defaultAccount, requestedAccount)
			if err != nil {
				return nil, ListFoldersOutput{}, err
			}
			if in.Page == "" {
				page, err = folderPageForInput(references, account, in)
				if err != nil {
					return nil, ListFoldersOutput{}, err
				}
			}
			folders, more, err := client.ListFolders(ctx, ews.ListFolderOptions{Parent: page.Parent, Recursive: page.Recursive, Limit: page.Limit, Offset: page.Offset})
			out := ListFoldersOutput{Account: account, Folders: summarizeFolders(references, account, folders), MoreItems: more}
			if more && len(folders) > 0 {
				page.Offset += len(folders)
				out.NextPageToken = references.rememberFolderPage(page)
			}
			return nil, out, err
		})
	if mutable.Mailbox {
		nondestructive := false
		destructive := true
		mcp.AddTool(server, &mcp.Tool{Name: "send_mail", Description: "Send a new plain-text email and save a copy in Sent Items",
			Annotations: &mcp.ToolAnnotations{DestructiveHint: &nondestructive}},
			func(ctx context.Context, _ *mcp.CallToolRequest, in SendMailInput) (*mcp.CallToolResult, MailMutationOutput, error) {
				client, account, err := clientFor(clients, defaultAccount, in.Account)
				if err != nil {
					return nil, MailMutationOutput{}, err
				}
				id, err := client.SendMail(ctx, in.To, in.CC, in.Subject, in.Body)
				reference := ""
				if id != "" {
					reference = references.rememberObject("message", account, id)
				}
				return nil, MailMutationOutput{Account: account, Success: err == nil, Reference: reference}, err
			})
		mcp.AddTool(server, &mcp.Tool{Name: "set_message_read", Description: "Mark an Exchange message as read or unread",
			Annotations: &mcp.ToolAnnotations{DestructiveHint: &nondestructive, IdempotentHint: true}},
			func(ctx context.Context, _ *mcp.CallToolRequest, in SetReadInput) (*mcp.CallToolResult, MailMutationOutput, error) {
				client, account, err := clientFor(clients, defaultAccount, in.Account)
				if err != nil {
					return nil, MailMutationOutput{}, err
				}
				id, err := references.resolveObject("message", account, in.Reference)
				if err != nil {
					return nil, MailMutationOutput{}, err
				}
				err = client.SetMessageRead(ctx, id, in.IsRead)
				return nil, MailMutationOutput{Account: account, Success: err == nil, Reference: in.Reference}, err
			})
		mcp.AddTool(server, &mcp.Tool{Name: "move_message", Description: "Move an Exchange message to another mailbox folder",
			Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive}},
			func(ctx context.Context, _ *mcp.CallToolRequest, in MoveMessageInput) (*mcp.CallToolResult, MailMutationOutput, error) {
				client, account, err := clientFor(clients, defaultAccount, in.Account)
				if err != nil {
					return nil, MailMutationOutput{}, err
				}
				id, err := references.resolveObject("message", account, in.Reference)
				if err != nil {
					return nil, MailMutationOutput{}, err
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
			})
		mcp.AddTool(server, &mcp.Tool{Name: "delete_message", Description: "Move an Exchange message to Deleted Items",
			Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive}},
			func(ctx context.Context, _ *mcp.CallToolRequest, in MessageIDInput) (*mcp.CallToolResult, MailMutationOutput, error) {
				client, account, err := clientFor(clients, defaultAccount, in.Account)
				if err != nil {
					return nil, MailMutationOutput{}, err
				}
				id, err := references.resolveObject("message", account, in.Reference)
				if err != nil {
					return nil, MailMutationOutput{}, err
				}
				err = client.DeleteMessage(ctx, id)
				return nil, MailMutationOutput{Account: account, Success: err == nil}, err
			})
	}
	registerCalendarTools(server, clients, defaultAccount, mutable.Calendar)
	registerContactTools(server, clients, defaultAccount, mutable.Contacts)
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
	folder, err := resolveFolderReference(references, account, in.Folder)
	if err != nil {
		return mailPageState{}, err
	}
	return mailPageState{
		Account: account, Query: in.Query, Sender: in.Sender, After: in.After, Before: in.Before,
		Folder: folder, Limit: clampLimit(in.Limit, 10, 25),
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
