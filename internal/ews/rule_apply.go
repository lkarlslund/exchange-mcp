package ews

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// Exchange runs Inbox rules once, on delivery. Applying a rule to messages
// already in a folder therefore means evaluating it here, so the evaluator
// accepts only conditions whose server semantics are unambiguous and reports
// every message it cannot decide instead of guessing:
//
//   - contains_subject_strings: case-insensitive substring of the subject,
//     any listed string (MAPI RES_CONTENT, FL_SUBSTRING|FL_IGNORECASE).
//   - from_addresses: the sender's address equals a listed address. Exchange
//     compares the sender (PR_SENDER_SEARCH_KEY), which can differ from the
//     From header on mail sent on behalf of someone; when the two disagree
//     about the outcome the message is reported as undecidable.
//   - sent_to_addresses: any To, Cc, or Bcc recipient equals a listed address.
//   - importance: equals the listed value.
//
// All conditions must hold. Rules with exceptions or any other predicate are
// refused, as are earlier enabled rules that cannot be evaluated, because a
// message an earlier rule claims never reaches a later one.

const ruleItemBatch = 100

// RuleItem is the part of a mail item that rule evaluation reads.
type RuleItem struct {
	ID               string
	ParentFolderID   string
	ItemClass        string
	Subject          string
	Received         time.Time
	Sender           RuleRecipient
	From             RuleRecipient
	Importance       string
	IsRead           bool
	Recipients       []RuleRecipient
	RecipientsLoaded bool
}

type RuleRecipient struct {
	Name        string
	Email       string
	RoutingType string
}

func (r RuleRecipient) smtp() (string, bool) {
	email := strings.ToLower(strings.TrimSpace(r.Email))
	routing := strings.ToUpper(strings.TrimSpace(r.RoutingType))
	if email == "" || (routing != "" && routing != "SMTP") || !strings.Contains(email, "@") || strings.HasPrefix(email, "/o=") {
		return "", false
	}
	return email, true
}

type truth int

const (
	no truth = iota
	yes
	unknown
)

// ruleMatcher evaluates one rule's conditions.
type ruleMatcher struct {
	rule       InboxRule
	subjects   []string
	from       map[string]bool
	sentTo     map[string]bool
	importance string
}

func compileRuleConditions(rule InboxRule) (*ruleMatcher, error) {
	if rule.IsNotSupported {
		return nil, errors.New("Exchange marks it as not supported by Exchange Web Services, so its full conditions are not visible")
	}
	if len(rule.Unmodeled) > 0 {
		return nil, fmt.Errorf("it contains elements this server does not understand (%s)", strings.Join(rule.Unmodeled, ", "))
	}
	if rule.Exceptions != nil && !reflect.DeepEqual(*rule.Exceptions, RulePredicates{}) {
		return nil, errors.New("it has exceptions, which this tool does not evaluate")
	}
	m := &ruleMatcher{rule: rule}
	if rule.Conditions == nil {
		return m, nil
	}
	rest := *rule.Conditions
	m.subjects = make([]string, 0, len(rest.ContainsSubjectStrings))
	for _, value := range rest.ContainsSubjectStrings {
		if value != "" {
			m.subjects = append(m.subjects, strings.ToLower(value))
		}
	}
	var err error
	if m.from, err = smtpSet("from_addresses", rest.FromAddresses); err != nil {
		return nil, err
	}
	if m.sentTo, err = smtpSet("sent_to_addresses", rest.SentToAddresses); err != nil {
		return nil, err
	}
	if rest.Importance != "" {
		canonical, ok := ruleImportance[strings.ToLower(rest.Importance)]
		if !ok {
			return nil, fmt.Errorf("its importance condition %q is not recognized", rest.Importance)
		}
		m.importance = canonical
	}
	rest.ContainsSubjectStrings, rest.FromAddresses, rest.SentToAddresses, rest.Importance = nil, nil, nil, ""
	if !reflect.DeepEqual(rest, RulePredicates{}) {
		return nil, fmt.Errorf("it uses conditions this tool does not evaluate exactly (%s); supported conditions are contains_subject_strings, from_addresses, sent_to_addresses, and importance", strings.Join(setPredicateNames(rest), ", "))
	}
	return m, nil
}

