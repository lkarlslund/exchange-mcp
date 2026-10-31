package ews

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// InboxRule is a server-side Inbox rule as GetInboxRules reports it. The same
// type carries a caller's rule into UpdateInboxRules, so the XML tags decode the
// EWS response and ruleXML writes the request in schema order.
type InboxRule struct {
	ID             string          `json:"rule_id,omitempty" xml:"RuleId"`
	DisplayName    string          `json:"display_name" xml:"DisplayName"`
	Priority       int             `json:"priority" xml:"Priority"`
	IsEnabled      bool            `json:"is_enabled" xml:"IsEnabled"`
	IsNotSupported bool            `json:"is_not_supported,omitempty" xml:"IsNotSupported"`
	IsInError      bool            `json:"is_in_error,omitempty" xml:"IsInError"`
	Conditions     *RulePredicates `json:"conditions,omitempty" xml:"Conditions"`
	Exceptions     *RulePredicates `json:"exceptions,omitempty" xml:"Exceptions"`
	Actions        *RuleActions    `json:"actions,omitempty" xml:"Actions"`
	// Unmodeled names elements Exchange returned that this server does not
	// understand. Writing such a rule back would silently drop them.
	Unmodeled []string `json:"unmodeled_elements,omitempty" xml:"-"`
}

// RulePredicates is the EWS RulePredicatesType, used for both conditions and
// exceptions. All listed predicates must match; a list predicate matches when
// any of its values does.
type RulePredicates struct {
	Categories                   []string        `json:"categories,omitempty" xml:"Categories>String"`
	ContainsBodyStrings          []string        `json:"contains_body_strings,omitempty" xml:"ContainsBodyStrings>String"`
	ContainsHeaderStrings        []string        `json:"contains_header_strings,omitempty" xml:"ContainsHeaderStrings>String"`
	ContainsRecipientStrings     []string        `json:"contains_recipient_strings,omitempty" xml:"ContainsRecipientStrings>String"`
	ContainsSenderStrings        []string        `json:"contains_sender_strings,omitempty" xml:"ContainsSenderStrings>String"`
	ContainsSubjectOrBodyStrings []string        `json:"contains_subject_or_body_strings,omitempty" xml:"ContainsSubjectOrBodyStrings>String"`
	ContainsSubjectStrings       []string        `json:"contains_subject_strings,omitempty" xml:"ContainsSubjectStrings>String"`
	FlaggedForAction             string          `json:"flagged_for_action,omitempty" xml:"FlaggedForAction" jsonschema:"One of Any, Call, DoNotForward, FollowUp, FYI, Forward, NoResponseNecessary, Read, Reply, ReplyToAll, Review"`
	FromAddresses                []RuleAddress   `json:"from_addresses,omitempty" xml:"FromAddresses>Address"`
	FromConnectedAccounts        []string        `json:"from_connected_accounts,omitempty" xml:"FromConnectedAccounts>String"`
	HasAttachments               bool            `json:"has_attachments,omitempty" xml:"HasAttachments"`
	Importance                   string          `json:"importance,omitempty" xml:"Importance" jsonschema:"One of Low, Normal, High"`
	IsApprovalRequest            bool            `json:"is_approval_request,omitempty" xml:"IsApprovalRequest"`
	IsAutomaticForward           bool            `json:"is_automatic_forward,omitempty" xml:"IsAutomaticForward"`
	IsAutomaticReply             bool            `json:"is_automatic_reply,omitempty" xml:"IsAutomaticReply"`
	IsEncrypted                  bool            `json:"is_encrypted,omitempty" xml:"IsEncrypted"`
	IsMeetingRequest             bool            `json:"is_meeting_request,omitempty" xml:"IsMeetingRequest"`
	IsMeetingResponse            bool            `json:"is_meeting_response,omitempty" xml:"IsMeetingResponse"`
	IsNDR                        bool            `json:"is_ndr,omitempty" xml:"IsNDR"`
	IsPermissionControlled       bool            `json:"is_permission_controlled,omitempty" xml:"IsPermissionControlled"`
	IsReadReceipt                bool            `json:"is_read_receipt,omitempty" xml:"IsReadReceipt"`
	IsSigned                     bool            `json:"is_signed,omitempty" xml:"IsSigned"`
	IsVoicemail                  bool            `json:"is_voicemail,omitempty" xml:"IsVoicemail"`
	ItemClasses                  []string        `json:"item_classes,omitempty" xml:"ItemClasses>String"`
	MessageClassifications       []string        `json:"message_classifications,omitempty" xml:"MessageClassifications>String"`
	NotSentToMe                  bool            `json:"not_sent_to_me,omitempty" xml:"NotSentToMe"`
	SentCcMe                     bool            `json:"sent_cc_me,omitempty" xml:"SentCcMe"`
	SentOnlyToMe                 bool            `json:"sent_only_to_me,omitempty" xml:"SentOnlyToMe"`
	SentToAddresses              []RuleAddress   `json:"sent_to_addresses,omitempty" xml:"SentToAddresses>Address"`
	SentToMe                     bool            `json:"sent_to_me,omitempty" xml:"SentToMe"`
	SentToOrCcMe                 bool            `json:"sent_to_or_cc_me,omitempty" xml:"SentToOrCcMe"`
	Sensitivity                  string          `json:"sensitivity,omitempty" xml:"Sensitivity" jsonschema:"One of Normal, Personal, Private, Confidential"`
	WithinDateRange              *RuleDateRange  `json:"within_date_range,omitempty" xml:"WithinDateRange"`
	WithinSizeRange              *RuleSizeRange  `json:"within_size_range,omitempty" xml:"WithinSizeRange"`
	Other                        []unknownXMLTag `json:"-" xml:",any"`
}

