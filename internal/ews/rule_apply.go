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
// accepts only predicates whose server semantics are unambiguous and reports
// every message it cannot decide instead of guessing:
//
//   - contains_subject_strings: case-insensitive substring of the subject,
//     any listed string (MAPI RES_CONTENT, FL_SUBSTRING|FL_IGNORECASE).
//   - contains_header_strings: the same test against the stored transport
//     headers (PR_TRANSPORT_MESSAGE_HEADERS), the property Exchange checks.
//   - from_addresses: the sender's address equals a listed address. Exchange
//     compares the sender (PR_SENDER_SEARCH_KEY), which can differ from the
//     From header on mail sent on behalf of someone; when the two disagree
//     about the outcome the message is reported as undecidable.
//   - sent_to_addresses: any To, Cc, or Bcc recipient equals a listed address.
//   - importance: equals the listed value.
//
// All conditions must hold. Exceptions use the same predicates and exempt a
// message that matches them, but only a single kind of exception predicate
// is accepted: with several kinds, whether Exchange requires all or any of
// them is not established here, so such rules are refused. Earlier enabled
// rules must be evaluable too, because a message an earlier rule claims
// never reaches a later one.

const ruleItemBatch = 100

// RuleItem is the part of a mail item that rule evaluation reads.
// Recipients and Headers are filled only when DetailsLoaded is set.
type RuleItem struct {
	ID             string
	ChangeKey      string
	ParentFolderID string
	ItemClass      string
	Subject        string
	Received       time.Time
	Sender         RuleRecipient
	From           RuleRecipient
	Importance     string
	IsRead         bool
	Recipients     []RuleRecipient
	Headers        string
	DetailsLoaded  bool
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

// predicateMatcher evaluates one RulePredicates value; every set predicate
// must hold.
type predicateMatcher struct {
	subjects   []string
	headers    []string
	from       map[string]bool
	sentTo     map[string]bool
	importance string
	start, end *time.Time
}

const supportedPredicates = "contains_subject_strings, contains_header_strings, from_addresses, sent_to_addresses, importance, and within_date_range"

func compilePredicates(section string, p RulePredicates) (*predicateMatcher, error) {
	m := &predicateMatcher{subjects: lowered(p.ContainsSubjectStrings), headers: lowered(p.ContainsHeaderStrings)}
	var err error
	if m.from, err = smtpSet(section, "from_addresses", p.FromAddresses); err != nil {
		return nil, err
	}
	if m.sentTo, err = smtpSet(section, "sent_to_addresses", p.SentToAddresses); err != nil {
		return nil, err
	}
	if p.Importance != "" {
		canonical, ok := ruleImportance[strings.ToLower(p.Importance)]
		if !ok {
			return nil, fmt.Errorf("its importance %s %q is not recognized", section, p.Importance)
		}
		m.importance = canonical
	}
	if r := p.WithinDateRange; r != nil {
		if r.Start == "" && r.End == "" {
			return nil, errors.New("within_date_range requires start or end")
		}
		for _, bound := range []struct {
			value  string
			target **time.Time
		}{{r.Start, &m.start}, {r.End, &m.end}} {
			if bound.value == "" {
				continue
			}
			parsed, err := time.Parse(time.RFC3339, bound.value)
			if err != nil {
				return nil, fmt.Errorf("invalid within_date_range %s: %w", section, err)
			}
			*bound.target = &parsed
		}
		if m.start != nil && m.end != nil && !m.start.Before(*m.end) {
			return nil, errors.New("within_date_range start must be before end")
		}
	}
	rest := p
	rest.WithinDateRange = nil
	rest.ContainsSubjectStrings, rest.ContainsHeaderStrings, rest.FromAddresses, rest.SentToAddresses, rest.Importance = nil, nil, nil, nil, ""
	if !reflect.DeepEqual(rest, RulePredicates{}) {
		return nil, fmt.Errorf("it uses %ss this tool does not evaluate exactly (%s); supported %ss are %s", section, strings.Join(setPredicateNames(rest), ", "), section, supportedPredicates)
	}
	return m, nil
}

func lowered(values []string) []string {
	var out []string
	for _, value := range values {
		if value != "" {
			out = append(out, strings.ToLower(value))
		}
	}
	return out
}

func smtpSet(section, name string, addresses []RuleAddress) (map[string]bool, error) {
	if len(addresses) == 0 {
		return nil, nil
	}
	set := make(map[string]bool, len(addresses))
	for _, address := range addresses {
		email, ok := RuleRecipient{Email: address.Email, RoutingType: address.RoutingType}.smtp()
		if !ok {
			return nil, fmt.Errorf("its %s %s lists %q, which is not an SMTP address", name, section, address.Email)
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

func (m *predicateMatcher) usesDetails() bool { return len(m.sentTo) > 0 || len(m.headers) > 0 }

// evaluate returns the verdict and, when unknown, why. With ignoreDetails
// the recipient and header predicates count as satisfied, which tells
// whether reading those details could change the outcome.
func (m *predicateMatcher) evaluate(item RuleItem, ignoreDetails bool) (truth, string) {
	verdicts := []func() (truth, string){
		func() (truth, string) { return containsAny(item.Subject, m.subjects), "" },
		func() (truth, string) { return m.importanceMatches(item), "" },
		func() (truth, string) { return m.senderMatches(item) },
		func() (truth, string) { return m.dateMatches(item) },
	}
	if !ignoreDetails {
		verdicts = append(verdicts,
			func() (truth, string) {
				return m.detailsMatch(item, len(m.headers) > 0, func() (truth, string) { return containsAny(item.Headers, m.headers), "" })
			},
			func() (truth, string) {
				return m.detailsMatch(item, len(m.sentTo) > 0, func() (truth, string) { return m.recipientsMatch(item) })
			},
		)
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

func containsAny(text string, lowerValues []string) truth {
	if len(lowerValues) == 0 {
		return yes
	}
	text = strings.ToLower(text)
	for _, value := range lowerValues {
		if strings.Contains(text, value) {
			return yes
		}
	}
	return no
}

func (m *predicateMatcher) importanceMatches(item RuleItem) truth {
	if m.importance == "" || strings.EqualFold(item.Importance, m.importance) {
		return yes
	}
	return no
}

func (m *predicateMatcher) detailsMatch(item RuleItem, used bool, match func() (truth, string)) (truth, string) {
	if !used {
		return yes, ""
	}
	if !item.DetailsLoaded {
		return unknown, "its recipients and headers were not read"
	}
	return match()
}

func (m *predicateMatcher) senderMatches(item RuleItem) (truth, string) {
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

func (m *predicateMatcher) recipientsMatch(item RuleItem) (truth, string) {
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

// ruleMatcher evaluates a rule: all conditions, minus its exceptions.
type ruleMatcher struct {
	rule       InboxRule
	conditions *predicateMatcher
	exceptions *predicateMatcher
}

func compileRule(rule InboxRule) (*ruleMatcher, error) {
	if rule.IsNotSupported {
		return nil, errors.New("Exchange marks it as not supported by Exchange Web Services, so its full conditions are not visible")
	}
	if len(rule.Unmodeled) > 0 {
		return nil, fmt.Errorf("it contains elements this server does not understand (%s)", strings.Join(rule.Unmodeled, ", "))
	}
	m := &ruleMatcher{rule: rule}
	var conditions RulePredicates
	if rule.Conditions != nil {
		conditions = *rule.Conditions
	}
	var err error
	if m.conditions, err = compilePredicates("condition", conditions); err != nil {
		return nil, err
	}
	if rule.Exceptions != nil && !reflect.DeepEqual(*rule.Exceptions, RulePredicates{}) {
		if kinds := setPredicateNames(*rule.Exceptions); len(kinds) > 1 {
			return nil, fmt.Errorf("its exceptions combine several kinds (%s), and whether Exchange exempts a message on any or only on all of them is not established", strings.Join(kinds, ", "))
		}
		if m.exceptions, err = compilePredicates("exception", *rule.Exceptions); err != nil {
			return nil, err
		}
	}
	return m, nil
}

func (m *ruleMatcher) usesDetails() bool {
	return m.conditions.usesDetails() || (m.exceptions != nil && m.exceptions.usesDetails())
}

// needsDetails reports whether reading item's recipients and headers could
// change this rule's verdict.
func (m *ruleMatcher) needsDetails(item RuleItem) bool {
	if item.DetailsLoaded || !m.usesDetails() {
		return false
	}
	verdict, _ := m.conditions.evaluate(item, true)
	return verdict != no
}

func (m *ruleMatcher) evaluate(item RuleItem) (truth, string) {
	verdict, reason := m.conditions.evaluate(item, false)
	if verdict == no || m.exceptions == nil {
		return verdict, reason
	}
	switch exempt, why := m.exceptions.evaluate(item, false); exempt {
	case yes:
		return no, ""
	case unknown:
		return unknown, "its exception may apply: " + why
	}
	return verdict, reason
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
	matcher, err := compileRule(*target)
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
		earlier, err := compileRule(rule)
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
	if !rest.MarkAsRead && rest.MoveToFolder == nil && !rest.Delete && !rest.StopProcessingRules {
		return errors.New("it has no action this tool replays; supported actions are move_to_folder, delete, mark_as_read, and stop_processing_rules")
	}
	rest.MoveToFolder, rest.Delete, rest.MarkAsRead, rest.StopProcessingRules = nil, false, false, false
	if !reflect.DeepEqual(rest, RuleActions{}) {
		return errors.New("it has actions this tool does not replay on existing mail; supported actions are move_to_folder, delete, mark_as_read, and stop_processing_rules")
	}
	return nil
}

func (e *RuleEvaluator) matchers() []*ruleMatcher {
	return append([]*ruleMatcher{e.target}, e.earlier...)
}

// NeedsDetails reports whether deciding item requires its recipients and
// headers, which only a per-item read returns.
func (e *RuleEvaluator) NeedsDetails(item RuleItem) bool {
	for _, matcher := range e.matchers() {
		if matcher.needsDetails(item) {
			return true
		}
	}
	return false
}

// UsesDetails reports whether any evaluated rule reads recipients or headers.
func (e *RuleEvaluator) UsesDetails() bool {
	for _, matcher := range e.matchers() {
		if matcher.usesDetails() {
			return true
		}
	}
	return false
}

func (e *RuleEvaluator) Evaluate(item RuleItem) RuleDecision {
	verdict, reason := e.target.evaluate(item)
	switch verdict {
	case no:
		return RuleDecision{}
	case unknown:
		return RuleDecision{Skip: "undecidable: " + reason}
	}
	for _, earlier := range e.earlier {
		switch got, why := earlier.evaluate(item); got {
		case yes:
			return RuleDecision{Skip: fmt.Sprintf("rule %q (priority %d) runs first and also matches", earlier.rule.DisplayName, earlier.rule.Priority)}
		case unknown:
			return RuleDecision{Skip: fmt.Sprintf("rule %q (priority %d) runs first and may match: %s", earlier.rule.DisplayName, earlier.rule.Priority, why)}
		}
	}
	return RuleDecision{Match: true}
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

// transportHeadersProperty is PR_TRANSPORT_MESSAGE_HEADERS, the stored
// header block that a header-string rule condition searches.
const transportHeadersProperty = `<t:ExtendedFieldURI PropertyTag="0x007D" PropertyType="String"/>`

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

// GetRuleItems reads items by ID, including recipients and transport headers. errs[i] is set when
// item i could not be read, for example because it was moved or deleted.
func (c *Client) GetRuleItems(ctx context.Context, ids []string) (items []RuleItem, errs []error, err error) {
	items = make([]RuleItem, len(ids))
	errs = make([]error, len(ids))
	for start := 0; start < len(ids); start += ruleItemBatch {
		batch := ids[start:min(start+ruleItemBatch, len(ids))]
		body := `<m:GetItem><m:ItemShape><t:BaseShape>IdOnly</t:BaseShape><t:AdditionalProperties>` + ruleItemProperties +
			`<t:FieldURI FieldURI="message:ToRecipients"/><t:FieldURI FieldURI="message:CcRecipients"/><t:FieldURI FieldURI="message:BccRecipients"/>` +
			transportHeadersProperty +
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

// MarkItemsRead marks items read. Exchange requires each item's current
// change key for an update, so items carry the key from their last read; an
// item changed since then fails with a conflict instead of being
// overwritten. errs[i] reports a failure for items[i].
func (c *Client) MarkItemsRead(ctx context.Context, items []RuleItem) ([]error, error) {
	keys := make(map[string]string, len(items))
	ids := make([]string, len(items))
	for i, item := range items {
		if item.ChangeKey == "" {
			return nil, fmt.Errorf("item %d has no change key; read it again before updating it", i)
		}
		ids[i], keys[item.ID] = item.ID, item.ChangeKey
	}
	return c.batchItems(ctx, ids, "UpdateItem", func(batch []string) string {
		var changes strings.Builder
		for _, id := range batch {
			changes.WriteString(`<t:ItemChange><t:ItemId Id="` + escape(id) + `" ChangeKey="` + escape(keys[id]) + `"/><t:Updates><t:SetItemField><t:FieldURI FieldURI="message:IsRead"/>` +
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
			for i := start; i < len(errs); i++ {
				errs[i] = fmt.Errorf("operation outcome unconfirmed; re-read before retrying: %w", err)
			}
			return errs, err
		}
		messages := result.Body.Response.ResponseMessages.Messages
		if len(messages) != len(batch) {
			err := fmt.Errorf("exchange answered %d of %d %s operations", len(messages), len(batch), action)
			for i := start; i < len(errs); i++ {
				errs[i] = err
			}
			return errs, err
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
		ID        string `xml:"Id,attr"`
		ChangeKey string `xml:"ChangeKey,attr"`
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
	Extended   []struct {
		Field struct {
			PropertyTag string `xml:"PropertyTag,attr"`
		} `xml:"ExtendedFieldURI"`
		Value string `xml:"Value"`
	} `xml:"ExtendedProperty"`
}

func (x ruleItemXML) ruleItem(withDetails bool) RuleItem {
	item := RuleItem{
		ID: x.ItemID.ID, ChangeKey: x.ItemID.ChangeKey, ParentFolderID: x.ParentFolderID.ID, ItemClass: x.ItemClass, Subject: x.Subject, Received: x.Received,
		Sender: x.Sender.recipient(), From: x.From.recipient(), Importance: x.Importance, IsRead: x.IsRead,
		DetailsLoaded: withDetails,
	}
	if withDetails {
		for _, property := range x.Extended {
			if strings.EqualFold(property.Field.PropertyTag, "0x7d") || strings.EqualFold(property.Field.PropertyTag, "0x007d") {
				item.Headers = property.Value
			}
		}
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

// MS-OXWSRULES defines the condition as received after StartDateTime and
// before EndDateTime. Missing bounds are open, and comparisons use instants.
func (m *predicateMatcher) dateMatches(item RuleItem) (truth, string) {
	if m.start == nil && m.end == nil {
		return yes, ""
	}
	if item.Received.IsZero() {
		return unknown, "received timestamp is missing; cannot evaluate within_date_range"
	}
	if m.start != nil && !item.Received.After(*m.start) {
		return no, ""
	}
	if m.end != nil && !item.Received.Before(*m.end) {
		return no, ""
	}
	return yes, ""
}