func smtpSet(name string, addresses []RuleAddress) (map[string]bool, error) {
	if len(addresses) == 0 {
		return nil, nil
	}
	set := make(map[string]bool, len(addresses))
	for _, address := range addresses {
		email, ok := RuleRecipient{Email: address.Email, RoutingType: address.RoutingType}.smtp()
		if !ok {
			return nil, fmt.Errorf("its %s condition lists %q, which is not an SMTP address", name, address.Email)
		}
		set[email] = true
	}
	return set, nil
}

// setPredicateNames lists the JSON names of the non-empty predicates.
func setPredicateNames(p RulePredicates) []string {
	var names []string
	value := reflect.ValueOf(p)
	for i := range value.NumField() {
		field := value.Type().Field(i)
		if value.Field(i).IsZero() {
			continue
		}
		name := strings.Split(field.Tag.Get("json"), ",")[0]
		if name == "-" {
			name = "unknown elements"
		}
		names = append(names, name)
	}
	return names
}

func (m *ruleMatcher) usesRecipients() bool { return len(m.sentTo) > 0 }

// evaluate returns the rule's verdict and, when unknown, why. With
// ignoreRecipients the recipient condition is treated as satisfied, which
// tells whether reading the recipients could change the outcome.
func (m *ruleMatcher) evaluate(item RuleItem, ignoreRecipients bool) (truth, string) {
	verdicts := []func() (truth, string){
		func() (truth, string) { return m.subjectMatches(item) },
		func() (truth, string) { return m.importanceMatches(item) },
		func() (truth, string) { return m.senderMatches(item) },
	}
	if !ignoreRecipients {
		verdicts = append(verdicts, func() (truth, string) { return m.recipientsMatch(item) })
	}
	result, reason := yes, ""
	for _, verdict := range verdicts {
		switch got, why := verdict(); got {
		case no:
			return no, ""
		case unknown:
			result, reason = unknown, why
		}
	}
	return result, reason
}

func (m *ruleMatcher) subjectMatches(item RuleItem) (truth, string) {
	if len(m.subjects) == 0 {
		return yes, ""
	}
	subject := strings.ToLower(item.Subject)
	for _, value := range m.subjects {
		if strings.Contains(subject, value) {
			return yes, ""
		}
	}
	return no, ""
}

func (m *ruleMatcher) importanceMatches(item RuleItem) (truth, string) {
	if m.importance == "" || strings.EqualFold(item.Importance, m.importance) {
		return yes, ""
	}
	return no, ""
}

func (m *ruleMatcher) senderMatches(item RuleItem) (truth, string) {
	if len(m.from) == 0 {
		return yes, ""
	}
	sender, senderOK := item.Sender.smtp()
	from, fromOK := item.From.smtp()
	switch {
	case item.Sender.Email == "" && item.From.Email == "":
		return no, ""
	case !senderOK && item.Sender.Email != "":
		return unknown, fmt.Sprintf("the sender address %q is not an SMTP address", item.Sender.Email)
	case !senderOK:
		// Exchange compares the sender; with only a From address the
		// outcome is decidable only if From would not match either way.
		if fromOK && !m.from[from] {
			return no, ""
		}
		return unknown, "the message has a From address but no sender address"
	}
	if fromOK && m.from[sender] != m.from[from] {
		return unknown, fmt.Sprintf("the sender %s and the From address %s differ, and only one of them is listed", sender, from)
	}
	if m.from[sender] {
		return yes, ""
	}
	return no, ""
}

func (m *ruleMatcher) recipientsMatch(item RuleItem) (truth, string) {
	if len(m.sentTo) == 0 {
		return yes, ""
	}
	if !item.RecipientsLoaded {
		return unknown, "the recipients were not read"
	}
	undecided := ""
	for _, recipient := range item.Recipients {
		email, ok := recipient.smtp()
		if ok && m.sentTo[email] {
			return yes, ""
		}
		if !ok && recipient.Email != "" {
			undecided = recipient.Email
		}
	}
	if undecided != "" {
		return unknown, fmt.Sprintf("recipient %q is not an SMTP address", undecided)
	}
	return no, ""
}