// RuleActions is the EWS RuleActionsType.
type RuleActions struct {
	AssignCategories                []string        `json:"assign_categories,omitempty" xml:"AssignCategories>String"`
	CopyToFolder                    *RuleFolder     `json:"copy_to_folder,omitempty" xml:"CopyToFolder"`
	Delete                          bool            `json:"delete,omitempty" xml:"Delete" jsonschema:"Move the message to Deleted Items"`
	ForwardAsAttachmentToRecipients []RuleAddress   `json:"forward_as_attachment_to_recipients,omitempty" xml:"ForwardAsAttachmentToRecipients>Address"`
	ForwardToRecipients             []RuleAddress   `json:"forward_to_recipients,omitempty" xml:"ForwardToRecipients>Address"`
	MarkImportance                  string          `json:"mark_importance,omitempty" xml:"MarkImportance" jsonschema:"One of Low, Normal, High"`
	MarkAsRead                      bool            `json:"mark_as_read,omitempty" xml:"MarkAsRead"`
	MoveToFolder                    *RuleFolder     `json:"move_to_folder,omitempty" xml:"MoveToFolder"`
	PermanentDelete                 bool            `json:"permanent_delete,omitempty" xml:"PermanentDelete" jsonschema:"Delete the message without keeping it in Deleted Items"`
	RedirectToRecipients            []RuleAddress   `json:"redirect_to_recipients,omitempty" xml:"RedirectToRecipients>Address"`
	SendSMSAlertToRecipients        []RuleAddress   `json:"send_sms_alert_to_recipients,omitempty" xml:"SendSMSAlertToRecipients>Address"`
	ServerReplyWithMessage          *RuleItemID     `json:"server_reply_with_message,omitempty" xml:"ServerReplyWithMessage" jsonschema:"Template message the server replies with; reported and preserved, not created by this tool"`
	StopProcessingRules             bool            `json:"stop_processing_rules,omitempty" xml:"StopProcessingRules"`
	Other                           []unknownXMLTag `json:"-" xml:",any"`
}

type RuleAddress struct {
	Email       string `json:"email" xml:"EmailAddress"`
	Name        string `json:"name,omitempty" xml:"Name"`
	RoutingType string `json:"routing_type,omitempty" xml:"RoutingType" jsonschema:"Address routing type such as SMTP or EX; defaults to SMTP"`
}

// RuleFolder names a rule's target folder. Folder holds a canonical folder
// name such as junkemail or an opaque EWS folder ID; the tools layer swaps the
// ID for a compact folder_ref in both directions.
type RuleFolder struct {
	Folder      string `json:"folder" jsonschema:"Canonical folder name such as junkemail, or a compact folder_ref"`
	DisplayName string `json:"display_name,omitempty" jsonschema:"Folder display name; reported only"`
}

