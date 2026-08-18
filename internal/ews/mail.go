package ews

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type SearchOptions struct {
	Query  string
	Sender string
	After  string
	Before string
	Folder string
	Limit  int
}

type Message struct {
	ID        string `json:"id"`
	ChangeKey string `json:"change_key,omitempty"`
	Subject   string `json:"subject"`
	Sender    string `json:"sender,omitempty"`
	Received  string `json:"received,omitempty"`
	Preview   string `json:"preview,omitempty"`
	Body      string `json:"body,omitempty"`
	BodyType  string `json:"body_type,omitempty"`
	IsRead    bool   `json:"is_read"`
	HasAttach bool   `json:"has_attachments"`
}

type Folder struct {
	ID          string `json:"id"`
	ChangeKey   string `json:"change_key,omitempty"`
	DisplayName string `json:"display_name"`
	ChildCount  int    `json:"child_count"`
	TotalCount  int    `json:"total_count"`
	UnreadCount int    `json:"unread_count"`
}

func (c *Client) Search(ctx context.Context, opts SearchOptions) ([]Message, bool, error) {
	if opts.Limit <= 0 {
		opts.Limit = 25
	}
	if opts.Limit > 100 {
		opts.Limit = 100
	}
	folder := folderXML(opts.Folder, "inbox")
	query := buildAQS(opts)
	queryXML := ""
	if query != "" {
		queryXML = "<m:QueryString>" + escape(query) + "</m:QueryString>"
	}
	body := `<m:FindItem Traversal="Shallow"><m:ItemShape><t:BaseShape>IdOnly</t:BaseShape>` +
		`<t:AdditionalProperties><t:FieldURI FieldURI="item:Subject"/><t:FieldURI FieldURI="item:DateTimeReceived"/>` +
		`<t:FieldURI FieldURI="item:Preview"/><t:FieldURI FieldURI="item:HasAttachments"/>` +
		`<t:FieldURI FieldURI="message:From"/><t:FieldURI FieldURI="message:IsRead"/></t:AdditionalProperties></m:ItemShape>` +
		`<m:IndexedPageItemView MaxEntriesReturned="` + strconv.Itoa(opts.Limit) + `" Offset="0" BasePoint="Beginning"/>` +
		queryXML + `<m:ParentFolderIds>` + folder + `</m:ParentFolderIds></m:FindItem>`
	var result findItemEnvelope
	if err := c.do(ctx, "FindItem", body, &result); err != nil {
		return nil, false, err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return nil, false, err
	}
	return convertMessages(rm.RootFolder.Items.Messages), !rm.RootFolder.IncludesLastItemInRange, nil
}

func (c *Client) GetMessage(ctx context.Context, id string) (Message, error) {
	body := `<m:GetItem><m:ItemShape><t:BaseShape>IdOnly</t:BaseShape><t:BodyType>Text</t:BodyType>` +
		`<t:AdditionalProperties><t:FieldURI FieldURI="item:Subject"/><t:FieldURI FieldURI="item:DateTimeReceived"/>` +
		`<t:FieldURI FieldURI="item:Body"/><t:FieldURI FieldURI="item:HasAttachments"/>` +
		`<t:FieldURI FieldURI="message:From"/><t:FieldURI FieldURI="message:IsRead"/></t:AdditionalProperties>` +
		`</m:ItemShape><m:ItemIds><t:ItemId Id="` + escape(id) + `"/></m:ItemIds></m:GetItem>`
	var result getItemEnvelope
	if err := c.do(ctx, "GetItem", body, &result); err != nil {
		return Message{}, err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return Message{}, err
	}
	items := convertMessages(rm.Items.Messages)
	if len(items) == 0 {
		return Message{}, fmt.Errorf("message not found")
	}
	return items[0], nil
}

func (c *Client) ListFolders(ctx context.Context, parent string) ([]Folder, error) {
	body := `<m:FindFolder Traversal="Deep"><m:FolderShape><t:BaseShape>Default</t:BaseShape></m:FolderShape>` +
		`<m:IndexedPageFolderView MaxEntriesReturned="500" Offset="0" BasePoint="Beginning"/>` +
		`<m:ParentFolderIds>` + folderXML(parent, "msgfolderroot") + `</m:ParentFolderIds></m:FindFolder>`
	var result findFolderEnvelope
	if err := c.do(ctx, "FindFolder", body, &result); err != nil {
		return nil, err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return nil, err
	}
	folders := make([]Folder, 0, len(rm.RootFolder.Folders.Folders))
	for _, f := range rm.RootFolder.Folders.Folders {
		folders = append(folders, Folder{ID: f.FolderID.ID, ChangeKey: f.FolderID.ChangeKey,
			DisplayName: f.DisplayName, ChildCount: f.ChildCount, TotalCount: f.TotalCount, UnreadCount: f.UnreadCount})
	}
	return folders, nil
}