// NotApplicableError reports that this server cannot replay a rule on
// existing mail. It is a limit of this server, never a fault in the rule.
type NotApplicableError struct {
	Rule   string
	Reason string
}

func (e *NotApplicableError) Error() string {
	return fmt.Sprintf("this MCP server cannot apply rule %q to existing mail: %s. "+
		"This is a limitation of the server's apply support, not a problem with the rule: the rule is valid and Exchange keeps running it on new mail. "+
		"Do not change, recreate, or delete the rule to work around this; tell the user the server does not support applying it", e.Rule, e.Reason)
}

// RuleEvaluator decides which messages one rule would act on, taking the
// earlier enabled rules into account.
type RuleEvaluator struct {
	Rule    InboxRule
	target  *ruleMatcher
	earlier []*ruleMatcher
}

// RuleDecision is the verdict for one message. Skip explains a message the
// rule's conditions may cover but that is not acted on.
type RuleDecision struct {
	Match bool
	Skip  string
}

func NewRuleEvaluator(rules []InboxRule, ruleID string) (*RuleEvaluator, error) {
	var target *InboxRule
	for i := range rules {
		if rules[i].ID == ruleID {
			target = &rules[i]
		}
	}
	if target == nil {
		return nil, fmt.Errorf("rule %q does not exist; run list for current rule IDs", ruleID)
	}
	matcher, err := compileRuleConditions(*target)
	if err != nil {
		return nil, &NotApplicableError{Rule: target.DisplayName, Reason: err.Error()}
	}
	if err := checkApplicableActions(target.Actions); err != nil {
		return nil, &NotApplicableError{Rule: target.DisplayName, Reason: err.Error()}
	}
	evaluator := &RuleEvaluator{Rule: *target, target: matcher}
	for _, rule := range rules {
		if rule.ID == target.ID || !rule.IsEnabled || rule.Priority >= target.Priority {
			continue
		}
		earlier, err := compileRuleConditions(rule)
		if err != nil {
			return nil, &NotApplicableError{Rule: target.DisplayName, Reason: fmt.Sprintf(
				"rule %q (priority %d) runs before it, and %v, so the server cannot tell which messages that earlier rule would have handled first", rule.DisplayName, rule.Priority, err)}
		}
		evaluator.earlier = append(evaluator.earlier, earlier)
	}
	return evaluator, nil
}

// checkApplicableActions accepts the actions that act on the message in
// place. Forwarding, redirecting, replying, and permanent deletion are not
// replayed on existing mail.
func checkApplicableActions(actions *RuleActions) error {
	if actions == nil {
		return errors.New("it has no actions")
	}
	rest := *actions
	if rest.MoveToFolder != nil && rest.Delete {
		return errors.New("it both moves and deletes, and the resulting folder is ambiguous")
	}
	if !rest.MarkAsRead && rest.MoveToFolder == nil && !rest.Delete {
		return errors.New("it has no action this tool replays; supported actions are move_to_folder, delete, mark_as_read, and stop_processing_rules")
	}
	rest.MoveToFolder, rest.Delete, rest.MarkAsRead, rest.StopProcessingRules = nil, false, false, false
	if !reflect.DeepEqual(rest, RuleActions{}) {
		return errors.New("it has actions this tool does not replay on existing mail; supported actions are move_to_folder, delete, mark_as_read, and stop_processing_rules")
	}
	return nil
}

// NeedsRecipients reports whether deciding item requires its recipients.
func (e *RuleEvaluator) NeedsRecipients(item RuleItem) bool {
	if item.RecipientsLoaded {
		return false
	}
	for _, matcher := range append([]*ruleMatcher{e.target}, e.earlier...) {
		if !matcher.usesRecipients() {
			continue
		}
		if verdict, _ := matcher.evaluate(item, true); verdict != no {
			return true
		}
	}
	return false
}

