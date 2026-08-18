package config

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	EWSURL             string
	Username           string
	Password           string
	Mailbox            string
	MutationsEnabled   bool
	InsecureSkipVerify bool
}

func Load() (Config, error) {
	if err := loadEnvironment(); err != nil {
		return Config{}, err
	}

	var cfg Config
	flag.StringVar(&cfg.EWSURL, "ews-url", os.Getenv("EXCHANGE_EWS_URL"), "Exchange EWS endpoint, for example https://mail.example.com/EWS/Exchange.asmx")
	flag.StringVar(&cfg.Username, "username", os.Getenv("EXCHANGE_USERNAME"), "Exchange username, usually DOMAIN\\user")
	flag.StringVar(&cfg.Mailbox, "mailbox", os.Getenv("EXCHANGE_MAILBOX"), "SMTP address of the mailbox (optional)")
	flag.BoolVar(&cfg.InsecureSkipVerify, "insecure-skip-verify", false, "disable TLS certificate verification (unsafe)")
	flag.Parse()

	cfg.Password = os.Getenv("EXCHANGE_PASSWORD")
	if value := os.Getenv("EXCHANGE_MCP_ENABLE_MUTATIONS"); value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return Config{}, fmt.Errorf("EXCHANGE_MCP_ENABLE_MUTATIONS must be true or false: %w", err)
		}
		cfg.MutationsEnabled = enabled
	}
	if strings.TrimSpace(cfg.EWSURL) == "" {
		return Config{}, errors.New("EWS URL is required")
	}
	if strings.TrimSpace(cfg.Username) == "" {
		return Config{}, errors.New("username is required (set EXCHANGE_USERNAME or --username)")
	}
	if cfg.Password == "" {
		return Config{}, fmt.Errorf("password is required in EXCHANGE_PASSWORD")
	}
	if !strings.HasPrefix(strings.ToLower(cfg.EWSURL), "https://") && !cfg.InsecureSkipVerify {
		return Config{}, errors.New("EWS URL must use HTTPS")
	}
	return cfg, nil
}

func loadEnvironment() error {
	path := os.Getenv("EXCHANGE_MCP_ENV_FILE")
	explicit := path != ""
	if path == "" {
		configDir, err := os.UserConfigDir()
		if err != nil {
			return fmt.Errorf("locate user configuration directory: %w", err)
		}
		path = filepath.Join(configDir, "exchange-mcp", ".env")
	}

	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) && !explicit {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect environment file %q: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("environment file %q is not a regular file", path)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("environment file %q is accessible by group or others; run chmod 600 %q", path, path)
	}
	if err := godotenv.Load(path); err != nil {
		return fmt.Errorf("load environment file %q: %w", path, err)
	}
	return nil
}
