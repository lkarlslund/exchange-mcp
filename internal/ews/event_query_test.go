package ews

import (
	"strings"
	"testing"
)

func TestParseEventQuery(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  []eventTerm
	}{
		{"plain", "pizza", []eventTerm{{value: "pizza"}}},
		{"case folded", "Pizza-Hygge", []eventTerm{{value: "pizza-hygge"}}},
		{"quoted phrase is one term", `"pizza hygge"`, []eventTerm{{value: "pizza hygge"}}},
		{"field prefix", "subject:pizza", []eventTerm{{field: "subject", value: "pizza"}}},
		{"quoted field value keeps spaces", `subject:"pizza hygge"`, []eventTerm{{field: "subject", value: "pizza hygge"}}},
		{"multiple terms are anded", "pizza location:aarhus", []eventTerm{{value: "pizza"}, {field: "location", value: "aarhus"}}},
		{"colon in a value is not a field", "https://meet.google.com/abc-defg-hij", []eventTerm{{value: "https://meet.google.com/abc-defg-hij"}}},
		{"repeated field", "attendee:a@x.dk attendee:b@x.dk", []eventTerm{{field: "attendee", value: "a@x.dk"}, {field: "attendee", value: "b@x.dk"}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := parseEventQuery(test.query)
			if err != nil {
				t.Fatalf("parseEventQuery(%q) error = %v", test.query, err)
			}
			if len(got) != len(test.want) {
				t.Fatalf("parseEventQuery(%q) = %+v, want %+v", test.query, got, test.want)
			}
			for i := range got {
				if got[i] != test.want[i] {
					t.Fatalf("parseEventQuery(%q)[%d] = %+v, want %+v", test.query, i, got[i], test.want[i])
				}
			}
		})
	}
}

func TestParseEventQueryRejectsEmptyTerms(t *testing.T) {
	if terms, err := parseEventQuery("   "); err != nil || terms != nil {
		t.Fatalf("parseEventQuery(blank) = %+v, %v; want nil terms and no error", terms, err)
	}
	for _, query := range []string{"subject:", `" "`, "location:   "} {
		if _, err := parseEventQuery(query); err == nil {
			t.Errorf("parseEventQuery(%q) unexpectedly succeeded", query)
		}
	}
}

func TestMatchesEventQuery(t *testing.T) {
	event := CalendarEvent{
		Subject: "Pizza-hygge hos Ada Example", Location: "Eksempelvej 1, 8000 Aarhus C",
		Body: "Adressen fås bekræftet hos Ada", Organizer: "Lars Karlslund <lars@example.com>",
		RequiredAttendees: []string{"ada@example.com"}, OptionalAttendees: []string{"bo@example.com"},
	}
	mustMatch := []string{
		"pizza", "PIZZA-HYGGE hos", "eksempelvej", "aarhus", "bekræftet", "lars@example.com",
		"attendee:ada", "attendee:BO", "subject:pizza location:aarhus", "all:ada", "body:hos ada",
	}
	for _, query := range mustMatch {
		terms, err := parseEventQuery(query)
		if err != nil {
			t.Fatalf("parseEventQuery(%q) error = %v", query, err)
		}
		if !matchesEventQuery(event, terms) {
			t.Errorf("query %q did not match the event", query)
		}
	}

	mustNotMatch := []string{
		"grisefest", "subject:aarhus", "location:pizza", "body:pizza", "organizer:ada",
		"attendee:lars", "pizza eksempelvej Odder", "subject:pizza location:odder",
	}
	for _, query := range mustNotMatch {
		terms, err := parseEventQuery(query)
		if err != nil {
			t.Fatalf("parseEventQuery(%q) error = %v", query, err)
		}
		if matchesEventQuery(event, terms) {
			t.Errorf("query %q matched the event, want no match", query)
		}
	}
}

func TestCompareEventTimes(t *testing.T) {
	if cmp, ok := compareEventTimes("2026-11-05T15:00:00Z", "2026-11-05T16:00:00Z"); !ok || cmp >= 0 {
		t.Fatalf("earlier time compared as %d, %v", cmp, ok)
	}
	if cmp, ok := compareEventTimes("2026-11-05T15:00:00Z", "2026-11-05T15:00:00Z"); !ok || cmp != 0 {
		t.Fatalf("equal times compared as %d, %v", cmp, ok)
	}
	// An unparseable timestamp must not silently drop an occurrence.
	if _, ok := compareEventTimes("not-a-time", "2026-11-05T15:00:00Z"); ok {
		t.Fatal("unparseable timestamp reported a usable comparison")
	}
}

func TestSplitQueryTermsUnbalancedQuotes(t *testing.T) {
	got := splitQueryTerms(`subject:"pizza hygge`)
	if len(got) != 1 || got[0] != "subject:pizza hygge" {
		t.Fatalf("splitQueryTerms() = %q, want [subject:pizza hygge]", strings.Join(got, "|"))
	}
}