func (e *RuleEvaluator) Evaluate(item RuleItem) RuleDecision {
	verdict, reason := e.target.evaluate(item, false)
	switch verdict {
	case no:
		return RuleDecision{}
	case unknown:
		return RuleDecision{Skip: "undecidable: " + reason}
	}
	for _, earlier := range e.earlier {
		switch got, why := earlier.evaluate(item, false); got {
		case yes:
			return RuleDecision{Skip: fmt.Sprintf("rule %q (priority %d) runs first and also matches", earlier.rule.DisplayName, earlier.rule.Priority)}
		case unknown:
			return RuleDecision{Skip: fmt.Sprintf("rule %q (priority %d) runs first and may match: %s", earlier.rule.DisplayName, earlier.rule.Priority, why)}
		}
	}
	return RuleDecision{Match: true}
}

// UsesRecipients reports whether any evaluated rule reads recipients.
func (e *RuleEvaluator) UsesRecipients() bool {
	for _, matcher := range append([]*ruleMatcher{e.target}, e.earlier...) {
		if matcher.usesRecipients() {
			return true
		}
	}
	return false
}

// FolderID resolves a canonical folder name or opaque ID to the folder's ID.
func (c *Client) FolderID(ctx context.Context, folder string) (string, error) {
	target, err := mailFolderXML(folder, "inbox")
	if err != nil {
		return "", err
	}
	body := `<m:GetFolder><m:FolderShape><t:BaseShape>IdOnly</t:BaseShape></m:FolderShape><m:FolderIds>` + target + `</m:FolderIds></m:GetFolder>`
	var result getFolderIDEnvelope
	if err := c.do(ctx, "GetFolder", body, &result); err != nil {
		return "", err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return "", err
	}
	if len(rm.Folders.Items) == 0 || rm.Folders.Items[0].FolderID.ID == "" {
		return "", errors.New("exchange did not return the folder ID")
	}
	return rm.Folders.Items[0].FolderID.ID, nil
}

const ruleItemProperties = `<t:FieldURI FieldURI="item:Subject"/><t:FieldURI FieldURI="item:DateTimeReceived"/>` +
	`<t:FieldURI FieldURI="item:ItemClass"/><t:FieldURI FieldURI="item:Importance"/><t:FieldURI FieldURI="item:ParentFolderId"/>` +
	`<t:FieldURI FieldURI="message:Sender"/><t:FieldURI FieldURI="message:From"/><t:FieldURI FieldURI="message:IsRead"/>`

// ScanFolderForRules lists up to maximum items in folderID, newest first.
// truncated reports that the folder holds more.
func (c *Client) ScanFolderForRules(ctx context.Context, folderID string, maximum int) (items []RuleItem, truncated bool, err error) {
	const page = 500
	for len(items) < maximum {
		size := min(page, maximum-len(items))
		body := `<m:FindItem Traversal="Shallow"><m:ItemShape><t:BaseShape>IdOnly</t:BaseShape><t:AdditionalProperties>` + ruleItemProperties +
			`</t:AdditionalProperties></m:ItemShape>` +
			`<m:IndexedPageItemView MaxEntriesReturned="` + strconv.Itoa(size) + `" Offset="` + strconv.Itoa(len(items)) + `" BasePoint="Beginning"/>` +
			`<m:SortOrder><t:FieldOrder Order="Descending"><t:FieldURI FieldURI="item:DateTimeReceived"/></t:FieldOrder></m:SortOrder>` +
			`<m:ParentFolderIds><t:FolderId Id="` + escape(folderID) + `"/></m:ParentFolderIds></m:FindItem>`
		var result findRuleItemsEnvelope
		if err := c.do(ctx, "FindItem", body, &result); err != nil {
			return nil, false, err
		}
		rm := result.Body.Response.ResponseMessages.Message
		if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
			return nil, false, err
		}
		for _, item := range rm.RootFolder.Items.Items {
			items = append(items, item.ruleItem(false))
		}
		if rm.RootFolder.IncludesLastItemInRange || len(rm.RootFolder.Items.Items) == 0 {
			return items, false, nil
		}
	}
	return items, true, nil
}

