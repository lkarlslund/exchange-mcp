package ews

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
	"time"
)

type OutboundAttachment struct {
	Name        string
	ContentType string
	Content     []byte
}

func (c *Client) SendMail(ctx context.Context, to, cc []string, subject, textBody string, attachments []OutboundAttachment) (string, error) {
	if len(to) == 0 {
		return "", errors.New("at least one recipient is required")
	}
	if len(attachments) > 0 {
		return c.sendMailWithAttachments(ctx, to, cc, subject, textBody, attachments)
	}
	body := `<m:CreateItem MessageDisposition="SendAndSaveCopy"><m:SavedItemFolderId>` +
		`<t:DistinguishedFolderId Id="sentitems"/></m:SavedItemFolderId><m:Items><t:Message>` +
		`<t:Subject>` + escape(subject) + `</t:Subject><t:Body BodyType="Text">` + escape(textBody) + `</t:Body>` +
		mailboxesXML("ToRecipients", to) + mailboxesXML("CcRecipients", cc) +
		`</t:Message></m:Items></m:CreateItem>`
	var result createItemEnvelope
	if err := c.do(ctx, "CreateItem", body, &result); err != nil {
		return "", err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return "", err
	}
	if len(rm.Items.Messages) > 0 {
		return rm.Items.Messages[0].ItemID.ID, nil
	}
	return "", nil // Exchange may omit the ID for SendAndSaveCopy.
}

func (c *Client) sendMailWithAttachments(ctx context.Context, to, cc []string, subject, textBody string, attachments []OutboundAttachment) (_ string, resultErr error) {
	draftID, changeKey, err := c.createMailDraft(ctx, to, cc, subject, textBody)
	if err != nil {
		return "", err
	}
	sent := false
	defer func() {
		if sent {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if cleanupErr := c.deleteItem(cleanupCtx, draftID, "HardDelete"); cleanupErr != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("discard unsent draft: %w", cleanupErr))
		}
	}()

	draftID, changeKey, err = c.createMailAttachments(ctx, draftID, changeKey, attachments)
	if err != nil {
		return "", err
	}
	if err := c.sendDraft(ctx, draftID, changeKey); err != nil {
		return "", err
	}
	sent = true
	return "", nil
}

func (c *Client) createMailDraft(ctx context.Context, to, cc []string, subject, textBody string) (string, string, error) {
	body := `<m:CreateItem MessageDisposition="SaveOnly"><m:SavedItemFolderId>` +
		`<t:DistinguishedFolderId Id="drafts"/></m:SavedItemFolderId><m:Items><t:Message>` +
		`<t:Subject>` + escape(subject) + `</t:Subject><t:Body BodyType="Text">` + escape(textBody) + `</t:Body>` +
		mailboxesXML("ToRecipients", to) + mailboxesXML("CcRecipients", cc) +
		`</t:Message></m:Items></m:CreateItem>`
	var result createItemEnvelope
	if err := c.do(ctx, "CreateItem", body, &result); err != nil {
		return "", "", err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return "", "", err
	}
	if len(rm.Items.Messages) == 0 || rm.Items.Messages[0].ItemID.ID == "" {
		return "", "", errors.New("exchange did not return the draft message ID")
	}
	itemID := rm.Items.Messages[0].ItemID
	return itemID.ID, itemID.ChangeKey, nil
}

