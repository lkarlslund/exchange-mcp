package ews

import (
	"context"
	"encoding/xml"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Item kinds. A folder such as Deleted Items holds every kind at once, so a
// search reads each item's element name to tell them apart.
const (
	KindMail    = "mail"
	KindEvent   = "event"
	KindContact = "contact"
	KindOther   = "other"
)

// itemKinds maps EWS item element names to kinds. Meeting requests,
// responses, and cancellations are messages that arrive in mail folders.
var itemKinds = map[string]string{
	"Message": KindMail, "MeetingMessage": KindMail, "MeetingRequest": KindMail,
	"MeetingResponse": KindMail, "MeetingCancellation": KindMail,
	"CalendarItem": KindEvent,
	"Contact":      KindContact, "DistributionList": KindContact,
}

// FoundItem is one row of a mixed-kind folder search: the properties every
// kind shares plus the start and end of calendar items.
type FoundItem struct {
	Kind      string
	ItemClass string
	ID        string
	Subject   string
	Received  string
	Sender    string
	Preview   string
	IsRead    bool
	HasAttach bool
	Start     string
	End       string
	Location  string
	IsAllDay  bool
	// CalendarItemType is Single, Occurrence, Exception, or RecurringMaster.
	CalendarItemType string
}

// Message converts a mail row to the shape mail search returns.
func (f FoundItem) Message() Message {
	return Message{ID: f.ID, Subject: f.Subject, Sender: f.Sender, Received: f.Received, Preview: f.Preview, IsRead: f.IsRead, HasAttach: f.HasAttach,
		Meeting: newMeeting(f.ItemClass, f.Start, f.End, f.Location, f.IsAllDay, "")}
}

type FindItemsOptions struct {
	// Folder is a canonical folder name or an opaque folder ID.
	Folder string
	// Query is an AQS string; see MailQuery.
	Query     string
	SortBy    string
	SortOrder string
	// ItemClassPrefix, when set, makes Exchange return only items whose
	// class starts with it, such as IPM.Appointment. It cannot be combined
	// with Query.
	ItemClassPrefix string
	Offset          int
	Limit           int
}

const maximumFindItems = 200

// FindItems reads one page of a folder in index order, whatever the kinds of
// its items. more reports whether items follow the page.
func (c *Client) FindItems(ctx context.Context, opts FindItemsOptions) ([]FoundItem, bool, error) {
	if opts.Limit <= 0 || opts.Limit > maximumFindItems {
		opts.Limit = maximumFindItems
	}
	if opts.Offset < 0 {
		return nil, false, errors.New("offset must not be negative")
	}
	sortField, sortOrder, err := MailSearchSort(opts.SortBy, opts.SortOrder)
	if err != nil {
		return nil, false, err
	}
	folder, err := mailFolderXML(opts.Folder, "inbox")
	if err != nil {
		return nil, false, err
	}
	if opts.Query != "" && opts.ItemClassPrefix != "" {
		return nil, false, errors.New("an item class filter cannot be combined with a query string")
	}
	queryXML, restrictionXML := "", ""
	if opts.Query != "" {
		queryXML = "<m:QueryString>" + escape(opts.Query) + "</m:QueryString>"
	}
	if opts.ItemClassPrefix != "" {
		restrictionXML = `<m:Restriction><t:Contains ContainmentMode="Prefixed" ContainmentComparison="IgnoreCase">` +
			`<t:FieldURI FieldURI="item:ItemClass"/><t:Constant Value="` + escape(opts.ItemClassPrefix) + `"/></t:Contains></m:Restriction>`
	}
	body := `<m:FindItem Traversal="Shallow"><m:ItemShape><t:BaseShape>IdOnly</t:BaseShape><t:AdditionalProperties>` +
		`<t:FieldURI FieldURI="item:Subject"/><t:FieldURI FieldURI="item:ItemClass"/><t:FieldURI FieldURI="item:DateTimeReceived"/>` +
		`<t:FieldURI FieldURI="item:Preview"/><t:FieldURI FieldURI="item:HasAttachments"/>` +
		`<t:FieldURI FieldURI="message:From"/><t:FieldURI FieldURI="message:IsRead"/>` +
		`<t:FieldURI FieldURI="calendar:Start"/><t:FieldURI FieldURI="calendar:End"/><t:FieldURI FieldURI="calendar:CalendarItemType"/>` +
		`<t:FieldURI FieldURI="calendar:Location"/><t:FieldURI FieldURI="calendar:IsAllDayEvent"/></t:AdditionalProperties></m:ItemShape>` +
		`<m:IndexedPageItemView MaxEntriesReturned="` + strconv.Itoa(opts.Limit) + `" Offset="` + strconv.Itoa(opts.Offset) + `" BasePoint="Beginning"/>` + restrictionXML +
		`<m:SortOrder><t:FieldOrder Order="` + sortOrder + `"><t:FieldURI FieldURI="` + sortField + `"/></t:FieldOrder></m:SortOrder>` +
		`<m:ParentFolderIds>` + folder + `</m:ParentFolderIds>` + queryXML + `</m:FindItem>`
	var result struct {
		Message struct {
			ResponseClass string `xml:"ResponseClass,attr"`
			MessageText   string `xml:"MessageText"`
			ResponseCode  string `xml:"ResponseCode"`
			RootFolder    struct {
				IncludesLastItemInRange bool `xml:"IncludesLastItemInRange,attr"`
				Items                   struct {
					Items []foundItemXML `xml:",any"`
				} `xml:"Items"`
			} `xml:"RootFolder"`
		} `xml:"Body>FindItemResponse>ResponseMessages>FindItemResponseMessage"`
	}
	if err := c.do(ctx, "FindItem", body, &result); err != nil {
		return nil, false, err
	}
	rm := result.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return nil, false, err
	}
	items := make([]FoundItem, 0, len(rm.RootFolder.Items.Items))
	for _, x := range rm.RootFolder.Items.Items {
		items = append(items, x.item())
	}
	return items, !rm.RootFolder.IncludesLastItemInRange, nil
}

