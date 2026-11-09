package ews

import (
	"strings"
	"testing"
)

func TestContactUpdateXMLWritesOnlyNamedFields(t *testing.T) {
	x := Contact{JobTitle: "Architect", Notes: "met at a conference", Email: "", Birthday: "", Surname: "Example"}
	got, err := contactUpdateXML(x, []string{"job_title", "notes", "email", "birthday"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<t:FieldURI FieldURI="contacts:JobTitle"/><t:Contact><t:JobTitle>Architect</t:JobTitle>`,
		`<t:FieldURI FieldURI="item:Body"/><t:Contact><t:Body BodyType="Text">met at a conference</t:Body>`,
		`<t:DeleteItemField><t:IndexedFieldURI FieldURI="contacts:EmailAddress" FieldIndex="EmailAddress1"/></t:DeleteItemField>`,
		`<t:DeleteItemField><t:FieldURI FieldURI="contacts:Birthday"/></t:DeleteItemField>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("update lacks %s\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"contacts:Notes", "contacts:Surname", "contacts:DisplayName"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("update touches %s, which was not named:\n%s", unwanted, got)
		}
	}
	if _, err := contactUpdateXML(x, []string{"nickname"}); err == nil {
		t.Fatal("an unknown field was accepted")
	}
}

func TestContactFieldsXMLPutsNotesInTheBodyInSchemaOrder(t *testing.T) {
	got := contactFieldsXML(Contact{DisplayName: "Bo Example", Notes: "Acme", Email: "kim@example.com", Email2: "k@example.com", MobilePhone: "+45 1", JobTitle: "CPO", Department: "People", Surname: "Example"})
	if strings.Contains(got, "<t:Notes>") || !strings.HasPrefix(got, `<t:Body BodyType="Text">Acme</t:Body>`) {
		t.Fatalf("notes are not the body: %s", got)
	}
	if strings.Count(got, "<t:EmailAddresses>") != 1 {
		t.Fatalf("email addresses are not one container: %s", got)
	}
	order := []string{"<t:Body", "<t:DisplayName>", "<t:EmailAddresses>", "<t:PhoneNumbers>", "<t:Department>", "<t:JobTitle>", "<t:Surname>"}
	last := -1
	for _, element := range order {
		at := strings.Index(got, element)
		if at <= last {
			t.Fatalf("%s is out of schema order: %s", element, got)
		}
		last = at
	}
}
