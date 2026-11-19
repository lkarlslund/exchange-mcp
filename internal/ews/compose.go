package ews

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Compose modes. A reply, reply-all, or forward is built by Exchange from the
// original message, so it keeps the conversation thread, quotes the original,
// and gets its RE: or FW: subject and its recipients from it.
const (
	ComposeNew      = "new"
	ComposeReply    = "reply"
	ComposeReplyAll = "reply_all"
	ComposeForward  = "forward"
)

var composeElements = map[string]string{
	ComposeReply: "ReplyToItem", ComposeReplyAll: "ReplyAllToItem", ComposeForward: "ForwardItem",
}

// Compose describes a message to send or save as a draft.
type Compose struct {
	Mode string
	// ReferenceID is the message a reply or forward answers. Exchange 2019
	// also wants its change key, which is read when ReferenceChangeKey is
	// empty.
	ReferenceID        string
	ReferenceChangeKey string
	// To and CC are the recipients of a new message or a forward; on a
	// reply they are added to the ones Exchange takes from the original.
	To, CC []string
	// Subject is only used by a new message.
	Subject     string
	Body        string
	Attachments []OutboundAttachment
	// Draft saves the message in Drafts instead of sending it.
	Draft bool
}

func (m Compose) validate() error {
	switch m.Mode {
	case ComposeNew:
		if len(m.To) == 0 || strings.TrimSpace(m.Subject) == "" {
			return errors.New("a new message needs recipients and a subject")
		}
	case ComposeReply, ComposeReplyAll, ComposeForward:
		if strings.TrimSpace(m.ReferenceID) == "" {
			return fmt.Errorf("a %s needs the message it answers", m.Mode)
		}
		if m.Subject != "" {
			return fmt.Errorf("a %s takes its subject from the original message", m.Mode)
		}
		if m.Mode == ComposeForward && len(m.To) == 0 {
			return errors.New("a forward needs recipients")
		}
	default:
		return fmt.Errorf("unknown compose mode %q", m.Mode)
	}
	return nil
}

// itemXML writes the item CreateItem creates, with elements in schema order.
func (m Compose) itemXML() string {
	if m.Mode == ComposeNew {
		return `<t:Message><t:Subject>` + escape(m.Subject) + `</t:Subject><t:Body BodyType="Text">` + escape(m.Body) + `</t:Body>` +
			mailboxesXML("ToRecipients", m.To) + mailboxesXML("CcRecipients", m.CC) + `</t:Message>`
	}
	element := composeElements[m.Mode]
	return `<t:` + element + `>` + mailboxesXML("ToRecipients", m.To) + mailboxesXML("CcRecipients", m.CC) +
		`<t:ReferenceItemId Id="` + escape(m.ReferenceID) + `" ChangeKey="` + escape(m.ReferenceChangeKey) + `"/><t:NewBodyContent BodyType="Text">` + escape(m.Body) + `</t:NewBodyContent></t:` + element + `>`
}

// ComposeMail sends a message, or saves it in Drafts when m.Draft is set,
// and returns the ID of the draft or, when Exchange reports it, the sent
// message. Attachments go on a draft first, which is then sent; a draft that
// fails to send is deleted.
func (c *Client) ComposeMail(ctx context.Context, m Compose) (_ string, resultErr error) {
	if err := m.validate(); err != nil {
		return "", err
	}
	if m.Mode != ComposeNew && m.ReferenceChangeKey == "" {
		key, err := c.currentChangeKey(ctx, m.ReferenceID)
		if err != nil {
			return "", fmt.Errorf("read the original message: %w", err)
		}
		m.ReferenceChangeKey = key
	}
	if !m.Draft && len(m.Attachments) == 0 {
		id, _, err := c.createComposed(ctx, m, "SendAndSaveCopy", "sentitems")
		return id, err
	}
	draftID, changeKey, err := c.createComposed(ctx, m, "SaveOnly", "drafts")
	if err != nil {
		return "", err
	}
	if draftID == "" {
		return "", errors.New("exchange did not return the draft message ID")
	}
	keep := m.Draft
	defer func() {
		if keep {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if cleanupErr := c.deleteItem(cleanupCtx, draftID, "HardDelete"); cleanupErr != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("discard unsent draft: %w", cleanupErr))
		}
	}()
	if len(m.Attachments) > 0 {
		if draftID, changeKey, err = c.createMailAttachments(ctx, draftID, changeKey, m.Attachments); err != nil {
			return "", err
		}
	}
	if m.Draft {
		return draftID, nil
	}
	if err := c.sendDraft(ctx, draftID, changeKey); err != nil {
		return "", err
	}
	keep = true
	return "", nil
}

func (c *Client) createComposed(ctx context.Context, m Compose, disposition, folder string) (string, string, error) {
	body := `<m:CreateItem MessageDisposition="` + disposition + `"><m:SavedItemFolderId><t:DistinguishedFolderId Id="` + folder + `"/></m:SavedItemFolderId>` +
		`<m:Items>` + m.itemXML() + `</m:Items></m:CreateItem>`
	var result createItemEnvelope
	if err := c.do(ctx, "CreateItem", body, &result); err != nil {
		return "", "", err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return "", "", err
	}
	if len(rm.Items.Messages) == 0 {
		return "", "", nil // Exchange may omit the ID for SendAndSaveCopy.
	}
	return rm.Items.Messages[0].ItemID.ID, rm.Items.Messages[0].ItemID.ChangeKey, nil
}
