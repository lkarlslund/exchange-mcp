package ews

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

const MaxMailAttachmentBytes = 25 << 20

type Attachment struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"content_type,omitempty"`
	Size        int    `json:"size,omitempty"`
	Content     []byte `json:"-"`
}

func (c *Client) ListAttachments(ctx context.Context, messageID string) ([]Attachment, error) {
	if strings.TrimSpace(messageID) == "" {
		return nil, errors.New("message ID is required")
	}
	body := `<m:GetItem><m:ItemShape><t:BaseShape>IdOnly</t:BaseShape><t:AdditionalProperties>` +
		`<t:FieldURI FieldURI="item:Attachments"/></t:AdditionalProperties></m:ItemShape>` +
		`<m:ItemIds><t:ItemId Id="` + escape(messageID) + `"/></m:ItemIds></m:GetItem>`
	var result attachmentListEnvelope
	if err := c.do(ctx, "GetItem", body, &result); err != nil {
		return nil, err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return nil, err
	}
	if len(rm.Items.Messages) == 0 {
		return nil, nil
	}
	files := rm.Items.Messages[0].Attachments.Files
	out := make([]Attachment, 0, len(files))
	for _, file := range files {
		out = append(out, file.attachment())
	}
	return out, nil
}

func (c *Client) GetAttachment(ctx context.Context, attachmentID string) (Attachment, error) {
	if strings.TrimSpace(attachmentID) == "" {
		return Attachment{}, errors.New("attachment ID is required")
	}
	body := `<m:GetAttachment><m:AttachmentShape/><m:AttachmentIds><t:AttachmentId Id="` +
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
	if len(rm.Attachments.Files) == 0 {
		return Attachment{}, errors.New("file attachment not found")
	}
	file := rm.Attachments.Files[0]
	content, err := base64.StdEncoding.DecodeString(strings.TrimSpace(file.ContentBase64))
	if err != nil {
		return Attachment{}, fmt.Errorf("decode attachment %q: %w", file.Name, err)
	}
	if len(content) > MaxMailAttachmentBytes {
		return Attachment{}, fmt.Errorf("attachment %q exceeds %d MiB", file.Name, MaxMailAttachmentBytes>>20)
	}
	attachment := file.attachment()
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
}

func (f attachmentFileXML) attachment() Attachment {
	return Attachment{ID: f.AttachmentID.ID, Name: f.Name, ContentType: f.ContentType, Size: f.Size}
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
						Messages []struct {
							Attachments struct {
								Files []attachmentFileXML `xml:"FileAttachment"`
							} `xml:"Attachments"`
						} `xml:"Message"`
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
					} `xml:"Attachments"`
				} `xml:"GetAttachmentResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"GetAttachmentResponse"`
	} `xml:"Body"`
}
