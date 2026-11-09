package ews

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFindItemsReadsEveryKindAndFiltersByClass(t *testing.T) {
	var request string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		request = string(body)
		_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><FindItemResponse><ResponseMessages><FindItemResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode><RootFolder IncludesLastItemInRange="false"><Items>`+
			`<Message><ItemId Id="m"/><Subject>mail</Subject><From><Mailbox><Name>Ann</Name><EmailAddress>ann@example.com</EmailAddress></Mailbox></From><IsRead>true</IsRead></Message>`+
			`<MeetingCancellation><ItemId Id="x"/><Subject>Canceled: Møde</Subject></MeetingCancellation>`+
			`<CalendarItem><ItemId Id="e"/><Subject>event</Subject><Start>2026-11-02T14:00:00Z</Start><End>2026-11-02T15:00:00Z</End><CalendarItemType>RecurringMaster</CalendarItemType></CalendarItem>`+
			`<Contact><ItemId Id="c"/><Subject>contact</Subject></Contact><Task><ItemId Id="t"/></Task>`+
			`</Items></RootFolder></FindItemResponseMessage></ResponseMessages></FindItemResponse></s:Body></s:Envelope>`)
	}))
	defer server.Close()
	client := New(server.URL, "user", "password", "", false)
	items, more, err := client.FindItems(context.Background(), FindItemsOptions{Folder: "recoverableitemsdeletions", ItemClassPrefix: "IPM.Appointment", Offset: 5, Limit: 7})
	if err != nil || !more {
		t.Fatalf("FindItems() more=%v err=%v", more, err)
	}
	var kinds []string
	for _, item := range items {
		kinds = append(kinds, item.Kind)
	}
	if strings.Join(kinds, ",") != "mail,mail,event,contact,other" {
		t.Fatalf("kinds = %v", kinds)
	}
	if items[0].Sender != "Ann <ann@example.com>" || !items[0].IsRead || items[2].Start != "2026-11-02T14:00:00Z" || items[2].CalendarItemType != "RecurringMaster" {
		t.Fatalf("items = %+v", items)
	}
	restriction := strings.Index(request, "<m:Restriction>")
	if restriction < 0 || !strings.Contains(request, `<t:Constant Value="IPM.Appointment"/>`) ||
		restriction < strings.Index(request, "IndexedPageItemView") || restriction > strings.Index(request, "<m:SortOrder>") {
		t.Fatalf("restriction missing or out of schema order: %s", request)
	}
	if !strings.Contains(request, `Offset="5"`) || !strings.Contains(request, `DistinguishedFolderId Id="recoverableitemsdeletions"`) {
		t.Fatalf("request = %s", request)
	}
	if _, _, err := client.FindItems(context.Background(), FindItemsOptions{Query: "x", ItemClassPrefix: "IPM.Contact"}); err == nil {
		t.Fatal("a query and a class filter were combined")
	}
}

func TestContactMatchesEveryTerm(t *testing.T) {
	contact := Contact{DisplayName: "Ada Example", Company: "Acme Widgets", Email: "ada@acme.example"}
	for query, want := range map[string]bool{"": true, "ada": true, "ADA acme": true, "ada pizza": false, "acme.example": true} {
		if got := ContactMatches(contact, query); got != want {
			t.Errorf("ContactMatches(%q) = %v, want %v", query, got, want)
		}
	}
}
