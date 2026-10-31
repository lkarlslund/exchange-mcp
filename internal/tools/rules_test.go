package tools

import (
	"strings"
	"testing"

	"example.com/exchange-mcp/internal/ews"
	"github.com/google/jsonschema-go/jsonschema"
)

const ruleFolderID = "AAMkADAwATM0MDAAMS1iNTcwLWI2NTEtMDACLTAwCgAuAAAAAAA="

func storedRule() ews.InboxRule {
	return ews.InboxRule{
		ID: "rule-1", DisplayName: "Newsletters", Priority: 2, IsEnabled: true,
		Conditions: &ews.RulePredicates{ContainsSubjectStrings: []string{"newsletter"}},
		Exceptions: &ews.RulePredicates{Importance: "High"},
		Actions:    &ews.RuleActions{MoveToFolder: &ews.RuleFolder{Folder: ruleFolderID}, StopProcessingRules: true},
	}
}

func TestPatchRuleChangesOnlySuppliedFields(t *testing.T) {
	references := newReferenceStore()
	disabled := false
	got, err := patchRule(references, "work", storedRule(), ExchangeRulesInput{RuleID: "rule-1", IsEnabled: &disabled})
	if err != nil {
		t.Fatal(err)
	}
	if got.IsEnabled || got.DisplayName != "Newsletters" || got.Priority != 2 ||
		got.Conditions.ContainsSubjectStrings[0] != "newsletter" || got.Exceptions.Importance != "High" ||
		got.Actions.MoveToFolder.Folder != ruleFolderID || !got.Actions.StopProcessingRules {
		t.Fatalf("patchRule() = %+v", got)
	}

	// A supplied section replaces that section whole, and {} clears it.
	ref := references.rememberObject("folder", "work", "BBMkADAwATM0MDAAMS1iNTcwLWI2NTEtMDACLTAwCgAuAAAAAAA=")
	got, err = patchRule(references, "work", storedRule(), ExchangeRulesInput{
		RuleID: "rule-1", Exceptions: &ews.RulePredicates{},
		Actions: &ews.RuleActions{CopyToFolder: &ews.RuleFolder{Folder: ref, DisplayName: "ignored"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Actions.MoveToFolder != nil || got.Actions.StopProcessingRules || got.Actions.CopyToFolder.Folder != "BBMkADAwATM0MDAAMS1iNTcwLWI2NTEtMDACLTAwCgAuAAAAAAA=" || got.Actions.CopyToFolder.DisplayName != "" {
		t.Fatalf("patchRule() actions = %+v", got.Actions)
	}
	if got.Exceptions == nil || got.Conditions.ContainsSubjectStrings[0] != "newsletter" {
		t.Fatalf("patchRule() sections = %+v / %+v", got.Conditions, got.Exceptions)
	}

	if _, err := patchRule(references, "work", storedRule(), ExchangeRulesInput{RuleID: "rule-1"}); err == nil {
		t.Fatal("empty patch unexpectedly succeeded")
	}
	unsupported := storedRule()
	unsupported.IsNotSupported = true
	if _, err := patchRule(references, "work", unsupported, ExchangeRulesInput{IsEnabled: &disabled}); err == nil {
		t.Fatal("patching an unsupported rule unexpectedly succeeded")
	}
	if _, err := patchRule(references, "other", storedRule(), ExchangeRulesInput{Actions: &ews.RuleActions{MoveToFolder: &ews.RuleFolder{Folder: ref}}}); err == nil {
		t.Fatal("cross-account folder_ref unexpectedly resolved")
	}
}

func TestPatchRuleDoesNotAliasTheStoredRule(t *testing.T) {
	stored := storedRule()
	name := "Renamed"
	if _, err := patchRule(newReferenceStore(), "work", stored, ExchangeRulesInput{DisplayName: name}); err != nil {
		t.Fatal(err)
	}
	present := cloneRule(stored)
	present.Actions.MoveToFolder.Folder = "folder_x"
	if stored.Actions.MoveToFolder.Folder != ruleFolderID {
		t.Fatal("cloneRule shares folder targets with the original")
	}
}

func TestRuleForCreateDefaults(t *testing.T) {
	existing := []ews.InboxRule{{Priority: 1}, {Priority: 4}}
	got, err := ruleForCreate(newReferenceStore(), "work", ExchangeRulesInput{
		DisplayName: "Junk", Actions: &ews.RuleActions{MoveToFolder: &ews.RuleFolder{Folder: "junkemail"}},
	}, existing)
	if err != nil {
		t.Fatal(err)
	}
	if got.Priority != 5 || !got.IsEnabled || got.Actions.MoveToFolder.Folder != "junkemail" {
		t.Fatalf("ruleForCreate() = %+v", got)
	}
	if _, err := ruleForCreate(newReferenceStore(), "work", ExchangeRulesInput{DisplayName: "x"}, nil); err == nil {
		t.Fatal("create without actions unexpectedly succeeded")
	}
}

func TestNewRuleFindsTheCreatedRule(t *testing.T) {
	before := []ews.InboxRule{{ID: "a", DisplayName: "A"}}
	after := []ews.InboxRule{{ID: "a", DisplayName: "A"}, {ID: "b", DisplayName: "B"}}
	if got, ok := newRule(before, after, "B"); !ok || got.ID != "b" {
		t.Fatalf("newRule() = %+v, %v", got, ok)
	}
	if _, ok := newRule(before, before, "B"); ok {
		t.Fatal("newRule() found a rule that was not created")
	}
}

func TestExchangeRulesSchemaHidesInternalFields(t *testing.T) {
	schema, err := jsonschema.For[ExchangeRulesInput](nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := schema.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{"move_to_folder", "forward_to_recipients", "contains_subject_strings", "remove_outlook_rule_blob"} {
		if !strings.Contains(text, want) {
			t.Errorf("schema lacks %s", want)
		}
	}
	for _, unwanted := range []string{`"Other"`, `"XMLName"`, "unmodeled_elements"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("schema exposes %s", unwanted)
		}
	}
}
