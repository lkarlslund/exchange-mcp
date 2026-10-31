package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

type Config struct {
	DefaultAccount     string             `toml:"default_account"`
	Mutable            []string           `toml:"mutable"`
	InsecureSkipVerify bool               `toml:"insecure_skip_verify"`
	Accounts           map[string]Account `toml:"accounts"`
}

type Account struct {
	EWSURL   string `toml:"ews_url"`
	Username string `toml:"username"`
	Password string `toml:"password"`
	Mailbox  string `toml:"mailbox"`
}

func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate user configuration directory: %w", err)
	}
	return filepath.Join(dir, "exchange-mcp", "config.toml"), nil
}

func Load() (Config, error) {
	path, err := Path()
	if err != nil {
		return Config{}, err
	}
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("configuration file not found: %s", path)
	}
	if err != nil {
		return Config{}, fmt.Errorf("inspect configuration file %q: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return Config{}, fmt.Errorf("configuration file %q is not a regular file", path)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return Config{}, fmt.Errorf("configuration file %q is accessible by group or others; run chmod 600 %q", path, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read configuration file %q: %w", path, err)
	}
	var cfg Config
	decoder := toml.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("parse configuration file %q: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("invalid configuration file %q: %w", path, err)
	}
	return cfg, nil
}

func (cfg Config) Validate() error {
	if len(cfg.Accounts) == 0 {
		return errors.New("at least one [accounts.NAME] section is required")
	}
	if cfg.DefaultAccount == "" {
		return errors.New("default_account is required")
	}
	if _, exists := cfg.Accounts[cfg.DefaultAccount]; !exists {
		return fmt.Errorf("default_account %q does not exist", cfg.DefaultAccount)
	}
	for name, account := range cfg.Accounts {
		if strings.TrimSpace(name) == "" {
			return errors.New("account names cannot be empty")
		}
		if account.EWSURL == "" || account.Username == "" || account.Password == "" {
			return fmt.Errorf("account %q requires ews_url, username, and password", name)
		}
		if !strings.HasPrefix(strings.ToLower(account.EWSURL), "https://") && !cfg.InsecureSkipVerify {
			return fmt.Errorf("account %q ews_url must use HTTPS", name)
		}
	}
	validScopes := map[string]bool{"all": true, "mailbox": true, "calendar": true, "contacts": true, "rules": true}
	for _, scope := range cfg.Mutable {
		if !validScopes[scope] {
			return fmt.Errorf("unknown mutable scope %q (use all, mailbox, calendar, contacts, or rules)", scope)
		}
	}
	return nil
}

func (cfg Config) IsMutable(scope string) bool {
	for _, configured := range cfg.Mutable {
		if configured == "all" || configured == scope {
			return true
		}
	}
	return false
}
