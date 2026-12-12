package ews

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"sort"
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
	Department    string `json:"department,omitempty"`
	Email         string `json:"email,omitempty"`
	BusinessPhone string `json:"business_phone,omitempty"`
	MobilePhone   string `json:"mobile_phone,omitempty"`
	HomePhone     string `json:"home_phone,omitempty"`
	Email2        string `json:"email_2,omitempty"`
	Email3        string `json:"email_3,omitempty"`
	Notes         string `json:"notes,omitempty"`
	Birthday      string `json:"birthday,omitempty"`
	HasPicture    bool   `json:"has_picture"`
	// Postal addresses; nil when the contact has none of that kind.
	BusinessAddress *PostalAddress `json:"business_address,omitempty"`
	HomeAddress     *PostalAddress `json:"home_address,omitempty"`
	OtherAddress    *PostalAddress `json:"other_address,omitempty"`
}

// PostalAddress is one of a contact's physical addresses.
type PostalAddress struct {
	Street     string `json:"street,omitempty"`
	City       string `json:"city,omitempty"`
	State      string `json:"state,omitempty"`
	PostalCode string `json:"postal_code,omitempty"`
	Country    string `json:"country,omitempty"`
}

func (a *PostalAddress) empty() bool { return a == nil || *a == PostalAddress{} }

// addressKinds are a contact's address slots: the JSON field name, the EWS
// entry key, and the address in a contact.
var addressKinds = []struct {
	field, key string
	of         func(*Contact) **PostalAddress
}{
	{"business_address", "Business", func(x *Contact) **PostalAddress { return &x.BusinessAddress }},
	{"home_address", "Home", func(x *Contact) **PostalAddress { return &x.HomeAddress }},
	{"other_address", "Other", func(x *Contact) **PostalAddress { return &x.OtherAddress }},
}