type foundItemXML struct {
	XMLName xml.Name
	ItemID  struct {
		ID string `xml:"Id,attr"`
	} `xml:"ItemId"`
	Subject   string    `xml:"Subject"`
	ItemClass string    `xml:"ItemClass"`
	Received  time.Time `xml:"DateTimeReceived"`
	Preview   string    `xml:"Preview"`
	From      struct {
		Mailbox struct {
			Name    string `xml:"Name"`
			Address string `xml:"EmailAddress"`
		} `xml:"Mailbox"`
	} `xml:"From"`
	IsRead           bool   `xml:"IsRead"`
	HasAttachments   bool   `xml:"HasAttachments"`
	Start            string `xml:"Start"`
	End              string `xml:"End"`
	Location         string `xml:"Location"`
	IsAllDayEvent    bool   `xml:"IsAllDayEvent"`
	CalendarItemType string `xml:"CalendarItemType"`
}

func (x foundItemXML) item() FoundItem {
	kind, ok := itemKinds[x.XMLName.Local]
	if !ok {
		kind = KindOther
	}
	sender := x.From.Mailbox.Address
	if x.From.Mailbox.Name != "" {
		sender = x.From.Mailbox.Name + " <" + sender + ">"
	}
	received := ""
	if !x.Received.IsZero() {
		received = x.Received.Format(time.RFC3339)
	}
	return FoundItem{
		Kind: kind, ItemClass: x.ItemClass, ID: x.ItemID.ID, Subject: x.Subject, Received: received, Sender: sender,
		Preview: x.Preview, IsRead: x.IsRead, HasAttach: x.HasAttachments, Start: x.Start, End: x.End,
		Location: x.Location, IsAllDay: x.IsAllDayEvent, CalendarItemType: x.CalendarItemType,
	}
}

// MailQuery builds the AQS string for a mail search: free terms, a sender,
// and a received-date range given as YYYY-MM-DD dates or RFC3339 timestamps.
func MailQuery(query, sender, after, before string) (string, error) {
	return buildAQS(SearchOptions{Query: query, Sender: sender, After: after, Before: before})
}

