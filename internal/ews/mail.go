package ews

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	defaultSearchLimit = 25
	maximumSearchLimit = 100
	defaultFolderLimit = 25
	maximumFolderLimit = 100
)

type SearchOptions struct {
	SortBy    string
	SortOrder string
	Query     string
	Sender    string
	After     string
	Before    string
	Folder    string
	Limit     int
	Offset    int
}

type ListFolderOptions struct {
	Parent    string
	Recursive bool
	Limit     int
	Offset    int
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
	// Meeting is set on meeting invitations, responses, and cancellations.
	Meeting *Meeting `json:"meeting,omitempty"`
	// Size is the item's size in bytes, when Exchange reports it.
	Size int `json:"-"`
}

// Meeting kinds, read from a message's item class.
const (
	MeetingRequest      = "request"
	MeetingResponse     = "response"
	MeetingCancellation = "cancellation"
	MeetingNotification = "notification"
)

// Meeting is what a meeting message says about its meeting.
type Meeting struct {
	Kind string `json:"kind"`
	// Response is accepted, tentative, or declined on a response.
	Response string `json:"response,omitempty"`
	Start    string `json:"start,omitempty"`
	End      string `json:"end,omitempty"`
	Location string `json:"location,omitempty"`
	IsAllDay bool   `json:"is_all_day,omitempty"`
	// Recurrence is the iCalendar RRULE of a recurring meeting read from
	// calendar data.
	Recurrence string `json:"recurrence,omitempty"`
	// Source is MeetingSourceICalendar when the meeting was read from the
	// message's calendar data; empty means Exchange's meeting properties.
	Source string `json:"source,omitempty"`
	// EventID is the calendar item the message belongs to, when Exchange
	// knows it.
	EventID string `json:"-"`
}

var meetingResponses = map[string]string{"pos": "accepted", "tent": "tentative", "neg": "declined"}

// newMeeting returns the meeting a message describes, or nil when its item
// class is not a meeting class.
func newMeeting(itemClass, start, end, location string, allDay bool, eventID string) *Meeting {
	class := strings.ToLower(itemClass)
	if !strings.HasPrefix(class, "ipm.schedule.meeting.") {
		return nil
	}
	m := &Meeting{Kind: MeetingNotification, Start: start, End: end, Location: location, IsAllDay: allDay, EventID: eventID}
	switch rest := strings.TrimPrefix(class, "ipm.schedule.meeting."); {
	case strings.HasPrefix(rest, "request"):
		m.Kind = MeetingRequest
	case strings.HasPrefix(rest, "canceled"):
		m.Kind = MeetingCancellation
	case strings.HasPrefix(rest, "resp."):
		m.Kind = MeetingResponse
		answer, _, _ := strings.Cut(strings.TrimPrefix(rest, "resp."), ".")
		m.Response = meetingResponses[answer]
	}
	return m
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
		opts.Limit = defaultSearchLimit
	}
	if opts.Limit > maximumSearchLimit {
		opts.Limit = maximumSearchLimit
	}
	if opts.Offset < 0 {
		return nil, false, fmt.Errorf("offset must not be negative")
	}
	sortField, sortOrder, err := MailSearchSort(opts.SortBy, opts.SortOrder)
	if err != nil {
		return nil, false, err
	}
	folder, err := mailFolderXML(opts.Folder, "inbox")
	if err != nil {
		return nil, false, err
	}
	query, err := buildAQS(opts)
	if err != nil {
		return nil, false, err
	}
	queryXML := ""
	if query != "" {
		queryXML = "<m:QueryString>" + escape(query) + "</m:QueryString>"
	}
	body := `<m:FindItem Traversal="Shallow"><m:ItemShape><t:BaseShape>IdOnly</t:BaseShape>` +
		`<t:AdditionalProperties><t:FieldURI FieldURI="item:Subject"/><t:FieldURI FieldURI="item:DateTimeReceived"/>` +
		`<t:FieldURI FieldURI="item:Preview"/><t:FieldURI FieldURI="item:HasAttachments"/>` +
		`<t:FieldURI FieldURI="message:From"/><t:FieldURI FieldURI="message:IsRead"/></t:AdditionalProperties></m:ItemShape>` +
		`<m:IndexedPageItemView MaxEntriesReturned="` + strconv.Itoa(opts.Limit) + `" Offset="` + strconv.Itoa(opts.Offset) + `" BasePoint="Beginning"/>` +
		`<m:SortOrder><t:FieldOrder Order="` + sortOrder + `"><t:FieldURI FieldURI="` + sortField + `"/></t:FieldOrder></m:SortOrder>` +
		`<m:ParentFolderIds>` + folder + `</m:ParentFolderIds>` + queryXML + `</m:FindItem>`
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
		`<t:FieldURI FieldURI="message:From"/><t:FieldURI FieldURI="message:IsRead"/>` +
		// Meeting messages also carry their meeting's details; a plain
		// message simply has none of these.
		`<t:FieldURI FieldURI="item:ItemClass"/><t:FieldURI FieldURI="item:Size"/><t:FieldURI FieldURI="calendar:Start"/><t:FieldURI FieldURI="calendar:End"/>` +
		`<t:FieldURI FieldURI="calendar:Location"/><t:FieldURI FieldURI="calendar:IsAllDayEvent"/>` +
		`<t:FieldURI FieldURI="meeting:AssociatedCalendarItemId"/></t:AdditionalProperties>` +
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

