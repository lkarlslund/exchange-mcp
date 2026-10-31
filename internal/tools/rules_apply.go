package tools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"example.com/exchange-mcp/internal/ews"
)

const (
	defaultRuleScan  = 1000
	maximumRuleScan  = 50000
	ruleListCap      = 50
	maximumRuleApply = 400
)

type RuleMessage struct {
	Reference string `json:"message_ref"`
	Subject   string `json:"subject"`
	Sender    string `json:"sender,omitempty"`
	Received  string `json:"received,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

type RulePreviewOutput struct {
	Account   string        `json:"account"`
	RuleID    string        `json:"rule_id"`
	RuleName  string        `json:"rule_name"`
	IsEnabled bool          `json:"is_enabled"`
	Actions   []string      `json:"actions"`
	Scanned   int           `json:"scanned"`
	Truncated bool          `json:"truncated"`
	Matched   int           `json:"matched"`
	Matches   []RuleMessage `json:"matches"`
	Skipped   int           `json:"skipped"`
	Skips     []RuleMessage `json:"skips,omitempty"`
	PlanToken string        `json:"plan_token,omitempty"`
	Note      string        `json:"note,omitempty"`
}

type RuleApplyOutput struct {
	Account       string        `json:"account"`
	RuleID        string        `json:"rule_id"`
	RuleName      string        `json:"rule_name"`
	Planned       int           `json:"planned"`
	Applied       int           `json:"applied"`
	Skipped       int           `json:"skipped"`
	Skips         []RuleMessage `json:"skips,omitempty"`
	Failed        int           `json:"failed"`
	Failures      []RuleMessage `json:"failures,omitempty"`
	Remaining     int           `json:"remaining"`
	NextPlanToken string        `json:"next_plan_token,omitempty"`
}

// previewRule evaluates a rule against the messages in a folder without
// changing anything and remembers the matches as a plan for apply.
func previewRule(ctx context.Context, client *ews.Client, references *referenceStore, account string, rules []ews.InboxRule, in ExchangeRulesInput) (RulePreviewOutput, error) {
	if err := requireString("rule_id", in.RuleID); err != nil {
		return RulePreviewOutput{}, err
	}
	evaluator, err := ews.NewRuleEvaluator(rules, in.RuleID)
	if err != nil {
		return RulePreviewOutput{}, err
	}
	folder, err := resolveFolderReference(references, account, in.Folder)
	if err != nil {
		return RulePreviewOutput{}, err
	}
	folder, err = client.ResolveMailFolder(ctx, folder)
	if err != nil {
		return RulePreviewOutput{}, err
	}
	folderID, err := client.FolderID(ctx, folder)
	if err != nil {
		return RulePreviewOutput{}, err
	}
	actions, err := describeRuleActions(ctx, client, evaluator.Rule.Actions)
	if err != nil {
		return RulePreviewOutput{}, err
	}
	items, truncated, err := client.ScanFolderForRules(ctx, folderID, clampLimit(in.ScanLimit, defaultRuleScan, maximumRuleScan))
	if err != nil {
		return RulePreviewOutput{}, err
	}
	unreadable, err := loadNeededDetails(ctx, client, evaluator, items)
	if err != nil {
		return RulePreviewOutput{}, err
	}
	out := RulePreviewOutput{
		Account: account, RuleID: evaluator.Rule.ID, RuleName: evaluator.Rule.DisplayName, IsEnabled: evaluator.Rule.IsEnabled,
		Actions: actions, Truncated: truncated, Matches: []RuleMessage{},
	}
	var matched []string
	matchLimit := clampLimit(in.Limit, maximumRuleApply, maximumRuleScan)
	for i, item := range items {
		out.Scanned++
		decision := evaluator.Evaluate(item)
		if unreadable[i] != nil {
			decision = ews.RuleDecision{Skip: "undecidable: its recipients and headers could not be read: " + unreadable[i].Error()}
		}
		switch {
		case decision.Match:
			matched = append(matched, item.ID)
			out.Matched++
			if len(out.Matches) < ruleListCap {
				out.Matches = append(out.Matches, ruleMessage(references, account, item, ""))
			}
		case decision.Skip != "":
			out.Skipped++
			if len(out.Skips) < ruleListCap {
				out.Skips = append(out.Skips, ruleMessage(references, account, item, decision.Skip))
			}
		}
		if out.Matched >= matchLimit {
			out.Truncated = truncated || i+1 < len(items)
			break
		}
	}
	if len(matched) > 0 {
		out.PlanToken = references.rememberRulePlan(rulePlanState{
			Account: account, RuleID: evaluator.Rule.ID, FolderID: folderID, RulesFingerprint: rulesFingerprint(rules), ItemIDs: matched,
		})
	}
	if out.Truncated {
		out.Note = "preview stopped at limit or scan_limit; after applying, preview again or raise the relevant limit to cover the rest"
	}
	return out, nil
}

// applyRulePlan acts on the messages a preview found. It refuses when any
// rule changed since, and re-reads and re-evaluates every message, skipping
// those that left the folder or no longer match.
func applyRulePlan(ctx context.Context, client *ews.Client, references *referenceStore, account string, rules []ews.InboxRule, token string, limit int) (RuleApplyOutput, error) {
	if err := requireString("plan_token", token); err != nil {
		return RuleApplyOutput{}, err
	}
	plan, err := references.resolveRulePlan(account, token)
	if err != nil {
		return RuleApplyOutput{}, err
	}
	if rulesFingerprint(rules) != plan.RulesFingerprint {
		return RuleApplyOutput{}, errors.New("the Inbox rules changed after the preview, so its plan may no longer describe what the rule would do; nothing was changed; run preview again")
	}
	evaluator, err := ews.NewRuleEvaluator(rules, plan.RuleID)
	if err != nil {
		return RuleApplyOutput{}, err
	}
	out := RuleApplyOutput{Account: account, RuleID: evaluator.Rule.ID, RuleName: evaluator.Rule.DisplayName, Planned: len(plan.ItemIDs)}
	batchIDs := plan.ItemIDs[:min(len(plan.ItemIDs), clampLimit(limit, maximumRuleApply, maximumRuleApply))]
	items, readErrs, err := client.GetRuleItems(ctx, batchIDs)
	if err != nil {
		return out, fmt.Errorf("re-reading the planned messages failed; nothing was changed: %w", err)
	}
	var confirmed []ews.RuleItem
	for i, item := range items {
		reason := ""
		switch {
		case readErrs[i] != nil:
			reason = "no longer readable, probably moved or deleted: " + readErrs[i].Error()
			item = ews.RuleItem{ID: batchIDs[i]}
		case item.ParentFolderID != plan.FolderID:
			reason = "no longer in the previewed folder"
		default:
			if decision := evaluator.Evaluate(item); !decision.Match {
				reason = decision.Skip
				if reason == "" {
					reason = "no longer matches the rule"
				}
			}
		}
		if reason != "" {
			out.Skipped++
			if len(out.Skips) < ruleListCap {
				out.Skips = append(out.Skips, ruleMessage(references, account, item, reason))
			}
			continue
		}
		confirmed = append(confirmed, item)
	}

	// Actions run in the order Exchange applies them. A message moves or is
	// deleted only after its earlier actions succeeded, so a failure leaves
	// it where it was and reports the step that failed.
	failed := make([]error, len(confirmed))
	pending := func() ([]int, []ews.RuleItem) {
		var indexes []int
		var items []ews.RuleItem
		for i, item := range confirmed {
			if failed[i] == nil {
				indexes, items = append(indexes, i), append(items, item)
			}
		}
		return indexes, items
	}
	record := func(step string, indexes []int, errs []error) {
		for n, err := range errs {
			if err != nil && failed[indexes[n]] == nil {
				failed[indexes[n]] = fmt.Errorf("%s failed; re-read the message before retrying: %w", step, err)
			}
		}
	}
	actions := evaluator.Rule.Actions
	if indexes, items := pending(); actions.MarkAsRead && len(items) > 0 {
		errs, err := client.MarkItemsRead(ctx, items)
		record("marking it read", indexes, errs)
		if err != nil {
			return finishApply(references, account, out, confirmed, failed, len(items) > 0), fmt.Errorf("marking messages read failed partway, so nothing was moved or deleted: %w", err)
		}
	}
	var batchErr error
	if indexes, items := pending(); len(items) > 0 && (actions.MoveToFolder != nil || actions.Delete) {
		ids := make([]string, len(items))
		for i, item := range items {
			ids[i] = item.ID
		}
		var errs []error
		step := "moving it to Deleted Items"
		if actions.MoveToFolder != nil {
			step = "moving it"
			errs, batchErr = client.MoveItems(ctx, ids, actions.MoveToFolder.Folder)
		} else {
			errs, batchErr = client.DeleteItems(ctx, ids)
		}
		record(step, indexes, errs)
	}
	out = finishApply(references, account, out, confirmed, failed, false)
	if batchErr == nil && len(plan.ItemIDs) > len(batchIDs) {
		plan.ItemIDs = plan.ItemIDs[len(batchIDs):]
		out.Remaining = len(plan.ItemIDs)
		out.NextPlanToken = references.rememberRulePlan(plan)
	}
	return out, batchErr
}

// finishApply counts the outcome. With interrupted, messages without a
// recorded failure were not acted on either and count as skipped.
func finishApply(references *referenceStore, account string, out RuleApplyOutput, confirmed []ews.RuleItem, failed []error, interrupted bool) RuleApplyOutput {
	for i, item := range confirmed {
		if interrupted && failed[i] == nil {
			out.Skipped++
			if len(out.Skips) < ruleListCap {
				out.Skips = append(out.Skips, ruleMessage(references, account, item, "not acted on because an earlier step failed for the batch"))
			}
			continue
		}
		if failed[i] != nil {
			out.Failed++
			if len(out.Failures) < ruleListCap {
				out.Failures = append(out.Failures, ruleMessage(references, account, item, failed[i].Error()))
			}
			continue
		}
		out.Applied++
	}
	return out
}

// loadNeededDetails reads recipients and headers for the items whose outcome
// depends on them, replacing those items in place. It returns a read error
// per item.
func loadNeededDetails(ctx context.Context, client *ews.Client, evaluator *ews.RuleEvaluator, items []ews.RuleItem) ([]error, error) {
	unreadable := make([]error, len(items))
	if !evaluator.UsesDetails() {
		return unreadable, nil
	}
	var indexes []int
	var ids []string
	for i, item := range items {
		if evaluator.NeedsDetails(item) {
			indexes = append(indexes, i)
			ids = append(ids, item.ID)
		}
	}
	loaded, errs, err := client.GetRuleItems(ctx, ids)
	if err != nil {
		return nil, err
	}
	for n, i := range indexes {
		if errs[n] != nil {
			unreadable[i] = errs[n]
			continue
		}
		items[i] = loaded[n]
	}
	return unreadable, nil
}

func describeRuleActions(ctx context.Context, client *ews.Client, actions *ews.RuleActions) ([]string, error) {
	var out []string
	if actions.MarkAsRead {
		out = append(out, "mark as read")
	}
	if folder := actions.MoveToFolder; folder != nil {
		name := folder.Folder
		if !ews.IsDistinguishedMailFolder(name) {
			names, err := client.FolderDisplayNames(ctx, []string{name})
			if err != nil {
				return nil, err
			}
			if names[name] == "" {
				return nil, errors.New("the rule's target folder could not be read, so it may have been deleted; nothing was changed")
			}
			name = names[name]
		}
		out = append(out, fmt.Sprintf("move to folder %q", name))
	}
	if actions.Delete {
		out = append(out, "move to Deleted Items")
	}
	return out, nil
}

func ruleMessage(references *referenceStore, account string, item ews.RuleItem, reason string) RuleMessage {
	message := RuleMessage{Reference: references.rememberObject("message", account, item.ID), Subject: item.Subject, Reason: reason}
	message.Sender = item.Sender.Email
	if message.Sender == "" {
		message.Sender = item.From.Email
	}
	if !item.Received.IsZero() {
		message.Received = item.Received.UTC().Format(time.RFC3339)
	}
	return message
}

func rulesFingerprint(rules []ews.InboxRule) string {
	encoded, _ := json.Marshal(rules)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}
