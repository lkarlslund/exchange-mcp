package ews

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const folderID = "AAMkADAwATM0MDAAMS1iNTcwLWI2NTEtMDACLTAwCgAuAAAAAAA="

func getInboxRulesResponse() string {
	return `<?xml version="1.0" encoding="utf-8"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>
<GetInboxRulesResponse ResponseClass="Success" xmlns="http://schemas.microsoft.com/exchange/services/2006/messages">
<ResponseCode>NoError</ResponseCode>
<OutlookRuleBlobExists>true</OutlookRuleBlobExists>
<InboxRules>
<Rule xmlns="http://schemas.microsoft.com/exchange/services/2006/types">
<RuleId>AQAAAAAAAAE=</RuleId><DisplayName>Newsletters</DisplayName><Priority>1</Priority><IsEnabled>true</IsEnabled>
<Conditions>
<ContainsSubjectStrings><String>newsletter</String><String>digest</String></ContainsSubjectStrings>
<FromAddresses><Address><Name>News</Name><EmailAddress>news@example.com</EmailAddress><RoutingType>SMTP</RoutingType></Address></FromAddresses>
<WithinSizeRange><MinimumSize>10</MinimumSize></WithinSizeRange>
</Conditions>
<Exceptions><Importance>High</Importance></Exceptions>
<Actions><MarkAsRead>true</MarkAsRead><MoveToFolder><FolderId Id="` + folderID + `" ChangeKey="AQ=="/></MoveToFolder><StopProcessingRules>true</StopProcessingRules></Actions>
</Rule>
<Rule xmlns="http://schemas.microsoft.com/exchange/services/2006/types">
<RuleId>AQAAAAAAAAI=</RuleId><DisplayName>Future</DisplayName><Priority>2</Priority><IsEnabled>false</IsEnabled><IsNotSupported>true</IsNotSupported>
<Conditions><SomeFutureCondition>true</SomeFutureCondition></Conditions>
<Actions><Delete>true</Delete></Actions>
</Rule>
</InboxRules>
</GetInboxRulesResponse></s:Body></s:Envelope>`
}

func TestGetInboxRulesDecodesRules(t *testing.T) {
	var requestBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		requestBody = string(data)
		_, _ = io.WriteString(w, getInboxRulesResponse())
	}))
	defer server.Close()

	got, err := New(server.URL, "user", "password", "me@example.com", false).GetInboxRules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(requestBody, `<m:GetInboxRules><m:MailboxSmtpAddress>me@example.com</m:MailboxSmtpAddress></m:GetInboxRules>`) {
		t.Fatalf("request = %s", requestBody)
	}
	if !got.OutlookRuleBlobExists || len(got.Rules) != 2 {
		t.Fatalf("GetInboxRules() = %+v", got)
	}
	rule := got.Rules[0]
	if rule.ID != "AQAAAAAAAAE=" || rule.DisplayName != "Newsletters" || rule.Priority != 1 || !rule.IsEnabled {
		t.Fatalf("rule = %+v", rule)
	}
	if c := rule.Conditions; c == nil || strings.Join(c.ContainsSubjectStrings, ",") != "newsletter,digest" ||
		len(c.FromAddresses) != 1 || c.FromAddresses[0].Email != "news@example.com" || c.FromAddresses[0].Name != "News" ||
		c.WithinSizeRange == nil || c.WithinSizeRange.MinimumKB == nil || *c.WithinSizeRange.MinimumKB != 10 || c.WithinSizeRange.MaximumKB != nil {
		t.Fatalf("conditions = %+v", rule.Conditions)
	}
	if rule.Exceptions == nil || rule.Exceptions.Importance != "High" {
		t.Fatalf("exceptions = %+v", rule.Exceptions)
	}
	if a := rule.Actions; a == nil || a.MoveToFolder == nil || a.MoveToFolder.Folder != folderID || !a.MarkAsRead || !a.StopProcessingRules || a.Delete {
		t.Fatalf("actions = %+v", rule.Actions)
	}
	if len(rule.Unmodeled) != 0 {
		t.Fatalf("modeled rule reports unmodeled elements %v", rule.Unmodeled)
	}
	future := got.Rules[1]
	if !future.IsNotSupported || strings.Join(future.Unmodeled, ",") != "conditions.SomeFutureCondition" {
		t.Fatalf("future rule = %+v", future)
	}
	if _, err := ruleXML(future, true); err == nil || !strings.Contains(err.Error(), "SomeFutureCondition") {
		t.Fatalf("writing a rule with unmodeled elements: err = %v", err)
	}
}

