package tools

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/exchange-mcp/internal/ews"
)

func TestApplyContinuesExactApprovedPlan(t *testing.T) {
	reads := map[string]int{}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		var req struct {
			Body struct {
				Get struct {
					IDs []struct {
						ID string `xml:"Id,attr"`
					} `xml:"ItemIds>ItemId"`
				} `xml:"GetItem"`
			} `xml:"Body"`
		}
		if err := xml.Unmarshal(data, &req); err != nil {
			t.Error(err)
			return
		}
		var messages strings.Builder
		for _, item := range req.Body.Get.IDs {
			reads[item.ID]++
			fmt.Fprintf(&messages, `<GetItemResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode><Items><Message><ItemId Id="%s"/><ParentFolderId Id="inbox-id"/><ItemClass>IPM.Note</ItemClass></Message></Items></GetItemResponseMessage>`, item.ID)
		}
		fmt.Fprintf(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><GetItemResponse><ResponseMessages>%s</ResponseMessages></GetItemResponse></s:Body></s:Envelope>`, messages.String())
	}))
	defer backend.Close()
	client := ews.New(backend.URL, "u", "p", "", false)
	refs := newReferenceStore()
	rules := []ews.InboxRule{{ID: "shield", DisplayName: "Shield", Priority: 1, IsEnabled: true, Actions: &ews.RuleActions{StopProcessingRules: true}}}
	ids := make([]string, 1349)
	for i := range ids {
		ids[i] = fmt.Sprintf("item-%d", i)
	}
	token := refs.rememberRulePlan(rulePlanState{Account: "work", RuleID: "shield", FolderID: "inbox-id", RulesFingerprint: rulesFingerprint(rules), ItemIDs: ids})
	processed := 0
	for round, count := range []int{100, 400, 400, 400, 49} {
		limit := 0
		if round == 0 {
			limit = 100
		}
		out, err := applyRulePlan(context.Background(), client, refs, "work", rules, token, limit)
		if err != nil {
			t.Fatal(err)
		}
		if out.Applied != count || out.Failed != 0 || out.Skipped != 0 {
			t.Fatalf("round %d: %+v", round, out)
		}
		processed += count
		if out.Remaining != 1349-processed {
			t.Fatalf("remaining: %+v", out)
		}
		token = out.NextPlanToken
	}
	if token != "" || len(reads) != 1349 {
		t.Fatalf("token=%q unique reads=%d", token, len(reads))
	}
	for id, count := range reads {
		if count != 1 {
			t.Fatalf("%s read %d times", id, count)
		}
	}
}

func TestPreviewSeparatesMatchAndScanLimits(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		limit, scan, matched, scanned int
		truncated                     bool
	}{
		{"skip nonmatches", 2, 5, 2, 4, true},
		{"scan bound", 2, 3, 1, 3, true},
		{"folder exhausted", 3, 5, 2, 5, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				data, _ := io.ReadAll(r.Body)
				body := ""
				if strings.Contains(r.Header.Get("SOAPAction"), "FindFolder") {
					name := "Archives"
					if strings.Contains(string(data), `<t:FolderId Id="`+ruleFolderID+`"/>`) {
						name = "2020"
					}
					body = `<FindFolderResponse><ResponseMessages><FindFolderResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode><RootFolder IncludesLastItemInRange="true"><Folders><Folder><FolderId Id="` + ruleFolderID + `"/><DisplayName>` + name + `</DisplayName></Folder></Folders></RootFolder></FindFolderResponseMessage></ResponseMessages></FindFolderResponse>`
				} else if strings.Contains(r.Header.Get("SOAPAction"), "GetFolder") {
					body = `<GetFolderResponse><ResponseMessages><GetFolderResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode><Folders><Folder><FolderId Id="` + ruleFolderID + `"/></Folder></Folders></GetFolderResponseMessage></ResponseMessages></GetFolderResponse>`
				} else {
					var req struct {
						Body struct {
							Find struct {
								Page struct {
									Size int `xml:"MaxEntriesReturned,attr"`
								} `xml:"IndexedPageItemView"`
							} `xml:"FindItem"`
						} `xml:"Body"`
					}
					if err := xml.Unmarshal(data, &req); err != nil {
						t.Error(err)
						return
					}
					size := min(req.Body.Find.Page.Size, 5)
					var items strings.Builder
					for i := 1; i <= size; i++ {
						subject := "other"
						if i%2 == 0 {
							subject = "match"
						}
						fmt.Fprintf(&items, `<Message><ItemId Id="item-%d"/><ItemClass>IPM.Note</ItemClass><Subject>%s</Subject></Message>`, i, subject)
					}
					body = fmt.Sprintf(`<FindItemResponse><ResponseMessages><FindItemResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode><RootFolder IncludesLastItemInRange="%t"><Items>%s</Items></RootFolder></FindItemResponseMessage></ResponseMessages></FindItemResponse>`, size == 5, items.String())
				}
				fmt.Fprintf(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>%s</s:Body></s:Envelope>`, body)
			}))
			defer backend.Close()
			refs := newReferenceStore()
			rules := []ews.InboxRule{{ID: "r", DisplayName: "R", Priority: 1, IsEnabled: true, Conditions: &ews.RulePredicates{ContainsSubjectStrings: []string{"match"}}, Actions: &ews.RuleActions{StopProcessingRules: true}}}
			out, err := previewRule(context.Background(), ews.New(backend.URL, "u", "p", "", false), refs, "work", rules, ExchangeRulesInput{RuleID: "r", Folder: `Archives\2020`, Limit: tc.limit, ScanLimit: tc.scan})
			if err != nil {
				t.Fatal(err)
			}
			if out.Matched != tc.matched || out.Scanned != tc.scanned || out.Truncated != tc.truncated {
				t.Fatalf("preview: %+v", out)
			}
			plan, err := refs.resolveRulePlan("work", out.PlanToken)
			if err != nil || len(plan.ItemIDs) != tc.matched || plan.FolderID != ruleFolderID {
				t.Fatalf("plan=%+v err=%v", plan, err)
			}
		})
	}
}
