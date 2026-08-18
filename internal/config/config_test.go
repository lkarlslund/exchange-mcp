package config

import "testing"

func TestValidateMultipleAccounts(t *testing.T) {
	cfg := Config{DefaultAccount: "work", Accounts: map[string]Account{
		"work":     {EWSURL: "https://mail.example.com/EWS/Exchange.asmx", Username: `EXAMPLE\work`, Password: "secret"},
		"personal": {EWSURL: "https://other.example.com/EWS/Exchange.asmx", Username: `OTHER\person`, Password: "secret"},
	}}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidateMissingDefault(t *testing.T) {
	cfg := Config{DefaultAccount: "missing", Accounts: map[string]Account{
		"work": {EWSURL: "https://mail.example.com/EWS/Exchange.asmx", Username: "user", Password: "secret"},
	}}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected missing default account to fail")
	}
}

func TestValidateRequiresHTTPS(t *testing.T) {
	cfg := Config{DefaultAccount: "work", Accounts: map[string]Account{
		"work": {EWSURL: "http://mail.example.com/EWS/Exchange.asmx", Username: "user", Password: "secret"},
	}}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected HTTP endpoint to fail")
	}
}