func buildAQS(opts SearchOptions) string {
	parts := make([]string, 0, 4)
	if opts.Query != "" {
		parts = append(parts, opts.Query)
	}
	if opts.Sender != "" {
		parts = append(parts, `from:"`+strings.ReplaceAll(opts.Sender, `"`, ``)+`"`)
	}
	if opts.After != "" {
		parts = append(parts, "received>=\""+opts.After+"\"")
	}
	if opts.Before != "" {
		parts = append(parts, "received<=\""+opts.Before+"\"")
	}
	return strings.Join(parts, " AND ")
}

func folderXML(value, fallback string) string {
	if value == "" {
		value = fallback
	}
	known := map[string]bool{"inbox": true, "sentitems": true, "drafts": true, "deleteditems": true, "junkemail": true, "msgfolderroot": true, "root": true, "searchfolders": true, "calendar": true, "contacts": true}
	if known[strings.ToLower(value)] {
		return `<t:DistinguishedFolderId Id="` + strings.ToLower(value) + `"/>`
	}
	return `<t:FolderId Id="` + escape(value) + `"/>`
}

func responseError(class, code, text string) error {
	if class == "Success" && (code == "" || code == "NoError") {
		return nil
	}
	return fmt.Errorf("EWS %s: %s", code, text)
}

type ewsMessage struct {
	ItemID struct {
		ID        string `xml:"Id,attr"`
		ChangeKey string `xml:"ChangeKey,attr"`
	} `xml:"ItemId"`
	Subject  string    `xml:"Subject"`
	Received time.Time `xml:"DateTimeReceived"`
	Preview  string    `xml:"Preview"`
	Body     struct {
		BodyType string `xml:"BodyType,attr"`
		Value    string `xml:",chardata"`
	} `xml:"Body"`
	From struct {
		Mailbox struct {
			Name    string `xml:"Name"`
			Address string `xml:"EmailAddress"`
		} `xml:"Mailbox"`
	} `xml:"From"`
	IsRead         bool `xml:"IsRead"`
	HasAttachments bool `xml:"HasAttachments"`
}

func convertMessages(items []ewsMessage) []Message {
	out := make([]Message, 0, len(items))
	for _, item := range items {
		sender := item.From.Mailbox.Address
		if item.From.Mailbox.Name != "" {
			sender = item.From.Mailbox.Name + " <" + sender + ">"
		}
		received := ""
		if !item.Received.IsZero() {
			received = item.Received.Format(time.RFC3339)
		}
		out = append(out, Message{ID: item.ItemID.ID, ChangeKey: item.ItemID.ChangeKey, Subject: item.Subject, Sender: sender,
			Received: received, Preview: item.Preview, Body: item.Body.Value, BodyType: item.Body.BodyType,
			IsRead: item.IsRead, HasAttach: item.HasAttachments})
	}
	return out
}

type findItemEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message struct {
					ResponseClass string `xml:"ResponseClass,attr"`
					MessageText   string `xml:"MessageText"`
					ResponseCode  string `xml:"ResponseCode"`
					RootFolder    struct {
						IncludesLastItemInRange bool `xml:"IncludesLastItemInRange,attr"`
						Items                   struct {
							Messages []ewsMessage `xml:"Message"`
						} `xml:"Items"`
					} `xml:"RootFolder"`
				} `xml:"FindItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"FindItemResponse"`
	} `xml:"Body"`
}

type getItemEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message struct {
					ResponseClass string `xml:"ResponseClass,attr"`
					MessageText   string `xml:"MessageText"`
					ResponseCode  string `xml:"ResponseCode"`
					Items         struct {
						Messages []ewsMessage `xml:"Message"`
					} `xml:"Items"`
				} `xml:"GetItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"GetItemResponse"`
	} `xml:"Body"`
}

type findFolderEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message struct {
					ResponseClass string `xml:"ResponseClass,attr"`
					MessageText   string `xml:"MessageText"`
					ResponseCode  string `xml:"ResponseCode"`
					RootFolder    struct {
						Folders struct {
							Folders []FolderXML `xml:"Folder"`
						} `xml:"Folders"`
					} `xml:"RootFolder"`
				} `xml:"FindFolderResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"FindFolderResponse"`
	} `xml:"Body"`
}

type FolderXML struct {
	FolderID struct {
		ID        string `xml:"Id,attr"`
		ChangeKey string `xml:"ChangeKey,attr"`
	} `xml:"FolderId"`
	DisplayName string `xml:"DisplayName"`
	ChildCount  int    `xml:"ChildFolderCount"`
	TotalCount  int    `xml:"TotalCount"`
	UnreadCount int    `xml:"UnreadCount"`
}
