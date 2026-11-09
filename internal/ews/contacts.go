package ews

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strconv"
	"strings"
)

var errContactPhotoNotFound = errors.New("contact has no picture")

const (
	// MaxContactPhotoBytes is the largest photo accepted from disk or Exchange.
	MaxContactPhotoBytes      = 5 << 20
	maximumContactPhotoPixels = 25_000_000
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
	HomePhone     string `json:"home_phone,omitempty"`
	Email2        string `json:"email_2,omitempty"`
	Email3        string `json:"email_3,omitempty"`
	Notes         string `json:"notes,omitempty"`
	Birthday      string `json:"birthday,omitempty"`
	HasPicture    bool   `json:"has_picture"`
}

// SearchContacts reads one page of the default contacts folder, filtered by
// an AQS query when one is given. more reports whether contacts follow.
func (c *Client) SearchContacts(ctx context.Context, query string, offset, limit int) ([]Contact, bool, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		return nil, false, errors.New("offset must not be negative")
	}
	queryXML := ""
	if query != "" {
		queryXML = "<m:QueryString>" + escape(query) + "</m:QueryString>"
	}
	body := `<m:FindItem Traversal="Shallow"><m:ItemShape><t:BaseShape>AllProperties</t:BaseShape></m:ItemShape><m:IndexedPageItemView MaxEntriesReturned="` + strconv.Itoa(limit) + `" Offset="` + strconv.Itoa(offset) + `" BasePoint="Beginning"/>` +
		`<m:ParentFolderIds><t:DistinguishedFolderId Id="contacts"/></m:ParentFolderIds>` + queryXML + `</m:FindItem>`
	var result contactItemsEnvelope
	if err := c.do(ctx, "FindItem", body, &result); err != nil {
		return nil, false, err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return nil, false, err
	}
	return convertContacts(rm.RootFolder.Items.Contacts), !rm.RootFolder.IncludesLastItemInRange, nil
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
	if x.ChangeKey == "" {
		key, err := c.currentChangeKey(ctx, x.ID)
		if err != nil {
			return "", err
		}
		x.ChangeKey = key
	}
	changeKey := ` ChangeKey="` + escape(x.ChangeKey) + `"`
	fields := []struct{ uri, name, value string }{{"contacts:DisplayName", "DisplayName", x.DisplayName}, {"contacts:GivenName", "GivenName", x.GivenName}, {"contacts:Surname", "Surname", x.Surname}, {"contacts:CompanyName", "CompanyName", x.Company}, {"contacts:JobTitle", "JobTitle", x.JobTitle}, {"contacts:Notes", "Notes", x.Notes}, {"contacts:Birthday", "Birthday", x.Birthday}}
	var updates strings.Builder
	for _, f := range fields {
		updates.WriteString(`<t:SetItemField><t:FieldURI FieldURI="` + f.uri + `"/><t:Contact><t:` + f.name + `>` + escape(f.value) + `</t:` + f.name + `></t:Contact></t:SetItemField>`)
	}
	updates.WriteString(indexedContactUpdate("contacts:EmailAddress", "EmailAddress1", "EmailAddresses", "Entry", x.Email))
	updates.WriteString(indexedContactUpdate("contacts:EmailAddress", "EmailAddress2", "EmailAddresses", "Entry", x.Email2))
	updates.WriteString(indexedContactUpdate("contacts:EmailAddress", "EmailAddress3", "EmailAddresses", "Entry", x.Email3))
	updates.WriteString(indexedContactUpdate("contacts:PhoneNumber", "BusinessPhone", "PhoneNumbers", "Entry", x.BusinessPhone))
	updates.WriteString(indexedContactUpdate("contacts:PhoneNumber", "MobilePhone", "PhoneNumbers", "Entry", x.MobilePhone))
	updates.WriteString(indexedContactUpdate("contacts:PhoneNumber", "HomePhone", "PhoneNumbers", "Entry", x.HomePhone))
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

