package tools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"example.com/exchange-mcp/internal/ews"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type ExchangeContactsInput struct {
	Action        string `json:"action" jsonschema:"Operation to perform"`
	Account       string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	Query         string `json:"query,omitempty" jsonschema:"Contact search text; used by search"`
	Limit         int    `json:"limit,omitempty" jsonschema:"Maximum contacts from 1 to 200; defaults to 50"`
	ID            string `json:"id,omitempty" jsonschema:"Opaque EWS contact item ID; required by get, get_photo, update, delete, set_photo, and delete_photo"`
	ChangeKey     string `json:"change_key,omitempty"`
	DisplayName   string `json:"display_name,omitempty" jsonschema:"Contact display name; required by create and update"`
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
	Path          string `json:"path,omitempty" jsonschema:"Absolute local path to a JPEG, PNG, or GIF photo, maximum 5 MiB; required by set_photo. Pass the path directly and never copy image bytes or base64 through the model."`
}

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

func registerContactTools(server *mcp.Server, clients map[string]*ews.Client, defaultAccount string, mutable bool) {
	actions := []string{"search", "get", "get_photo"}
	if mutable {
		actions = append(actions, "create", "update", "delete", "set_photo", "delete_photo")
	}
	mcp.AddTool(server, actionTool[ExchangeContactsInput](
		"exchange_contacts",
		"Work with Exchange contacts. Read actions: search, get, get_photo. Mutation actions, when available: create, update, delete, set_photo, delete_photo. Mutation actions change external contact data and must only be used when the user explicitly requests that change. set_photo reads a local image directly from an absolute path; never copy image bytes or base64 through the model.",
		actions,
		mutable,
	), func(ctx context.Context, _ *mcp.CallToolRequest, in ExchangeContactsInput) (*mcp.CallToolResult, any, error) {
		switch in.Action {
		case "search":
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			items, err := client.SearchContacts(ctx, in.Query, in.Limit)
			return nil, ContactsOutput{Account: account, Contacts: items}, err
		case "get", "get_photo":
			if err := requireString("id", in.ID); err != nil {
				return nil, nil, err
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			if in.Action == "get" {
				item, err := client.GetContact(ctx, in.ID)
				return nil, ContactOutput{Account: account, Contact: item}, err
			}
			photo, err := client.GetContactPhoto(ctx, in.ID)
			if err != nil {
				return nil, nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.TextContent{Text: fmt.Sprintf("Contact photo %q from account %q (%s, %d bytes).", photo.Name, account, photo.ContentType, len(photo.Content))},
				&mcp.ImageContent{Data: photo.Content, MIMEType: photo.ContentType},
			}}, nil, nil
		case "create", "update":
			if !mutable {
				return nil, nil, fmt.Errorf("exchange_contacts action %s is disabled", in.Action)
			}
			values := map[string]string{"display_name": in.DisplayName}
			if in.Action == "update" {
				values["id"] = in.ID
			}
			if err := requireStrings(values); err != nil {
				return nil, nil, err
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			contact := contactFromResourceInput(in)
			var id string
			if in.Action == "create" {
				id, err = client.CreateContact(ctx, contact)
			} else {
				id, err = client.UpdateContact(ctx, contact)
			}
			return nil, MutationOutput{Account: account, Success: err == nil, ID: id}, err
		case "delete", "delete_photo":
			if !mutable {
				return nil, nil, fmt.Errorf("exchange_contacts action %s is disabled", in.Action)
			}
			if err := requireString("id", in.ID); err != nil {
				return nil, nil, err
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			if in.Action == "delete" {
				err = client.DeleteContact(ctx, in.ID)
			} else {
				err = client.DeleteContactPhoto(ctx, in.ID)
			}
			return nil, MutationOutput{Account: account, Success: err == nil, ID: in.ID}, err
		case "set_photo":
			if !mutable {
				return nil, nil, errors.New("exchange_contacts action set_photo is disabled")
			}
			if strings.TrimSpace(in.ID) == "" || strings.TrimSpace(in.Path) == "" {
				return nil, nil, errors.New("set_photo requires id and path")
			}
			photo, err := readContactPhoto(in.Path)
			if err != nil {
				return nil, nil, err
			}
			client, account, err := clientFor(clients, defaultAccount, in.Account)
			if err != nil {
				return nil, nil, err
			}
			err = client.SetContactPhoto(ctx, in.ID, photo)
			return nil, MutationOutput{Account: account, Success: err == nil, ID: in.ID}, err
		default:
			return nil, nil, fmt.Errorf("unsupported exchange_contacts action %q", in.Action)
		}
	})
}

func readContactPhoto(path string) ([]byte, error) {
	path = strings.TrimSpace(path)
	if !filepath.IsAbs(path) {
		return nil, errors.New("contact photo path must be absolute")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open contact photo: %w", err)
	}
	defer func() { _ = file.Close() }()
	content, err := io.ReadAll(io.LimitReader(file, ews.MaxContactPhotoBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read contact photo: %w", err)
	}
	if len(content) > ews.MaxContactPhotoBytes {
		return nil, fmt.Errorf("contact photo exceeds %d MiB", ews.MaxContactPhotoBytes>>20)
	}
	return content, nil
}

func contactFromResourceInput(in ExchangeContactsInput) ews.Contact {
	return contactFromInput(ContactInput{
		Account: in.Account, ID: in.ID, ChangeKey: in.ChangeKey, DisplayName: in.DisplayName, GivenName: in.GivenName,
		Surname: in.Surname, Company: in.Company, JobTitle: in.JobTitle, Email: in.Email, BusinessPhone: in.BusinessPhone,
		MobilePhone: in.MobilePhone, HomePhone: in.HomePhone, Email2: in.Email2, Email3: in.Email3, Notes: in.Notes, Birthday: in.Birthday,
	})
}

func contactFromInput(in ContactInput) ews.Contact {
	return ews.Contact{ID: in.ID, ChangeKey: in.ChangeKey, DisplayName: in.DisplayName, GivenName: in.GivenName, Surname: in.Surname, Company: in.Company, JobTitle: in.JobTitle, Email: in.Email, Email2: in.Email2, Email3: in.Email3, BusinessPhone: in.BusinessPhone, MobilePhone: in.MobilePhone, HomePhone: in.HomePhone, Notes: in.Notes, Birthday: in.Birthday}
}
