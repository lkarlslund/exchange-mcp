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
	defaultRuleScan = 5000
	maximumRuleScan = 50000
	ruleListCap     = 50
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
	Account  string        `json:"account"`
	RuleID   string        `json:"rule_id"`
	RuleName string        `json:"rule_name"`
	Planned  int           `json:"planned"`
	Applied  int           `json:"applied"`
	Skipped  int           `json:"skipped"`
	Skips    []RuleMessage `json:"skips,omitempty"`
	Failed   int           `json:"failed"`
	Failures []RuleMessage `json:"failures,omitempty"`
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
	folderID, err := client.FolderID(ctx, folder)
	if err != nil {
		return RulePreviewOutput{}, err
	}
	actions, err := describeRuleActions(ctx, client, evaluator.Rule.Actions)
	if err != nil {
		return RulePreviewOutput{}, err
	}
	items, truncated, err := client.ScanFolderForRules(ctx, folderID, clampLimit(in.Limit, defaultRuleScan, maximumRuleScan))
	if err != nil {
		return RulePreviewOutput{}, err
	}
	unreadable, err := loadNeededRecipients(ctx, client, evaluator, items)
	if err != nil {
		return RulePreviewOutput{}, err
	}
	out := RulePreviewOutput{
		Account: account, RuleID: evaluator.Rule.ID, RuleName: evaluator.Rule.DisplayName, IsEnabled: evaluator.Rule.IsEnabled,
		Actions: actions, Scanned: len(items), Truncated: truncated, Matches: []RuleMessage{},
	}
	var matched []string
	for i, item := range items {
		decision := evaluator.Evaluate(item)
		if unreadable[i] != nil {
			decision = ews.RuleDecision{Skip: "undecidable: its recipients could not be read: " + unreadable[i].Error()}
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
	}
	if len(matched) > 0 {
		out.PlanToken = references.rememberRulePlan(rulePlanState{
			Account: account, RuleID: evaluator.Rule.ID, FolderID: folderID, RulesFingerprint: rulesFingerprint(rules), ItemIDs: matched,
		})
	}
	if truncated {
		out.Note = "the folder holds more messages than were scanned; after applying, preview again or raise limit to cover the rest"
	}
	return out, nil
}

// applyRulePlan acts on the messages a preview found. It refuses when any
// rule changed since, and re-reads and re-evaluates every message, skipping
// those that left the folder or no longer match.
func applyRulePlan(ctx context.Context, client *ews.Client, references *referenceStore, account string, rules []ews.InboxRule, token string) (RuleApplyOutput, error) {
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
	items, readErrs, err := client.GetRuleItems(ctx, plan.ItemIDs)
	if err != nil {
		return out, fmt.Errorf("re-reading the planned messages failed; nothing was changed: %w", err)
	}
	var confirmed []ews.RuleItem
	for i, item := range items {
		reason := ""
		switch {
		case readErrs[i] != nil:
			reason = "no longer readable, probably moved or deleted: " + readErrs[i].Error()
			item = ews.RuleItem{ID: plan.ItemIDs[i]}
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

	ids := make([]string, len(confirmed))
	for i, item := range confirmed {
		ids[i] = item.ID
	}
	failed := make([]error, len(confirmed))
	record := func(errs []error) {
		for i, err := range errs {
			if err != nil && failed[i] == nil {
				failed[i] = err
			}
		}
	}
	actions := evaluator.Rule.Actions
	if len(ids) > 0 && actions.MarkAsRead {
		errs, err := client.MarkItemsRead(ctx, ids)
		record(errs)
		if err != nil {
			return finishApply(references, account, out, confirmed, failed), fmt.Errorf("marking messages read failed, so nothing was moved or deleted: %w", err)
		}
	}
	var batchErr error
	if len(ids) > 0 {
		var errs []error
		switch {
		case actions.MoveToFolder != nil:
			errs, batchErr = client.MoveItems(ctx, ids, actions.MoveToFolder.Folder)
		case actions.Delete:
			errs, batchErr = client.DeleteItems(ctx, ids)
		}
		record(errs)
	}
	return finishApply(references, account, out, confirmed, failed), batchErr
}

func finishApply(references *referenceStore, account string, out RuleApplyOutput, confirmed []ews.RuleItem, failed []error) RuleApplyOutput {
	for i, item := range confirmed {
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

// loadNeededRecipients reads recipients for the items whose outcome depends
// on them, replacing those items in place. It returns a read error per item.
func loadNeededRecipients(ctx context.Context, client *ews.Client, evaluator *ews.RuleEvaluator, items []ews.RuleItem) ([]error, error) {
	unreadable := make([]error, len(items))
	if !evaluator.UsesRecipients() {
		return unreadable, nil
	}
	var indexes []int
	var ids []string
	for i, item := range items {
		if evaluator.NeedsRecipients(item) {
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