func (c *Client) GetContactPhoto(ctx context.Context, id string) (Attachment, error) {
	attachmentID, err := c.contactPhotoID(ctx, id)
	if err != nil {
		return Attachment{}, err
	}
	attachment, err := c.GetAttachment(ctx, attachmentID)
	if err != nil {
		return Attachment{}, err
	}
	contentType, name, err := validateContactPhoto(attachment.Content)
	if err != nil {
		return Attachment{}, fmt.Errorf("invalid Exchange contact photo: %w", err)
	}
	attachment.ContentType = contentType
	if strings.TrimSpace(attachment.Name) == "" {
		attachment.Name = name
	}
	return attachment, nil
}

func (c *Client) contactPhotoID(ctx context.Context, id string) (string, error) {
	if id == "" {
		return "", errors.New("contact ID is required")
	}
	body := `<m:GetItem><m:ItemShape><t:BaseShape>IdOnly</t:BaseShape><t:AdditionalProperties><t:FieldURI FieldURI="item:Attachments"/></t:AdditionalProperties></m:ItemShape><m:ItemIds><t:ItemId Id="` + escape(id) + `"/></m:ItemIds></m:GetItem>`
	var result contactPhotoItemEnvelope
	if err := c.do(ctx, "GetItem", body, &result); err != nil {
		return "", err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return "", err
	}
	if len(rm.Items.Contacts) == 0 {
		return "", errors.New("contact not found")
	}
	for _, file := range rm.Items.Contacts[0].Attachments.Files {
		if file.IsContactPhoto {
			return file.AttachmentID.ID, nil
		}
	}
	return "", errContactPhotoNotFound
}

func (c *Client) SetContactPhoto(ctx context.Context, id string, content []byte) error {
	if id == "" {
		return errors.New("contact ID is required")
	}
	contentType, name, err := validateContactPhoto(content)
	if err != nil {
		return err
	}
	if existing, lookupErr := c.contactPhotoID(ctx, id); lookupErr == nil {
		if err := c.deleteAttachment(ctx, existing); err != nil {
			return fmt.Errorf("replace contact photo: %w", err)
		}
	} else if !errors.Is(lookupErr, errContactPhotoNotFound) {
		return lookupErr
	}
	body := `<m:CreateAttachment><m:ParentItemId Id="` + escape(id) + `"/><m:Attachments><t:FileAttachment><t:Name>` + name + `</t:Name><t:ContentType>` + contentType + `</t:ContentType><t:IsContactPhoto>true</t:IsContactPhoto><t:Content>` + base64.StdEncoding.EncodeToString(content) + `</t:Content></t:FileAttachment></m:Attachments></m:CreateAttachment>`
	var result createContactPhotoEnvelope
	if err := c.do(ctx, "CreateAttachment", body, &result); err != nil {
		return err
	}
	rm := result.Body.Response.ResponseMessages.Message
	return responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText)
}

func validateContactPhoto(content []byte) (contentType, name string, err error) {
	if len(content) == 0 || len(content) > MaxContactPhotoBytes {
		return "", "", errors.New("contact photo must be between 1 byte and 5 MiB")
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(content))
	if err != nil {
		return "", "", fmt.Errorf("contact photo is not a valid JPEG, PNG, or GIF: %w", err)
	}
	if config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > maximumContactPhotoPixels {
		return "", "", fmt.Errorf("contact photo dimensions %dx%d are invalid or exceed 25 megapixels", config.Width, config.Height)
	}
	decoded, decodedFormat, err := image.Decode(bytes.NewReader(content))
	if err != nil {
		return "", "", fmt.Errorf("contact photo image data is corrupt: %w", err)
	}
	if decodedFormat != format || decoded.Bounds().Dx() != config.Width || decoded.Bounds().Dy() != config.Height {
		return "", "", errors.New("contact photo image data does not match its header")
	}
	switch format {
	case "jpeg":
		return "image/jpeg", "ContactPicture.jpg", nil
	case "png":
		return "image/png", "ContactPicture.png", nil
	case "gif":
		return "image/gif", "ContactPicture.gif", nil
	default:
		return "", "", fmt.Errorf("unsupported contact photo format %q", format)
	}
}

func (c *Client) DeleteContactPhoto(ctx context.Context, id string) error {
	attachmentID, err := c.contactPhotoID(ctx, id)
	if err != nil {
		return err
	}
	return c.deleteAttachment(ctx, attachmentID)
}

