package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"example.com/exchange-mcp/internal/ews"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type ExchangeRulesInput struct {
	Action                string              `json:"action" jsonschema:"Operation to perform"`
	Account               string              `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	RuleID                string              `json:"rule_id,omitempty" jsonschema:"Rule ID returned by list; required by get, update, and delete"`
	DisplayName           string              `json:"display_name,omitempty" jsonschema:"Rule name; required by create"`
	Priority              *int                `json:"priority,omitempty" jsonschema:"Evaluation order starting at 1; create defaults to after the last rule"`
	IsEnabled             *bool               `json:"is_enabled,omitempty" jsonschema:"Whether the rule runs; create defaults to true"`
	Conditions            *ews.RulePredicates `json:"conditions,omitempty" jsonschema:"Conditions that must all match; omit on create to match every message. update replaces the whole conditions object when supplied, and {} clears it"`
	Exceptions            *ews.RulePredicates `json:"exceptions,omitempty" jsonschema:"Conditions that exempt a message from the rule. update replaces the whole exceptions object when supplied, and {} clears it"`
	Actions               *ews.RuleActions    `json:"actions,omitempty" jsonschema:"What the rule does; required by create. update replaces the whole actions object when supplied"`
	Folder                string              `json:"folder,omitempty" jsonschema:"Folder preview evaluates: canonical name, compact folder_ref, or mailbox-relative path such as Archives/2020; defaults to inbox. apply uses the folder saved in the plan"`
	Limit                 int                 `json:"limit,omitempty" jsonschema:"Maximum matching messages preview plans or planned messages apply attempts; defaults to 400. Preview caps at 50000; apply caps at 400"`
	ScanLimit             int                 `json:"scan_limit,omitempty" jsonschema:"Maximum messages preview examines, including nonmatches and skips; defaults to 1000 and caps at 50000. Independent of limit; newest first"`
	PlanToken             string              `json:"plan_token,omitempty" jsonschema:"plan_token returned by preview, or next_plan_token returned by apply; required by apply"`
	RemoveOutlookRuleBlob bool                `json:"remove_outlook_rule_blob,omitempty" jsonschema:"Required when list reports outlook_rule_blob_exists: Exchange then changes rules only after removing Outlook's rule blob, which deletes rules that exist only in Outlook on the client. Set only after the user agrees"`
}

type RulesOutput struct {
	Account               string          `json:"account"`
	OutlookRuleBlobExists bool            `json:"outlook_rule_blob_exists"`
	Rules                 []ews.InboxRule `json:"rules"`
}

type RuleOutput struct {
	Account string        `json:"account"`
	Rule    ews.InboxRule `json:"rule"`
}

type RuleMutationOutput struct {
	Account string         `json:"account"`
	Success bool           `json:"success"`
	RuleID  string         `json:"rule_id,omitempty"`
	Rule    *ews.InboxRule `json:"rule,omitempty"`
}

func registerRuleTools(server *mcp.Server, clients map[string]*ews.Client, defaultAccount string, mutable bool, references *referenceStore) {
	actions := []string{"list", "get", "preview"}
	if mutable {
		actions = append(actions, "create", "update", "delete", "apply")
	}
	mcp.AddTool(server, actionTool[ExchangeRulesInput](
		"exchange_rules",
		"Work with server-side Exchange Inbox rules, which run on the server for every arriving message whether or not a client is open. Read actions: list, get, preview. Rules report conditions, exceptions, and actions; folder targets carry a compact folder_ref usable by exchange_search and exchange_move, and rules Exchange marks is_not_supported or is_in_error, or that report unmodeled_elements, are best fixed in Outlook. Exchange runs rules only when mail arrives; to run one on mail already in a folder, call preview with rule_id (and optionally folder), which changes nothing and lists the messages the rule would act on, the messages skipped and why, and a plan_token; after the user confirms, apply with that plan_token acts on at most 400 of those messages per call; while next_plan_token is returned, continue apply with it to finish the same approved plan, re-checking each one and refusing if any rule changed. preview limit caps matching messages (default 400); scan_limit separately caps examined messages (default 1000). preview scans one folder, inbox by default, so pass folder (a canonical name, folder_ref, or path such as Archives/2020) to sweep mail already filed elsewhere. apply and continuations retain that source folder from the preview. preview supports conditions and exceptions using contains_subject_strings, contains_header_strings, from_addresses, sent_to_addresses, importance, and within_date_range (exceptions limited to one kind), and actions move_to_folder, delete, mark_as_read, and stop_processing_rules; a refusal for anything else is a limitation of this server, not a fault in the rule, so do not change the rule because of it. Mutation actions, when available: create, update, delete, apply. update is a patch: display_name, priority, and is_enabled change individually, while a supplied conditions, exceptions, or actions object replaces that whole section; the stored rule is returned for verification. If list reports outlook_rule_blob_exists, Exchange refuses changes unless remove_outlook_rule_blob is true, which deletes Outlook's client-only rules; ask the user first. Forward, redirect, and delete actions send mail out of the mailbox or destroy it without further confirmation. Mutation actions change external mailbox state and must only be used when the user explicitly requests that change.",
		actions,
		mutable,
	), func(ctx context.Context, _ *mcp.CallToolRequest, in ExchangeRulesInput) (*mcp.CallToolResult, any, error) {
		client, account, err := clientFor(clients, defaultAccount, in.Account)
		if err != nil {
			return nil, nil, err
		}
		if !slices.Contains(actions, in.Action) {
			if slices.Contains([]string{"create", "update", "delete", "apply"}, in.Action) {
				return nil, nil, fmt.Errorf("exchange_rules action %s is disabled", in.Action)
			}
			return nil, nil, fmt.Errorf("unsupported exchange_rules action %q", in.Action)
		}
		current, err := client.GetInboxRules(ctx)
		if err != nil {
			return nil, nil, err
		}
		view := ruleView{ctx: ctx, client: client, references: references, account: account}
		switch in.Action {
		case "list":
			return nil, RulesOutput{Account: account, OutlookRuleBlobExists: current.OutlookRuleBlobExists, Rules: view.present(current.Rules)}, nil
		case "get":
			rule, err := findRule(current.Rules, in.RuleID)
			if err != nil {
				return nil, nil, err
			}
			return nil, RuleOutput{Account: account, Rule: view.present([]ews.InboxRule{rule})[0]}, nil
		case "preview":
			out, err := previewRule(ctx, client, references, account, current.Rules, in)
			return nil, out, err
		case "apply":
			out, err := applyRulePlan(ctx, client, references, account, current.Rules, in.PlanToken, in.Limit)
			return nil, out, err
		}

		if current.OutlookRuleBlobExists && !in.RemoveOutlookRuleBlob {
			return nil, nil, fmt.Errorf("%w; ask the user, then repeat with remove_outlook_rule_blob: true", ews.ErrOutlookRuleBlobExists)
		}
		switch in.Action {
		case "create":
			rule, err := ruleForCreate(references, account, in, current.Rules)
			if err != nil {
				return nil, nil, err
			}
			if err := client.UpdateInboxRules(ctx, []ews.RuleOperation{{Create: &rule}}, in.RemoveOutlookRuleBlob); err != nil {
				return nil, nil, err
			}
			// UpdateInboxRules does not report the new rule's ID, so read
			// the rules again and report the one that was not there before.
			expected := rule
			// Exchange compacts priorities to consecutive positions.
			expected.Priority = min(rule.Priority, len(current.Rules)+1)
			stored, err := view.storedRule(expected, func(after []ews.InboxRule) (ews.InboxRule, bool) {
				return newRule(current.Rules, after, rule.DisplayName)
			})
			return nil, RuleMutationOutput{Account: account, Success: err == nil, RuleID: ruleID(stored), Rule: stored}, err
		case "update":
			existing, err := findRule(current.Rules, in.RuleID)
			if err != nil {
				return nil, nil, err
			}
			rule, err := patchRule(references, account, existing, in)
			if err != nil {
				return nil, nil, err
			}
			if err := client.UpdateInboxRules(ctx, []ews.RuleOperation{{Set: &rule}}, in.RemoveOutlookRuleBlob); err != nil {
				return nil, nil, err
			}
			expected := rule
			if in.Priority != nil {
				expected.Priority = min(rule.Priority, len(current.Rules))
			}
			stored, err := view.storedRule(expected, func(after []ews.InboxRule) (ews.InboxRule, bool) {
				found, err := findRule(after, rule.ID)
				return found, err == nil
			})
			return nil, RuleMutationOutput{Account: account, Success: err == nil, RuleID: rule.ID, Rule: stored}, err
		case "delete":
			if _, err := findRule(current.Rules, in.RuleID); err != nil {
				return nil, nil, err
			}
			err := client.UpdateInboxRules(ctx, []ews.RuleOperation{{DeleteID: in.RuleID}}, in.RemoveOutlookRuleBlob)
			return nil, RuleMutationOutput{Account: account, Success: err == nil, RuleID: in.RuleID}, err
		}
		return nil, nil, fmt.Errorf("unsupported exchange_rules action %q", in.Action)
	})
}

// ruleView renders rules for a caller: opaque folder IDs become folder_refs
// with their display names.
type ruleView struct {
	ctx        context.Context
	client     *ews.Client
	references *referenceStore
	account    string
}

func (v ruleView) present(rules []ews.InboxRule) []ews.InboxRule {
	var ids []string
	for _, rule := range rules {
		for _, folder := range ruleFolders(&rule) {
			if !slices.Contains(ids, folder.Folder) && strings.TrimSpace(folder.Folder) != "" && !ews.IsDistinguishedMailFolder(folder.Folder) {
				ids = append(ids, folder.Folder)
			}
		}
	}
	names, err := v.client.FolderDisplayNames(v.ctx, ids)
	if err != nil {
		// Names are a convenience; the rules themselves are still accurate.
		names = map[string]string{}
	}
	out := make([]ews.InboxRule, len(rules))
	for i, rule := range rules {
		out[i] = cloneRule(rule)
		for _, folder := range ruleFolders(&out[i]) {
			if folder.Folder == "" || ews.IsDistinguishedMailFolder(folder.Folder) {
				continue
			}
			folder.DisplayName = names[folder.Folder]
			folder.Folder = v.references.rememberObject("folder", v.account, folder.Folder)
		}
	}
	return out
}

func (v ruleView) storedRule(expected ews.InboxRule, pick func([]ews.InboxRule) (ews.InboxRule, bool)) (*ews.InboxRule, error) {
	after, err := v.client.GetInboxRules(v.ctx)
	if err != nil {
		return nil, fmt.Errorf("Exchange acknowledged the write, but reading it back failed; the mailbox may already have changed: %w", err)
	}
	rule, ok := pick(after.Rules)
	if !ok {
		return nil, errors.New("Exchange acknowledged the write, but the rule could not be identified when reading it back; run list before retrying")
	}
	presented := v.present([]ews.InboxRule{rule})
	return &presented[0], expected.VerifyStored(rule)
}

func ruleForCreate(references *referenceStore, account string, in ExchangeRulesInput, existing []ews.InboxRule) (ews.InboxRule, error) {
	if strings.TrimSpace(in.DisplayName) == "" {
		return ews.InboxRule{}, errors.New("create requires display_name")
	}
	if in.Actions == nil {
		return ews.InboxRule{}, errors.New("create requires actions")
	}
	rule := ews.InboxRule{DisplayName: in.DisplayName, IsEnabled: true, Conditions: in.Conditions, Exceptions: in.Exceptions, Actions: in.Actions}
	if in.IsEnabled != nil {
		rule.IsEnabled = *in.IsEnabled
	}
	rule.Priority = 1
	for _, other := range existing {
		rule.Priority = max(rule.Priority, other.Priority+1)
	}
	if in.Priority != nil {
		rule.Priority = *in.Priority
	}
	return rule, resolveRuleFolders(references, account, &rule)
}

func patchRule(references *referenceStore, account string, existing ews.InboxRule, in ExchangeRulesInput) (ews.InboxRule, error) {
	if in.DisplayName == "" && in.Priority == nil && in.IsEnabled == nil && in.Conditions == nil && in.Exceptions == nil && in.Actions == nil {
		return ews.InboxRule{}, errors.New("update requires at least one of display_name, priority, is_enabled, conditions, exceptions, or actions")
	}
	if existing.IsNotSupported {
		return ews.InboxRule{}, fmt.Errorf("rule %q uses features Exchange Web Services cannot edit; change it in Outlook", existing.DisplayName)
	}
	rule := cloneRule(existing)
	// Sections the caller supplies may name folder_refs; the stored sections
	// already carry raw Exchange IDs and must not be resolved again.
	supplied := ews.InboxRule{Conditions: in.Conditions, Exceptions: in.Exceptions, Actions: in.Actions}
	if err := resolveRuleFolders(references, account, &supplied); err != nil {
		return ews.InboxRule{}, err
	}
	if in.DisplayName != "" {
		rule.DisplayName = in.DisplayName
	}
	if in.Priority != nil {
		rule.Priority = *in.Priority
	}
	if in.IsEnabled != nil {
		rule.IsEnabled = *in.IsEnabled
	}
	if in.Conditions != nil {
		rule.Conditions = supplied.Conditions
	}
	if in.Exceptions != nil {
		rule.Exceptions = supplied.Exceptions
	}
	if in.Actions != nil {
		rule.Actions = supplied.Actions
	}
	return rule, nil
}

func resolveRuleFolders(references *referenceStore, account string, rule *ews.InboxRule) error {
	for _, folder := range ruleFolders(rule) {
		resolved, err := resolveFolderReference(references, account, strings.TrimSpace(folder.Folder))
		if err != nil {
			return err
		}
		folder.Folder = resolved
		folder.DisplayName = ""
	}
	return nil
}

// ruleFolders returns pointers to the rule's folder targets so callers can
// rewrite them in place. The rule must not share action structs with another
// rule; use cloneRule first.
func ruleFolders(rule *ews.InboxRule) []*ews.RuleFolder {
	if rule.Actions == nil {
		return nil
	}
	var folders []*ews.RuleFolder
	for _, folder := range []*ews.RuleFolder{rule.Actions.CopyToFolder, rule.Actions.MoveToFolder} {
		if folder != nil {
			folders = append(folders, folder)
		}
	}
	return folders
}

// cloneRule copies the parts of a rule that presentation and patching rewrite.
func cloneRule(rule ews.InboxRule) ews.InboxRule {
	if rule.Actions != nil {
		actions := *rule.Actions
		if actions.CopyToFolder != nil {
			folder := *actions.CopyToFolder
			actions.CopyToFolder = &folder
		}
		if actions.MoveToFolder != nil {
			folder := *actions.MoveToFolder
			actions.MoveToFolder = &folder
		}
		rule.Actions = &actions
	}
	return rule
}

func findRule(rules []ews.InboxRule, id string) (ews.InboxRule, error) {
	if strings.TrimSpace(id) == "" {
		return ews.InboxRule{}, errors.New("rule_id is required")
	}
	for _, rule := range rules {
		if rule.ID == id {
			return rule, nil
		}
	}
	return ews.InboxRule{}, fmt.Errorf("rule %q does not exist; run list for current rule IDs", id)
}

func newRule(before, after []ews.InboxRule, displayName string) (ews.InboxRule, bool) {
	var found []ews.InboxRule
	for _, rule := range after {
		if _, err := findRule(before, rule.ID); err != nil {
			found = append(found, rule)
		}
	}
	if len(found) == 1 {
		return found[0], true
	}
	for _, rule := range found {
		if rule.DisplayName == displayName {
			return rule, true
		}
	}
	return ews.InboxRule{}, false
}

func ruleID(rule *ews.InboxRule) string {
	if rule == nil {
		return ""
	}
	return rule.ID
}
