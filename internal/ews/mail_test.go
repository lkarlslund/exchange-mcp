package ews

import "testing"

func TestBuildAQS(t *testing.T) {
	got := buildAQS(SearchOptions{Query: "subject:invoice", Sender: `person@example.com`, After: "2026-01-01", Before: "2026-02-01"})
	want := `subject:invoice AND from:"person@example.com" AND received>="2026-01-01" AND received<="2026-02-01"`
	if got != want {
		t.Fatalf("buildAQS() = %q, want %q", got, want)
	}
}

func TestFolderXML(t *testing.T) {
	if got := folderXML("", "inbox"); got != `<t:DistinguishedFolderId Id="inbox"/>` {
		t.Fatalf("default folder = %q", got)
	}
	if got := folderXML(`id&amp;value`, "inbox"); got != `<t:FolderId Id="id&amp;amp;value"/>` {
		t.Fatalf("custom folder was not escaped: %q", got)
	}
}

func TestResponseFault(t *testing.T) {
	data := []byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultstring>denied</faultstring></s:Fault></s:Body></s:Envelope>`)
	if got := responseFault(data); got != "EWS SOAP fault: denied" {
		t.Fatalf("responseFault() = %q", got)
	}
}
