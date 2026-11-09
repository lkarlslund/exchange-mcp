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

// testServer serves one account named work through client.
func testServer(client *ews.Client, mutable MutableScopes) *server {
	return &server{clients: map[string]*ews.Client{"work": client}, defaultAccount: "work", mutable: mutable, references: newReferenceStore()}
}

func TestDeleteFolderRefusesARuleTargetInItsSubtree(t *testing.T) {
	deletes := 0
	s := testServer(fakeEWS(t, &deletes), MutableScopes{Mailbox: true})
	ref := s.references.rememberObject("folder", "work", parentFolderID)
	_, err := s.delete(context.Background(), DeleteInput{Ref: ref})
	if err == nil || !strings.Contains(err.Error(), `"News"`) || !strings.Contains(err.Error(), "nothing was deleted") {
		t.Fatalf("delete error = %v, want a refusal naming the rule", err)
	}
	if deletes != 0 {
		t.Fatalf("DeleteFolder was sent %d times despite the refusal", deletes)
	}
}

func TestFolderChangesRequireTheirArguments(t *testing.T) {
	deletes := 0
	s := testServer(fakeEWS(t, &deletes), MutableScopes{Mailbox: true})
	ctx := context.Background()
	ref := s.references.rememberObject("folder", "work", parentFolderID)
	checks := map[string]func() (any, error){
		"create without name":   func() (any, error) { return s.create(ctx, CreateInput{Type: "folder"}) },
		"rename without name":   func() (any, error) { return s.update(ctx, UpdateInput{Ref: ref}) },
		"move without target":   func() (any, error) { return s.move(ctx, MoveInput{Ref: ref}) },
		"delete without ref":    func() (any, error) { return s.delete(ctx, DeleteInput{}) },
		"delete expired ref":    func() (any, error) { return s.delete(ctx, DeleteInput{Ref: "folder_unknown"}) },
		"rename with is_read":   func() (any, error) { return s.update(ctx, UpdateInput{Ref: ref, Name: "x", IsRead: new(bool)}) },
		"create mail":           func() (any, error) { return s.create(ctx, CreateInput{Name: "x"}) },
		"create event readonly": func() (any, error) { return s.create(ctx, CreateInput{Type: "event"}) },
	}
	for name, check := range checks {
		if _, err := check(); err == nil {
			t.Errorf("%s unexpectedly succeeded", name)
		}
	}
	if deletes != 0 {
		t.Fatalf("DeleteFolder was sent %d times", deletes)
	}
}
