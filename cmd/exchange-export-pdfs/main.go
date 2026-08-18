package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"example.com/exchange-mcp/internal/config"
	"example.com/exchange-mcp/internal/ews"
)

type stringList []string

func (s *stringList) String() string         { return strings.Join(*s, ",") }
func (s *stringList) Set(value string) error { *s = append(*s, value); return nil }

type manifestEntry struct {
	Account  string   `json:"account"`
	Subject  string   `json:"subject"`
	Sender   string   `json:"sender"`
	Received string   `json:"received"`
	Preview  string   `json:"preview"`
	Files    []string `json:"files"`
}

func main() {
	var queries stringList
	var output, account, after, before string
	flag.Var(&queries, "query", "Exchange AQS query; repeat for multiple searches")
	flag.StringVar(&output, "output", "", "output directory")
	flag.StringVar(&account, "account", "", "account name, or all; defaults to the configured default")
	flag.StringVar(&after, "after", "", "earliest received date (YYYY-MM-DD)")
	flag.StringVar(&before, "before", "", "latest received date (YYYY-MM-DD)")
	flag.Parse()
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	if output == "" || len(queries) == 0 {
		log.Fatal("--output and at least one --query are required")
	}
	if err := os.MkdirAll(output, 0o700); err != nil {
		log.Fatal(err)
	}
	if err := os.Chmod(output, 0o700); err != nil {
		log.Fatal(err)
	}

	accounts, err := selectAccounts(cfg, account)
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	seen := map[string]bool{}
	var manifest []manifestEntry
	for _, name := range accounts {
		a := cfg.Accounts[name]
		client := ews.New(a.EWSURL, a.Username, a.Password, a.Mailbox, cfg.InsecureSkipVerify)
		for _, query := range queries {
			messages, _, err := client.Search(ctx, ews.SearchOptions{Query: query, After: after, Before: before, Folder: "inbox", Limit: 100})
			if err != nil {
				log.Fatalf("search account %q for %q: %v", name, query, err)
			}
			for _, message := range messages {
				key := name + "\x00" + message.ID
				if seen[key] || !message.HasAttach {
					continue
				}
				seen[key] = true
				entry := manifestEntry{Account: name, Subject: message.Subject, Sender: message.Sender, Received: message.Received, Preview: message.Preview}
				attachments, err := client.ListAttachments(ctx, message.ID)
				if err != nil {
					log.Printf("list attachments for %q: %v", message.Subject, err)
					continue
				}
				for _, meta := range attachments {
					if !isPDF(meta) {
						continue
					}
					file, err := client.GetAttachment(ctx, meta.ID)
					if err != nil {
						log.Printf("download %q: %v", meta.Name, err)
						continue
					}
					if len(file.Content) < 5 || string(file.Content[:5]) != "%PDF-" {
						log.Printf("skip %q: content is not a PDF", meta.Name)
						continue
					}
					path := uniquePath(output, message, file)
					if err := os.WriteFile(path, file.Content, 0o600); err != nil {
						log.Fatal(err)
					}
					entry.Files = append(entry.Files, filepath.Base(path))
				}
				if len(entry.Files) > 0 {
					manifest = append(manifest, entry)
				}
			}
		}
	}
	sort.Slice(manifest, func(i, j int) bool { return manifest[i].Received > manifest[j].Received })
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(output, "manifest.json"), append(data, '\n'), 0o600); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("exported %d messages with PDF attachments to %s\n", len(manifest), output)
}

func selectAccounts(cfg config.Config, requested string) ([]string, error) {
	if requested == "" {
		return []string{cfg.DefaultAccount}, nil
	}
	if requested == "all" {
		names := make([]string, 0, len(cfg.Accounts))
		for name := range cfg.Accounts {
			names = append(names, name)
		}
		sort.Strings(names)
		return names, nil
	}
	if _, ok := cfg.Accounts[requested]; !ok {
		return nil, fmt.Errorf("unknown account %q", requested)
	}
	return []string{requested}, nil
}

func isPDF(a ews.Attachment) bool {
	return strings.EqualFold(a.ContentType, "application/pdf") || strings.EqualFold(filepath.Ext(a.Name), ".pdf")
}

func uniquePath(dir string, message ews.Message, attachment ews.Attachment) string {
	date := strings.ReplaceAll(strings.Split(message.Received, "T")[0], "-", "")
	hash := sha256.Sum256([]byte(message.ID + attachment.ID))
	base := clean(date + "_" + message.Subject + "_" + attachment.Name)
	base = strings.TrimSuffix(base, filepath.Ext(base)) + "_" + hex.EncodeToString(hash[:3]) + ".pdf"
	return filepath.Join(dir, base)
}

func clean(value string) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.' {
			return r
		}
		if unicode.IsSpace(r) {
			return '_'
		}
		return -1
	}, value)
	value = strings.Trim(value, "._-")
	if len(value) > 180 {
		value = value[:180]
	}
	if value == "" {
		return "attachment.pdf"
	}
	return value
}