func (c *Client) deleteAttachment(ctx context.Context, id string) error {
	body := `<m:DeleteAttachment><m:AttachmentIds><t:AttachmentId Id="` + escape(id) + `"/></m:AttachmentIds></m:DeleteAttachment>`
	var result deleteContactPhotoEnvelope
	if err := c.do(ctx, "DeleteAttachment", body, &result); err != nil {
		return err
	}
	rm := result.Body.Response.ResponseMessages.Message
	return responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText)
}

func contactFieldsXML(x Contact) string {
	return `<t:DisplayName>` + escape(x.DisplayName) + `</t:DisplayName><t:GivenName>` + escape(x.GivenName) + `</t:GivenName><t:Surname>` + escape(x.Surname) + `</t:Surname><t:CompanyName>` + escape(x.Company) + `</t:CompanyName><t:JobTitle>` + escape(x.JobTitle) + `</t:JobTitle><t:Notes>` + escape(x.Notes) + `</t:Notes>` + optionalContactElement("Birthday", x.Birthday) + contactEntriesXML("EmailAddresses", "EmailAddress1", x.Email) + contactEntriesXML("EmailAddresses", "EmailAddress2", x.Email2) + contactEntriesXML("EmailAddresses", "EmailAddress3", x.Email3) + contactEntriesXML("PhoneNumbers", "BusinessPhone", x.BusinessPhone) + contactEntriesXML("PhoneNumbers", "MobilePhone", x.MobilePhone) + contactEntriesXML("PhoneNumbers", "HomePhone", x.HomePhone)
}
func optionalContactElement(name, value string) string {
	if value == "" {
		return ""
	}
	return `<t:` + name + `>` + escape(value) + `</t:` + name + `>`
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
	Notes       string `xml:"Notes"`
	Birthday    string `xml:"Birthday"`
	HasPicture  bool   `xml:"HasPicture"`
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
		c := Contact{ID: x.ID.ID, ChangeKey: x.ID.ChangeKey, DisplayName: x.DisplayName, GivenName: x.GivenName, Surname: x.Surname, Company: x.Company, JobTitle: x.JobTitle, Notes: x.Notes, Birthday: x.Birthday, HasPicture: x.HasPicture}
		for _, e := range x.Emails {
			if e.Key == "EmailAddress1" {
				c.Email = e.Value
			}
			if e.Key == "EmailAddress2" {
				c.Email2 = e.Value
			}
			if e.Key == "EmailAddress3" {
				c.Email3 = e.Value
			}
		}
		for _, p := range x.Phones {
			if p.Key == "BusinessPhone" {
				c.BusinessPhone = p.Value
			}
			if p.Key == "MobilePhone" {
				c.MobilePhone = p.Value
			}
			if p.Key == "HomePhone" {
				c.HomePhone = p.Value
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
		IncludesLastItemInRange bool `xml:"IncludesLastItemInRange,attr"`
		Items                   struct {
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

type contactPhotoItemEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message struct {
					ResponseClass string `xml:"ResponseClass,attr"`
					MessageText   string `xml:"MessageText"`
					ResponseCode  string `xml:"ResponseCode"`
					Items         struct {
						Contacts []struct {
							Attachments struct {
								Files []attachmentFileXML `xml:"FileAttachment"`
							} `xml:"Attachments"`
						} `xml:"Contact"`
					} `xml:"Items"`
				} `xml:"GetItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"GetItemResponse"`
	} `xml:"Body"`
}
type createContactPhotoEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message struct {
					ResponseClass string `xml:"ResponseClass,attr"`
					MessageText   string `xml:"MessageText"`
					ResponseCode  string `xml:"ResponseCode"`
				} `xml:"CreateAttachmentResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"CreateAttachmentResponse"`
	} `xml:"Body"`
}
type deleteContactPhotoEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message struct {
					ResponseClass string `xml:"ResponseClass,attr"`
					MessageText   string `xml:"MessageText"`
					ResponseCode  string `xml:"ResponseCode"`
				} `xml:"DeleteAttachmentResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"DeleteAttachmentResponse"`
	} `xml:"Body"`
}
