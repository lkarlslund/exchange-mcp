package tools

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sync"
)

const maximumStoredReferences = 4096

// searchPhase is one source a search reads in turn: a live folder or calendar,
// or one of the folders deleted items pass through.
type searchPhase struct {
	// Folder is the EWS folder, or for a live event search the calendar.
	Folder string
	// DeletedIn is empty for live items, else deleted_items or recoverable_items.
	DeletedIn string
	// Optional phases read a default folder the caller did not name; a
	// mailbox without that folder skips the phase instead of failing.
	Optional bool `json:",omitempty"`
}

// searchPageState is everything a search needs to continue where its last
// page stopped: the filters, the sources left to read, and the position in
// the first of them.
type searchPageState struct {
	Account   string
	Type      string
	Query     string
	Sender    string
	Start     string
	End       string
	SortBy    string
	SortOrder string
	Recursive bool
	Limit     int
	Phases    []searchPhase
	Offset    int
	ResumeAt  string
	Seen      []string
}

// rulePlanState is the exact set of messages a rule preview found, which
// apply acts on after checking each message and the rules again.
type rulePlanState struct {
	Account          string
	RuleID           string
	FolderID         string
	RulesFingerprint string
	ItemIDs          []string
}

type referenceEntry struct {
	Kind       string
	Account    string
	ExchangeID string
	SearchPage *searchPageState
	RulePlan   *rulePlanState
}

type referenceStore struct {
	mu      sync.RWMutex
	entries map[string]referenceEntry
	order   []string
}

func newReferenceStore() *referenceStore {
	return &referenceStore{entries: make(map[string]referenceEntry)}
}

func (s *referenceStore) rememberObject(kind, account, exchangeID string) string {
	reference := shortReference(kind, account, exchangeID)
	s.put(reference, referenceEntry{Kind: kind, Account: account, ExchangeID: exchangeID})
	return reference
}

func (s *referenceStore) resolveObject(kind, account, reference string) (string, error) {
	s.mu.RLock()
	entry, ok := s.entries[reference]
	s.mu.RUnlock()
	if !ok || entry.Kind != kind || entry.Account != account || entry.ExchangeID == "" {
		return "", fmt.Errorf("%s reference %q is unknown or expired; run the corresponding search or list tool again", kind, reference)
	}
	return entry.ExchangeID, nil
}

func (s *referenceStore) rememberSearchPage(page searchPageState) string {
	token := pageReference("search-page", page)
	s.put(token, referenceEntry{Kind: "search-page", Account: page.Account, SearchPage: &page})
	return token
}

func (s *referenceStore) resolveSearchPage(account, token string) (searchPageState, error) {
	s.mu.RLock()
	entry, ok := s.entries[token]
	s.mu.RUnlock()
	if !ok || entry.Kind != "search-page" || entry.SearchPage == nil || (account != "" && entry.Account != account) {
		return searchPageState{}, fmt.Errorf("page token %q is unknown or expired; start the search again without a page token", token)
	}
	page := *entry.SearchPage
	page.Phases = append([]searchPhase(nil), page.Phases...)
	page.Seen = append([]string(nil), page.Seen...)
	return page, nil
}

// lookup returns what a reference names, whatever its kind.
func (s *referenceStore) lookup(reference string) (referenceEntry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry, ok := s.entries[reference]
	return entry, ok && entry.ExchangeID != ""
}

func (s *referenceStore) rememberRulePlan(plan rulePlanState) string {
	encoded, _ := json.Marshal(plan)
	sum := sha256.Sum256(append([]byte("rule-plan\x00"), encoded...))
	token := "plan_" + base64.RawURLEncoding.EncodeToString(sum[:12])
	s.put(token, referenceEntry{Kind: "rule-plan", Account: plan.Account, RulePlan: &plan})
	return token
}

func (s *referenceStore) resolveRulePlan(account, token string) (rulePlanState, error) {
	s.mu.RLock()
	entry, ok := s.entries[token]
	s.mu.RUnlock()
	if !ok || entry.Kind != "rule-plan" || entry.RulePlan == nil || (account != "" && entry.Account != account) {
		return rulePlanState{}, fmt.Errorf("plan token %q is unknown or expired; run preview again", token)
	}
	return *entry.RulePlan, nil
}

func (s *referenceStore) put(reference string, entry referenceEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.entries[reference]; !exists {
		s.order = append(s.order, reference)
	}
	s.entries[reference] = entry
	for len(s.order) > maximumStoredReferences {
		delete(s.entries, s.order[0])
		s.order = s.order[1:]
	}
}

func shortReference(kind, account, exchangeID string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + account + "\x00" + exchangeID))
	prefix := map[string]string{"message": "msg_", "folder": "folder_", "attachment": "attachment_", "event": "evt_", "calendar": "cal_", "contact": "con_"}[kind]
	return prefix + base64.RawURLEncoding.EncodeToString(sum[:12])
}

func pageReference(kind string, page any) string {
	encoded, _ := json.Marshal(page)
	sum := sha256.Sum256(append([]byte(kind+"\x00"), encoded...))
	return "page_" + base64.RawURLEncoding.EncodeToString(sum[:12])
}
