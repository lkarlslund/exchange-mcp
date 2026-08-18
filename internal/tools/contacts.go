package tools

import (
	"context"
	"encoding/base64"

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
	HomePhone     string `json:"home_phone,omitempty"`
	Email2        string `json:"email_2,omitempty"`
	Email3        string `json:"email_3,omitempty"`
	Notes         string `json:"notes,omitempty"`
	Birthday      string `json:"birthday,omitempty" jsonschema:"Birthday as an ISO 8601 date or timestamp"`
}
type ContactsOutput struct {
	Account  string        `json:"account"`
	Contacts []ews.Contact `json:"contacts"`
}
type ContactOutput struct {
	Account string      `json:"account"`
	Contact ews.Contact `json:"contact"`
}
type ContactPhotoInput struct {
	Account string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	ID      string `json:"id" jsonschema:"Opaque EWS contact item ID"`
}
type SetContactPhotoInput struct {
	Account       string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	ID            string `json:"id"`
	ContentType   string `json:"content_type,omitempty" jsonschema:"Image media type; defaults to image/jpeg"`
	ContentBase64 string `json:"content_base64" jsonschema:"Base64-encoded image, maximum 5 MiB decoded"`
}
type ContactPhotoOutput struct {
	Account       string `json:"account"`
	Name          string `json:"name"`
	ContentType   string `json:"content_type"`
	ContentBase64 string `json:"content_base64"`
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
	mcp.AddTool(server, &mcp.Tool{Name: "get_contact_photo", Description: "Read a contact picture as base64", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, in ContactPhotoInput) (*mcp.CallToolResult, ContactPhotoOutput, error) {
		client, account, err := clientFor(clients, defaultAccount, in.Account)
		if err != nil {
			return nil, ContactPhotoOutput{}, err
		}
		photo, err := client.GetContactPhoto(ctx, in.ID)
		return nil, ContactPhotoOutput{Account: account, Name: photo.Name, ContentType: photo.ContentType, ContentBase64: base64.StdEncoding.EncodeToString(photo.Content)}, err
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
	mcp.AddTool(server, &mcp.Tool{Name: "set_contact_photo", Description: "Set or replace an Exchange contact picture", Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive}}, func(ctx context.Context, _ *mcp.CallToolRequest, in SetContactPhotoInput) (*mcp.CallToolResult, MutationOutput, error) {
		client, account, err := clientFor(clients, defaultAccount, in.Account)
		if err != nil {
			return nil, MutationOutput{}, err
		}
		err = client.SetContactPhoto(ctx, in.ID, in.ContentType, in.ContentBase64)
		return nil, MutationOutput{Account: account, Success: err == nil, ID: in.ID}, err
	})
	mcp.AddTool(server, &mcp.Tool{Name: "delete_contact_photo", Description: "Delete an Exchange contact picture", Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive}}, func(ctx context.Context, _ *mcp.CallToolRequest, in ContactPhotoInput) (*mcp.CallToolResult, MutationOutput, error) {
		client, account, err := clientFor(clients, defaultAccount, in.Account)
		if err != nil {
			return nil, MutationOutput{}, err
		}
		err = client.DeleteContactPhoto(ctx, in.ID)
		return nil, MutationOutput{Account: account, Success: err == nil, ID: in.ID}, err
	})
}

func contactFromInput(in ContactInput) ews.Contact {
	return ews.Contact{ID: in.ID, ChangeKey: in.ChangeKey, DisplayName: in.DisplayName, GivenName: in.GivenName, Surname: in.Surname, Company: in.Company, JobTitle: in.JobTitle, Email: in.Email, Email2: in.Email2, Email3: in.Email3, BusinessPhone: in.BusinessPhone, MobilePhone: in.MobilePhone, HomePhone: in.HomePhone, Notes: in.Notes, Birthday: in.Birthday}
}
