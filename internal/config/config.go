package config

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
)

type Config struct {
	EWSURL             string
	Username           string
	Password           string
	Mailbox            string
	InsecureSkipVerify bool
}

func Load() (Config, error) {
	var cfg Config
	flag.StringVar(&cfg.EWSURL, "ews-url", os.Getenv("EXCHANGE_EWS_URL"), "Exchange EWS endpoint, for example https://mail.example.com/EWS/Exchange.asmx")
	flag.StringVar(&cfg.Username, "username", os.Getenv("EXCHANGE_USERNAME"), "Exchange username, usually DOMAIN\\user")
	flag.StringVar(&cfg.Mailbox, "mailbox", os.Getenv("EXCHANGE_MAILBOX"), "SMTP address of the mailbox (optional)")
	flag.BoolVar(&cfg.InsecureSkipVerify, "insecure-skip-verify", false, "disable TLS certificate verification (unsafe)")
	flag.Parse()

	cfg.Password = os.Getenv("EXCHANGE_PASSWORD")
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
