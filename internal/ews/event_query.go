package ews

import (
	"fmt"
	"strings"
	"unicode"
)

// eventQueryFields lists the accepted "field:" prefixes in a calendar query.
var eventQueryFields = map[string]bool{
	"subject": true, "location": true, "body": true, "description": true,
	"organizer": true, "attendee": true, "all": true,
}

type eventTerm struct {
	field string // "" means any field
	value string // lower-cased search value
}

// parseEventQuery splits a calendar search string into ANDed terms. Terms are
// separated by whitespace and a double-quoted value may contain spaces, so
// "pizza hygge" is one term. An optional "field:" prefix restricts a term to
// subject, location, body, description, organizer, attendee, or all.
//
// EWS CalendarView does not accept a search constraint, so callers filter the
// returned occurrences with these terms. A colon in a term whose prefix is not
// a known field, such as a URL in a meeting location, keeps the whole term as
// the search value.
func parseEventQuery(query string) ([]eventTerm, error) {
	if strings.TrimSpace(query) == "" {
		return nil, nil
	}
	terms := make([]eventTerm, 0, 4)
	for _, token := range splitQueryTerms(query) {
		field, value := "", token
		if i := strings.Index(token, ":"); i > 0 {
			if prefix := strings.ToLower(token[:i]); eventQueryFields[prefix] {
				field, value = prefix, token[i+1:]
			}
		}
		value = strings.TrimSpace(value)
		if value == "" {
			if field != "" {
				return nil, fmt.Errorf("query field %q has no value", field)
			}
			return nil, fmt.Errorf("query term %q is empty", token)
		}
		terms = append(terms, eventTerm{field: field, value: strings.ToLower(value)})
	}
	if len(terms) == 0 {
		return nil, fmt.Errorf("query has no search terms")
	}
	return terms, nil
}

// splitQueryTerms splits on whitespace outside double quotes and drops the
// quote characters, which keeps a quoted value attached to its field prefix.
func splitQueryTerms(query string) []string {
	var (
		terms   []string
		current strings.Builder
		quoted  bool
	)
	flush := func() {
		if current.Len() > 0 {
			terms = append(terms, current.String())
			current.Reset()
		}
	}
	for _, r := range query {
		switch {
		case r == '"':
			quoted = !quoted
		case unicode.IsSpace(r) && !quoted:
			flush()
		default:
			current.WriteRune(r)
		}
	}
	flush()
	return terms
}

// matchesEventQuery reports whether every term matches the event.
func matchesEventQuery(event CalendarEvent, terms []eventTerm) bool {
	for _, term := range terms {
		if !matchesEventTerm(event, term) {
			return false
		}
	}
	return true
}

func matchesEventTerm(event CalendarEvent, term eventTerm) bool {
	switch term.field {
	case "subject":
		return containsFold(event.Subject, term.value)
	case "location":
		return containsFold(event.Location, term.value)
	case "body", "description":
		return containsFold(event.Body, term.value)
	case "organizer":
		return containsFold(event.Organizer, term.value)
	case "attendee":
		return containsAnyFold(event.RequiredAttendees, term.value) || containsAnyFold(event.OptionalAttendees, term.value)
	default:
		fields := []string{event.Subject, event.Location, event.Body, event.Organizer}
		fields = append(fields, event.RequiredAttendees...)
		fields = append(fields, event.OptionalAttendees...)
		for _, field := range fields {
			if containsFold(field, term.value) {
				return true
			}
		}
		return false
	}
}

func containsFold(haystack, lowerNeedle string) bool {
	return strings.Contains(strings.ToLower(haystack), lowerNeedle)
}

func containsAnyFold(haystacks []string, lowerNeedle string) bool {
	for _, haystack := range haystacks {
		if containsFold(haystack, lowerNeedle) {
			return true
		}
	}
	return false
}