func (f *RuleFolder) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	var target struct {
		FolderID struct {
			ID string `xml:"Id,attr"`
		} `xml:"FolderId"`
		Distinguished struct {
			ID string `xml:"Id,attr"`
		} `xml:"DistinguishedFolderId"`
	}
	if err := d.DecodeElement(&target, &start); err != nil {
		return err
	}
	f.Folder = target.FolderID.ID
	if f.Folder == "" {
		f.Folder = target.Distinguished.ID
	}
	return nil
}

type RuleItemID struct {
	ID        string `json:"id" xml:"Id,attr"`
	ChangeKey string `json:"change_key,omitempty" xml:"ChangeKey,attr"`
}

type RuleDateRange struct {
	Start string `json:"start,omitempty" xml:"StartDateTime" jsonschema:"RFC3339 timestamp"`
	End   string `json:"end,omitempty" xml:"EndDateTime" jsonschema:"RFC3339 timestamp"`
}

type RuleSizeRange struct {
	MinimumKB *int `json:"minimum_kb,omitempty" xml:"MinimumSize"`
	MaximumKB *int `json:"maximum_kb,omitempty" xml:"MaximumSize"`
}

type unknownXMLTag struct {
	XMLName xml.Name
}

type InboxRules struct {
	// OutlookRuleBlobExists reports that Outlook keeps its own copy of the
	// rules. Exchange refuses UpdateInboxRules until that blob is removed.
	OutlookRuleBlobExists bool
	Rules                 []InboxRule
}

// ErrOutlookRuleBlobExists is returned by UpdateInboxRules when Exchange
// refuses a change because Outlook's rule blob is present.
var ErrOutlookRuleBlobExists = errors.New("the mailbox holds an Outlook rule blob; Exchange changes rules only after removing it, which deletes rules that exist only in Outlook on the client")

// RuleOperation is one entry of an UpdateInboxRules request. Exactly one of
// Create, Set, or DeleteID applies.
type RuleOperation struct {
	Create   *InboxRule
	Set      *InboxRule
	DeleteID string
}

func (c *Client) GetInboxRules(ctx context.Context) (InboxRules, error) {
	body := `<m:GetInboxRules>` + c.mailboxSMTPXML() + `</m:GetInboxRules>`
	var result getInboxRulesEnvelope
	if err := c.do(ctx, "GetInboxRules", body, &result); err != nil {
		return InboxRules{}, err
	}
	response := result.Body.Response
	if err := responseError(response.ResponseClass, response.ResponseCode, response.MessageText); err != nil {
		return InboxRules{}, err
	}
	rules := response.InboxRules.Rules
	for i := range rules {
		rules[i].Unmodeled = unmodeledRuleElements(rules[i])
	}
	return InboxRules{OutlookRuleBlobExists: response.OutlookRuleBlobExists, Rules: rules}, nil
}

func (c *Client) UpdateInboxRules(ctx context.Context, operations []RuleOperation, removeOutlookRuleBlob bool) error {
	if len(operations) == 0 {
		return errors.New("at least one rule operation is required")
	}
	var ops strings.Builder
	for i, operation := range operations {
		switch {
		case operation.Create != nil:
			rule, err := ruleXML(*operation.Create, false)
			if err != nil {
				return err
			}
			ops.WriteString(`<t:CreateRuleOperation>` + rule + `</t:CreateRuleOperation>`)
		case operation.Set != nil:
			if strings.TrimSpace(operation.Set.ID) == "" {
				return errors.New("updating a rule requires its rule_id")
			}
			rule, err := ruleXML(*operation.Set, true)
			if err != nil {
				return err
			}
			ops.WriteString(`<t:SetRuleOperation>` + rule + `</t:SetRuleOperation>`)
		case strings.TrimSpace(operation.DeleteID) != "":
			ops.WriteString(`<t:DeleteRuleOperation><t:RuleId>` + escape(operation.DeleteID) + `</t:RuleId></t:DeleteRuleOperation>`)
		default:
			return fmt.Errorf("rule operation %d is empty", i)
		}
	}
	body := `<m:UpdateInboxRules>` + c.mailboxSMTPXML() +
		`<m:RemoveOutlookRuleBlob>` + strconv.FormatBool(removeOutlookRuleBlob) + `</m:RemoveOutlookRuleBlob>` +
		`<m:Operations>` + ops.String() + `</m:Operations></m:UpdateInboxRules>`
	var result updateInboxRulesEnvelope
	if err := c.do(ctx, "UpdateInboxRules", body, &result); err != nil {
		return err
	}
	response := result.Body.Response
	if response.ResponseCode == "ErrorOutlookRuleBlobExists" {
		return ErrOutlookRuleBlobExists
	}
	if err := responseError(response.ResponseClass, response.ResponseCode, response.MessageText); err != nil {
		return errors.Join(err, ruleOperationErrors(response.RuleOperationErrors.Errors))
	}
	return nil
}

