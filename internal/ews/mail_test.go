package ews

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBuildAQS(t *testing.T) {
	got, err := buildAQS(SearchOptions{Query: "subject:invoice", Sender: `person@example.com`, After: "2026-01-01", Before: "2026-02-01"})
	if err != nil {
		t.Fatalf("buildAQS() error = %v", err)
	}
	want := `subject:invoice AND from:"person@example.com" AND received:>=2026-01-01 AND received:<2026-02-02`
	if got != want {
		t.Fatalf("buildAQS() = %q, want %q", got, want)
	}
}

// A date-only upper bound names a whole day. Exchange reads received:<=2026-02-01
// as midnight at the start of that date, which dropped every message received
// during the named day, so the bound is the next midnight, exclusive.
func TestBuildAQSIncludesTheWholeFinalDay(t *testing.T) {
	got, err := buildAQS(SearchOptions{After: "2026-02-01", Before: "2026-02-01"})
	if err != nil {
		t.Fatalf("buildAQS() error = %v", err)
	}
	if want := `received:>=2026-02-01 AND received:<2026-02-02`; got != want {
		t.Fatalf("buildAQS() = %q, want %q", got, want)
	}
	if _, err := buildAQS(SearchOptions{After: "2026-02-02", Before: "2026-02-01"}); err == nil {
		t.Fatal("an empty range unexpectedly succeeded")
	}
}

func TestBuildAQSAcceptsTimestamps(t *testing.T) {
	got, err := buildAQS(SearchOptions{After: "2026-10-28T08:00:00+01:00", Before: "2026-10-28T10:30:00Z"})
	if err != nil {
		t.Fatalf("buildAQS() error = %v", err)
	}
	want := `received:>=2026-10-28T08:00:00+01:00 AND received:<2026-10-28T10:30:00Z`
	if got != want {
		t.Fatalf("buildAQS() = %q, want %q", got, want)
	}
}

func TestBuildAQSRejectsInvalidDates(t *testing.T) {
	tests := []SearchOptions{
		{After: "01/02/2026"},
		{Before: "2026-02-30"},
		{After: "2026-02-02", Before: "2026-02-01"},
	}
	for _, opts := range tests {
		if _, err := buildAQS(opts); err == nil {
			t.Errorf("buildAQS(%+v) unexpectedly succeeded", opts)
		}
	}
}

func TestMailFolderXML(t *testing.T) {
	t.Run("default", func(t *testing.T) {
		got, err := mailFolderXML("", "inbox")
		if err != nil {
			t.Fatal(err)
		}
		if want := `<t:DistinguishedFolderId Id="inbox"/>`; got != want {
			t.Fatalf("mailFolderXML() = %q, want %q", got, want)
		}
	})

	t.Run("canonical name", func(t *testing.T) {
		got, err := mailFolderXML("JunkEmail", "inbox")
		if err != nil {
			t.Fatal(err)
		}
		if want := `<t:DistinguishedFolderId Id="junkemail"/>`; got != want {
			t.Fatalf("mailFolderXML() = %q, want %q", got, want)
		}
	})

	t.Run("opaque ID", func(t *testing.T) {
		id := base64.StdEncoding.EncodeToString([]byte("opaque-folder-id"))
		got, err := mailFolderXML(id, "inbox")
		if err != nil {
			t.Fatal(err)
		}
		if want := `<t:FolderId Id="` + id + `"/>`; got != want {
			t.Fatalf("mailFolderXML() = %q, want %q", got, want)
		}
	})

	t.Run("display name", func(t *testing.T) {
		if _, err := mailFolderXML("Junk Email", "inbox"); err == nil || !strings.Contains(err.Error(), "display names are not accepted") {
			t.Fatalf("mailFolderXML() error = %v", err)
		}
	})
}

func TestFolderXML(t *testing.T) {
	if got := folderXML("", "inbox"); got != `<t:DistinguishedFolderId Id="inbox"/>` {
		t.Fatalf("default folder = %q", got)
	}
	if got := folderXML(`id&amp;value`, "inbox"); got != `<t:FolderId Id="id&amp;amp;value"/>` {
		t.Fatalf("custom folder was not escaped: %q", got)
	}
}

