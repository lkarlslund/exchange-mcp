package ews

import "testing"

func TestMailboxesXML(t *testing.T) {
	got := mailboxesXML("ToRecipients", []string{"one@example.com", "two&three@example.com"})
	want := `<t:ToRecipients><t:Mailbox><t:EmailAddress>one@example.com</t:EmailAddress></t:Mailbox><t:Mailbox><t:EmailAddress>two&amp;three@example.com</t:EmailAddress></t:Mailbox></t:ToRecipients>`
	if got != want {
		t.Fatalf("mailboxesXML() = %q, want %q", got, want)
	}
}

func TestMailboxesXMLEmpty(t *testing.T) {
	if got := mailboxesXML("CcRecipients", nil); got != "" {
		t.Fatalf("mailboxesXML(nil) = %q", got)
	}
}
