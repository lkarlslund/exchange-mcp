package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLoadEnvironment(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("EXCHANGE_EWS_URL=https://mail.example.com/EWS/Exchange.asmx\nEXCHANGE_USERNAME=EXAMPLE\\user\nEXCHANGE_PASSWORD=test-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXCHANGE_MCP_ENV_FILE", path)
	unsetForTest(t, "EXCHANGE_EWS_URL")
	unsetForTest(t, "EXCHANGE_USERNAME")
	unsetForTest(t, "EXCHANGE_PASSWORD")
	if err := loadEnvironment(); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("EXCHANGE_EWS_URL"); got != "https://mail.example.com/EWS/Exchange.asmx" {
		t.Fatalf("EXCHANGE_EWS_URL = %q", got)
	}
	if got := os.Getenv("EXCHANGE_USERNAME"); got != `EXAMPLE\user` {
		t.Fatalf("EXCHANGE_USERNAME = %q", got)
	}
}

func unsetForTest(t *testing.T, name string) {
	t.Helper()
	old, existed := os.LookupEnv(name)
	if err := os.Unsetenv(name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if existed {
			_ = os.Setenv(name, old)
		} else {
			_ = os.Unsetenv(name)
		}
	})
}

func TestLoadEnvironmentDoesNotOverrideProcess(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("EXCHANGE_USERNAME=file-user\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXCHANGE_MCP_ENV_FILE", path)
	t.Setenv("EXCHANGE_USERNAME", "process-user")
	if err := loadEnvironment(); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("EXCHANGE_USERNAME"); got != "process-user" {
		t.Fatalf("process environment was overwritten: %q", got)
	}
}

func TestLoadEnvironmentRejectsOpenPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission test")
	}
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("EXCHANGE_PASSWORD=test-secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXCHANGE_MCP_ENV_FILE", path)
	if err := loadEnvironment(); err == nil {
		t.Fatal("expected insecure permissions to be rejected")
	}
}
