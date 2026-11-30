package ews

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
)

const MaxMailAttachmentBytes = 25 << 20

// Attachment kinds. A file attachment holds bytes; an item attachment holds
// a whole Exchange item, such as a forwarded email, which is downloaded as
// its MIME content (an .eml, or an .ics or .vcf for events and contacts).
const (
	AttachmentFile = "file"
	AttachmentItem = "item"
)

type Attachment struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	ContentType string `json:"content_type,omitempty"`
	Size        int    `json:"size,omitempty"`
	IsInline    bool   `json:"is_inline,omitempty"`
	Content     []byte `json:"-"`
}

func (c *Client) ListAttachments(ctx context.Context, messageID string) ([]Attachment, error) {
	if strings.TrimSpace(messageID) == "" {
		return nil, errors.New("message ID is required")
	}
	shape := `<t:BaseShape>IdOnly</t:BaseShape><t:AdditionalProperties><t:FieldURI FieldURI="item:Attachments"/>` +
		`<t:FieldURI FieldURI="item:HasAttachments"/></t:AdditionalProperties>`
	attachments, listed, err := c.listAttachments(ctx, messageID, shape)
	if err != nil || listed {
		return attachments, err
	}
	// Some EWS servers ignore AdditionalProperties and answer with the
	// default shape, which leaves the attachments out; all properties
	// include them.
	attachments, _, err = c.listAttachments(ctx, messageID, `<t:BaseShape>AllProperties</t:BaseShape>`)
	return attachments, err
}

// listAttachments reports the attachments and whether the response listed
// them, which it did unless the item has attachments and none came back.
func (c *Client) listAttachments(ctx context.Context, messageID, shape string) ([]Attachment, bool, error) {
	body := `<m:GetItem><m:ItemShape>` + shape + `</m:ItemShape>` +
		`<m:ItemIds><t:ItemId Id="` + escape(messageID) + `"/></m:ItemIds></m:GetItem>`
	var result attachmentListEnvelope
	if err := c.doWithLimit(ctx, "GetItem", body, &result, (MaxMailAttachmentBytes*4/3)+(4<<20)); err != nil {
		return nil, false, err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return nil, false, err
	}
	if len(rm.Items.Messages) == 0 {
		return nil, true, nil
	}
	item := rm.Items.Messages[0]
	out := make([]Attachment, 0, len(item.Attachments.Files)+len(item.Attachments.Items))
	for _, file := range item.Attachments.Files {
		out = append(out, file.attachment())
	}
	for _, attached := range item.Attachments.Items {
		out = append(out, attached.attachment())
	}
	return out, len(out) > 0 || !item.HasAttachments, nil
}

func (c *Client) GetAttachment(ctx context.Context, attachmentID string) (Attachment, error) {
	if strings.TrimSpace(attachmentID) == "" {
		return Attachment{}, errors.New("attachment ID is required")
	}
	// IncludeMimeContent only affects item attachments, which then carry
	// the attached item as MIME.
	body := `<m:GetAttachment><m:AttachmentShape><t:IncludeMimeContent>true</t:IncludeMimeContent></m:AttachmentShape><m:AttachmentIds><t:AttachmentId Id="` +
		escape(attachmentID) + `"/></m:AttachmentIds></m:GetAttachment>`
	var result getAttachmentEnvelope
	// Base64 and the SOAP envelope add roughly one third to the binary size.
	if err := c.doWithLimit(ctx, "GetAttachment", body, &result, (MaxMailAttachmentBytes*4/3)+(1<<20)); err != nil {
		return Attachment{}, err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return Attachment{}, err
	}
	var attachment Attachment
	var encoded string
	switch {
	case len(rm.Attachments.Files) > 0:
		file := rm.Attachments.Files[0]
		attachment, encoded = file.attachment(), file.ContentBase64
	case len(rm.Attachments.Items) > 0:
		item := rm.Attachments.Items[0]
		attachment = item.attachment()
		if _, encoded = item.item(); encoded == "" {
			return Attachment{}, fmt.Errorf("exchange returned no MIME content for attached item %q", item.Name)
		}
	default:
		return Attachment{}, errors.New("attachment not found")
	}
	content, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(encoded), ""))
	if err != nil {
		return Attachment{}, fmt.Errorf("decode attachment %q: %w", attachment.Name, err)
	}
	if len(content) > MaxMailAttachmentBytes {
		return Attachment{}, fmt.Errorf("attachment %q exceeds %d MiB", attachment.Name, MaxMailAttachmentBytes>>20)
	}
	attachment.Content = content
	return attachment, nil
}