func (c *Client) ListFolders(ctx context.Context, opts ListFolderOptions) ([]Folder, bool, error) {
	if opts.Limit <= 0 {
		opts.Limit = defaultFolderLimit
	}
	if opts.Limit > maximumFolderLimit {
		opts.Limit = maximumFolderLimit
	}
	if opts.Offset < 0 {
		return nil, false, fmt.Errorf("offset must not be negative")
	}
	parent, err := mailFolderXML(opts.Parent, "msgfolderroot")
	if err != nil {
		return nil, false, err
	}
	traversal := "Shallow"
	if opts.Recursive {
		traversal = "Deep"
	}
	body := `<m:FindFolder Traversal="` + traversal + `"><m:FolderShape><t:BaseShape>Default</t:BaseShape></m:FolderShape>` +
		`<m:IndexedPageFolderView MaxEntriesReturned="` + strconv.Itoa(opts.Limit) + `" Offset="` + strconv.Itoa(opts.Offset) + `" BasePoint="Beginning"/>` +
		`<m:ParentFolderIds>` + parent + `</m:ParentFolderIds></m:FindFolder>`
	var result findFolderEnvelope
	if err := c.do(ctx, "FindFolder", body, &result); err != nil {
		return nil, false, err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return nil, false, err
	}
	folders := make([]Folder, 0, len(rm.RootFolder.Folders.Folders))
	for _, f := range rm.RootFolder.Folders.Folders {
		folders = append(folders, Folder{ID: f.FolderID.ID, ChangeKey: f.FolderID.ChangeKey,
			DisplayName: f.DisplayName, ChildCount: f.ChildCount, TotalCount: f.TotalCount, UnreadCount: f.UnreadCount})
	}
	return folders, !rm.RootFolder.IncludesLastItemInRange, nil
}

// searchBound is a parsed received-date filter: the timestamp plus the AQS
// literal to send, which keeps a plain date in the form Exchange reads in the
// mailbox timezone.
type searchBound struct {
	literal string
	at      time.Time
}

func buildAQS(opts SearchOptions) (string, error) {
	parts := make([]string, 0, 4)
	if opts.Query != "" {
		parts = append(parts, opts.Query)
	}
	if opts.Sender != "" {
		parts = append(parts, `from:"`+strings.ReplaceAll(opts.Sender, `"`, ``)+`"`)
	}
	after, err := parseSearchBound("after", opts.After, false)
	if err != nil {
		return "", err
	}
	before, err := parseSearchBound("before", opts.Before, true)
	if err != nil {
		return "", err
	}
	if !after.at.IsZero() && !before.at.IsZero() && !after.at.Before(before.at) {
		return "", fmt.Errorf("after must be earlier than before")
	}
	if opts.After != "" {
		parts = append(parts, "received:>="+after.literal)
	}
	if opts.Before != "" {
		parts = append(parts, "received:<"+before.literal)
	}
	return strings.Join(parts, " AND "), nil
}

// parseSearchBound accepts a YYYY-MM-DD date or an RFC3339 timestamp.
//
// A date-only bound names a whole day, not an instant, so the upper bound is
// the following midnight with an exclusive <. Exchange reads received:<= as
// midnight at the start of that date, so the inclusive form silently dropped
// every message received during the final day. A date-only value is sent
// unqualified, which Exchange interprets in the mailbox timezone; a full
// timestamp keeps the offset the caller supplied.
func parseSearchBound(name, value string, upper bool) (searchBound, error) {
	if value == "" {
		return searchBound{}, nil
	}
	if day, err := time.Parse(time.DateOnly, value); err == nil {
		if !upper {
			return searchBound{literal: value, at: day}, nil
		}
		next := day.AddDate(0, 0, 1)
		return searchBound{literal: next.Format(time.DateOnly), at: next}, nil
	}
	at, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return searchBound{}, fmt.Errorf("%s must be a YYYY-MM-DD date or an RFC3339 timestamp such as 2026-10-28T10:00:00Z: %w", name, err)
	}
	return searchBound{literal: at.Format(time.RFC3339), at: at}, nil
}

var distinguishedMailFolders = map[string]bool{
	"archiveinbox": true, "archivemsgfolderroot": true, "archivedeleteditems": true,
	"archiverecoverableitemsdeletions": true, "archiverecoverableitemspurges": true, "archiverecoverableitemsroot": true,
	"conflicts": true, "conversationhistory": true, "deleteditems": true, "drafts": true, "inbox": true,
	"junkemail": true, "localfailures": true, "msgfolderroot": true, "outbox": true,
	"recoverableitemsdeletions": true, "recoverableitemsdiscoveryholds": true, "recoverableitemspurges": true,
	"recoverableitemsroot": true, "recipientcache": true, "root": true, "searchfolders": true,
	"sentitems": true, "serverfailures": true, "syncissues": true, "voicemail": true,
}