// GetRuleItems reads items by ID, including recipients. errs[i] is set when
// item i could not be read, for example because it was moved or deleted.
func (c *Client) GetRuleItems(ctx context.Context, ids []string) (items []RuleItem, errs []error, err error) {
	items = make([]RuleItem, len(ids))
	errs = make([]error, len(ids))
	for start := 0; start < len(ids); start += ruleItemBatch {
		batch := ids[start:min(start+ruleItemBatch, len(ids))]
		body := `<m:GetItem><m:ItemShape><t:BaseShape>IdOnly</t:BaseShape><t:AdditionalProperties>` + ruleItemProperties +
			`<t:FieldURI FieldURI="message:ToRecipients"/><t:FieldURI FieldURI="message:CcRecipients"/><t:FieldURI FieldURI="message:BccRecipients"/>` +
			`</t:AdditionalProperties></m:ItemShape><m:ItemIds>` + itemIDsXML(batch) + `</m:ItemIds></m:GetItem>`
		var result getRuleItemsEnvelope
		if err := c.do(ctx, "GetItem", body, &result); err != nil {
			return nil, nil, err
		}
		messages := result.Body.Response.ResponseMessages.Messages
		if len(messages) != len(batch) {
			return nil, nil, fmt.Errorf("exchange answered %d of %d item reads", len(messages), len(batch))
		}
		for i, message := range messages {
			if err := responseError(message.ResponseClass, message.ResponseCode, message.MessageText); err != nil {
				errs[start+i] = err
				continue
			}
			if len(message.Items.Items) == 0 {
				errs[start+i] = errors.New("exchange returned no item")
				continue
			}
			items[start+i] = message.Items.Items[0].ruleItem(true)
		}
	}
	return items, errs, nil
}

// MarkItemsRead marks items read. errs[i] reports a failure for ids[i].
func (c *Client) MarkItemsRead(ctx context.Context, ids []string) ([]error, error) {
	return c.batchItems(ctx, ids, "UpdateItem", func(batch []string) string {
		var changes strings.Builder
		for _, id := range batch {
			changes.WriteString(`<t:ItemChange><t:ItemId Id="` + escape(id) + `"/><t:Updates><t:SetItemField><t:FieldURI FieldURI="message:IsRead"/>` +
				`<t:Message><t:IsRead>true</t:IsRead></t:Message></t:SetItemField></t:Updates></t:ItemChange>`)
		}
		return `<m:UpdateItem ConflictResolution="AutoResolve" MessageDisposition="SaveOnly"><m:ItemChanges>` + changes.String() + `</m:ItemChanges></m:UpdateItem>`
	})
}

// MoveItems moves items to folder, a canonical name or opaque folder ID.
func (c *Client) MoveItems(ctx context.Context, ids []string, folder string) ([]error, error) {
	target, err := mailFolderXML(folder, "")
	if err != nil {
		return nil, err
	}
	return c.batchItems(ctx, ids, "MoveItem", func(batch []string) string {
		return `<m:MoveItem><m:ToFolderId>` + target + `</m:ToFolderId><m:ItemIds>` + itemIDsXML(batch) + `</m:ItemIds></m:MoveItem>`
	})
}

// DeleteItems moves items to Deleted Items, as the rule delete action does.
func (c *Client) DeleteItems(ctx context.Context, ids []string) ([]error, error) {
	return c.batchItems(ctx, ids, "DeleteItem", func(batch []string) string {
		return `<m:DeleteItem DeleteType="MoveToDeletedItems"><m:ItemIds>` + itemIDsXML(batch) + `</m:ItemIds></m:DeleteItem>`
	})
}

func (c *Client) batchItems(ctx context.Context, ids []string, action string, request func([]string) string) ([]error, error) {
	errs := make([]error, len(ids))
	for start := 0; start < len(ids); start += ruleItemBatch {
		batch := ids[start:min(start+ruleItemBatch, len(ids))]
		var result batchItemEnvelope
		if err := c.do(ctx, action, request(batch), &result); err != nil {
			return errs, err
		}
		messages := result.Body.Response.ResponseMessages.Messages
		if len(messages) != len(batch) {
			return errs, fmt.Errorf("exchange answered %d of %d %s operations", len(messages), len(batch), action)
		}
		for i, message := range messages {
			errs[start+i] = responseError(message.ResponseClass, message.ResponseCode, message.MessageText)
		}
	}
	return errs, nil
}