// FolderDisplayNames maps each opaque folder ID to its display name. Folders
// that cannot be read, such as a deleted rule target, are left out.
func (c *Client) FolderDisplayNames(ctx context.Context, ids []string) (map[string]string, error) {
	names := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return names, nil
	}
	var folders strings.Builder
	for _, id := range ids {
		folders.WriteString(`<t:FolderId Id="` + escape(id) + `"/>`)
	}
	body := `<m:GetFolder><m:FolderShape><t:BaseShape>IdOnly</t:BaseShape><t:AdditionalProperties>` +
		`<t:FieldURI FieldURI="folder:DisplayName"/></t:AdditionalProperties></m:FolderShape>` +
		`<m:FolderIds>` + folders.String() + `</m:FolderIds></m:GetFolder>`
	var result getFolderNamesEnvelope
	if err := c.do(ctx, "GetFolder", body, &result); err != nil {
		return nil, err
	}
	// Exchange answers in request order, one message per requested folder.
	for i, message := range result.Body.Response.ResponseMessages.Messages {
		if i >= len(ids) || message.ResponseClass != "Success" || len(message.Folders.Items) == 0 {
			continue
		}
		names[ids[i]] = message.Folders.Items[0].DisplayName
	}
	return names, nil
}

func (c *Client) mailboxSMTPXML() string {
	if c.mailbox == "" {
		return ""
	}
	return `<m:MailboxSmtpAddress>` + escape(c.mailbox) + `</m:MailboxSmtpAddress>`
}

func unmodeledRuleElements(rule InboxRule) []string {
	var names []string
	add := func(section string, tags []unknownXMLTag) {
		for _, tag := range tags {
			names = append(names, section+"."+tag.XMLName.Local)
		}
	}
	if rule.Conditions != nil {
		add("conditions", rule.Conditions.Other)
	}
	if rule.Exceptions != nil {
		add("exceptions", rule.Exceptions.Other)
	}
	if rule.Actions != nil {
		add("actions", rule.Actions.Other)
	}
	return names
}

func ruleOperationErrors(errs []ruleOperationErrorXML) error {
	var out []error
	for _, operation := range errs {
		for _, validation := range operation.ValidationErrors {
			detail := validation.ErrorCode + ": " + validation.ErrorMessage
			if validation.FieldURI != "" {
				detail = validation.FieldURI + " " + detail
			}
			if validation.FieldValue != "" {
				detail += fmt.Sprintf(" (value %q)", validation.FieldValue)
			}
			out = append(out, fmt.Errorf("rule operation %d: %s", operation.OperationIndex, detail))
		}
	}
	return errors.Join(out...)
}