// ItemParentFolder returns the ID of the folder holding an item.
func (c *Client) ItemParentFolder(ctx context.Context, id string) (string, error) {
	if strings.TrimSpace(id) == "" {
		return "", errors.New("item ID is required")
	}
	body := `<m:GetItem><m:ItemShape><t:BaseShape>IdOnly</t:BaseShape><t:AdditionalProperties><t:FieldURI FieldURI="item:ParentFolderId"/></t:AdditionalProperties></m:ItemShape>` +
		`<m:ItemIds><t:ItemId Id="` + escape(id) + `"/></m:ItemIds></m:GetItem>`
	var result struct {
		Message struct {
			ResponseClass string `xml:"ResponseClass,attr"`
			MessageText   string `xml:"MessageText"`
			ResponseCode  string `xml:"ResponseCode"`
			Items         struct {
				Items []struct {
					Parent struct {
						ID string `xml:"Id,attr"`
					} `xml:"ParentFolderId"`
				} `xml:",any"`
			} `xml:"Items"`
		} `xml:"Body>GetItemResponse>ResponseMessages>GetItemResponseMessage"`
	}
	if err := c.do(ctx, "GetItem", body, &result); err != nil {
		return "", err
	}
	rm := result.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return "", err
	}
	if len(rm.Items.Items) == 0 || rm.Items.Items[0].Parent.ID == "" {
		return "", errors.New("exchange did not return the item's folder")
	}
	return rm.Items.Items[0].Parent.ID, nil
}

// itemFolders are the canonical names an item can be moved into besides the
// mail folders: the default calendar, contacts, and tasks folders.
var itemFolders = map[string]bool{"calendar": true, "contacts": true, "tasks": true}

// MoveItem moves an item of any kind into destination, a canonical folder
// name or an opaque folder ID, and returns the item's new ID.
func (c *Client) MoveItem(ctx context.Context, id, destination string) (string, error) {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(destination) == "" {
		return "", errors.New("item ID and destination are required")
	}
	var folder string
	if itemFolders[strings.ToLower(destination)] {
		folder = `<t:DistinguishedFolderId Id="` + strings.ToLower(destination) + `"/>`
	} else {
		var err error
		if folder, err = mailFolderXML(destination, ""); err != nil {
			return "", err
		}
	}
	body := `<m:MoveItem><m:ToFolderId>` + folder + `</m:ToFolderId><m:ItemIds><t:ItemId Id="` + escape(id) + `"/></m:ItemIds></m:MoveItem>`
	var result struct {
		Message struct {
			ResponseClass string `xml:"ResponseClass,attr"`
			MessageText   string `xml:"MessageText"`
			ResponseCode  string `xml:"ResponseCode"`
			Items         struct {
				Items []struct {
					ItemID struct {
						ID string `xml:"Id,attr"`
					} `xml:"ItemId"`
				} `xml:",any"`
			} `xml:"Items"`
		} `xml:"Body>MoveItemResponse>ResponseMessages>MoveItemResponseMessage"`
	}
	if err := c.do(ctx, "MoveItem", body, &result); err != nil {
		return "", err
	}
	rm := result.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return "", err
	}
	if len(rm.Items.Items) == 0 {
		return "", nil
	}
	return rm.Items.Items[0].ItemID.ID, nil
}

// SoftDeleteItem moves an item from Deleted Items to Recoverable Items
// without notifying anyone, which is what emptying Deleted Items does.
func (c *Client) SoftDeleteItem(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("item ID is required")
	}
	body := `<m:DeleteItem DeleteType="SoftDelete" SendMeetingCancellations="SendToNone" AffectedTaskOccurrences="AllOccurrences">` +
		`<m:ItemIds><t:ItemId Id="` + escape(id) + `"/></m:ItemIds></m:DeleteItem>`
	var result deleteItemEnvelope
	if err := c.do(ctx, "DeleteItem", body, &result); err != nil {
		return err
	}
	rm := result.Body.Response.ResponseMessages.Message
	return responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText)
}

// EventQuery is a parsed calendar search query, matched on the client.
type EventQuery struct{ terms []eventTerm }

// ParseEventQuery parses the query syntax calendar search accepts.
func ParseEventQuery(query string) (EventQuery, error) {
	terms, err := parseEventQuery(query)
	return EventQuery{terms: terms}, err
}

// Matches reports whether an event satisfies every term.
func (q EventQuery) Matches(event CalendarEvent) bool {
	return matchesEventQuery(event, q.terms)
}

// ContactMatches reports whether every whitespace-separated term of query
// occurs, ignoring case, in a contact's names, company, or email addresses.
func ContactMatches(contact Contact, query string) bool {
	fields := []string{contact.DisplayName, contact.GivenName, contact.Surname, contact.Company, contact.Email, contact.Email2, contact.Email3}
	for _, address := range []*PostalAddress{contact.BusinessAddress, contact.HomeAddress, contact.OtherAddress} {
		if address != nil {
			fields = append(fields, address.Street, address.City, address.PostalCode)
		}
	}
	for term := range strings.FieldsSeq(query) {
		if !containsAnyFold(fields, strings.ToLower(term)) {
			return false
		}
	}
	return true
}
