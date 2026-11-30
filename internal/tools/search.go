package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"example.com/exchange-mcp/internal/ews"
)

type SearchInput struct {
	Account   string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	Type      string `json:"type,omitempty" jsonschema:"What to search: mail (default), event, contact, folder, or calendar"`
	Deleted   string `json:"deleted,omitempty" jsonschema:"no (default) searches live items. yes searches only deleted ones: Deleted Items, then Recoverable Items, which holds what was emptied from Deleted Items for the retention period (14 days by default). both searches live items first, then deleted ones. For folder, yes lists the folders inside Deleted Items"`
	Query     string `json:"query,omitempty" jsonschema:"Search text. mail: Exchange AQS terms such as an exact phrase or subject:invoice. event: case-insensitive terms that must all match; a subject:, location:, body:, organizer:, attendee:, or all: prefix restricts a term, and a quoted value may contain spaces. contact: names, company, or email addresses. Not used by folder or calendar"`
	Sender    string `json:"sender,omitempty" jsonschema:"mail only: sender name or email address"`
	Start     string `json:"start,omitempty" jsonschema:"Start of the date range, as YYYY-MM-DD or an RFC3339 timestamp. mail: earliest received time. event: occurrences ending after it; required for live events. A date is read in timezone, else UTC for events and the mailbox timezone for mail"`
	End       string `json:"end,omitempty" jsonschema:"End of the date range, as YYYY-MM-DD (inclusive of that whole day) or an RFC3339 timestamp. mail: latest received time. event: occurrences starting before it; required for live events"`
	Folder    string `json:"folder,omitempty" jsonschema:"mail: folder to search, as a canonical name such as inbox or sentitems, a ref, or a path such as Archives/2020; defaults to inbox. event: calendar ref; defaults to the primary calendar. folder: parent to list; defaults to the top of the mailbox. Not allowed with deleted=yes, which picks the deleted folders itself"`
	Recursive bool   `json:"recursive,omitempty" jsonschema:"folder only: list all descendants instead of immediate children"`
	SortBy    string `json:"sort_by,omitempty" jsonschema:"mail only: received (default) or subject"`
	SortOrder string `json:"sort_order,omitempty" jsonschema:"mail only: descending (default, newest first) or ascending"`
	Timezone  string `json:"timezone,omitempty" jsonschema:"event only: IANA timezone such as Europe/Copenhagen; dates in start and end are read in it, and events also report start_local and end_local in it"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Maximum results. mail defaults to 10 and caps at 25; event and contact default to 50 and cap at 200; folder defaults to 25 and caps at 100"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token from the previous page of the same search; when set, the other search fields except timezone are ignored"`
}

type ContactSummary struct {
	ews.Contact
	Reference string `json:"ref"`
	DeletedIn string `json:"deleted_in,omitempty"`
}

type SearchOutput struct {
	Account       string              `json:"account"`
	Type          string              `json:"type"`
	Count         int                 `json:"count"`
	Messages      []MailSummary       `json:"messages,omitempty"`
	Events        []EventSummary      `json:"events,omitempty"`
	Contacts      []ContactSummary    `json:"contacts,omitempty"`
	Folders       []MailFolderSummary `json:"folders,omitempty"`
	Calendars     []CalendarSummary   `json:"calendars,omitempty"`
	Scanned       int                 `json:"scanned,omitempty"`
	Notes         []string            `json:"notes,omitempty"`
	MoreItems     bool                `json:"more_items"`
	NextPageToken string              `json:"next_page_token,omitempty"`
}

const (
	deletedItems     = "deleted_items"
	recoverableItems = "recoverable_items"
	// searchScanBudget bounds the items one search call reads from a folder
	// that mixes kinds, so a sparse match cannot make a call run unbounded.
	searchScanBudget = 2000
)

// deletedPhases are the folders deleted items pass through, in order.
var deletedPhases = []searchPhase{
	{Folder: "deleteditems", DeletedIn: deletedItems, Optional: true},
	{Folder: "recoverableitemsdeletions", DeletedIn: recoverableItems, Optional: true},
}

// searchFields says which types each optional search field applies to.
var searchFields = map[string][]string{
	"query":      {typeMail, typeEvent, typeContact},
	"sender":     {typeMail},
	"start":      {typeMail, typeEvent},
	"end":        {typeMail, typeEvent},
	"folder":     {typeMail, typeEvent, typeFolder},
	"recursive":  {typeFolder},
	"sort_by":    {typeMail},
	"sort_order": {typeMail},
	"timezone":   {typeEvent},
}