// A decoded rule written back must produce the same elements in EWS schema
// order, or SetRuleOperation fails validation.
func TestRuleXMLRoundTripsInSchemaOrder(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, getInboxRulesResponse())
	}))
	defer server.Close()
	rules, err := New(server.URL, "user", "password", "", false).GetInboxRules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got, err := ruleXML(rules.Rules[0], true)
	if err != nil {
		t.Fatal(err)
	}
	want := `<t:Rule><t:RuleId>AQAAAAAAAAE=</t:RuleId><t:DisplayName>Newsletters</t:DisplayName><t:Priority>1</t:Priority><t:IsEnabled>true</t:IsEnabled><t:IsInError>false</t:IsInError>` +
		`<t:Conditions><t:ContainsSubjectStrings><t:String>newsletter</t:String><t:String>digest</t:String></t:ContainsSubjectStrings>` +
		`<t:FromAddresses><t:Address><t:Name>News</t:Name><t:EmailAddress>news@example.com</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType></t:Address></t:FromAddresses>` +
		`<t:WithinSizeRange><t:MinimumSize>10</t:MinimumSize></t:WithinSizeRange></t:Conditions>` +
		`<t:Exceptions><t:Importance>High</t:Importance></t:Exceptions>` +
		`<t:Actions><t:MarkAsRead>true</t:MarkAsRead><t:MoveToFolder><t:FolderId Id="` + folderID + `"/></t:MoveToFolder><t:StopProcessingRules>true</t:StopProcessingRules></t:Actions></t:Rule>`
	if got != want {
		t.Fatalf("ruleXML() =\n%s\nwant\n%s", got, want)
	}
}

