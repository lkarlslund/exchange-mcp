package ews

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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
	if !evaluator.NeedsDetails(item) {
		t.Fatal("recipient rule does not ask for recipients")
	}
	if got := evaluator.Evaluate(item); got.Match {
		t.Fatalf("matched without recipients: %+v", got)
	}
	item.DetailsLoaded = true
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
		"mixed exceptions": func(r []InboxRule) {
			r[1].Exceptions = &RulePredicates{Importance: "High", ContainsSubjectStrings: []string{"x"}}
		},
		"unsupported exception": func(r []InboxRule) { r[1].Exceptions = &RulePredicates{HasAttachments: true} },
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

// Exchange 2019 refuses UpdateItem without a change key
// (ErrorChangeKeyRequiredForWriteOperations), so an update that was not
// given one reads it first and sends it.
func TestSetMessageReadSendsTheCurrentChangeKey(t *testing.T) {
	var requests []string
	client := folderServer(t, &requests, func(action string) string {
		if action == "GetItem" {
			return `<GetItemResponse><ResponseMessages><GetItemResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode>` +
				`<Items><Message><ItemId Id="item" ChangeKey="CK1"/></Message></Items></GetItemResponseMessage></ResponseMessages></GetItemResponse>`
		}
		return `<UpdateItemResponse><ResponseMessages><UpdateItemResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode></UpdateItemResponseMessage></ResponseMessages></UpdateItemResponse>`
	})
	if err := client.SetMessageRead(context.Background(), "item", true); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 2 || !strings.Contains(requests[1], `<t:ItemId Id="item" ChangeKey="CK1"/>`) {
		t.Fatalf("requests = %q", requests)
	}
}

func TestMarkItemsReadRequiresChangeKeys(t *testing.T) {
	var requests []string
	client := folderServer(t, &requests, func(string) string {
		return `<UpdateItemResponse><ResponseMessages>` +
			`<UpdateItemResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode></UpdateItemResponseMessage>` +
			`<UpdateItemResponseMessage ResponseClass="Error"><MessageText>changed</MessageText><ResponseCode>ErrorIrresolvableConflict</ResponseCode></UpdateItemResponseMessage>` +
			`</ResponseMessages></UpdateItemResponse>`
	})
	if _, err := client.MarkItemsRead(context.Background(), []RuleItem{{ID: "a"}}); err == nil {
		t.Fatal("MarkItemsRead without a change key unexpectedly succeeded")
	}
	errs, err := client.MarkItemsRead(context.Background(), []RuleItem{{ID: "a", ChangeKey: "k1"}, {ID: "b", ChangeKey: "k2"}})
	if err != nil {
		t.Fatal(err)
	}
	if errs[0] != nil || errs[1] == nil || !strings.Contains(errs[1].Error(), "ErrorIrresolvableConflict") {
		t.Fatalf("per-item errors = %v", errs)
	}
	if !strings.Contains(requests[len(requests)-1], `<t:ItemId Id="b" ChangeKey="k2"/>`) {
		t.Fatalf("request lacks change key: %s", requests[len(requests)-1])
	}
}

func TestRuleEvaluatorHeaderConditionAndSingleKindException(t *testing.T) {
	rules := []InboxRule{{ID: "m", DisplayName: "Marketing", Priority: 1, IsEnabled: true,
		Conditions: &RulePredicates{ContainsHeaderStrings: []string{"List-Unsubscribe"}},
		Exceptions: &RulePredicates{FromAddresses: []RuleAddress{{Email: "security@example.com"}}},
		Actions:    &RuleActions{MoveToFolder: &RuleFolder{Folder: "junkemail"}}}}
	evaluator, err := NewRuleEvaluator(rules, "m")
	if err != nil {
		t.Fatal(err)
	}
	withHeaders := func(sender, headers string) RuleItem {
		item := message("x", sender)
		item.DetailsLoaded, item.Headers = true, headers
		return item
	}
	if item := message("x", "shop@example.com"); !evaluator.NeedsDetails(item) {
		t.Fatal("header condition does not ask for headers")
	}
	tests := []struct {
		name  string
		item  RuleItem
		match bool
		skip  string
	}{
		{"header present, case-insensitive", withHeaders("shop@example.com", "Received: x\r\nlist-unsubscribe: <mailto:u@example.com>\r\n"), true, ""},
		{"header absent", withHeaders("shop@example.com", "Received: x\r\n"), false, ""},
		{"exception exempts the sender", withHeaders("security@example.com", "List-Unsubscribe: <x>"), false, ""},
		{"no stored headers", withHeaders("shop@example.com", ""), false, ""},
	}
	for _, tt := range tests {
		got := evaluator.Evaluate(tt.item)
		if got.Match != tt.match || (tt.skip == "" && got.Skip != "") {
			t.Errorf("%s: Evaluate() = %+v, want match=%v", tt.name, got, tt.match)
		}
	}
	onBehalf := withHeaders("assistant@example.com", "List-Unsubscribe: <x>")
	onBehalf.From = smtp("security@example.com")
	if got := evaluator.Evaluate(onBehalf); got.Match || !strings.Contains(got.Skip, "exception may apply") {
		t.Errorf("ambiguous exception: %+v", got)
	}
}