func (s *server) search(ctx context.Context, in SearchInput) (SearchOutput, error) {
	location, err := loadTimezone(in.Timezone)
	if err != nil {
		return SearchOutput{}, err
	}
	var page searchPageState
	if in.PageToken != "" {
		if page, err = s.references.resolveSearchPage(in.Account, in.PageToken); err != nil {
			return SearchOutput{}, err
		}
	} else if page, err = s.newSearchPage(ctx, in, location); err != nil {
		return SearchOutput{}, err
	}
	client, account, err := clientFor(s.clients, s.defaultAccount, page.Account)
	if err != nil {
		return SearchOutput{}, err
	}
	out := SearchOutput{Account: account, Type: page.Type}
	switch page.Type {
	case typeFolder:
		err = s.searchFolders(ctx, client, &page, &out)
	case typeCalendar:
		err = s.searchCalendars(ctx, client, &page, &out)
	default:
		err = s.searchPhases(ctx, client, &page, &out, in.Timezone, location)
	}
	if err != nil {
		return SearchOutput{}, err
	}
	out.Count = len(out.Messages) + len(out.Events) + len(out.Contacts) + len(out.Folders) + len(out.Calendars)
	if out.MoreItems {
		out.NextPageToken = s.references.rememberSearchPage(page)
	}
	return out, nil
}

// newSearchPage validates a fresh search and plans the sources it reads.
func (s *server) newSearchPage(ctx context.Context, in SearchInput, location *time.Location) (searchPageState, error) {
	typ, err := itemType(in.Type)
	if err != nil {
		return searchPageState{}, err
	}
	deleted := strings.ToLower(strings.TrimSpace(in.Deleted))
	switch deleted {
	case "":
		deleted = "no"
	case "no", "yes", "both":
	default:
		return searchPageState{}, errors.New("deleted must be no, yes, or both")
	}
	supplied := map[string]bool{
		"query": in.Query != "", "sender": in.Sender != "", "start": in.Start != "", "end": in.End != "",
		"folder": in.Folder != "", "recursive": in.Recursive, "sort_by": in.SortBy != "", "sort_order": in.SortOrder != "",
		"timezone": in.Timezone != "",
	}
	var unused []string
	for field, types := range searchFields {
		if supplied[field] && !slices.Contains(types, typ) {
			unused = append(unused, field)
		}
	}
	if len(unused) > 0 {
		sort.Strings(unused)
		return searchPageState{}, errors.New(notUsed(unused, "when searching type "+typ))
	}
	if deleted == "yes" && in.Folder != "" {
		return searchPageState{}, errors.New("folder cannot be combined with deleted=yes, which searches Deleted Items and Recoverable Items")
	}
	_, account, err := clientFor(s.clients, s.defaultAccount, in.Account)
	if err != nil {
		return searchPageState{}, err
	}
	page := searchPageState{
		Account: account, Type: typ, Query: in.Query, Sender: in.Sender, SortBy: in.SortBy, SortOrder: in.SortOrder, Recursive: in.Recursive,
	}
	folder, err := s.resolveFolderValue(account, in.Folder)
	if err != nil {
		return searchPageState{}, err
	}
	defaulted := false
	switch typ {
	case typeMail:
		page.Limit = clampLimit(in.Limit, 10, 25)
		if _, _, err := ews.MailSearchSort(in.SortBy, in.SortOrder); err != nil {
			return searchPageState{}, err
		}
		if _, err := ews.MailQuery(in.Query, in.Sender, in.Start, in.End); err != nil {
			return searchPageState{}, err
		}
		page.Start, page.End = in.Start, in.End
		if deleted != "yes" {
			client, _, _ := clientFor(s.clients, s.defaultAccount, account)
			if folder, err = client.ResolveMailFolder(ctx, folder); err != nil {
				return searchPageState{}, err
			}
		}
	case typeEvent:
		page.Limit = clampLimit(in.Limit, 50, 200)
		if _, err := ews.ParseEventQuery(in.Query); err != nil {
			return searchPageState{}, err
		}
		if deleted != "yes" && (in.Start == "" || in.End == "") {
			return searchPageState{}, errors.New("start and end are required to search live events; only deleted=yes may leave them out")
		}
		start, end, err := eventRange(in.Start, in.End, location)
		if err != nil {
			return searchPageState{}, err
		}
		page.Start, page.End = formatBound(start), formatBound(end)
		if folder == "" {
			folder, defaulted = "calendar", true
		}
	case typeContact:
		page.Limit = clampLimit(in.Limit, 50, 200)
	case typeFolder:
		page.Limit = clampLimit(in.Limit, 25, 100)
		if deleted == "yes" {
			folder = "deleteditems"
		}
		page.Phases = []searchPhase{{Folder: folder}}
		return page, nil
	case typeCalendar:
		page.Phases = []searchPhase{{Folder: deleted}}
		return page, nil
	}
	if deleted != "yes" {
		page.Phases = append(page.Phases, searchPhase{Folder: folder, Optional: defaulted})
	}
	if deleted != "no" {
		page.Phases = append(page.Phases, deletedPhases...)
	}
	return page, nil
}