// ruleXML writes a t:Rule element. RuleType and its predicate and action types
// are xs:sequence types, so element order follows the EWS schema exactly.
func ruleXML(rule InboxRule, includeID bool) (string, error) {
	if strings.TrimSpace(rule.DisplayName) == "" {
		return "", errors.New("a rule requires display_name")
	}
	if rule.Priority < 1 {
		return "", errors.New("rule priority must be 1 or greater")
	}
	if unmodeled := unmodeledRuleElements(rule); len(unmodeled) > 0 {
		return "", fmt.Errorf("rule %q contains elements this server cannot write back (%s); replace that section or change the rule in Outlook", rule.DisplayName, strings.Join(unmodeled, ", "))
	}
	conditions, err := predicatesXML("Conditions", rule.Conditions)
	if err != nil {
		return "", fmt.Errorf("conditions: %w", err)
	}
	exceptions, err := predicatesXML("Exceptions", rule.Exceptions)
	if err != nil {
		return "", fmt.Errorf("exceptions: %w", err)
	}
	actions, err := actionsXML(rule.Actions)
	if err != nil {
		return "", fmt.Errorf("actions: %w", err)
	}
	if actions == "" {
		return "", errors.New("a rule requires at least one action")
	}
	var b strings.Builder
	b.WriteString(`<t:Rule>`)
	if includeID {
		b.WriteString(textElement("RuleId", rule.ID))
	}
	b.WriteString(textElement("DisplayName", rule.DisplayName))
	b.WriteString(textElement("Priority", strconv.Itoa(rule.Priority)))
	b.WriteString(textElement("IsEnabled", strconv.FormatBool(rule.IsEnabled)))
	b.WriteString(textElement("IsInError", strconv.FormatBool(rule.IsInError)))
	// Match the Managed API's complete rule representation, including empty
	// predicate sections. SetRuleOperation replaces a rule, not individual fields.
	if conditions == "" {
		conditions = `<t:Conditions/>`
	}
	if exceptions == "" {
		exceptions = `<t:Exceptions/>`
	}
	b.WriteString(conditions + exceptions + actions + `</t:Rule>`)
	return b.String(), nil
}

// VerifyStored checks the rule properties involved in predicate preservation
// and ordering after Exchange acknowledges a write. A successful SOAP response
// alone does not establish that Exchange retained the requested values.
func (rule InboxRule) VerifyStored(stored InboxRule) error {
	var differences []string
	if rule.Priority != stored.Priority {
		differences = append(differences, fmt.Sprintf("priority: requested %d, stored %d", rule.Priority, stored.Priority))
	}
	for _, section := range []struct {
		name      string
		want, got *RulePredicates
	}{
		{"conditions", rule.Conditions, stored.Conditions},
		{"exceptions", rule.Exceptions, stored.Exceptions},
	} {
		want, wantErr := verificationPredicatesXML(section.name, section.want)
		got, gotErr := verificationPredicatesXML(section.name, section.got)
		if wantErr != nil || gotErr != nil || want != got {
			differences = append(differences, section.name+": stored predicates differ from the requested predicates")
		}
	}
	if len(differences) > 0 {
		return fmt.Errorf("Exchange acknowledged the write, but rule %q failed readback verification (%s); the mailbox may already have changed; inspect the stored rule before retrying", stored.ID, strings.Join(differences, "; "))
	}
	return nil
}

func verificationPredicatesXML(section string, predicates *RulePredicates) (string, error) {
	if predicates == nil {
		return "", nil
	}
	p := *predicates
	// Predicate lists are alternatives; Exchange may reorder or deduplicate
	// them without changing the rule's behavior. Work on copies for comparison.
	for _, values := range []*[]string{
		&p.Categories, &p.ContainsBodyStrings, &p.ContainsHeaderStrings,
		&p.ContainsRecipientStrings, &p.ContainsSenderStrings,
		&p.ContainsSubjectOrBodyStrings, &p.ContainsSubjectStrings,
		&p.FromConnectedAccounts, &p.ItemClasses, &p.MessageClassifications,
	} {
		*values = slices.Clone(*values)
		slices.Sort(*values)
		*values = slices.Compact(*values)
	}
	// Exchange can resolve names and fill in the default SMTP routing type.
	// Those presentation changes do not change which address a predicate matches.
	normalize := func(addresses []RuleAddress) []RuleAddress {
		out := make([]RuleAddress, len(addresses))
		for i, address := range addresses {
			address.Name = ""
			address.RoutingType = strings.ToUpper(address.RoutingType)
			if address.RoutingType == "" {
				address.RoutingType = "SMTP"
			}
			if address.RoutingType == "SMTP" {
				address.Email = strings.ToLower(strings.TrimSpace(address.Email))
			}
			out[i] = address
		}
		slices.SortFunc(out, func(a, b RuleAddress) int {
			if order := strings.Compare(a.RoutingType, b.RoutingType); order != 0 {
				return order
			}
			return strings.Compare(a.Email, b.Email)
		})
		return slices.Compact(out)
	}
	p.FromAddresses = normalize(p.FromAddresses)
	p.SentToAddresses = normalize(p.SentToAddresses)
	if p.WithinDateRange != nil {
		dates := *p.WithinDateRange
		for _, bound := range []*string{&dates.Start, &dates.End} {
			if instant, err := time.Parse(time.RFC3339, *bound); err == nil {
				*bound = instant.UTC().Format(time.RFC3339Nano)
			}
		}
		p.WithinDateRange = &dates
	}
	return predicatesXML(section, &p)
}