func TestRuleEvaluatorAcceptsStopOnlyShield(t *testing.T) {
	shield := InboxRule{ID: "shield", DisplayName: "Shield", Priority: 1, IsEnabled: true,
		Conditions: &RulePredicates{FromAddresses: []RuleAddress{{Email: "billing@example.com"}}},
		Actions:    &RuleActions{StopProcessingRules: true}}
	evaluator, err := NewRuleEvaluator([]InboxRule{shield}, "shield")
	if err != nil {
		t.Fatal(err)
	}
	if got := evaluator.Evaluate(message("Invoice", "billing@example.com")); !got.Match {
		t.Fatalf("shield did not match protected sender: %+v", got)
	}
	if got := evaluator.Evaluate(message("Newsletter", "news@example.com")); got.Match {
		t.Fatalf("shield matched unrelated sender: %+v", got)
	}
	if err := checkApplicableActions(&RuleActions{}); err == nil {
		t.Fatal("empty actions unexpectedly accepted")
	}
	if err := checkApplicableActions(&RuleActions{StopProcessingRules: true, ForwardToRecipients: []RuleAddress{{Email: "other@example.com"}}}); err == nil {
		t.Fatal("unsupported action accepted alongside stop_processing_rules")
	}
}

func TestInterruptedMoveBatchDoesNotReportUnconfirmedItemsAsSuccessful(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls > 1 {
			http.Error(w, "interrupted", http.StatusGatewayTimeout)
			return
		}
		_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><MoveItemResponse><ResponseMessages>`+strings.Repeat(`<MoveItemResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode></MoveItemResponseMessage>`, ruleItemBatch)+`</ResponseMessages></MoveItemResponse></s:Body></s:Envelope>`)
	}))
	defer server.Close()
	ids := make([]string, ruleItemBatch*3)
	for i := range ids {
		ids[i] = "item"
	}
	errs, err := New(server.URL, "u", "p", "", false).MoveItems(context.Background(), ids, "junkemail")
	if err == nil {
		t.Fatal("expected interrupted batch error")
	}
	for i, itemErr := range errs {
		if (i < ruleItemBatch) != (itemErr == nil) {
			t.Fatalf("item %d outcome: %v", i, itemErr)
		}
	}
}

func TestRuleEvaluatorDateRanges(t *testing.T) {
	for _, tc := range []struct {
		name, start, end, received string
		match, skip                bool
	}{
		{"inside", "2025-01-01T00:00:00Z", "2026-01-01T00:00:00Z", "2025-06-01T00:00:00Z", true, false},
		{"at start", "2025-01-01T00:00:00Z", "", "2025-01-01T00:00:00Z", false, false},
		{"at end", "", "2026-01-01T00:00:00Z", "2026-01-01T00:00:00Z", false, false},
		{"offset at start", "2025-01-01T01:00:00+01:00", "", "2025-01-01T00:00:00Z", false, false},
		{"start only", "2025-01-01T00:00:00Z", "", "2027-01-01T00:00:00Z", true, false},
		{"end only", "", "2026-01-01T00:00:00Z", "2024-01-01T00:00:00Z", true, false},
		{"missing timestamp", "2025-01-01T00:00:00Z", "", "", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			date := &RulePredicates{WithinDateRange: &RuleDateRange{Start: tc.start, End: tc.end}}
			for _, exception := range []bool{false, true} {
				rule := InboxRule{ID: "r", DisplayName: "R", Priority: 1, IsEnabled: true, Actions: &RuleActions{StopProcessingRules: true}}
				if exception {
					rule.Exceptions = date
				} else {
					rule.Conditions = date
				}
				evaluator, err := NewRuleEvaluator([]InboxRule{rule}, "r")
				if err != nil {
					t.Fatal(err)
				}
				item := message("x", "me@example.com")
				if tc.received != "" {
					item.Received, err = time.Parse(time.RFC3339, tc.received)
					if err != nil {
						t.Fatal(err)
					}
				}
				got := evaluator.Evaluate(item)
				want := tc.match
				if exception && !tc.skip {
					want = !want
				}
				if got.Match != want || (tc.skip && got.Skip == "") {
					t.Fatalf("exception=%v got=%+v want match=%v", exception, got, want)
				}
			}
		})
	}
	for _, r := range []*RuleDateRange{{}, {Start: "2025-01-01"}, {Start: "2026-01-01T00:00:00Z", End: "2025-01-01T00:00:00Z"}} {
		if _, err := compilePredicates("condition", RulePredicates{WithinDateRange: r}); err == nil {
			t.Fatalf("accepted invalid range %+v", r)
		}
	}
}