// searchPhases reads the planned sources in order until the page is full.
// A source that still has items keeps the page token pointing into it.
func (s *server) searchPhases(ctx context.Context, client *ews.Client, page *searchPageState, out *SearchOutput, timezone string, location *time.Location) error {
	for len(page.Phases) > 0 {
		want := page.Limit - (len(out.Messages) + len(out.Events) + len(out.Contacts))
		if want <= 0 {
			out.MoreItems = true
			return nil
		}
		phase := page.Phases[0]
		var exhausted bool
		var err error
		switch {
		case page.Type == typeEvent && phase.DeletedIn == "":
			exhausted, err = s.searchLiveEvents(ctx, client, page, phase, want, out, timezone, location)
		case page.Type == typeContact && phase.DeletedIn == "":
			exhausted, err = s.searchLiveContacts(ctx, client, page, want, out)
		default:
			exhausted, err = s.scanFolder(ctx, client, page, phase, want, out, timezone, location)
		}
		if err != nil {
			if !phase.Optional || !ews.IsFolderNotFound(err) {
				return err
			}
			out.Notes = append(out.Notes, missingFolderNote(phase))
			exhausted = true
		}
		if !exhausted {
			out.MoreItems = true
			return nil
		}
		page.Phases, page.Offset, page.ResumeAt, page.Seen = page.Phases[1:], 0, "", nil
	}
	return nil
}

func missingFolderNote(phase searchPhase) string {
	switch phase.DeletedIn {
	case deletedItems:
		return "this mailbox has no Deleted Items folder, so it was skipped"
	case recoverableItems:
		return "this mailbox's server offers no Recoverable Items folder, so items deleted from Deleted Items were not searched"
	}
	return "this mailbox has no " + phase.Folder + " folder, so it was skipped"
}

func (s *server) searchLiveEvents(ctx context.Context, client *ews.Client, page *searchPageState, phase searchPhase, want int, out *SearchOutput, timezone string, location *time.Location) (bool, error) {
	result, err := client.SearchEventPage(ctx, ews.EventSearchPage{
		CalendarID: phase.Folder, Start: page.Start, End: page.End, Query: page.Query, Limit: want, ResumeAt: page.ResumeAt, Seen: page.Seen,
	})
	if err != nil {
		return false, err
	}
	for _, event := range result.Events {
		out.Events = append(out.Events, summarizeEvent(s.references, page.Account, event, timezone, location))
	}
	out.Scanned += result.Scanned
	page.ResumeAt, page.Seen = result.Next.ResumeAt, result.Next.Seen
	return !result.More, nil
}

func (s *server) searchLiveContacts(ctx context.Context, client *ews.Client, page *searchPageState, want int, out *SearchOutput) (bool, error) {
	contacts, more, err := client.SearchContacts(ctx, page.Query, page.Offset, want)
	if err != nil {
		return false, err
	}
	for _, contact := range contacts {
		out.Contacts = append(out.Contacts, s.summarizeContact(page.Account, contact, ""))
	}
	out.Scanned += len(contacts)
	page.Offset += len(contacts)
	return !more || len(contacts) == 0, nil
}