var (
	ruleImportance  = canonicalSet("Low", "Normal", "High")
	ruleSensitivity = canonicalSet("Normal", "Personal", "Private", "Confidential")
	ruleFlagActions = canonicalSet("Any", "Call", "DoNotForward", "FollowUp", "FYI", "Forward", "NoResponseNecessary", "Read", "Reply", "ReplyToAll", "Review")
)

func predicatesXML(element string, p *RulePredicates) (string, error) {
	if p == nil {
		return "", nil
	}
	if len(p.Other) > 0 {
		return "", fmt.Errorf("unsupported element %s", p.Other[0].XMLName.Local)
	}
	var b strings.Builder
	b.WriteString(stringsElement("Categories", p.Categories))
	b.WriteString(stringsElement("ContainsBodyStrings", p.ContainsBodyStrings))
	b.WriteString(stringsElement("ContainsHeaderStrings", p.ContainsHeaderStrings))
	b.WriteString(stringsElement("ContainsRecipientStrings", p.ContainsRecipientStrings))
	b.WriteString(stringsElement("ContainsSenderStrings", p.ContainsSenderStrings))
	b.WriteString(stringsElement("ContainsSubjectOrBodyStrings", p.ContainsSubjectOrBodyStrings))
	b.WriteString(stringsElement("ContainsSubjectStrings", p.ContainsSubjectStrings))
	flag, err := enumElement("FlaggedForAction", p.FlaggedForAction, ruleFlagActions)
	if err != nil {
		return "", err
	}
	b.WriteString(flag)
	from, err := addressesElement("FromAddresses", p.FromAddresses)
	if err != nil {
		return "", err
	}
	b.WriteString(from)
	b.WriteString(stringsElement("FromConnectedAccounts", p.FromConnectedAccounts))
	b.WriteString(trueElement("HasAttachments", p.HasAttachments))
	importance, err := enumElement("Importance", p.Importance, ruleImportance)
	if err != nil {
		return "", err
	}
	b.WriteString(importance)
	b.WriteString(trueElement("IsApprovalRequest", p.IsApprovalRequest))
	b.WriteString(trueElement("IsAutomaticForward", p.IsAutomaticForward))
	b.WriteString(trueElement("IsAutomaticReply", p.IsAutomaticReply))
	b.WriteString(trueElement("IsEncrypted", p.IsEncrypted))
	b.WriteString(trueElement("IsMeetingRequest", p.IsMeetingRequest))
	b.WriteString(trueElement("IsMeetingResponse", p.IsMeetingResponse))
	b.WriteString(trueElement("IsNDR", p.IsNDR))
	b.WriteString(trueElement("IsPermissionControlled", p.IsPermissionControlled))
	b.WriteString(trueElement("IsReadReceipt", p.IsReadReceipt))
	b.WriteString(trueElement("IsSigned", p.IsSigned))
	b.WriteString(trueElement("IsVoicemail", p.IsVoicemail))
	b.WriteString(stringsElement("ItemClasses", p.ItemClasses))
	b.WriteString(stringsElement("MessageClassifications", p.MessageClassifications))
	b.WriteString(trueElement("NotSentToMe", p.NotSentToMe))
	b.WriteString(trueElement("SentCcMe", p.SentCcMe))
	b.WriteString(trueElement("SentOnlyToMe", p.SentOnlyToMe))
	sentTo, err := addressesElement("SentToAddresses", p.SentToAddresses)
	if err != nil {
		return "", err
	}
	b.WriteString(sentTo)
	b.WriteString(trueElement("SentToMe", p.SentToMe))
	b.WriteString(trueElement("SentToOrCcMe", p.SentToOrCcMe))
	sensitivity, err := enumElement("Sensitivity", p.Sensitivity, ruleSensitivity)
	if err != nil {
		return "", err
	}
	b.WriteString(sensitivity)
	dates, err := dateRangeElement(p.WithinDateRange)
	if err != nil {
		return "", err
	}
	b.WriteString(dates)
	sizes, err := sizeRangeElement(p.WithinSizeRange)
	if err != nil {
		return "", err
	}
	b.WriteString(sizes)
	if b.Len() == 0 {
		return "", nil
	}
	return `<t:` + element + `>` + b.String() + `</t:` + element + `>`, nil
}

