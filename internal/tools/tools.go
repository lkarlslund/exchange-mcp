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

func Register(server *mcp.Server, client *ews.Client) {
	mcp.AddTool(server, &mcp.Tool{Name: "search_mail", Description: "Search an Exchange mailbox without modifying it"},
		func(ctx context.Context, _ *mcp.CallToolRequest, in SearchMailInput) (*mcp.CallToolResult, SearchMailOutput, error) {
			messages, more, err := client.Search(ctx, ews.SearchOptions{Query: in.Query, Sender: in.Sender, After: in.After, Before: in.Before, Folder: in.Folder, Limit: in.Limit})
			return nil, SearchMailOutput{Messages: messages, MoreItems: more}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "get_message", Description: "Read one Exchange message by its opaque item ID"},
		func(ctx context.Context, _ *mcp.CallToolRequest, in GetMessageInput) (*mcp.CallToolResult, GetMessageOutput, error) {
			message, err := client.GetMessage(ctx, in.ID)
			return nil, GetMessageOutput{Message: message}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "list_mail_folders", Description: "List Exchange mail folders without modifying them"},
		func(ctx context.Context, _ *mcp.CallToolRequest, in ListFoldersInput) (*mcp.CallToolResult, ListFoldersOutput, error) {
			folders, err := client.ListFolders(ctx, in.Parent)
			return nil, ListFoldersOutput{Folders: folders}, err
		})
}