// scanFolder reads a folder in index order, keeping the items of the
// searched type that pass its filters, until want are kept, the folder ends,
// or the scan budget runs out. page.Offset records exactly how far it read.
func (s *server) scanFolder(ctx context.Context, client *ews.Client, page *searchPageState, phase searchPhase, want int, out *SearchOutput, timezone string, location *time.Location) (bool, error) {
	opts := ews.FindItemsOptions{Folder: phase.Folder}
	var keep func(ews.FoundItem) (bool, error)
	switch page.Type {
	case typeMail:
		query, err := ews.MailQuery(page.Query, page.Sender, page.Start, page.End)
		if err != nil {
			return false, err
		}
		opts.Query, opts.SortBy, opts.SortOrder = query, page.SortBy, page.SortOrder
		keep = func(item ews.FoundItem) (bool, error) {
			if item.Kind != ews.KindMail {
				return false, nil
			}
			out.Messages = append(out.Messages, summarizeMessage(s.references, page.Account, item.Message(), phase.DeletedIn))
			return true, nil
		}
	case typeEvent:
		query, err := ews.ParseEventQuery(page.Query)
		if err != nil {
			return false, err
		}
		opts.ItemClassPrefix = "IPM.Appointment"
		keep = func(item ews.FoundItem) (bool, error) {
			if item.Kind != ews.KindEvent || !overlaps(item, page.Start, page.End) {
				return false, nil
			}
			event, err := client.GetEvent(ctx, item.ID)
			if err != nil {
				return false, fmt.Errorf("read deleted event %q: %w", item.Subject, err)
			}
			if !query.Matches(event) {
				return false, nil
			}
			summary := summarizeEvent(s.references, page.Account, event, timezone, location)
			summary.DeletedIn = phase.DeletedIn
			out.Events = append(out.Events, summary)
			return true, nil
		}
	case typeContact:
		opts.ItemClassPrefix = "IPM.Contact"
		keep = func(item ews.FoundItem) (bool, error) {
			if item.Kind != ews.KindContact {
				return false, nil
			}
			contact, err := client.GetContact(ctx, item.ID)
			if err != nil {
				return false, fmt.Errorf("read deleted contact %q: %w", item.Subject, err)
			}
			if !ews.ContactMatches(contact, page.Query) {
				return false, nil
			}
			out.Contacts = append(out.Contacts, s.summarizeContact(page.Account, contact, phase.DeletedIn))
			return true, nil
		}
	default:
		return false, fmt.Errorf("type %s cannot be searched in a folder", page.Type)
	}

	kept, scanned := 0, 0
	for {
		size := min(max(want*2, 25), 200)
		if page.Type != typeMail {
			size = 200
		}
		opts.Offset, opts.Limit = page.Offset, size
		items, more, err := client.FindItems(ctx, opts)
		if err != nil {
			return false, err
		}
		for i, item := range items {
			scanned++
			out.Scanned++
			ok, err := keep(item)
			if err != nil {
				return false, err
			}
			if ok {
				kept++
			}
			if kept == want {
				page.Offset += i + 1
				return !more && i == len(items)-1, nil
			}
		}
		page.Offset += len(items)
		if !more || len(items) == 0 {
			return true, nil
		}
		if scanned >= searchScanBudget {
			return false, nil
		}
	}
}

// overlaps reports whether a calendar item falls in the searched range. A
// recurring master's own times are its first occurrence, so it matches when
// the series started before the range ends. Unreadable times keep the item.
func overlaps(item ews.FoundItem, start, end string) bool {
	itemStart, startErr := time.Parse(time.RFC3339, item.Start)
	itemEnd, endErr := time.Parse(time.RFC3339, item.End)
	if startErr != nil || endErr != nil {
		return true
	}
	if end != "" {
		if bound, err := time.Parse(time.RFC3339, end); err == nil && !itemStart.Before(bound) {
			return false
		}
	}
	if start != "" && item.CalendarItemType != "RecurringMaster" {
		if bound, err := time.Parse(time.RFC3339, start); err == nil && !itemEnd.After(bound) {
			return false
		}
	}
	return true
}

func (s *server) searchFolders(ctx context.Context, client *ews.Client, page *searchPageState, out *SearchOutput) error {
	folders, more, err := client.ListFolders(ctx, ews.ListFolderOptions{Parent: page.Phases[0].Folder, Recursive: page.Recursive, Limit: page.Limit, Offset: page.Offset})
	if err != nil {
		return err
	}
	out.Folders = summarizeFolders(s.references, page.Account, folders)
	page.Offset += len(folders)
	out.MoreItems = more && len(folders) > 0
	return nil
}

func (s *server) searchCalendars(ctx context.Context, client *ews.Client, page *searchPageState, out *SearchOutput) error {
	deleted := page.Phases[0].Folder
	calendars, err := client.ListCalendars(ctx, deleted != "no")
	if err != nil {
		return err
	}
	var kept []ews.CalendarFolder
	for _, calendar := range calendars {
		if deleted != "yes" || calendar.Deleted {
			kept = append(kept, calendar)
		}
	}
	out.Calendars = summarizeCalendars(s.references, page.Account, kept)
	return nil
}

func (s *server) summarizeContact(account string, contact ews.Contact, deletedIn string) ContactSummary {
	return ContactSummary{Contact: contact, Reference: s.references.rememberObject("contact", account, contact.ID), DeletedIn: deletedIn}
}

// eventRange parses an event search range. A YYYY-MM-DD start is midnight
// at the start of that day and a YYYY-MM-DD end is midnight after it, read in
// location, or UTC without one.
func eventRange(start, end string, location *time.Location) (time.Time, time.Time, error) {
	from, err := eventBound("start", start, false, location)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	to, err := eventBound("end", end, true, location)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if !from.IsZero() && !to.IsZero() && !from.Before(to) {
		return time.Time{}, time.Time{}, errors.New("start must be earlier than end")
	}
	return from, to, nil
}

func eventBound(name, value string, upper bool, location *time.Location) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	if location == nil {
		location = time.UTC
	}
	if day, err := time.ParseInLocation(time.DateOnly, value, location); err == nil {
		if upper {
			day = day.AddDate(0, 0, 1)
		}
		return day, nil
	}
	at, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("%s must be a YYYY-MM-DD date or an RFC3339 timestamp such as 2026-11-09T08:00:00Z", name)
	}
	return at, nil
}

func formatBound(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339)
}
