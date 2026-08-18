package ews

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

type Contact struct {
	ID            string `json:"id"`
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

func (c *Client) SearchContacts(ctx context.Context, query string, limit int) ([]Contact, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	queryXML := ""
	if query != "" {
		queryXML = "<m:QueryString>" + escape(query) + "</m:QueryString>"
	}
	body := `<m:FindItem Traversal="Shallow"><m:ItemShape><t:BaseShape>AllProperties</t:BaseShape></m:ItemShape><m:IndexedPageItemView MaxEntriesReturned="` + strconv.Itoa(limit) + `" Offset="0" BasePoint="Beginning"/>` + queryXML + `<m:ParentFolderIds><t:DistinguishedFolderId Id="contacts"/></m:ParentFolderIds></m:FindItem>`
	var result contactItemsEnvelope
	if err := c.do(ctx, "FindItem", body, &result); err != nil {
		return nil, err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return nil, err
	}
	return convertContacts(rm.RootFolder.Items.Contacts), nil
}

func (c *Client) GetContact(ctx context.Context, id string) (Contact, error) {
	if id == "" {
		return Contact{}, errors.New("contact ID is required")
	}
	body := `<m:GetItem><m:ItemShape><t:BaseShape>AllProperties</t:BaseShape></m:ItemShape><m:ItemIds><t:ItemId Id="` + escape(id) + `"/></m:ItemIds></m:GetItem>`
	var result getContactEnvelope
	if err := c.do(ctx, "GetItem", body, &result); err != nil {
		return Contact{}, err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return Contact{}, err
	}
	items := convertContacts(rm.Items.Contacts)
	if len(items) == 0 {
		return Contact{}, errors.New("contact not found")
	}
	return items[0], nil
}

func (c *Client) CreateContact(ctx context.Context, x Contact) (string, error) {
	if x.DisplayName == "" {
		return "", errors.New("display_name is required")
	}
	body := `<m:CreateItem MessageDisposition="SaveOnly"><m:SavedItemFolderId><t:DistinguishedFolderId Id="contacts"/></m:SavedItemFolderId><m:Items><t:Contact>` + contactFieldsXML(x) + `</t:Contact></m:Items></m:CreateItem>`
	var result createContactEnvelope
	if err := c.do(ctx, "CreateItem", body, &result); err != nil {
		return "", err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return "", err
	}
	if len(rm.Items.Contacts) > 0 {
		return rm.Items.Contacts[0].ID.ID, nil
	}
	return "", nil
}

func (c *Client) UpdateContact(ctx context.Context, x Contact) (string, error) {
	if x.ID == "" {
		return "", errors.New("contact ID is required")
	}
	changeKey := ""
	if x.ChangeKey != "" {
		changeKey = ` ChangeKey="` + escape(x.ChangeKey) + `"`
	}
	fields := []struct{ uri, name, value string }{{"contacts:DisplayName", "DisplayName", x.DisplayName}, {"contacts:GivenName", "GivenName", x.GivenName}, {"contacts:Surname", "Surname", x.Surname}, {"contacts:CompanyName", "CompanyName", x.Company}, {"contacts:JobTitle", "JobTitle", x.JobTitle}}
	var updates strings.Builder
	for _, f := range fields {
		updates.WriteString(`<t:SetItemField><t:FieldURI FieldURI="` + f.uri + `"/><t:Contact><t:` + f.name + `>` + escape(f.value) + `</t:` + f.name + `></t:Contact></t:SetItemField>`)
	}
	updates.WriteString(indexedContactUpdate("contacts:EmailAddress", "EmailAddress1", "EmailAddresses", "Entry", x.Email))
	updates.WriteString(indexedContactUpdate("contacts:PhoneNumber", "BusinessPhone", "PhoneNumbers", "Entry", x.BusinessPhone))
	updates.WriteString(indexedContactUpdate("contacts:PhoneNumber", "MobilePhone", "PhoneNumbers", "Entry", x.MobilePhone))
	body := `<m:UpdateItem ConflictResolution="AutoResolve" MessageDisposition="SaveOnly"><m:ItemChanges><t:ItemChange><t:ItemId Id="` + escape(x.ID) + `"` + changeKey + `/><t:Updates>` + updates.String() + `</t:Updates></t:ItemChange></m:ItemChanges></m:UpdateItem>`
	var result updateContactEnvelope
	if err := c.do(ctx, "UpdateItem", body, &result); err != nil {
		return "", err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return "", err
	}
	if len(rm.Items.Contacts) > 0 {
		return rm.Items.Contacts[0].ID.ID, nil
	}
	return x.ID, nil
}

func (c *Client) DeleteContact(ctx context.Context, id string) error {
	if id == "" {
		return errors.New("contact ID is required")
	}
	body := `<m:DeleteItem DeleteType="MoveToDeletedItems"><m:ItemIds><t:ItemId Id="` + escape(id) + `"/></m:ItemIds></m:DeleteItem>`
	var result deleteItemEnvelope
	if err := c.do(ctx, "DeleteItem", body, &result); err != nil {
		return err
	}
	rm := result.Body.Response.ResponseMessages.Message
	return responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText)
}