func TestSearchBuildsOrderedPagedRequest(t *testing.T) {
	var requestBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
		}
		requestBody = string(data)
		w.Header().Set("Content-Type", "text/xml")
		_, _ = io.WriteString(w, findItemSuccessResponse(false))
	}))
	defer server.Close()

	client := New(server.URL, "user", "password", "", false)
	_, more, err := client.Search(context.Background(), SearchOptions{
		Query: "subject:invoice", After: "2026-01-01", Folder: "junkemail", Limit: 7, Offset: 14,
	})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if !more {
		t.Fatal("Search() more = false, want true")
	}

	ordered := []string{
		`<m:IndexedPageItemView MaxEntriesReturned="7" Offset="14" BasePoint="Beginning"/>`,
		`<m:SortOrder><t:FieldOrder Order="Descending"><t:FieldURI FieldURI="item:DateTimeReceived"/></t:FieldOrder></m:SortOrder>`,
		`<m:ParentFolderIds><t:DistinguishedFolderId Id="junkemail"/></m:ParentFolderIds>`,
		`<m:QueryString>subject:invoice AND received:&gt;=2026-01-01</m:QueryString>`,
	}
	last := -1
	for _, fragment := range ordered {
		index := strings.Index(requestBody, fragment)
		if index < 0 {
			t.Fatalf("request does not contain %q:\n%s", fragment, requestBody)
		}
		if index <= last {
			t.Fatalf("request fragment %q is out of EWS schema order:\n%s", fragment, requestBody)
		}
		last = index
	}
}

func TestListFoldersDefaultsToShallowAndPaginates(t *testing.T) {
	var requestBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
		}
		requestBody = string(data)
		w.Header().Set("Content-Type", "text/xml")
		_, _ = io.WriteString(w, findFolderSuccessResponse(false))
	}))
	defer server.Close()

	client := New(server.URL, "user", "password", "", false)
	_, more, err := client.ListFolders(context.Background(), ListFolderOptions{Limit: 8, Offset: 16})
	if err != nil {
		t.Fatalf("ListFolders() error = %v", err)
	}
	if !more {
		t.Fatal("ListFolders() more = false, want true")
	}
	for _, fragment := range []string{
		`<m:FindFolder Traversal="Shallow">`,
		`<m:IndexedPageFolderView MaxEntriesReturned="8" Offset="16" BasePoint="Beginning"/>`,
	} {
		if !strings.Contains(requestBody, fragment) {
			t.Fatalf("request does not contain %q:\n%s", fragment, requestBody)
		}
	}
}

func TestResponseFault(t *testing.T) {
	data := []byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultstring>denied</faultstring></s:Fault></s:Body></s:Envelope>`)
	if got := responseFault(data); got != "EWS SOAP fault: denied" {
		t.Fatalf("responseFault() = %q", got)
	}
}

func findItemSuccessResponse(includesLast bool) string {
	return `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages" xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"><s:Body><m:FindItemResponse><m:ResponseMessages><m:FindItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:RootFolder IncludesLastItemInRange="` + boolString(includesLast) + `"><t:Items/></m:RootFolder></m:FindItemResponseMessage></m:ResponseMessages></m:FindItemResponse></s:Body></s:Envelope>`
}

func findFolderSuccessResponse(includesLast bool) string {
	return `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages" xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"><s:Body><m:FindFolderResponse><m:ResponseMessages><m:FindFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:RootFolder IncludesLastItemInRange="` + boolString(includesLast) + `"><t:Folders/></m:RootFolder></m:FindFolderResponseMessage></m:ResponseMessages></m:FindFolderResponse></s:Body></s:Envelope>`
}

func boolString(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

func TestSearchFolderPathAndAscendingSubjectOrder(t *testing.T) {
	var requests []string
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		request := string(data)
		requests = append(requests, request)
		if strings.Contains(r.Header.Get("SOAPAction"), "FindFolder") {
			calls++
			name := "Archives"
			if calls == 2 {
				name = "2020"
				if !strings.Contains(request, `<t:FolderId Id="`+folderID+`"/>`) {
					t.Error("child lookup not scoped to Archives")
				}
			}
			_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><FindFolderResponse><ResponseMessages><FindFolderResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode><RootFolder IncludesLastItemInRange="true"><Folders><Folder><FolderId Id="`+folderID+`"/><DisplayName>`+name+`</DisplayName></Folder></Folders></RootFolder></FindFolderResponseMessage></ResponseMessages></FindFolderResponse></s:Body></s:Envelope>`)
		} else {
			_, _ = io.WriteString(w, findItemSuccessResponse(false))
		}
	}))
	defer server.Close()
	client := New(server.URL, "u", "p", "", false)
	folder, err := client.ResolveMailSearchFolder(context.Background(), `Archives\2020`)
	if err != nil || folder != folderID {
		t.Fatalf("folder=%q err=%v", folder, err)
	}
	for _, offset := range []int{0, 7} {
		_, _, err = client.Search(context.Background(), SearchOptions{Folder: folder, SortBy: "subject", SortOrder: "ascending", Limit: 7, Offset: offset})
		if err != nil {
			t.Fatal(err)
		}
		request := requests[len(requests)-1]
		for _, want := range []string{`<t:FieldOrder Order="Ascending"><t:FieldURI FieldURI="item:Subject"/>`, `<m:ParentFolderIds><t:FolderId Id="` + folderID + `"/></m:ParentFolderIds>`} {
			if !strings.Contains(request, want) {
				t.Fatalf("missing %s in %s", want, request)
			}
		}
	}
	if calls != 2 {
		t.Fatalf("folder path resolved %d times", calls)
	}
}
