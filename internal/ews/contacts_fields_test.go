package ews

import (
	"context"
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
	got := contactFieldsXML(Contact{DisplayName: "Bo Example", Notes: "Acme", Email: "bo@example.com", Email2: "b@example.com", MobilePhone: "+45 1", JobTitle: "CPO", Department: "People", Surname: "Example"})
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

func TestContactUpdateXMLPatchesAddressParts(t *testing.T) {
	x := Contact{HomeAddress: &PostalAddress{City: "Aarhus C", Street: ""}}
	got, err := contactUpdateXML(x, []string{"home_address.city", "home_address.street"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<t:SetItemField><t:IndexedFieldURI FieldURI="contacts:PhysicalAddress:City" FieldIndex="Home"/><t:Contact><t:PhysicalAddresses><t:Entry Key="Home"><t:City>Aarhus C</t:City></t:Entry></t:PhysicalAddresses></t:Contact></t:SetItemField>`,
		`<t:DeleteItemField><t:IndexedFieldURI FieldURI="contacts:PhysicalAddress:Street" FieldIndex="Home"/></t:DeleteItemField>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("update lacks %s\n%s", want, got)
		}
	}
	if strings.Contains(got, "PostalCode") || strings.Contains(got, `FieldIndex="Business"`) {
		t.Errorf("update touches parts that were not named:\n%s", got)
	}
	// A part of a kind the contact has no address for is cleared.
	if got, _ := contactUpdateXML(Contact{}, []string{"other_address.country"}); !strings.Contains(got, `<t:DeleteItemField><t:IndexedFieldURI FieldURI="contacts:PhysicalAddress:CountryOrRegion" FieldIndex="Other"/>`) {
		t.Errorf("clearing a missing address: %s", got)
	}
}

func TestContactFieldsXMLWritesAddressesInSchemaOrder(t *testing.T) {
	got := contactFieldsXML(Contact{DisplayName: "Ada Example", Email: "ada@example.com", MobilePhone: "+1 555 0100",
		HomeAddress:     &PostalAddress{Street: "Eksempelvej 1", City: "Aarhus C", PostalCode: "8000", Country: "Denmark"},
		BusinessAddress: &PostalAddress{City: "Acme City"}, OtherAddress: &PostalAddress{}})
	want := `<t:PhysicalAddresses><t:Entry Key="Business"><t:City>Acme City</t:City></t:Entry>` +
		`<t:Entry Key="Home"><t:Street>Eksempelvej 1</t:Street><t:City>Aarhus C</t:City><t:CountryOrRegion>Denmark</t:CountryOrRegion><t:PostalCode>8000</t:PostalCode></t:Entry></t:PhysicalAddresses>`
	if !strings.Contains(got, want) {
		t.Fatalf("addresses = %s", got)
	}
	if e, a, p := strings.Index(got, "<t:EmailAddresses>"), strings.Index(got, "<t:PhysicalAddresses>"), strings.Index(got, "<t:PhoneNumbers>"); !(e < a && a < p) {
		t.Fatalf("addresses are not between email addresses and phone numbers: %s", got)
	}
	if strings.Contains(got, `Key="Other"`) {
		t.Fatalf("an empty address was written: %s", got)
	}
	if contactFieldsXML(Contact{DisplayName: "Ada"}) != `<t:DisplayName>Ada</t:DisplayName>` {
		t.Fatal("a contact without addresses got an address container")
	}
}

func TestConvertContactsReadsAddresses(t *testing.T) {
	client, _ := respondWith(t, `<m:GetItemResponse><m:ResponseMessages><m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items><t:Contact>`+
		`<t:ItemId Id="c1"/><t:DisplayName>Ada Example</t:DisplayName><t:PhysicalAddresses>`+
		`<t:Entry Key="Home"><t:Street>Eksempelvej 1</t:Street><t:City>Aarhus C</t:City><t:CountryOrRegion>Denmark</t:CountryOrRegion><t:PostalCode>8000</t:PostalCode></t:Entry>`+
		`<t:Entry Key="Business"/></t:PhysicalAddresses></t:Contact></m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`)
	contact, err := client.GetContact(context.Background(), "c1")
	if err != nil {
		t.Fatal(err)
	}
	want := PostalAddress{Street: "Eksempelvej 1", City: "Aarhus C", PostalCode: "8000", Country: "Denmark"}
	if contact.HomeAddress == nil || *contact.HomeAddress != want || contact.BusinessAddress != nil || contact.OtherAddress != nil {
		t.Fatalf("addresses = home %+v business %+v other %+v", contact.HomeAddress, contact.BusinessAddress, contact.OtherAddress)
	}
	if !ContactMatches(contact, "aarhus") || !ContactMatches(contact, "eksempelvej") {
		t.Fatal("search does not match the address")
	}
}
