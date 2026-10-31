package tools

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sync"
)

const maximumStoredReferences = 4096

type mailPageState struct {
	SortBy    string
	SortOrder string
	Account   string
	Query     string
	Sender    string
	After     string
	Before    string
	Folder    string
	Limit     int
	Offset    int
}

type folderPageState struct {
	Account   string
	Parent    string
	Recursive bool
	Limit     int
	Offset    int
}

type eventPageState struct {
	Account  string
	Calendar string
	Start    string
	End      string
	Query    string
	Limit    int
	ResumeAt string
	Seen     []string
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
	MailPage   *mailPageState
	FolderPage *folderPageState
	EventPage  *eventPageState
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

func (s *referenceStore) rememberMailPage(page mailPageState) string {
	token := pageReference("mail-page", page)
	s.put(token, referenceEntry{Kind: "mail-page", Account: page.Account, MailPage: &page})
	return token
}

func (s *referenceStore) resolveMailPage(account, token string) (mailPageState, error) {
	s.mu.RLock()
	entry, ok := s.entries[token]
	s.mu.RUnlock()
	if !ok || entry.Kind != "mail-page" || entry.MailPage == nil || (account != "" && entry.Account != account) {
		return mailPageState{}, fmt.Errorf("mail page token %q is unknown or expired; start the search again without a page token", token)
	}
	return *entry.MailPage, nil
}

func (s *referenceStore) rememberFolderPage(page folderPageState) string {
	token := pageReference("folder-page", page)
	s.put(token, referenceEntry{Kind: "folder-page", Account: page.Account, FolderPage: &page})
	return token
}

func (s *referenceStore) resolveFolderPage(account, token string) (folderPageState, error) {
	s.mu.RLock()
	entry, ok := s.entries[token]
	s.mu.RUnlock()
	if !ok || entry.Kind != "folder-page" || entry.FolderPage == nil || (account != "" && entry.Account != account) {
		return folderPageState{}, fmt.Errorf("folder page token %q is unknown or expired; start the listing again without a page token", token)
	}
	return *entry.FolderPage, nil
}

func (s *referenceStore) rememberEventPage(page eventPageState) string {
	token := pageReference("event-page", page)
	s.put(token, referenceEntry{Kind: "event-page", Account: page.Account, EventPage: &page})
	return token
}

func (s *referenceStore) resolveEventPage(account, token string) (eventPageState, error) {
	s.mu.RLock()
	entry, ok := s.entries[token]
	s.mu.RUnlock()
	if !ok || entry.Kind != "event-page" || entry.EventPage == nil || (account != "" && entry.Account != account) {
		return eventPageState{}, fmt.Errorf("event page token %q is unknown or expired; start the search again without a page token", token)
	}
	return *entry.EventPage, nil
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
	prefix := map[string]string{"message": "msg_", "folder": "folder_", "attachment": "attachment_", "event": "evt_", "calendar": "cal_"}[kind]
	return prefix + base64.RawURLEncoding.EncodeToString(sum[:12])
}

func pageReference(kind string, page any) string {
	encoded, _ := json.Marshal(page)
	sum := sha256.Sum256(append([]byte(kind+"\x00"), encoded...))
	return "page_" + base64.RawURLEncoding.EncodeToString(sum[:12])
}
