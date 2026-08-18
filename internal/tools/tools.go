package tools

import (
	"context"
	"fmt"
	"sort"

	"example.com/exchange-mcp/internal/ews"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type SearchMailInput struct {
	Account string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	Query   string `json:"query,omitempty" jsonschema:"Exchange AQS search terms, such as an exact phrase or subject:invoice"`
	Sender  string `json:"sender,omitempty" jsonschema:"Sender name or email address"`
	After   string `json:"after,omitempty" jsonschema:"Earliest received date in YYYY-MM-DD format"`
	Before  string `json:"before,omitempty" jsonschema:"Latest received date in YYYY-MM-DD format"`
	Folder  string `json:"folder,omitempty" jsonschema:"Distinguished folder name or folder ID; defaults to inbox"`
	Limit   int    `json:"limit,omitempty" jsonschema:"Maximum results from 1 to 100; defaults to 25"`
}

type SearchMailOutput struct {
	Account   string        `json:"account"`
	Messages  []ews.Message `json:"messages"`
	MoreItems bool          `json:"more_items"`
}

type GetMessageInput struct {
	Account string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	ID      string `json:"id" jsonschema:"Opaque EWS item ID returned by search_mail"`
}

type GetMessageOutput struct {
	Account string      `json:"account"`
	Message ews.Message `json:"message"`
}

type ListFoldersInput struct {
	Account string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	Parent  string `json:"parent,omitempty" jsonschema:"Distinguished folder name or folder ID; defaults to the message folder root"`
}

type ListFoldersOutput struct {
	Account string       `json:"account"`
	Folders []ews.Folder `json:"folders"`
}

type SendMailInput struct {
	Account string   `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	To      []string `json:"to" jsonschema:"Email addresses of the recipients"`
	CC      []string `json:"cc,omitempty" jsonschema:"Email addresses to copy"`
	Subject string   `json:"subject" jsonschema:"Message subject"`
	Body    string   `json:"body" jsonschema:"Plain-text message body"`
}

type MessageIDInput struct {
	Account string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	ID      string `json:"id" jsonschema:"Opaque EWS item ID returned by search_mail"`
}

type SetReadInput struct {
	Account string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	ID      string `json:"id" jsonschema:"Opaque EWS item ID returned by search_mail"`
	IsRead  bool   `json:"is_read" jsonschema:"True to mark read; false to mark unread"`
}

type MoveMessageInput struct {
	Account     string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	ID          string `json:"id" jsonschema:"Opaque EWS item ID returned by search_mail"`
	Destination string `json:"destination" jsonschema:"Destination distinguished folder name or folder ID"`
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
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, SearchMailOutput{}, err
			}
			messages, more, err := client.Search(ctx, ews.SearchOptions{Query: in.Query, Sender: in.Sender, After: in.After, Before: in.Before, Folder: in.Folder, Limit: in.Limit})
			return nil, SearchMailOutput{Account: account, Messages: messages, MoreItems: more}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "get_message", Description: "Read one Exchange message by its opaque item ID", Annotations: readOnly},
		func(ctx context.Context, _ *mcp.CallToolRequest, in GetMessageInput) (*mcp.CallToolResult, GetMessageOutput, error) {
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, GetMessageOutput{}, err
			}
			message, err := client.GetMessage(ctx, in.ID)
			return nil, GetMessageOutput{Account: account, Message: message}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "list_mail_folders", Description: "List Exchange mail folders without modifying them", Annotations: readOnly},
		func(ctx context.Context, _ *mcp.CallToolRequest, in ListFoldersInput) (*mcp.CallToolResult, ListFoldersOutput, error) {
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, ListFoldersOutput{}, err
			}
			folders, err := client.ListFolders(ctx, in.Parent)
			return nil, ListFoldersOutput{Account: account, Folders: folders}, err
		})
	if mutable.Mailbox {
		nondestructive := false
		destructive := true
		mcp.AddTool(server, &mcp.Tool{Name: "send_mail", Description: "Send a new plain-text email and save a copy in Sent Items",
			Annotations: &mcp.ToolAnnotations{DestructiveHint: &nondestructive}},
			func(ctx context.Context, _ *mcp.CallToolRequest, in SendMailInput) (*mcp.CallToolResult, MutationOutput, error) {
				client, account, err := clientFor(clients, defaultAccount, in.Account)
				if err != nil {
					return nil, MutationOutput{}, err
				}
				id, err := client.SendMail(ctx, in.To, in.CC, in.Subject, in.Body)
				return nil, MutationOutput{Account: account, Success: err == nil, ID: id}, err
			})
		mcp.AddTool(server, &mcp.Tool{Name: "set_message_read", Description: "Mark an Exchange message as read or unread",
			Annotations: &mcp.ToolAnnotations{DestructiveHint: &nondestructive, IdempotentHint: true}},
			func(ctx context.Context, _ *mcp.CallToolRequest, in SetReadInput) (*mcp.CallToolResult, MutationOutput, error) {
				client, account, err := clientFor(clients, defaultAccount, in.Account)
				if err != nil {
					return nil, MutationOutput{}, err
				}
				err = client.SetMessageRead(ctx, in.ID, in.IsRead)
				return nil, MutationOutput{Account: account, Success: err == nil, ID: in.ID}, err
			})
		mcp.AddTool(server, &mcp.Tool{Name: "move_message", Description: "Move an Exchange message to another mailbox folder",
			Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive}},
			func(ctx context.Context, _ *mcp.CallToolRequest, in MoveMessageInput) (*mcp.CallToolResult, MutationOutput, error) {
				client, account, err := clientFor(clients, defaultAccount, in.Account)
				if err != nil {
					return nil, MutationOutput{}, err
				}
				id, err := client.MoveMessage(ctx, in.ID, in.Destination)
				return nil, MutationOutput{Account: account, Success: err == nil, ID: id}, err
			})
		mcp.AddTool(server, &mcp.Tool{Name: "delete_message", Description: "Move an Exchange message to Deleted Items",
			Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive}},
			func(ctx context.Context, _ *mcp.CallToolRequest, in MessageIDInput) (*mcp.CallToolResult, MutationOutput, error) {
				client, account, err := clientFor(clients, defaultAccount, in.Account)
				if err != nil {
					return nil, MutationOutput{}, err
				}
				err = client.DeleteMessage(ctx, in.ID)
				return nil, MutationOutput{Account: account, Success: err == nil}, err
			})
	}
	registerCalendarTools(server, clients, defaultAccount, mutable.Calendar)
	registerContactTools(server, clients, defaultAccount, mutable.Contacts)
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
