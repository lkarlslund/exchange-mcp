package ews

import (
	"errors"
	"strings"
	"testing"
)

func smtp(email string) RuleRecipient { return RuleRecipient{Email: email, RoutingType: "SMTP"} }

func message(subject, sender string) RuleItem {
	return RuleItem{ID: subject, Subject: subject, Sender: smtp(sender), From: smtp(sender), Importance: "Normal"}
}

func rulesForApply() []InboxRule {
	return []InboxRule{
		{ID: "first", DisplayName: "First", Priority: 1, IsEnabled: true,
			Conditions: &RulePredicates{FromAddresses: []RuleAddress{{Email: "boss@example.com"}}},
			Actions:    &RuleActions{MarkAsRead: true}},
		{ID: "news", DisplayName: "News", Priority: 2, IsEnabled: true,
			Conditions: &RulePredicates{
				ContainsSubjectStrings: []string{"Nye annoncer", "digest"},
				FromAddresses:          []RuleAddress{{Email: "News@Example.com", RoutingType: "SMTP"}, {Email: "boss@example.com"}},
			},
			Actions: &RuleActions{MoveToFolder: &RuleFolder{Folder: "junkemail"}, StopProcessingRules: true}},
		{ID: "disabled", DisplayName: "Disabled", Priority: 0, IsEnabled: false, IsNotSupported: true},
	}
}

func TestRuleEvaluatorMatchesExchangeSemantics(t *testing.T) {
	evaluator, err := NewRuleEvaluator(rulesForApply(), "news")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name  string
		item  RuleItem
		match bool
		skip  string
	}{
		{"case-insensitive substring and address", message("Weekly DIGEST #4", "news@example.com"), true, ""},
		{"any listed subject string", message("3 nye annoncer til dig", "NEWS@example.com"), true, ""},
		{"subject must match", message("Hello", "news@example.com"), false, ""},
		{"sender must match", message("digest", "other@example.com"), false, ""},
		{"no partial address match", message("digest", "xnews@example.com"), false, ""},
		{"earlier enabled rule claims it", message("digest", "boss@example.com"), false, `"First" (priority 1) runs first`},
	}
	for _, tt := range tests {
		got := evaluator.Evaluate(tt.item)
		if got.Match != tt.match || (tt.skip == "" && got.Skip != "") || !strings.Contains(got.Skip, tt.skip) {
			t.Errorf("%s: Evaluate() = %+v, want match=%v skip~%q", tt.name, got, tt.match, tt.skip)
		}
	}
}

// Exchange compares the sender, which differs from From on mail sent on
// behalf of someone. Only when the two disagree about the outcome is the
// message undecidable.
func TestRuleEvaluatorReportsSenderAmbiguity(t *testing.T) {
	evaluator, err := NewRuleEvaluator(rulesForApply(), "news")
	if err != nil {
		t.Fatal(err)
	}
	onBehalf := message("digest", "assistant@example.com")
	onBehalf.From = smtp("news@example.com")
	if got := evaluator.Evaluate(onBehalf); got.Match || !strings.Contains(got.Skip, "differ") {
		t.Errorf("on-behalf message: %+v", got)
	}
	bothUnlisted := message("digest", "a@example.com")
	bothUnlisted.From = smtp("b@example.com")
	if got := evaluator.Evaluate(bothUnlisted); got.Match || got.Skip != "" {
		t.Errorf("unlisted sender and From: %+v", got)
	}
	exchangeAddress := message("digest", "")
	exchangeAddress.Sender = RuleRecipient{Email: "/O=EXCHANGE/OU=GROUP/CN=RECIPIENTS/CN=USER", RoutingType: "EX"}
	if got := evaluator.Evaluate(exchangeAddress); got.Match || !strings.Contains(got.Skip, "not an SMTP address") {
		t.Errorf("EX sender: %+v", got)
	}
}

func TestRuleEvaluatorRecipients(t *testing.T) {
	rules := []InboxRule{{ID: "r", DisplayName: "R", Priority: 1, IsEnabled: true,
		Conditions: &RulePredicates{SentToAddresses: []RuleAddress{{Email: "alerts@example.com"}}},
		Actions:    &RuleActions{Delete: true}}}
	evaluator, err := NewRuleEvaluator(rules, "r")
	if err != nil {
		t.Fatal(err)
	}
	item := message("x", "someone@example.com")
	if !evaluator.NeedsRecipients(item) {
		t.Fatal("recipient rule does not ask for recipients")
	}
	if got := evaluator.Evaluate(item); got.Match {
		t.Fatalf("matched without recipients: %+v", got)
	}
	item.RecipientsLoaded = true
	item.Recipients = []RuleRecipient{smtp("me@example.com"), smtp("Alerts@Example.com")}
	if got := evaluator.Evaluate(item); !got.Match {
		t.Fatalf("Bcc/Cc/To recipient did not match: %+v", got)
	}
	item.Recipients = []RuleRecipient{smtp("me@example.com")}
	if got := evaluator.Evaluate(item); got.Match || got.Skip != "" {
		t.Fatalf("unlisted recipients: %+v", got)
	}
}

func TestRuleEvaluatorRefusesWhatItCannotDecide(t *testing.T) {
	base := func() []InboxRule { return rulesForApply() }
	tests := map[string]func([]InboxRule){
		"unsupported condition": func(r []InboxRule) { r[1].Conditions.ContainsBodyStrings = []string{"x"} },
		"exceptions":            func(r []InboxRule) { r[1].Exceptions = &RulePredicates{Importance: "High"} },
		"forwarding action":     func(r []InboxRule) { r[1].Actions.ForwardToRecipients = []RuleAddress{{Email: "x@example.com"}} },
		"non-SMTP address":      func(r []InboxRule) { r[1].Conditions.FromAddresses[0].RoutingType = "EX" },
		"earlier rule unknown":  func(r []InboxRule) { r[0].Conditions.HasAttachments = true },
		"not supported rule":    func(r []InboxRule) { r[1].IsNotSupported = true },
	}
	for name, mutate := range tests {
		rules := base()
		mutate(rules)
		_, err := NewRuleEvaluator(rules, "news")
		var notApplicable *NotApplicableError
		if !errors.As(err, &notApplicable) {
			t.Errorf("%s: error = %v, want NotApplicableError", name, err)
			continue
		}
		if !strings.Contains(err.Error(), "not a problem with the rule") || !strings.Contains(err.Error(), "Do not change") {
			t.Errorf("%s: error does not say the rule is fine: %v", name, err)
		}
	}
	// Disabled earlier rules never run on delivery, so they do not block.
	if _, err := NewRuleEvaluator(base(), "news"); err != nil {
		t.Fatalf("disabled unsupported rule blocked evaluation: %v", err)
	}
}
