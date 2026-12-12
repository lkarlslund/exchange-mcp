package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"example.com/exchange-mcp/internal/ews"
)

func TestReadContactPhotoRequiresAbsoluteBoundedPath(t *testing.T) {
	if _, err := readContactPhoto("photo.jpg"); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("readContactPhoto(relative) error = %v, want absolute-path error", err)
	}

	path := filepath.Join(t.TempDir(), "photo.jpg")
	content := []byte("photo bytes")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readContactPhoto("  " + path + "  ")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(content) {
		t.Fatalf("readContactPhoto() = %q, want %q", got, content)
	}

	tooLarge := filepath.Join(t.TempDir(), "too-large.jpg")
	file, err := os.Create(tooLarge)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(ews.MaxContactPhotoBytes + 1); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := readContactPhoto(tooLarge); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("readContactPhoto(too large) error = %v, want size error", err)
	}
}

func TestContactFieldsPatchAddressParts(t *testing.T) {
	city, empty := "Aarhus C", ""
	contact := ews.Contact{HomeAddress: &ews.PostalAddress{Street: "Eksempelvej 1", City: "Old Town", PostalCode: "8000"}}
	changed := ContactFields{HomeAddress: &AddressFields{City: &city, Street: &empty}}.apply(&contact)
	if strings.Join(changed, ",") != "home_address.street,home_address.city" {
		t.Fatalf("changed = %v", changed)
	}
	if *contact.HomeAddress != (ews.PostalAddress{City: "Aarhus C", PostalCode: "8000"}) {
		t.Fatalf("home address = %+v", contact.HomeAddress)
	}
	if contact.BusinessAddress != nil {
		t.Fatal("an address that was not supplied was created")
	}
	if (ContactFields{OtherAddress: &AddressFields{}}).supplied() {
		t.Fatal("an address without parts counts as supplied")
	}
}
