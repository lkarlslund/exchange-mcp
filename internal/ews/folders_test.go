package ews

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testFolderID = "AAMkADAwATM0MDAAMS1iNTcwLWI2NTEtMDACLTAwCgAuAAAAAAA="

func folderServer(t *testing.T, requests *[]string, response func(action string) string) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		*requests = append(*requests, string(data))
		action := strings.TrimSuffix(r.Header.Get("SOAPAction")[strings.LastIndex(r.Header.Get("SOAPAction"), "/")+1:], `"`)
		_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>`+response(action)+`</s:Body></s:Envelope>`)
	}))
	t.Cleanup(server.Close)
	return New(server.URL, "user", "password", "", false)
}

func folderResponse(action, class, code, folderID string) string {
	folders := ""
	if folderID != "" {
		folders = `<Folders><Folder><FolderId Id="` + folderID + `"/></Folder></Folders>`
	}
	return `<` + action + `Response><ResponseMessages><` + action + `ResponseMessage ResponseClass="` + class + `"><MessageText>text</MessageText><ResponseCode>` + code + `</ResponseCode>` +
		folders + `</` + action + `ResponseMessage></ResponseMessages></` + action + `Response>`
}

func TestFolderMutationsSendExpectedRequests(t *testing.T) {
	var requests []string
	client := folderServer(t, &requests, func(action string) string {
		return folderResponse(action, "Success", "NoError", testFolderID)
	})
	ctx := context.Background()
	id, err := client.CreateMailFolder(ctx, "inbox", "News & offers")
	if err != nil || id != testFolderID {
		t.Fatalf("CreateMailFolder() = %q, %v", id, err)
	}
	if err := client.RenameMailFolder(ctx, testFolderID, "Offers"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.MoveMailFolder(ctx, testFolderID, "msgfolderroot"); err != nil {
		t.Fatal(err)
	}
	if err := client.DeleteMailFolder(ctx, testFolderID); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`<m:CreateFolder><m:ParentFolderId><t:DistinguishedFolderId Id="inbox"/></m:ParentFolderId><m:Folders><t:Folder><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>News &amp; offers</t:DisplayName></t:Folder></m:Folders></m:CreateFolder>`,
		`<t:FolderChange><t:FolderId Id="` + testFolderID + `"/><t:Updates><t:SetFolderField><t:FieldURI FieldURI="folder:DisplayName"/><t:Folder><t:DisplayName>Offers</t:DisplayName></t:Folder></t:SetFolderField></t:Updates></t:FolderChange>`,
		`<m:MoveFolder><m:ToFolderId><t:DistinguishedFolderId Id="msgfolderroot"/></m:ToFolderId><m:FolderIds><t:FolderId Id="` + testFolderID + `"/></m:FolderIds></m:MoveFolder>`,
		`<m:DeleteFolder DeleteType="MoveToDeletedItems"><m:FolderIds><t:FolderId Id="` + testFolderID + `"/></m:FolderIds></m:DeleteFolder>`,
	}
	for i, fragment := range want {
		if !strings.Contains(requests[i], fragment) {
			t.Errorf("request %d = %s\nwant fragment %s", i, requests[i], fragment)
		}
	}
}

func TestFolderMutationsRefuseBuiltInFoldersAndReportErrors(t *testing.T) {
	var requests []string
	client := folderServer(t, &requests, func(action string) string {
		return folderResponse(action, "Error", "ErrorFolderExists", "")
	})
	ctx := context.Background()
	for _, folder := range []string{"inbox", "Inbox", "deleteditems", "", "My Folder"} {
		if err := client.DeleteMailFolder(ctx, folder); err == nil {
			t.Errorf("DeleteMailFolder(%q) unexpectedly succeeded", folder)
		}
		if err := client.RenameMailFolder(ctx, folder, "x"); err == nil {
			t.Errorf("RenameMailFolder(%q) unexpectedly succeeded", folder)
		}
	}
	if len(requests) != 0 {
		t.Fatalf("refused operations reached Exchange: %d requests", len(requests))
	}
	if _, err := client.CreateMailFolder(ctx, "", "Dup"); err == nil || !strings.Contains(err.Error(), "ErrorFolderExists") {
		t.Fatalf("CreateMailFolder() error = %v, want ErrorFolderExists", err)
	}
}
