package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadBackwardCompatibleAdminDefaults(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	raw := `{"addr": "127.0.0.1:9090", "database": "test.db"}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !cfg.Admin.Enabled {
		t.Fatalf("expected Admin.Enabled default true, got false")
	}
	if cfg.Admin.SessionTTL.Duration() != 24*time.Hour {
		t.Fatalf("expected Admin.SessionTTL default 24h, got %s", cfg.Admin.SessionTTL)
	}
}

func TestLoadExplicitAdminDisabled(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	raw := `{"admin": {"enabled": false}}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.Admin.Enabled {
		t.Fatalf("expected Admin.Enabled false, got true")
	}
	if cfg.Admin.SessionTTL.Duration() != 24*time.Hour {
		t.Fatalf("expected Admin.SessionTTL fallback 24h, got %s", cfg.Admin.SessionTTL)
	}
}
