package ews

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
)

func (c *Client) SendMail(ctx context.Context, to, cc []string, subject, textBody string) (string, error) {
	if len(to) == 0 {
		return "", errors.New("at least one recipient is required")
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

func (c *Client) SetMessageRead(ctx context.Context, id string, isRead bool) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("message ID is required")
	}
	body := `<m:UpdateItem ConflictResolution="AutoResolve" MessageDisposition="SaveOnly">` +
		`<m:ItemChanges><t:ItemChange><t:ItemId Id="` + escape(id) + `"/><t:Updates>` +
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
	body := `<m:DeleteItem DeleteType="MoveToDeletedItems"><m:ItemIds><t:ItemId Id="` +
		escape(id) + `"/></m:ItemIds></m:DeleteItem>`
	var result deleteItemEnvelope
	if err := c.do(ctx, "DeleteItem", body, &result); err != nil {
		return err
	}
	rm := result.Body.Response.ResponseMessages.Message
	return responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText)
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
