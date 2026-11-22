package oauth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"quickwork-openai/internal/store"
)

func TestWebFlowManagerEnterpriseStepByStep(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "acc-123",
				"refresh_token": "ref-123",
				"id_token":      "id-123",
				"expires_in":    3600,
			})
		case "/integration/quick-work/user-info":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"email":       "user@example.com",
				"displayName": "Test User",
				"tenantUrl":   "https://tenant.example.com",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSrv.Close()

	mgr := NewWebFlowManager(st, "1.2.4660")
	startRes, err := mgr.Start(LoginOptions{
		Provider: "enterprise",
		Stage:    "prod",
		Port:     18080,
	})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if startRes.FlowID == "" || startRes.DiscoveryURL == "" || startRes.RedirectURI == "" {
		t.Fatalf("unexpected start result: %+v", startRes)
	}

	mgr.mu.Lock()
	flow := mgr.flows[startRes.FlowID].flow
	mgr.mu.Unlock()

	discParams := url.Values{
		"nonce":         {flow.nonce},
		"authEndpoint":  {mockSrv.URL + "/authorize"},
		"tokenEndpoint": {mockSrv.URL + "/token"},
		"tenantUrl":     {mockSrv.URL},
		"clientId":      {"cid-1"},
		"clientSecret":  {"csec-1"},
		"region":        {"us-east-1"},
	}
	sub1, err := mgr.Submit(context.Background(), startRes.FlowID, "http://localhost:18080/callback?"+discParams.Encode())
	if err != nil {
		t.Fatalf("Submit discovery failed: %v", err)
	}
	if sub1.Status != "need_authorize" || !strings.HasPrefix(sub1.AuthorizeURL, mockSrv.URL+"/authorize") {
		t.Fatalf("unexpected submit 1 result: %+v", sub1)
	}

	codeParams := url.Values{
		"code":  {"auth-code-1"},
		"state": {flow.state},
	}
	sub2, err := mgr.Submit(context.Background(), startRes.FlowID, "http://localhost:18080/?"+codeParams.Encode())
	if err != nil {
		t.Fatalf("Submit code failed: %v", err)
	}
	if sub2.Status != "completed" || sub2.Account == nil || sub2.Account.Email != "user@example.com" {
		t.Fatalf("unexpected submit 2 result: %+v", sub2)
	}
}

func TestCallbackHTMLVisualTokens(t *testing.T) {
	okHTML := successHTML("user@example.com")
	for _, token := range []string{"#F3F5F7", "#FFFFFF", "#0F1722", "#0F5C4D"} {
		if !strings.Contains(okHTML, token) {
			t.Fatalf("successHTML missing visual token %s", token)
		}
	}

	f := &loginFlow{opts: normalizeLoginOptions(LoginOptions{}), done: make(chan struct{})}
	rec := httptest.NewRecorder()
	f.failPage(rec, http.StatusBadRequest, "bad callback <script>")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", rec.Code)
	}
	body := rec.Body.String()
	for _, token := range []string{"#F3F5F7", "#FFFFFF", "#0F1722", "#B42318"} {
		if !strings.Contains(body, token) {
			t.Fatalf("failPage missing visual token %s", token)
		}
	}
	if strings.Contains(body, "<script>") {
		t.Fatalf("failPage must escape HTML")
	}
}