// addressParts are the parts of an address in EWS schema order: the JSON
// name, the EWS element, and the part in an address.
var addressParts = []struct {
	field, element string
	of             func(*PostalAddress) *string
}{
	{"street", "Street", func(a *PostalAddress) *string { return &a.Street }},
	{"city", "City", func(a *PostalAddress) *string { return &a.City }},
	{"state", "State", func(a *PostalAddress) *string { return &a.State }},
	{"country", "CountryOrRegion", func(a *PostalAddress) *string { return &a.Country }},
	{"postal_code", "PostalCode", func(a *PostalAddress) *string { return &a.PostalCode }},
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
	// Contact notes are the item body; FindItem cannot return it, so only a
	// read of one contact reports them.
	body := `<m:GetItem><m:ItemShape><t:BaseShape>AllProperties</t:BaseShape><t:BodyType>Text</t:BodyType></m:ItemShape><m:ItemIds><t:ItemId Id="` + escape(id) + `"/></m:ItemIds></m:GetItem>`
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

// contactFields maps the field names UpdateContact takes to how EWS
// addresses them. Notes are the item body: contacts:Notes is read-only.
type contactField struct {
	uri, element, index, container string
	// part is the element inside an indexed entry, for address parts.
	part  string
	value func(Contact) string
}

var contactFields = func() map[string]contactField {
	fields := map[string]contactField{
		"display_name":   {uri: "contacts:DisplayName", element: "DisplayName", value: func(x Contact) string { return x.DisplayName }},
		"given_name":     {uri: "contacts:GivenName", element: "GivenName", value: func(x Contact) string { return x.GivenName }},
		"surname":        {uri: "contacts:Surname", element: "Surname", value: func(x Contact) string { return x.Surname }},
		"company":        {uri: "contacts:CompanyName", element: "CompanyName", value: func(x Contact) string { return x.Company }},
		"job_title":      {uri: "contacts:JobTitle", element: "JobTitle", value: func(x Contact) string { return x.JobTitle }},
		"department":     {uri: "contacts:Department", element: "Department", value: func(x Contact) string { return x.Department }},
		"birthday":       {uri: "contacts:Birthday", element: "Birthday", value: func(x Contact) string { return x.Birthday }},
		"notes":          {uri: "item:Body", element: "Body", value: func(x Contact) string { return x.Notes }},
		"email":          {uri: "contacts:EmailAddress", index: "EmailAddress1", container: "EmailAddresses", value: func(x Contact) string { return x.Email }},
		"email_2":        {uri: "contacts:EmailAddress", index: "EmailAddress2", container: "EmailAddresses", value: func(x Contact) string { return x.Email2 }},
		"email_3":        {uri: "contacts:EmailAddress", index: "EmailAddress3", container: "EmailAddresses", value: func(x Contact) string { return x.Email3 }},
		"business_phone": {uri: "contacts:PhoneNumber", index: "BusinessPhone", container: "PhoneNumbers", value: func(x Contact) string { return x.BusinessPhone }},
		"mobile_phone":   {uri: "contacts:PhoneNumber", index: "MobilePhone", container: "PhoneNumbers", value: func(x Contact) string { return x.MobilePhone }},
		"home_phone":     {uri: "contacts:PhoneNumber", index: "HomePhone", container: "PhoneNumbers", value: func(x Contact) string { return x.HomePhone }},
	}
	// Address parts are fields of their own, such as home_address.city.
	for _, kind := range addressKinds {
		for _, part := range addressParts {
			fields[kind.field+"."+part.field] = contactField{
				uri: "contacts:PhysicalAddress:" + part.element, index: kind.key, container: "PhysicalAddresses", part: part.element,
				value: func(x Contact) string {
					if address := *kind.of(&x); address != nil {
						return *part.of(address)
					}
					return ""
				},
			}
		}
	}
	return fields
}()

// contactUpdateXML writes the updates for the named fields. An empty value
// clears the field: Exchange refuses an empty date or address, so those are
// deleted rather than set.
func contactUpdateXML(x Contact, fields []string) (string, error) {
	var b strings.Builder
	for _, name := range fields {
		field, ok := contactFields[name]
		if !ok {
			return "", fmt.Errorf("unknown contact field %q", name)
		}
		value := field.value(x)
		switch {
		case field.element == "Body":
			b.WriteString(`<t:SetItemField><t:FieldURI FieldURI="item:Body"/><t:Contact><t:Body BodyType="Text">` + escape(value) + `</t:Body></t:Contact></t:SetItemField>`)
		case field.index != "" && value == "":
			b.WriteString(`<t:DeleteItemField><t:IndexedFieldURI FieldURI="` + field.uri + `" FieldIndex="` + field.index + `"/></t:DeleteItemField>`)
		case field.part != "":
			b.WriteString(`<t:SetItemField><t:IndexedFieldURI FieldURI="` + field.uri + `" FieldIndex="` + field.index + `"/><t:Contact><t:` + field.container +
				`><t:Entry Key="` + field.index + `"><t:` + field.part + `>` + escape(value) + `</t:` + field.part + `></t:Entry></t:` + field.container + `></t:Contact></t:SetItemField>`)
		case field.index != "":
			b.WriteString(indexedContactUpdate(field.uri, field.index, field.container, "Entry", value))
		case value == "":
			b.WriteString(`<t:DeleteItemField><t:FieldURI FieldURI="` + field.uri + `"/></t:DeleteItemField>`)
		default:
			b.WriteString(`<t:SetItemField><t:FieldURI FieldURI="` + field.uri + `"/><t:Contact><t:` + field.element + `>` + escape(value) + `</t:` + field.element + `></t:Contact></t:SetItemField>`)
		}
	}
	return b.String(), nil
}

// UpdateContact writes the named fields of x, leaving every other field as
// it is. Field names are those of the contact's JSON form, such as job_title.
func (c *Client) UpdateContact(ctx context.Context, x Contact, fields []string) (string, error) {
	if x.ID == "" {
		return "", errors.New("contact ID is required")
	}
	if len(fields) == 0 {
		return "", errors.New("no contact fields to update")
	}
	updates, err := contactUpdateXML(x, fields)
	if err != nil {
		return "", err
	}
	if x.ChangeKey == "" {
		key, err := c.currentChangeKey(ctx, x.ID)
		if err != nil {
			return "", err
		}
		x.ChangeKey = key
	}
	changeKey := ` ChangeKey="` + escape(x.ChangeKey) + `"`
	body := `<m:UpdateItem ConflictResolution="AutoResolve" MessageDisposition="SaveOnly"><m:ItemChanges><t:ItemChange><t:ItemId Id="` + escape(x.ID) + `"` + changeKey + `/><t:Updates>` + updates + `</t:Updates></t:ItemChange></m:ItemChanges></m:UpdateItem>`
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

// contactFieldsXML writes a new contact's fields in schema order. Notes go
// in the item body, since Exchange silently drops a Notes element.
func contactFieldsXML(x Contact) string {
	body := ""
	if x.Notes != "" {
		body = `<t:Body BodyType="Text">` + escape(x.Notes) + `</t:Body>`
	}
	return body + `<t:DisplayName>` + escape(x.DisplayName) + `</t:DisplayName>` + optionalContactElement("GivenName", x.GivenName) +
		optionalContactElement("CompanyName", x.Company) + contactEntriesXML("EmailAddresses", map[string]string{"EmailAddress1": x.Email, "EmailAddress2": x.Email2, "EmailAddress3": x.Email3}) +
		physicalAddressesXML(x) + contactEntriesXML("PhoneNumbers", map[string]string{"BusinessPhone": x.BusinessPhone, "HomePhone": x.HomePhone, "MobilePhone": x.MobilePhone}) +
		optionalContactElement("Birthday", x.Birthday) + optionalContactElement("Department", x.Department) +
		optionalContactElement("JobTitle", x.JobTitle) + optionalContactElement("Surname", x.Surname)
}

// physicalAddressesXML writes a new contact's addresses, one entry per
// address that has any part.
func physicalAddressesXML(x Contact) string {
	var b strings.Builder
	for _, kind := range addressKinds {
		address := *kind.of(&x)
		if address.empty() {
			continue
		}
		b.WriteString(`<t:Entry Key="` + kind.key + `">`)
		for _, part := range addressParts {
			b.WriteString(optionalContactElement(part.element, *part.of(address)))
		}
		b.WriteString(`</t:Entry>`)
	}
	if b.Len() == 0 {
		return ""
	}
	return `<t:PhysicalAddresses>` + b.String() + `</t:PhysicalAddresses>`
}

func optionalContactElement(name, value string) string {
	if value == "" {
		return ""
	}
	return `<t:` + name + `>` + escape(value) + `</t:` + name + `>`
}

// contactEntriesXML writes one indexed container with an entry per
// non-empty value; EWS allows each container only once per contact.
func contactEntriesXML(container string, values map[string]string) string {
	keys := make([]string, 0, len(values))
	for key, value := range values {
		if value != "" {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return ""
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(`<t:` + container + `>`)
	for _, key := range keys {
		b.WriteString(`<t:Entry Key="` + key + `">` + escape(values[key]) + `</t:Entry>`)
	}
	b.WriteString(`</t:` + container + `>`)
	return b.String()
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
	Department  string `xml:"Department"`
	Notes       string `xml:"Notes"`
	Body        string `xml:"Body"`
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
	Addresses []struct {
		Key        string `xml:"Key,attr"`
		Street     string `xml:"Street"`
		City       string `xml:"City"`
		State      string `xml:"State"`
		Country    string `xml:"CountryOrRegion"`
		PostalCode string `xml:"PostalCode"`
	} `xml:"PhysicalAddresses>Entry"`
}

func convertContacts(items []contactXML) []Contact {
	out := make([]Contact, 0, len(items))
	for _, x := range items {
		c := Contact{ID: x.ID.ID, ChangeKey: x.ID.ChangeKey, DisplayName: x.DisplayName, GivenName: x.GivenName, Surname: x.Surname, Company: x.Company, JobTitle: x.JobTitle, Department: x.Department, Notes: cmp.Or(x.Body, x.Notes), Birthday: x.Birthday, HasPicture: x.HasPicture}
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
		for _, a := range x.Addresses {
			address := &PostalAddress{Street: a.Street, City: a.City, State: a.State, PostalCode: a.PostalCode, Country: a.Country}
			for _, kind := range addressKinds {
				if kind.key == a.Key && !address.empty() {
					*kind.of(&c) = address
				}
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