func (c *Client) createMailAttachments(ctx context.Context, draftID, changeKey string, attachments []OutboundAttachment) (string, string, error) {
	var files strings.Builder
	for _, attachment := range attachments {
		if strings.TrimSpace(attachment.Name) == "" {
			return "", "", errors.New("mail attachments require a name")
		}
		contentType := strings.TrimSpace(attachment.ContentType)
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		files.WriteString(`<t:FileAttachment><t:Name>` + escape(attachment.Name) + `</t:Name><t:ContentType>` + escape(contentType) + `</t:ContentType><t:Content>` + base64.StdEncoding.EncodeToString(attachment.Content) + `</t:Content></t:FileAttachment>`)
	}
	parent := `<m:ParentItemId Id="` + escape(draftID) + `"`
	if changeKey != "" {
		parent += ` ChangeKey="` + escape(changeKey) + `"`
	}
	body := `<m:CreateAttachment>` + parent + `/><m:Attachments>` + files.String() + `</m:Attachments></m:CreateAttachment>`
	var result createMailAttachmentsEnvelope
	if err := c.do(ctx, "CreateAttachment", body, &result); err != nil {
		return "", "", err
	}
	responseMessages := result.Body.Response.ResponseMessages.Messages
	if len(responseMessages) == 0 {
		return "", "", errors.New("exchange did not return attachment metadata")
	}
	for _, responseMessage := range responseMessages {
		if err := responseError(responseMessage.ResponseClass, responseMessage.ResponseCode, responseMessage.MessageText); err != nil {
			return "", "", err
		}
		if len(responseMessage.Attachments.Files) == 0 {
			return "", "", errors.New("exchange did not return attachment metadata")
		}
		for _, file := range responseMessage.Attachments.Files {
			root := file.AttachmentID
			if root.RootItemID != "" {
				draftID = root.RootItemID
			}
			if root.RootItemChangeKey != "" {
				changeKey = root.RootItemChangeKey
			}
		}
	}
	return draftID, changeKey, nil
}

func (c *Client) sendDraft(ctx context.Context, draftID, changeKey string) error {
	item := `<t:ItemId Id="` + escape(draftID) + `"`
	if changeKey != "" {
		item += ` ChangeKey="` + escape(changeKey) + `"`
	}
	body := `<m:SendItem SaveItemToFolder="true"><m:ItemIds>` + item + `/></m:ItemIds><m:SavedItemFolderId><t:DistinguishedFolderId Id="sentitems"/></m:SavedItemFolderId></m:SendItem>`
	var result sendItemEnvelope
	if err := c.do(ctx, "SendItem", body, &result); err != nil {
		return err
	}
	rm := result.Body.Response.ResponseMessages.Message
	return responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText)
}

func (c *Client) SetMessageRead(ctx context.Context, id string, isRead bool) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("message ID is required")
	}
	changeKey, err := c.currentChangeKey(ctx, id)
	if err != nil {
		return err
	}
	body := `<m:UpdateItem ConflictResolution="AutoResolve" MessageDisposition="SaveOnly">` +
		`<m:ItemChanges><t:ItemChange><t:ItemId Id="` + escape(id) + `" ChangeKey="` + escape(changeKey) + `"/><t:Updates>` +
		`<t:SetItemField><t:FieldURI FieldURI="message:IsRead"/><t:Message><t:IsRead>` +
		fmt.Sprintf("%t", isRead) + `</t:IsRead></t:Message></t:SetItemField>` +
		`</t:Updates></t:ItemChange></m:ItemChanges></m:UpdateItem>`
	var result updateItemEnvelope
	if err := c.do(ctx, "UpdateItem", body, &result); err != nil {
		return err
	}
	rm := result.Body.Response.ResponseMessages.Message
	return responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText)
}

func (c *Client) MoveMessage(ctx context.Context, id, destination string) (string, error) {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(destination) == "" {
		return "", errors.New("message ID and destination are required")
	}
	folder, err := mailFolderXML(destination, "")
	if err != nil {
		return "", err
	}
	body := `<m:MoveItem><m:ToFolderId>` + folder + `</m:ToFolderId>` +
		`<m:ItemIds><t:ItemId Id="` + escape(id) + `"/></m:ItemIds></m:MoveItem>`
	var result moveItemEnvelope
	if err := c.do(ctx, "MoveItem", body, &result); err != nil {
		return "", err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return "", err
	}
	if len(rm.Items.Messages) == 0 {
		return "", nil
	}
	return rm.Items.Messages[0].ItemID.ID, nil
}

func (c *Client) DeleteMessage(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("message ID is required")
	}
	return c.deleteItem(ctx, id, "MoveToDeletedItems")
}