func TestRuleXMLValidates(t *testing.T) {
	valid := func() InboxRule {
		return InboxRule{DisplayName: "r", Priority: 1, Actions: &RuleActions{MarkAsRead: true}}
	}
	tests := map[string]func(*InboxRule){
		"no name":       func(r *InboxRule) { r.DisplayName = " " },
		"no priority":   func(r *InboxRule) { r.Priority = 0 },
		"no actions":    func(r *InboxRule) { r.Actions = &RuleActions{} },
		"importance":    func(r *InboxRule) { r.Conditions = &RulePredicates{Importance: "urgent"} },
		"display name":  func(r *InboxRule) { r.Actions.MoveToFolder = &RuleFolder{Folder: "My Newsletters"} },
		"empty address": func(r *InboxRule) { r.Actions.ForwardToRecipients = []RuleAddress{{Name: "x"}} },
		"date range": func(r *InboxRule) {
			r.Conditions = &RulePredicates{WithinDateRange: &RuleDateRange{Start: "2026-01-02"}}
		},
	}
	for name, mutate := range tests {
		rule := valid()
		mutate(&rule)
		if _, err := ruleXML(rule, false); err == nil {
			t.Errorf("%s: ruleXML() unexpectedly succeeded", name)
		}
	}
	rule := valid()
	rule.Conditions = &RulePredicates{Importance: "high", FlaggedForAction: "fyi"}
	rule.Actions.MoveToFolder = &RuleFolder{Folder: "JunkEmail"}
	got, err := ruleXML(rule, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<t:FlaggedForAction>FYI</t:FlaggedForAction>`, `<t:Importance>High</t:Importance>`, `<t:DistinguishedFolderId Id="junkemail"/>`} {
		if !strings.Contains(got, want) {
			t.Errorf("ruleXML() = %s, missing %s", got, want)
		}
	}
	if strings.Contains(got, "RuleId") {
		t.Errorf("create rule includes a RuleId: %s", got)
	}
}

func TestVerifyStoredPredicates(t *testing.T) {
	want := InboxRule{Priority: 1, Exceptions: &RulePredicates{
		FromAddresses: []RuleAddress{{Email: "Billing@Example.com"}}, Importance: "high",
		ContainsHeaderStrings: []string{"invoice", "receipt", "invoice"},
		WithinDateRange:       &RuleDateRange{Start: "2026-10-31T12:00:00+01:00"},
	}}
	got := InboxRule{ID: "r", Priority: 1, Conditions: &RulePredicates{}, Exceptions: &RulePredicates{
		FromAddresses: []RuleAddress{{Email: "billing@example.com", Name: "Billing", RoutingType: "SMTP"}}, Importance: "High",
		ContainsHeaderStrings: []string{"receipt", "invoice"},
		WithinDateRange:       &RuleDateRange{Start: "2026-10-31T11:00:00Z"},
	}}
	if err := want.VerifyStored(got); err != nil {
		t.Fatalf("equivalent predicates failed verification: %v", err)
	}
	if want.Exceptions.FromAddresses[0].Email != "Billing@Example.com" || len(want.Exceptions.ContainsHeaderStrings) != 3 || want.Exceptions.WithinDateRange.Start != "2026-10-31T12:00:00+01:00" {
		t.Fatal("verification modified the requested predicates")
	}
	got.Exceptions.FromAddresses[0].Email = "someone-else@example.com"
	if err := want.VerifyStored(got); err == nil || !strings.Contains(err.Error(), "exceptions") {
		t.Fatalf("different exception address: %v", err)
	}
	want.Exceptions = &RulePredicates{}
	got.Exceptions = nil
	if err := want.VerifyStored(got); err != nil {
		t.Fatalf("empty and omitted predicates should be equivalent: %v", err)
	}
	want.Conditions = &RulePredicates{ContainsHeaderStrings: []string{"List-Unsubscribe"}}
	if err := want.VerifyStored(got); err == nil || !strings.Contains(err.Error(), "conditions") {
		t.Fatalf("missing conditions: %v", err)
	}
}

func TestUpdateInboxRulesSendsOperationsAndReportsErrors(t *testing.T) {
	var requestBody string
	response := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		requestBody = string(data)
		_, _ = io.WriteString(w, response)
	}))
	defer server.Close()
	client := New(server.URL, "user", "password", "", false)
	wrap := func(inner string) string {
		return `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>` + inner + `</s:Body></s:Envelope>`
	}

	response = wrap(`<UpdateInboxRulesResponse ResponseClass="Success"><ResponseCode>NoError</ResponseCode></UpdateInboxRulesResponse>`)
	rule := InboxRule{DisplayName: "r", Priority: 3, IsEnabled: true, Actions: &RuleActions{Delete: true}}
	if err := client.UpdateInboxRules(context.Background(), []RuleOperation{{Create: &rule}, {DeleteID: "old"}}, true); err != nil {
		t.Fatal(err)
	}
	want := `<m:UpdateInboxRules><m:RemoveOutlookRuleBlob>true</m:RemoveOutlookRuleBlob><m:Operations>` +
		`<t:CreateRuleOperation><t:Rule><t:DisplayName>r</t:DisplayName><t:Priority>3</t:Priority><t:IsEnabled>true</t:IsEnabled><t:IsInError>false</t:IsInError><t:Conditions/><t:Exceptions/><t:Actions><t:Delete>true</t:Delete></t:Actions></t:Rule></t:CreateRuleOperation>` +
		`<t:DeleteRuleOperation><t:RuleId>old</t:RuleId></t:DeleteRuleOperation></m:Operations></m:UpdateInboxRules>`
	if !strings.Contains(requestBody, want) {
		t.Fatalf("request = %s\nwant %s", requestBody, want)
	}

	response = wrap(`<UpdateInboxRulesResponse ResponseClass="Error"><MessageText>blob</MessageText><ResponseCode>ErrorOutlookRuleBlobExists</ResponseCode></UpdateInboxRulesResponse>`)
	if err := client.UpdateInboxRules(context.Background(), []RuleOperation{{DeleteID: "old"}}, false); !errors.Is(err, ErrOutlookRuleBlobExists) {
		t.Fatalf("blob error = %v", err)
	}

	response = wrap(`<UpdateInboxRulesResponse ResponseClass="Error"><MessageText>bad</MessageText><ResponseCode>ErrorInboxRulesValidationError</ResponseCode>` +
		`<RuleOperationErrors><RuleOperationError><OperationIndex>0</OperationIndex><ValidationErrors><Error>` +
		`<FieldURI>RuleActions</FieldURI><ErrorCode>MissingAction</ErrorCode><ErrorMessage>No action</ErrorMessage><FieldValue/></Error></ValidationErrors></RuleOperationError></RuleOperationErrors>` +
		`</UpdateInboxRulesResponse>`)
	err := client.UpdateInboxRules(context.Background(), []RuleOperation{{DeleteID: "old"}}, false)
	if err == nil || !strings.Contains(err.Error(), "rule operation 0: RuleActions MissingAction: No action") {
		t.Fatalf("validation error = %v", err)
	}
}