func mailFolderXML(value, fallback string) (string, error) {
	if value == "" {
		value = fallback
	}
	normalized := strings.ToLower(value)
	if distinguishedMailFolders[normalized] {
		return `<t:DistinguishedFolderId Id="` + normalized + `"/>`, nil
	}
	if !isOpaqueEWSID(value) {
		return "", fmt.Errorf("mail folder %q must be a canonical EWS folder name such as inbox or junkemail, or an opaque ID returned by list_mail_folders; display names are not accepted", value)
	}
	return `<t:FolderId Id="` + escape(value) + `"/>`, nil
}

// IsDistinguishedMailFolder reports whether name is a canonical EWS folder
// name such as inbox or junkemail rather than an opaque folder ID.
func IsDistinguishedMailFolder(name string) bool {
	return distinguishedMailFolders[strings.ToLower(name)]
}

func isOpaqueEWSID(value string) bool {
	if value != strings.TrimSpace(value) || strings.ContainsAny(value, " \t\r\n") {
		return false
	}
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		decoded, err = base64.RawStdEncoding.DecodeString(value)
	}
	return err == nil && len(decoded) >= 16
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

// ResponseError is an error Exchange reported in a response message.
type ResponseError struct {
	Code string
	Text string
}

func (e *ResponseError) Error() string { return "EWS " + e.Code + ": " + e.Text }

// IsFolderNotFound reports whether Exchange said a folder does not exist,
// as it does for a distinguished folder that a mailbox lacks.
func IsFolderNotFound(err error) bool {
	var responseErr *ResponseError
	return errors.As(err, &responseErr) && responseErr.Code == "ErrorFolderNotFound"
}

func responseError(class, code, text string) error {
	if class == "Success" && (code == "" || code == "NoError") {
		return nil
	}
	return &ResponseError{Code: code, Text: text}
}

type ewsMessage struct {
	XMLName xml.Name
	ItemID  struct {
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
	IsRead         bool   `xml:"IsRead"`
	HasAttachments bool   `xml:"HasAttachments"`
	ItemClass      string `xml:"ItemClass"`
	Size           int    `xml:"Size"`
	Start          string `xml:"Start"`
	End            string `xml:"End"`
	Location       string `xml:"Location"`
	IsAllDayEvent  bool   `xml:"IsAllDayEvent"`
	AssociatedItem struct {
		ID string `xml:"Id,attr"`
	} `xml:"AssociatedCalendarItemId"`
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
			IsRead: item.IsRead, HasAttach: item.HasAttachments, Size: item.Size,
			Meeting: newMeeting(item.ItemClass, item.Start, item.End, item.Location, item.IsAllDayEvent, item.AssociatedItem.ID)})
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
						// Any element: a meeting invitation comes back as a
						// MeetingRequest, not a Message.
						Messages []ewsMessage `xml:",any"`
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
						IncludesLastItemInRange bool `xml:"IncludesLastItemInRange,attr"`
						Folders                 struct {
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

// MailSearchSort validates and translates the mail search ordering.
func MailSearchSort(by, order string) (string, string, error) {
	field := "item:DateTimeReceived"
	switch by {
	case "", "received":
	case "subject":
		field = "item:Subject"
	default:
		return "", "", fmt.Errorf("sort_by must be received or subject")
	}
	direction := "Descending"
	switch strings.ToLower(order) {
	case "", "descending", "desc":
	case "ascending", "asc":
		direction = "Ascending"
	default:
		return "", "", fmt.Errorf("sort_order must be ascending or descending")
	}
	return field, direction, nil
}

// ResolveMailFolder accepts a distinguished name, opaque ID, or a
// display-name path relative to the mailbox root. Ambiguous paths fail closed.
func (c *Client) ResolveMailFolder(ctx context.Context, value string) (string, error) {
	value = strings.TrimSpace(value)
	if _, err := mailFolderXML(value, "inbox"); err == nil {
		return value, nil
	}
	parent := "msgfolderroot"
	for _, part := range strings.Split(strings.ReplaceAll(value, `\`, "/"), "/") {
		if part == "" {
			return "", fmt.Errorf("folder path contains an empty component")
		}
		found := ""
		for offset := 0; ; {
			folders, more, err := c.ListFolders(ctx, ListFolderOptions{Parent: parent, Limit: 100, Offset: offset})
			if err != nil {
				return "", err
			}
			for _, folder := range folders {
				if strings.EqualFold(folder.DisplayName, part) {
					if found != "" {
						return "", fmt.Errorf("folder path %q is ambiguous; use a folder_ref", value)
					}
					found = folder.ID
				}
			}
			if !more {
				break
			}
			if len(folders) == 0 {
				return "", fmt.Errorf("folder listing made no progress")
			}
			offset += len(folders)
		}
		if found == "" {
			return "", fmt.Errorf("folder path %q does not exist; use folders to find a folder_ref", value)
		}
		parent = found
	}
	return parent, nil
}