func actionsXML(a *RuleActions) (string, error) {
	if a == nil {
		return "", nil
	}
	if len(a.Other) > 0 {
		return "", fmt.Errorf("unsupported element %s", a.Other[0].XMLName.Local)
	}
	var b strings.Builder
	b.WriteString(stringsElement("AssignCategories", a.AssignCategories))
	copyTo, err := folderElement("CopyToFolder", a.CopyToFolder)
	if err != nil {
		return "", err
	}
	b.WriteString(copyTo)
	b.WriteString(trueElement("Delete", a.Delete))
	for _, recipients := range []struct {
		name  string
		value []RuleAddress
	}{
		{"ForwardAsAttachmentToRecipients", a.ForwardAsAttachmentToRecipients},
		{"ForwardToRecipients", a.ForwardToRecipients},
	} {
		element, err := addressesElement(recipients.name, recipients.value)
		if err != nil {
			return "", err
		}
		b.WriteString(element)
	}
	importance, err := enumElement("MarkImportance", a.MarkImportance, ruleImportance)
	if err != nil {
		return "", err
	}
	b.WriteString(importance)
	b.WriteString(trueElement("MarkAsRead", a.MarkAsRead))
	moveTo, err := folderElement("MoveToFolder", a.MoveToFolder)
	if err != nil {
		return "", err
	}
	b.WriteString(moveTo)
	b.WriteString(trueElement("PermanentDelete", a.PermanentDelete))
	for _, recipients := range []struct {
		name  string
		value []RuleAddress
	}{
		{"RedirectToRecipients", a.RedirectToRecipients},
		{"SendSMSAlertToRecipients", a.SendSMSAlertToRecipients},
	} {
		element, err := addressesElement(recipients.name, recipients.value)
		if err != nil {
			return "", err
		}
		b.WriteString(element)
	}
	if reply := a.ServerReplyWithMessage; reply != nil && reply.ID != "" {
		b.WriteString(`<t:ServerReplyWithMessage Id="` + escape(reply.ID) + `"`)
		if reply.ChangeKey != "" {
			b.WriteString(` ChangeKey="` + escape(reply.ChangeKey) + `"`)
		}
		b.WriteString(`/>`)
	}
	b.WriteString(trueElement("StopProcessingRules", a.StopProcessingRules))
	if b.Len() == 0 {
		return "", nil
	}
	return `<t:Actions>` + b.String() + `</t:Actions>`, nil
}

func textElement(name, value string) string {
	return `<t:` + name + `>` + escape(value) + `</t:` + name + `>`
}

func trueElement(name string, value bool) string {
	if !value {
		return ""
	}
	return `<t:` + name + `>true</t:` + name + `>`
}

func stringsElement(name string, values []string) string {
	var b strings.Builder
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			b.WriteString(textElement("String", value))
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return `<t:` + name + `>` + b.String() + `</t:` + name + `>`
}

func addressesElement(name string, addresses []RuleAddress) (string, error) {
	var b strings.Builder
	for _, address := range addresses {
		email := strings.TrimSpace(address.Email)
		if email == "" {
			return "", fmt.Errorf("%s entries require an email address", name)
		}
		b.WriteString(`<t:Address>`)
		if address.Name != "" {
			b.WriteString(textElement("Name", address.Name))
		}
		b.WriteString(textElement("EmailAddress", email))
		if address.RoutingType != "" {
			b.WriteString(textElement("RoutingType", address.RoutingType))
		}
		b.WriteString(`</t:Address>`)
	}
	if b.Len() == 0 {
		return "", nil
	}
	return `<t:` + name + `>` + b.String() + `</t:` + name + `>`, nil
}

func folderElement(name string, folder *RuleFolder) (string, error) {
	if folder == nil {
		return "", nil
	}
	target, err := mailFolderXML(strings.TrimSpace(folder.Folder), "")
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	return `<t:` + name + `>` + target + `</t:` + name + `>`, nil
}

