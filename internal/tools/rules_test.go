package tools

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/exchange-mcp/internal/ews"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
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

// Exercise JSON input decoding, patching, SOAP serialization, and readback
// together. In particular a priority-only patch must send the old exceptions.
func TestRuleMutationsPreserveAndVerifyPredicatesAndPriority(t *testing.T) {
	for _, behavior := range []string{"persist", "drop exceptions", "drop exceptions on update", "ignore priority", "ignore create priority"} {
		t.Run(behavior, func(t *testing.T) {
			var stored *ews.InboxRule
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				data, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				var body strings.Builder
				if strings.Contains(r.Header.Get("SOAPAction"), "UpdateInboxRules") {
					var request struct {
						Body struct {
							Update struct {
								Operations struct {
									Create *ews.InboxRule `xml:"CreateRuleOperation>Rule"`
									Set    *ews.InboxRule `xml:"SetRuleOperation>Rule"`
								} `xml:"Operations"`
							} `xml:"UpdateInboxRules"`
						} `xml:"Body"`
					}
					if err := xml.Unmarshal(data, &request); err != nil {
						t.Error(err)
						return
					}
					incoming := request.Body.Update.Operations.Create
					if incoming == nil {
						incoming = request.Body.Update.Operations.Set
						if incoming == nil || incoming.ID != "catch-all" {
							t.Error("missing SetRuleOperation or rule ID")
							return
						}
					}
					if incoming.Conditions == nil || incoming.Exceptions == nil || !strings.Contains(string(data), "<t:IsInError>false</t:IsInError>") {
						t.Error("write omitted the complete rule representation")
					}
					if stored != nil && incoming.Priority != stored.Priority && (incoming.Exceptions == nil || len(incoming.Exceptions.FromAddresses) != 1) {
						t.Error("priority-only update discarded existing exceptions in the request")
					}
					incoming.ID = "catch-all"
					if behavior == "drop exceptions" || (behavior == "drop exceptions on update" && stored != nil) {
						incoming.Exceptions = nil
					}
					if behavior == "ignore priority" || behavior == "ignore create priority" {
						incoming.Priority = 2
					}
					stored = incoming
					body.WriteString(`<UpdateInboxRulesResponse ResponseClass="Success"><ResponseCode>NoError</ResponseCode></UpdateInboxRulesResponse>`)
				} else {
					body.WriteString(`<GetInboxRulesResponse ResponseClass="Success"><ResponseCode>NoError</ResponseCode><InboxRules><Rule><RuleId>shield</RuleId><DisplayName>Shield</DisplayName><Priority>1</Priority><IsEnabled>true</IsEnabled><Actions><StopProcessingRules>true</StopProcessingRules></Actions></Rule>`)
					if stored != nil {
						encoder := xml.NewEncoder(&body)
						if err := encoder.EncodeElement(stored, xml.StartElement{Name: xml.Name{Local: "Rule"}}); err != nil {
							t.Error(err)
						}
					}
					body.WriteString(`</InboxRules></GetInboxRulesResponse>`)
				}
				_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>`+body.String()+`</s:Body></s:Envelope>`)
			}))
			t.Cleanup(backend.Close)
			server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
			registerRuleTools(server, map[string]*ews.Client{"work": ews.New(backend.URL, "u", "p", "", false)}, "work", true, newReferenceStore())
			serverTransport, clientTransport := mcp.NewInMemoryTransports()
			ctx := context.Background()
			serverSession, err := server.Connect(ctx, serverTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = serverSession.Close() })
			client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
			session, err := client.Connect(ctx, clientTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = session.Close() })
			call := func(arguments string, wantError string) {
				t.Helper()
				result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "exchange_rules", Arguments: json.RawMessage(arguments)})
				if err != nil {
					t.Fatal(err)
				}
				if wantError != "" {
					data, _ := json.Marshal(result)
					if !result.IsError || !strings.Contains(string(data), wantError) {
						t.Fatalf("result = %s, want verification error containing %q", data, wantError)
					}
				} else if result.IsError {
					t.Fatalf("unexpected tool error: %+v", result.Content)
				}
			}
			create := `{"action":"create","display_name":"Catch-all","exceptions":{"from_addresses":[{"email":"billing@example.com"}]},"actions":{"stop_processing_rules":true}}`
			if behavior == "ignore create priority" {
				call(strings.Replace(create, `"action":"create"`, `"action":"create","priority":1`, 1), "priority: requested 1, stored 2")
				return
			}
			if behavior == "drop exceptions" {
				call(create, "exceptions")
				return
			}
			call(create, "")
			if behavior == "drop exceptions on update" {
				call(`{"action":"update","rule_id":"catch-all","priority":1}`, "exceptions")
				return
			}
			if behavior == "ignore priority" {
				call(`{"action":"update","rule_id":"catch-all","priority":1}`, "priority: requested 1, stored 2")
				return
			}
			call(`{"action":"update","rule_id":"catch-all","priority":1}`, "")
			call(`{"action":"update","rule_id":"catch-all","exceptions":{"contains_header_strings":["important"]}}`, "")
			call(`{"action":"update","rule_id":"catch-all","exceptions":{}}`, "")
		})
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
