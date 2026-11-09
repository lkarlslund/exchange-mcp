package tools

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"example.com/exchange-mcp/internal/ews"
)

// ContactFields are the contact properties create sets and update patches.
type ContactFields struct {
	DisplayName   *string `json:"display_name,omitempty" jsonschema:"contact: display name; required by create"`
	GivenName     *string `json:"given_name,omitempty" jsonschema:"contact: first name"`
	Surname       *string `json:"surname,omitempty" jsonschema:"contact: last name"`
	Company       *string `json:"company,omitempty" jsonschema:"contact: company"`
	JobTitle      *string `json:"job_title,omitempty" jsonschema:"contact: job title"`
	Department    *string `json:"department,omitempty" jsonschema:"contact: department"`
	Email         *string `json:"email,omitempty" jsonschema:"contact: primary email address"`
	Email2        *string `json:"email_2,omitempty" jsonschema:"contact: second email address"`
	Email3        *string `json:"email_3,omitempty" jsonschema:"contact: third email address"`
	BusinessPhone *string `json:"business_phone,omitempty" jsonschema:"contact: business phone"`
	MobilePhone   *string `json:"mobile_phone,omitempty" jsonschema:"contact: mobile phone"`
	HomePhone     *string `json:"home_phone,omitempty" jsonschema:"contact: home phone"`
	Notes         *string `json:"notes,omitempty" jsonschema:"contact: notes, stored as the contact's body"`
	Birthday      *string `json:"birthday,omitempty" jsonschema:"contact: birthday as an ISO 8601 date or timestamp"`
}

// apply overlays the supplied fields on a contact and reports their names.
func (f ContactFields) apply(contact *ews.Contact) []string {
	var changed []string
	set := func(name string, value *string, target *string) {
		if value != nil {
			*target = *value
			changed = append(changed, name)
		}
	}
	set("display_name", f.DisplayName, &contact.DisplayName)
	set("given_name", f.GivenName, &contact.GivenName)
	set("surname", f.Surname, &contact.Surname)
	set("company", f.Company, &contact.Company)
	set("job_title", f.JobTitle, &contact.JobTitle)
	set("department", f.Department, &contact.Department)
	set("email", f.Email, &contact.Email)
	set("email_2", f.Email2, &contact.Email2)
	set("email_3", f.Email3, &contact.Email3)
	set("business_phone", f.BusinessPhone, &contact.BusinessPhone)
	set("mobile_phone", f.MobilePhone, &contact.MobilePhone)
	set("home_phone", f.HomePhone, &contact.HomePhone)
	set("notes", f.Notes, &contact.Notes)
	set("birthday", f.Birthday, &contact.Birthday)
	return changed
}

func (f ContactFields) supplied() bool {
	var scratch ews.Contact
	return len(f.apply(&scratch)) > 0
}

func readContactPhoto(path string) ([]byte, error) {
	path = strings.TrimSpace(path)
	if !filepath.IsAbs(path) {
		return nil, errors.New("contact photo path must be absolute")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open contact photo: %w", err)
	}
	defer func() { _ = file.Close() }()
	content, err := io.ReadAll(io.LimitReader(file, ews.MaxContactPhotoBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read contact photo: %w", err)
	}
	if len(content) > ews.MaxContactPhotoBytes {
		return nil, fmt.Errorf("contact photo exceeds %d MiB", ews.MaxContactPhotoBytes>>20)
	}
	return content, nil
}
