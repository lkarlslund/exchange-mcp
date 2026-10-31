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
	for round, count := range []int{400, 400, 400, 149} {
		out, err := applyRulePlan(context.Background(), client, refs, "work", rules, token)
		if err != nil {
			t.Fatal(err)
		}
		if out.Applied != count || out.Failed != 0 || out.Skipped != 0 {
			t.Fatalf("round %d: %+v", round, out)
		}
		if out.Remaining != 1349-min((round+1)*400, 1349) {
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