func (c *Client) deleteItem(ctx context.Context, id, deleteType string) error {
	body := `<m:DeleteItem DeleteType="` + deleteType + `"><m:ItemIds><t:ItemId Id="` + escape(id) + `"/></m:ItemIds></m:DeleteItem>`
	var result deleteItemEnvelope
	if err := c.do(ctx, "DeleteItem", body, &result); err != nil {
		return err
	}
	rm := result.Body.Response.ResponseMessages.Message
	return responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText)
}

// currentChangeKey reads an item's current change key. Exchange refuses an
// UpdateItem without one (ErrorChangeKeyRequiredForWriteOperations), so an
// update that was not handed a key reads it first.
func (c *Client) currentChangeKey(ctx context.Context, id string) (string, error) {
	body := `<m:GetItem><m:ItemShape><t:BaseShape>IdOnly</t:BaseShape></m:ItemShape><m:ItemIds><t:ItemId Id="` + escape(id) + `"/></m:ItemIds></m:GetItem>`
	var result struct {
		Messages []struct {
			ResponseClass string `xml:"ResponseClass,attr"`
			MessageText   string `xml:"MessageText"`
			ResponseCode  string `xml:"ResponseCode"`
			Items         struct {
				Items []struct {
					ItemID struct {
						ChangeKey string `xml:"ChangeKey,attr"`
					} `xml:"ItemId"`
				} `xml:",any"`
			} `xml:"Items"`
		} `xml:"Body>GetItemResponse>ResponseMessages>GetItemResponseMessage"`
	}
	if err := c.do(ctx, "GetItem", body, &result); err != nil {
		return "", err
	}
	if len(result.Messages) != 1 {
		return "", errors.New("exchange did not answer the change key read")
	}
	message := result.Messages[0]
	if err := responseError(message.ResponseClass, message.ResponseCode, message.MessageText); err != nil {
		return "", err
	}
	if len(message.Items.Items) == 0 || message.Items.Items[0].ItemID.ChangeKey == "" {
		return "", errors.New("exchange did not return the item's change key")
	}
	return message.Items.Items[0].ItemID.ChangeKey, nil
}

func mailboxesXML(element string, addresses []string) string {
	if len(addresses) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<t:" + element + ">")
	for _, address := range addresses {
		if strings.TrimSpace(address) == "" {
			continue
		}
		b.WriteString("<t:Mailbox><t:EmailAddress>" + escape(address) + "</t:EmailAddress></t:Mailbox>")
	}
	b.WriteString("</t:" + element + ">")
	return b.String()
}

type mutationResponse struct {
	ResponseClass string `xml:"ResponseClass,attr"`
	MessageText   string `xml:"MessageText"`
	ResponseCode  string `xml:"ResponseCode"`
	Items         struct {
		Messages []ewsMessage `xml:"Message"`
	} `xml:"Items"`
}

type createItemEnvelope struct {
	XMLName xml.Name `xml:"Envelope"`
	Body    struct {
		Response struct {
			ResponseMessages struct {
				Message mutationResponse `xml:"CreateItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"CreateItemResponse"`
	} `xml:"Body"`
}
type updateItemEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message mutationResponse `xml:"UpdateItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"UpdateItemResponse"`
	} `xml:"Body"`
}
type moveItemEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message mutationResponse `xml:"MoveItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"MoveItemResponse"`
	} `xml:"Body"`
}
type deleteItemEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message mutationResponse `xml:"DeleteItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"DeleteItemResponse"`
	} `xml:"Body"`
}

type createMailAttachmentsEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Messages []struct {
					ResponseClass string `xml:"ResponseClass,attr"`
					MessageText   string `xml:"MessageText"`
					ResponseCode  string `xml:"ResponseCode"`
					Attachments   struct {
						Files []struct {
							AttachmentID struct {
								ID                string `xml:"Id,attr"`
								RootItemID        string `xml:"RootItemId,attr"`
								RootItemChangeKey string `xml:"RootItemChangeKey,attr"`
							} `xml:"AttachmentId"`
						} `xml:"FileAttachment"`
					} `xml:"Attachments"`
				} `xml:"CreateAttachmentResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"CreateAttachmentResponse"`
	} `xml:"Body"`
}

type sendItemEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message mutationResponse `xml:"SendItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"SendItemResponse"`
	} `xml:"Body"`
}
