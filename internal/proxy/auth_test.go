package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"quickwork-openai/internal/accounts"
	"quickwork-openai/internal/config"
	"quickwork-openai/internal/store"
)

func TestAPIKeyAuthCompatibility(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	cfg.Admin.Enabled = false
	mgr := accounts.New(st, &cfg)
	srv := NewServerWithStore(&cfg, mgr, st)
	h := srv.Handler()

	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 when both static and db keys are empty, got %d", rec.Code)
	}

	plain, k, err := st.CreateAPIKey(context.Background(), "k1")
	if err != nil {
		t.Fatalf("CreateAPIKey failed: %v", err)
	}

	reqNoAuth := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	recNoAuth := httptest.NewRecorder()
	h.ServeHTTP(recNoAuth, reqNoAuth)
	if recNoAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when db key exists, got %d", recNoAuth.Code)
	}
	var errBody struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(recNoAuth.Body.Bytes(), &errBody)
	if errBody.Error.Code != "invalid_api_key" {
		t.Fatalf("expected invalid_api_key code, got %q", errBody.Error.Code)
	}

	reqValid := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	reqValid.Header.Set("Authorization", "Bearer "+plain)
	recValid := httptest.NewRecorder()
	h.ServeHTTP(recValid, reqValid)
	if recValid.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid dynamic key, got %d", recValid.Code)
	}

	keys, err := st.ListAPIKeys(context.Background())
	if err != nil || len(keys) != 1 || keys[0].UseCount != 1 {
		t.Fatalf("expected dynamic key use_count=1, got %+v err=%v", keys, err)
	}

	if _, err := st.ToggleAPIKey(context.Background(), k.ID); err != nil {
		t.Fatalf("ToggleAPIKey failed: %v", err)
	}

	reqDisabled := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	reqDisabled.Header.Set("X-Api-Key", plain)
	recDisabled := httptest.NewRecorder()
	h.ServeHTTP(recDisabled, reqDisabled)
	if recDisabled.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when all db keys are disabled, got %d", recDisabled.Code)
	}

	cfgStatic := config.Default()
	cfgStatic.Admin.Enabled = false
	cfgStatic.APIKeys = []string{"static-secret-key"}
	srvStatic := NewServerWithStore(&cfgStatic, mgr, st)
	reqStatic := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	reqStatic.Header.Set("Authorization", "Bearer static-secret-key")
	recStatic := httptest.NewRecorder()
	srvStatic.Handler().ServeHTTP(recStatic, reqStatic)
	if recStatic.Code != http.StatusOK {
		t.Fatalf("expected 200 with static key, got %d", recStatic.Code)
	}
}
