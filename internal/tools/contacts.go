package tools

import (
	"context"

	"example.com/exchange-mcp/internal/ews"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type SearchContactsInput struct {
	Account string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	Query   string `json:"query,omitempty"`
	Limit   int    `json:"limit,omitempty" jsonschema:"Maximum contacts from 1 to 200; defaults to 50"`
}
type ContactIDInput struct {
	Account string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	ID      string `json:"id" jsonschema:"Opaque EWS contact item ID"`
}
type ContactInput struct {
	Account       string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	ID            string `json:"id,omitempty"`
	ChangeKey     string `json:"change_key,omitempty"`
	DisplayName   string `json:"display_name"`
	GivenName     string `json:"given_name,omitempty"`
	Surname       string `json:"surname,omitempty"`
	Company       string `json:"company,omitempty"`
	JobTitle      string `json:"job_title,omitempty"`
	Email         string `json:"email,omitempty"`
	BusinessPhone string `json:"business_phone,omitempty"`
	MobilePhone   string `json:"mobile_phone,omitempty"`
}
type ContactsOutput struct {
	Account  string        `json:"account"`
	Contacts []ews.Contact `json:"contacts"`
}
type ContactOutput struct {
	Account string      `json:"account"`
	Contact ews.Contact `json:"contact"`
}

func registerContactTools(server *mcp.Server, clients map[string]*ews.Client, defaultAccount string, mutable bool) {
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true}
	mcp.AddTool(server, &mcp.Tool{Name: "search_contacts", Description: "Search contacts in the default Exchange Contacts folder", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, in SearchContactsInput) (*mcp.CallToolResult, ContactsOutput, error) {
		client, account, err := clientFor(clients, defaultAccount, in.Account)
		if err != nil {
			return nil, ContactsOutput{}, err
		}
		items, err := client.SearchContacts(ctx, in.Query, in.Limit)
		return nil, ContactsOutput{Account: account, Contacts: items}, err
	})
	mcp.AddTool(server, &mcp.Tool{Name: "get_contact", Description: "Read one Exchange contact", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, in ContactIDInput) (*mcp.CallToolResult, ContactOutput, error) {
		client, account, err := clientFor(clients, defaultAccount, in.Account)
		if err != nil {
			return nil, ContactOutput{}, err
		}
		item, err := client.GetContact(ctx, in.ID)
		return nil, ContactOutput{Account: account, Contact: item}, err
	})
	if !mutable {
		return
	}
	nondestructive, destructive := false, true
	mcp.AddTool(server, &mcp.Tool{Name: "create_contact", Description: "Create an Exchange contact", Annotations: &mcp.ToolAnnotations{DestructiveHint: &nondestructive}}, func(ctx context.Context, _ *mcp.CallToolRequest, in ContactInput) (*mcp.CallToolResult, MutationOutput, error) {
		client, account, err := clientFor(clients, defaultAccount, in.Account)
		if err != nil {
			return nil, MutationOutput{}, err
		}
		id, err := client.CreateContact(ctx, contactFromInput(in))
		return nil, MutationOutput{Account: account, Success: err == nil, ID: id}, err
	})
	mcp.AddTool(server, &mcp.Tool{Name: "update_contact", Description: "Update an Exchange contact", Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive}}, func(ctx context.Context, _ *mcp.CallToolRequest, in ContactInput) (*mcp.CallToolResult, MutationOutput, error) {
		client, account, err := clientFor(clients, defaultAccount, in.Account)
		if err != nil {
			return nil, MutationOutput{}, err
		}
		id, err := client.UpdateContact(ctx, contactFromInput(in))
		return nil, MutationOutput{Account: account, Success: err == nil, ID: id}, err
	})
	mcp.AddTool(server, &mcp.Tool{Name: "delete_contact", Description: "Move an Exchange contact to Deleted Items", Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive}}, func(ctx context.Context, _ *mcp.CallToolRequest, in ContactIDInput) (*mcp.CallToolResult, MutationOutput, error) {
		client, account, err := clientFor(clients, defaultAccount, in.Account)
		if err != nil {
			return nil, MutationOutput{}, err
		}
		err = client.DeleteContact(ctx, in.ID)
		return nil, MutationOutput{Account: account, Success: err == nil}, err
	})
}

func contactFromInput(in ContactInput) ews.Contact {
	return ews.Contact{ID: in.ID, ChangeKey: in.ChangeKey, DisplayName: in.DisplayName, GivenName: in.GivenName, Surname: in.Surname, Company: in.Company, JobTitle: in.JobTitle, Email: in.Email, BusinessPhone: in.BusinessPhone, MobilePhone: in.MobilePhone}
}
