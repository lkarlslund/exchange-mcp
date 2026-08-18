package tools

import (
	"context"

	"example.com/exchange-mcp/internal/ews"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type SearchMailInput struct {
	Query  string `json:"query,omitempty" jsonschema:"Exchange AQS search terms, such as an exact phrase or subject:invoice"`
	Sender string `json:"sender,omitempty" jsonschema:"Sender name or email address"`
	After  string `json:"after,omitempty" jsonschema:"Earliest received date in YYYY-MM-DD format"`
	Before string `json:"before,omitempty" jsonschema:"Latest received date in YYYY-MM-DD format"`
	Folder string `json:"folder,omitempty" jsonschema:"Distinguished folder name or folder ID; defaults to inbox"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Maximum results from 1 to 100; defaults to 25"`
}

type SearchMailOutput struct {
	Messages  []ews.Message `json:"messages"`
	MoreItems bool          `json:"more_items"`
}

type GetMessageInput struct {
	ID string `json:"id" jsonschema:"Opaque EWS item ID returned by search_mail"`
}

type GetMessageOutput struct {
	Message ews.Message `json:"message"`
}

type ListFoldersInput struct {
	Parent string `json:"parent,omitempty" jsonschema:"Distinguished folder name or folder ID; defaults to the message folder root"`
}

type ListFoldersOutput struct {
	Folders []ews.Folder `json:"folders"`
}

type SendMailInput struct {
	To      []string `json:"to" jsonschema:"Email addresses of the recipients"`
	CC      []string `json:"cc,omitempty" jsonschema:"Email addresses to copy"`
	Subject string   `json:"subject" jsonschema:"Message subject"`
	Body    string   `json:"body" jsonschema:"Plain-text message body"`
}

type MessageIDInput struct {
	ID string `json:"id" jsonschema:"Opaque EWS item ID returned by search_mail"`
}

type SetReadInput struct {
	ID     string `json:"id" jsonschema:"Opaque EWS item ID returned by search_mail"`
	IsRead bool   `json:"is_read" jsonschema:"True to mark read; false to mark unread"`
}

type MoveMessageInput struct {
	ID          string `json:"id" jsonschema:"Opaque EWS item ID returned by search_mail"`
	Destination string `json:"destination" jsonschema:"Destination distinguished folder name or folder ID"`
}

type MutationOutput struct {
	Success bool   `json:"success"`
	ID      string `json:"id,omitempty"`
}

func Register(server *mcp.Server, client *ews.Client, mutationsEnabled bool) {
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true}
	mcp.AddTool(server, &mcp.Tool{Name: "search_mail", Description: "Search an Exchange mailbox without modifying it", Annotations: readOnly},
		func(ctx context.Context, _ *mcp.CallToolRequest, in SearchMailInput) (*mcp.CallToolResult, SearchMailOutput, error) {
			messages, more, err := client.Search(ctx, ews.SearchOptions{Query: in.Query, Sender: in.Sender, After: in.After, Before: in.Before, Folder: in.Folder, Limit: in.Limit})
			return nil, SearchMailOutput{Messages: messages, MoreItems: more}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "get_message", Description: "Read one Exchange message by its opaque item ID", Annotations: readOnly},
		func(ctx context.Context, _ *mcp.CallToolRequest, in GetMessageInput) (*mcp.CallToolResult, GetMessageOutput, error) {
			message, err := client.GetMessage(ctx, in.ID)
			return nil, GetMessageOutput{Message: message}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "list_mail_folders", Description: "List Exchange mail folders without modifying them", Annotations: readOnly},
		func(ctx context.Context, _ *mcp.CallToolRequest, in ListFoldersInput) (*mcp.CallToolResult, ListFoldersOutput, error) {
			folders, err := client.ListFolders(ctx, in.Parent)
			return nil, ListFoldersOutput{Folders: folders}, err
		})
	if !mutationsEnabled {
		return
	}

	nondestructive := false
	destructive := true
	mcp.AddTool(server, &mcp.Tool{Name: "send_mail", Description: "Send a new plain-text email and save a copy in Sent Items",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &nondestructive}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in SendMailInput) (*mcp.CallToolResult, MutationOutput, error) {
			id, err := client.SendMail(ctx, in.To, in.CC, in.Subject, in.Body)
			return nil, MutationOutput{Success: err == nil, ID: id}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "set_message_read", Description: "Mark an Exchange message as read or unread",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &nondestructive, IdempotentHint: true}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in SetReadInput) (*mcp.CallToolResult, MutationOutput, error) {
			err := client.SetMessageRead(ctx, in.ID, in.IsRead)
			return nil, MutationOutput{Success: err == nil, ID: in.ID}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "move_message", Description: "Move an Exchange message to another mailbox folder",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in MoveMessageInput) (*mcp.CallToolResult, MutationOutput, error) {
			id, err := client.MoveMessage(ctx, in.ID, in.Destination)
			return nil, MutationOutput{Success: err == nil, ID: id}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "delete_message", Description: "Move an Exchange message to Deleted Items",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in MessageIDInput) (*mcp.CallToolResult, MutationOutput, error) {
			err := client.DeleteMessage(ctx, in.ID)
			return nil, MutationOutput{Success: err == nil}, err
		})
}
