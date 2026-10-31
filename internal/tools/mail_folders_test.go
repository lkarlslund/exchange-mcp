package tools

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/exchange-mcp/internal/ews"
)

const (
	parentFolderID = "AAMkADAwATM0MDAAMS1iNTcwLWI2NTEtMDACLTAwCgAuAAAAAAA="
	childFolderID  = "BBMkADAwATM0MDAAMS1iNTcwLWI2NTEtMDACLTAwCgAuAAAAAAA="
)

// fakeEWS answers GetInboxRules with one rule filing into childFolderID,
// FindFolder with childFolderID under any parent, and counts DeleteFolder.
func fakeEWS(t *testing.T, deletes *int) *ews.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		action := r.Header.Get("SOAPAction")
		body := ""
		switch {
		case strings.Contains(action, "GetInboxRules"):
			body = `<GetInboxRulesResponse ResponseClass="Success"><ResponseCode>NoError</ResponseCode><InboxRules><Rule><RuleId>r1</RuleId><DisplayName>News</DisplayName><Priority>1</Priority><IsEnabled>true</IsEnabled>` +
				`<Actions><MoveToFolder><FolderId Id="` + childFolderID + `"/></MoveToFolder></Actions></Rule></InboxRules></GetInboxRulesResponse>`
		case strings.Contains(action, "FindFolder"):
			body = `<FindFolderResponse><ResponseMessages><FindFolderResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode><RootFolder IncludesLastItemInRange="true"><Folders>` +
				`<Folder><FolderId Id="` + childFolderID + `"/><DisplayName>Child</DisplayName></Folder></Folders></RootFolder></FindFolderResponseMessage></ResponseMessages></FindFolderResponse>`
		case strings.Contains(action, "DeleteFolder"):
			*deletes++
			body = `<DeleteFolderResponse><ResponseMessages><DeleteFolderResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode></DeleteFolderResponseMessage></ResponseMessages></DeleteFolderResponse>`
		}
		_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>`+body+`</s:Body></s:Envelope>`)
	}))
	t.Cleanup(server.Close)
	return ews.New(server.URL, "user", "password", "", false)
}

func TestDeleteFolderRefusesARuleTargetInItsSubtree(t *testing.T) {
	deletes := 0
	client := fakeEWS(t, &deletes)
	references := newReferenceStore()
	ref := references.rememberObject("folder", "work", parentFolderID)
	_, err := mailFolderAction(context.Background(), client, references, "work", ExchangeMailInput{Action: "delete_folder", Folder: ref})
	if err == nil || !strings.Contains(err.Error(), `"News"`) || !strings.Contains(err.Error(), "nothing was deleted") {
		t.Fatalf("delete_folder error = %v, want a refusal naming the rule", err)
	}
	if deletes != 0 {
		t.Fatalf("DeleteFolder was sent %d times despite the refusal", deletes)
	}
}

func TestFolderActionsRequireTheirArguments(t *testing.T) {
	deletes := 0
	client := fakeEWS(t, &deletes)
	references := newReferenceStore()
	ref := references.rememberObject("folder", "work", parentFolderID)
	for _, in := range []ExchangeMailInput{
		{Action: "create_folder"},
		{Action: "rename_folder", Folder: ref},
		{Action: "move_folder", Folder: ref},
		{Action: "delete_folder"},
		{Action: "delete_folder", Folder: "folder_unknown"},
	} {
		if _, err := mailFolderAction(context.Background(), client, references, "work", in); err == nil {
			t.Errorf("%+v unexpectedly succeeded", in)
		}
	}
}