func enumElement(name, value string, allowed map[string]string) (string, error) {
	if value == "" {
		return "", nil
	}
	canonical, ok := allowed[strings.ToLower(value)]
	if !ok {
		return "", fmt.Errorf("%s %q is not one of %s", name, value, strings.Join(sortedValues(allowed), ", "))
	}
	return textElement(name, canonical), nil
}

func dateRangeElement(r *RuleDateRange) (string, error) {
	if r == nil || (r.Start == "" && r.End == "") {
		return "", nil
	}
	var b strings.Builder
	var start, end time.Time
	for _, bound := range []struct {
		name  string
		value string
		into  *time.Time
	}{{"StartDateTime", r.Start, &start}, {"EndDateTime", r.End, &end}} {
		if bound.value == "" {
			continue
		}
		parsed, err := time.Parse(time.RFC3339, bound.value)
		if err != nil {
			return "", fmt.Errorf("within_date_range %s must be an RFC3339 timestamp: %w", bound.name, err)
		}
		*bound.into = parsed
		b.WriteString(textElement(bound.name, bound.value))
	}
	if !start.IsZero() && !end.IsZero() && !start.Before(end) {
		return "", errors.New("within_date_range start must be before end")
	}
	return `<t:WithinDateRange>` + b.String() + `</t:WithinDateRange>`, nil
}

func sizeRangeElement(r *RuleSizeRange) (string, error) {
	if r == nil || (r.MinimumKB == nil && r.MaximumKB == nil) {
		return "", nil
	}
	var b strings.Builder
	if r.MinimumKB != nil {
		if *r.MinimumKB < 0 {
			return "", errors.New("within_size_range minimum_kb must not be negative")
		}
		b.WriteString(textElement("MinimumSize", strconv.Itoa(*r.MinimumKB)))
	}
	if r.MaximumKB != nil {
		if *r.MaximumKB < 0 || (r.MinimumKB != nil && *r.MaximumKB < *r.MinimumKB) {
			return "", errors.New("within_size_range maximum_kb must not be negative or below minimum_kb")
		}
		b.WriteString(textElement("MaximumSize", strconv.Itoa(*r.MaximumKB)))
	}
	return `<t:WithinSizeRange>` + b.String() + `</t:WithinSizeRange>`, nil
}

func canonicalSet(values ...string) map[string]string {
	set := make(map[string]string, len(values))
	for _, value := range values {
		set[strings.ToLower(value)] = value
	}
	return set
}

func sortedValues(set map[string]string) []string {
	keys := make(map[string]bool, len(set))
	for _, value := range set {
		keys[value] = true
	}
	return sortedKeys(keys)
}

type getInboxRulesEnvelope struct {
	Body struct {
		Response struct {
			ResponseClass         string `xml:"ResponseClass,attr"`
			ResponseCode          string `xml:"ResponseCode"`
			MessageText           string `xml:"MessageText"`
			OutlookRuleBlobExists bool   `xml:"OutlookRuleBlobExists"`
			InboxRules            struct {
				Rules []InboxRule `xml:"Rule"`
			} `xml:"InboxRules"`
		} `xml:"GetInboxRulesResponse"`
	} `xml:"Body"`
}

type ruleOperationErrorXML struct {
	OperationIndex   int `xml:"OperationIndex"`
	ValidationErrors []struct {
		FieldURI     string `xml:"FieldURI"`
		ErrorCode    string `xml:"ErrorCode"`
		ErrorMessage string `xml:"ErrorMessage"`
		FieldValue   string `xml:"FieldValue"`
	} `xml:"ValidationErrors>Error"`
}

type updateInboxRulesEnvelope struct {
	Body struct {
		Response struct {
			ResponseClass       string `xml:"ResponseClass,attr"`
			ResponseCode        string `xml:"ResponseCode"`
			MessageText         string `xml:"MessageText"`
			RuleOperationErrors struct {
				Errors []ruleOperationErrorXML `xml:"RuleOperationError"`
			} `xml:"RuleOperationErrors"`
		} `xml:"UpdateInboxRulesResponse"`
	} `xml:"Body"`
}

type getFolderNamesEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Messages []struct {
					ResponseClass string `xml:"ResponseClass,attr"`
					Folders       struct {
						Items []struct {
							DisplayName string `xml:"DisplayName"`
						} `xml:",any"`
					} `xml:"Folders"`
				} `xml:"GetFolderResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"GetFolderResponse"`
	} `xml:"Body"`
}
