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

func TestLongRequestTimeouts(t *testing.T) {
	for _, tc := range []struct {
		body         string
		queue, first time.Duration
	}{
		{`{}`, time.Minute, 2 * time.Minute},
		{`{"queue_timeout":"10s","first_output_timeout":180}`, 10 * time.Second, 3 * time.Minute},
		{`{"queue_timeout":-1,"first_output_timeout":0}`, time.Minute, 2 * time.Minute},
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(tc.body), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.QueueTimeout.Duration() != tc.queue || cfg.FirstOutputTimeout.Duration() != tc.first || cfg.RequestTimeout.Duration() != 5*time.Minute {
			t.Fatal("请求超时配置错误")
		}
	}
}