func itemIDsXML(ids []string) string {
	var b strings.Builder
	for _, id := range ids {
		b.WriteString(`<t:ItemId Id="` + escape(id) + `"/>`)
	}
	return b.String()
}

type mailboxXML struct {
	Name        string `xml:"Name"`
	Email       string `xml:"EmailAddress"`
	RoutingType string `xml:"RoutingType"`
}

func (m mailboxXML) recipient() RuleRecipient {
	return RuleRecipient{Name: m.Name, Email: m.Email, RoutingType: m.RoutingType}
}

// ruleItemXML decodes any item element (Message, MeetingRequest, ...).
type ruleItemXML struct {
	XMLName xml.Name
	ItemID  struct {
		ID string `xml:"Id,attr"`
	} `xml:"ItemId"`
	ParentFolderID struct {
		ID string `xml:"Id,attr"`
	} `xml:"ParentFolderId"`
	ItemClass  string       `xml:"ItemClass"`
	Subject    string       `xml:"Subject"`
	Received   time.Time    `xml:"DateTimeReceived"`
	Importance string       `xml:"Importance"`
	Sender     mailboxXML   `xml:"Sender>Mailbox"`
	From       mailboxXML   `xml:"From>Mailbox"`
	IsRead     bool         `xml:"IsRead"`
	To         []mailboxXML `xml:"ToRecipients>Mailbox"`
	Cc         []mailboxXML `xml:"CcRecipients>Mailbox"`
	Bcc        []mailboxXML `xml:"BccRecipients>Mailbox"`
}

func (x ruleItemXML) ruleItem(withRecipients bool) RuleItem {
	item := RuleItem{
		ID: x.ItemID.ID, ParentFolderID: x.ParentFolderID.ID, ItemClass: x.ItemClass, Subject: x.Subject, Received: x.Received,
		Sender: x.Sender.recipient(), From: x.From.recipient(), Importance: x.Importance, IsRead: x.IsRead,
		RecipientsLoaded: withRecipients,
	}
	if withRecipients {
		for _, group := range [][]mailboxXML{x.To, x.Cc, x.Bcc} {
			for _, mailbox := range group {
				item.Recipients = append(item.Recipients, mailbox.recipient())
			}
		}
	}
	return item
}

type findRuleItemsEnvelope struct {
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
							Items []ruleItemXML `xml:",any"`
						} `xml:"Items"`
					} `xml:"RootFolder"`
				} `xml:"FindItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"FindItemResponse"`
	} `xml:"Body"`
}

type getRuleItemsEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Messages []struct {
					ResponseClass string `xml:"ResponseClass,attr"`
					MessageText   string `xml:"MessageText"`
					ResponseCode  string `xml:"ResponseCode"`
					Items         struct {
						Items []ruleItemXML `xml:",any"`
					} `xml:"Items"`
				} `xml:"GetItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"GetItemResponse"`
	} `xml:"Body"`
}

// batchItemEnvelope decodes UpdateItem, MoveItem, and DeleteItem responses,
// whose response messages differ only in element name.
type batchItemEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Messages []struct {
					ResponseClass string `xml:"ResponseClass,attr"`
					MessageText   string `xml:"MessageText"`
					ResponseCode  string `xml:"ResponseCode"`
				} `xml:",any"`
			} `xml:"ResponseMessages"`
		} `xml:",any"`
	} `xml:"Body"`
}

type getFolderIDEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message struct {
					ResponseClass string `xml:"ResponseClass,attr"`
					MessageText   string `xml:"MessageText"`
					ResponseCode  string `xml:"ResponseCode"`
					Folders       struct {
						Items []struct {
							FolderID struct {
								ID string `xml:"Id,attr"`
							} `xml:"FolderId"`
						} `xml:",any"`
					} `xml:"Folders"`
				} `xml:"GetFolderResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"GetFolderResponse"`
	} `xml:"Body"`
}