type attachmentFileXML struct {
	AttachmentID struct {
		ID string `xml:"Id,attr"`
	} `xml:"AttachmentId"`
	Name           string `xml:"Name"`
	ContentType    string `xml:"ContentType"`
	Size           int    `xml:"Size"`
	ContentBase64  string `xml:"Content"`
	IsContactPhoto bool   `xml:"IsContactPhoto"`
	IsInline       bool   `xml:"IsInline"`
}

func (f attachmentFileXML) attachment() Attachment {
	return Attachment{ID: f.AttachmentID.ID, Kind: AttachmentFile, Name: f.Name, ContentType: f.ContentType, Size: f.Size, IsInline: f.IsInline}
}

type attachmentItemXML struct {
	AttachmentID struct {
		ID string `xml:"Id,attr"`
	} `xml:"AttachmentId"`
	Name     string `xml:"Name"`
	Size     int    `xml:"Size"`
	IsInline bool   `xml:"IsInline"`
	// Other collects the remaining elements; in a GetAttachment response one
	// of them is the attached Message, CalendarItem, Contact, and so on,
	// with its MimeContent.
	Other []struct {
		XMLName     xml.Name
		MimeContent string `xml:"MimeContent"`
	} `xml:",any"`
}

// itemFormats gives the file extension and content type of an attached
// item's MIME content by its element name; anything else is a message.
var itemFormats = map[string][2]string{
	"CalendarItem": {".ics", "text/calendar"},
	"Contact":      {".vcf", "text/vcard"},
}

func (i attachmentItemXML) attachment() Attachment {
	format := [2]string{".eml", "message/rfc822"}
	if element, _ := i.item(); element != "" {
		if known, ok := itemFormats[element]; ok {
			format = known
		}
	}
	name := strings.TrimSpace(i.Name)
	if name == "" {
		name = "attached item"
	}
	if !strings.HasSuffix(strings.ToLower(name), format[0]) {
		name += format[0]
	}
	return Attachment{ID: i.AttachmentID.ID, Kind: AttachmentItem, Name: name, ContentType: format[1], Size: i.Size, IsInline: i.IsInline}
}

// item returns the element name and MIME content of the attached item.
func (i attachmentItemXML) item() (string, string) {
	for _, element := range i.Other {
		if strings.TrimSpace(element.MimeContent) != "" {
			return element.XMLName.Local, element.MimeContent
		}
	}
	return "", ""
}

type attachmentListEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message struct {
					ResponseClass string `xml:"ResponseClass,attr"`
					MessageText   string `xml:"MessageText"`
					ResponseCode  string `xml:"ResponseCode"`
					Items         struct {
						// Any element: meeting messages and calendar items
						// have attachments too.
						Messages []struct {
							HasAttachments bool `xml:"HasAttachments"`
							Attachments    struct {
								Files []attachmentFileXML `xml:"FileAttachment"`
								Items []attachmentItemXML `xml:"ItemAttachment"`
							} `xml:"Attachments"`
						} `xml:",any"`
					} `xml:"Items"`
				} `xml:"GetItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"GetItemResponse"`
	} `xml:"Body"`
}

type getAttachmentEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message struct {
					ResponseClass string `xml:"ResponseClass,attr"`
					MessageText   string `xml:"MessageText"`
					ResponseCode  string `xml:"ResponseCode"`
					Attachments   struct {
						Files []attachmentFileXML `xml:"FileAttachment"`
						Items []attachmentItemXML `xml:"ItemAttachment"`
					} `xml:"Attachments"`
				} `xml:"GetAttachmentResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"GetAttachmentResponse"`
	} `xml:"Body"`
}