func contactFieldsXML(x Contact) string {
	return `<t:DisplayName>` + escape(x.DisplayName) + `</t:DisplayName><t:GivenName>` + escape(x.GivenName) + `</t:GivenName><t:Surname>` + escape(x.Surname) + `</t:Surname><t:CompanyName>` + escape(x.Company) + `</t:CompanyName><t:JobTitle>` + escape(x.JobTitle) + `</t:JobTitle>` + contactEntriesXML("EmailAddresses", "EmailAddress1", x.Email) + contactEntriesXML("PhoneNumbers", "BusinessPhone", x.BusinessPhone) + contactEntriesXML("PhoneNumbers", "MobilePhone", x.MobilePhone)
}
func contactEntriesXML(container, key, value string) string {
	if value == "" {
		return ""
	}
	return `<t:` + container + `><t:Entry Key="` + key + `">` + escape(value) + `</t:Entry></t:` + container + `>`
}
func indexedContactUpdate(uri, index, container, entry, value string) string {
	if value == "" {
		return ""
	}
	return `<t:SetItemField><t:IndexedFieldURI FieldURI="` + uri + `" FieldIndex="` + index + `"/><t:Contact><t:` + container + `><t:` + entry + ` Key="` + index + `">` + escape(value) + `</t:` + entry + `></t:` + container + `></t:Contact></t:SetItemField>`
}

type contactXML struct {
	ID struct {
		ID        string `xml:"Id,attr"`
		ChangeKey string `xml:"ChangeKey,attr"`
	} `xml:"ItemId"`
	DisplayName string `xml:"DisplayName"`
	GivenName   string `xml:"GivenName"`
	Surname     string `xml:"Surname"`
	Company     string `xml:"CompanyName"`
	JobTitle    string `xml:"JobTitle"`
	Emails      []struct {
		Key   string `xml:"Key,attr"`
		Value string `xml:",chardata"`
	} `xml:"EmailAddresses>Entry"`
	Phones []struct {
		Key   string `xml:"Key,attr"`
		Value string `xml:",chardata"`
	} `xml:"PhoneNumbers>Entry"`
}

func convertContacts(items []contactXML) []Contact {
	out := make([]Contact, 0, len(items))
	for _, x := range items {
		c := Contact{ID: x.ID.ID, ChangeKey: x.ID.ChangeKey, DisplayName: x.DisplayName, GivenName: x.GivenName, Surname: x.Surname, Company: x.Company, JobTitle: x.JobTitle}
		for _, e := range x.Emails {
			if e.Key == "EmailAddress1" {
				c.Email = e.Value
			}
		}
		for _, p := range x.Phones {
			if p.Key == "BusinessPhone" {
				c.BusinessPhone = p.Value
			}
			if p.Key == "MobilePhone" {
				c.MobilePhone = p.Value
			}
		}
		out = append(out, c)
	}
	return out
}

type contactResponse struct {
	ResponseClass string `xml:"ResponseClass,attr"`
	MessageText   string `xml:"MessageText"`
	ResponseCode  string `xml:"ResponseCode"`
	RootFolder    struct {
		Items struct {
			Contacts []contactXML `xml:"Contact"`
		} `xml:"Items"`
	} `xml:"RootFolder"`
	Items struct {
		Contacts []contactXML `xml:"Contact"`
	} `xml:"Items"`
}
type contactItemsEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message contactResponse `xml:"FindItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"FindItemResponse"`
	} `xml:"Body"`
}
type getContactEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message contactResponse `xml:"GetItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"GetItemResponse"`
	} `xml:"Body"`
}
type createContactEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message contactResponse `xml:"CreateItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"CreateItemResponse"`
	} `xml:"Body"`
}
type updateContactEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message contactResponse `xml:"UpdateItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"UpdateItemResponse"`
	} `xml:"Body"`
}
