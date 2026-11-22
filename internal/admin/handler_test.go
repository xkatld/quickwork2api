package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"quickwork-openai/internal/accounts"
	"quickwork-openai/internal/config"
	"quickwork-openai/internal/store"
)

func newTestAdminHandler(t *testing.T) (*Handler, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := config.Default()
	cfg.APIKeys = []string{"sk-static-1234567890"}
	mgr := accounts.New(st, &cfg)
	return NewHandler(&cfg, st, mgr), st
}

func doAdminReq(t *testing.T, h http.Handler, method, path string, body any, cookies []*http.Cookie, csrf bool) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if csrf {
		req.Header.Set("X-Requested-With", "fetch")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAdminSPAAndNotFound(t *testing.T) {
	h, _ := newTestAdminHandler(t)

	for _, p := range []string{"/admin", "/admin/", "/admin/index.html", "/admin/accounts"} {
		rec := doAdminReq(t, h, http.MethodGet, p, nil, nil, false)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("expected 200 HTML for %s, got %d %q", p, rec.Code, rec.Header().Get("Content-Type"))
		}
	}

	rec := doAdminReq(t, h, http.MethodPost, "/admin/api/auth/setup", map[string]string{
		"username": "admin", "password": "password123",
	}, nil, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()

	rec404 := doAdminReq(t, h, http.MethodGet, "/admin/api/unknown/route", nil, cookies, false)
	if rec404.Code != http.StatusNotFound || !strings.Contains(rec404.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("expected JSON 404, got %d %q", rec404.Code, rec404.Header().Get("Content-Type"))
	}
}

func TestAdminAuthAccountsAndKeys(t *testing.T) {
	h, st := newTestAdminHandler(t)

	recStatus := doAdminReq(t, h, http.MethodGet, "/admin/api/auth/status", nil, nil, false)
	if recStatus.Code != http.StatusOK {
		t.Fatalf("status failed: %d", recStatus.Code)
	}
	var statusResp map[string]any
	_ = json.Unmarshal(recStatus.Body.Bytes(), &statusResp)
	if statusResp["initialized"] != false || statusResp["authenticated"] != false {
		t.Fatalf("unexpected initial status: %+v", statusResp)
	}

	recShort := doAdminReq(t, h, http.MethodPost, "/admin/api/auth/setup", map[string]string{
		"username": "admin", "password": "123",
	}, nil, false)
	if recShort.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for short password, got %d", recShort.Code)
	}

	recSetup := doAdminReq(t, h, http.MethodPost, "/admin/api/auth/setup", map[string]string{
		"username": "admin", "password": "password123",
	}, nil, false)
	if recSetup.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", recSetup.Code, recSetup.Body.String())
	}
	cookies := recSetup.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != sessionCookieName || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected session cookie: %+v", cookies)
	}

	recDup := doAdminReq(t, h, http.MethodPost, "/admin/api/auth/setup", map[string]string{
		"username": "admin2", "password": "password123",
	}, nil, false)
	if recDup.Code != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate setup, got %d", recDup.Code)
	}

	recCSRF := doAdminReq(t, h, http.MethodPost, "/admin/api/keys", map[string]string{"name": "k1"}, cookies, false)
	if recCSRF.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF header, got %d", recCSRF.Code)
	}

	recKey := doAdminReq(t, h, http.MethodPost, "/admin/api/keys", map[string]string{"name": "k1"}, cookies, true)
	if recKey.Code != http.StatusOK {
		t.Fatalf("create key failed: %d %s", recKey.Code, recKey.Body.String())
	}
	var keyResp struct {
		PlaintextKey string       `json:"plaintext_key"`
		Key          store.APIKey `json:"key"`
	}
	_ = json.Unmarshal(recKey.Body.Bytes(), &keyResp)
	if !strings.HasPrefix(keyResp.PlaintextKey, "sk-qw-") {
		t.Fatalf("expected sk-qw- plaintext key, got %q", keyResp.PlaintextKey)
	}

	recKeys := doAdminReq(t, h, http.MethodGet, "/admin/api/keys", nil, cookies, false)
	if recKeys.Code != http.StatusOK || strings.Contains(recKeys.Body.String(), "sk-static-1234567890") || strings.Contains(recKeys.Body.String(), keyResp.PlaintextKey) {
		t.Fatalf("keys list leaked plaintext key: %s", recKeys.Body.String())
	}

	recToggleKey := doAdminReq(t, h, http.MethodPost, "/admin/api/keys/1/toggle", nil, cookies, true)
	if recToggleKey.Code != http.StatusOK {
		t.Fatalf("toggle key failed: %d", recToggleKey.Code)
	}
	recDelKey := doAdminReq(t, h, http.MethodDelete, "/admin/api/keys/1", nil, cookies, true)
	if recDelKey.Code != http.StatusOK {
		t.Fatalf("delete key failed: %d", recDelKey.Code)
	}

	acct := &store.Account{
		Email:        "secret@example.com",
		Provider:     "social",
		BuildStage:   "prod",
		TenantURL:    "https://tenant.example.com",
		AccessToken:  "SECRET_ACCESS_TOKEN",
		RefreshToken: "SECRET_REFRESH_TOKEN",
		IDToken:      "SECRET_ID_TOKEN",
		ClientID:     "SECRET_CLIENT_ID",
		ClientSecret: "SECRET_CLIENT_SECRET",
	}
	if err := st.Save(context.Background(), acct); err != nil {
		t.Fatalf("save account failed: %v", err)
	}

	recAccts := doAdminReq(t, h, http.MethodGet, "/admin/api/accounts", nil, cookies, false)
	if recAccts.Code != http.StatusOK {
		t.Fatalf("list accounts failed: %d", recAccts.Code)
	}
	bodyStr := recAccts.Body.String()
	for _, secret := range []string{"SECRET_ACCESS_TOKEN", "SECRET_REFRESH_TOKEN", "SECRET_ID_TOKEN", "SECRET_CLIENT_ID", "SECRET_CLIENT_SECRET"} {
		if strings.Contains(bodyStr, secret) {
			t.Fatalf("accounts endpoint leaked secret %s", secret)
		}
	}
	if !strings.Contains(bodyStr, `"status":"ready"`) {
		t.Fatalf("expected status ready in accounts response: %s", bodyStr)
	}

	recOAuthStart := doAdminReq(t, h, http.MethodPost, "/admin/api/accounts/oauth/start", map[string]string{"provider": "social"}, cookies, true)
	if recOAuthStart.Code != http.StatusOK || !strings.Contains(recOAuthStart.Body.String(), "flow_id") {
		t.Fatalf("oauth start failed: %d %s", recOAuthStart.Code, recOAuthStart.Body.String())
	}

	recOverview := doAdminReq(t, h, http.MethodGet, "/admin/api/overview", nil, cookies, false)
	if recOverview.Code != http.StatusOK || !strings.Contains(recOverview.Body.String(), "counts") {
		t.Fatalf("overview failed: %d %s", recOverview.Code, recOverview.Body.String())
	}
	var overviewResp struct {
		Service map[string]any `json:"service"`
	}
	if err := json.Unmarshal(recOverview.Body.Bytes(), &overviewResp); err != nil {
		t.Fatalf("unmarshal overview failed: %v", err)
	}
	if _, ok := overviewResp.Service["keep_sessions"]; !ok {
		t.Fatalf("expected keep_sessions in overview service: %+v", overviewResp.Service)
	}

	recLogout := doAdminReq(t, h, http.MethodPost, "/admin/api/auth/logout", nil, cookies, true)
	if recLogout.Code != http.StatusOK {
		t.Fatalf("logout failed: %d", recLogout.Code)
	}
	recAfterLogout := doAdminReq(t, h, http.MethodGet, "/admin/api/overview", nil, cookies, false)
	if recAfterLogout.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", recAfterLogout.Code)
	}
}

func TestAdminEmbeddedStaticAssets(t *testing.T) {
	h, _ := newTestAdminHandler(t)

	rec_index := doAdminReq(t, h, http.MethodGet, "/admin/", nil, nil, false)
	if rec_index.Code != http.StatusOK || !strings.Contains(rec_index.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("expected 200 HTML for /admin/, got %d %q", rec_index.Code, rec_index.Header().Get("Content-Type"))
	}
	html_body := rec_index.Body.String()
	if !strings.Contains(html_body, `<div id="root"></div>`) {
		t.Fatalf("expected embedded frontend root container in /admin/ html: %s", html_body)
	}

	asset_pattern := regexp.MustCompile(`/admin/assets/[^"'\s>]+`)
	asset_paths := asset_pattern.FindAllString(html_body, -1)
	if len(asset_paths) < 2 {
		t.Fatalf("expected at least js and css assets in index.html, got %v", asset_paths)
	}

	var has_js, has_css bool
	for _, asset_path := range asset_paths {
		rec_asset := doAdminReq(t, h, http.MethodGet, asset_path, nil, nil, false)
		if rec_asset.Code != http.StatusOK {
			t.Fatalf("expected 200 for %s, got %d", asset_path, rec_asset.Code)
		}
		if rec_asset.Body.Len() == 0 {
			t.Fatalf("expected non-empty body for %s", asset_path)
		}
		content_type := rec_asset.Header().Get("Content-Type")
		if strings.HasSuffix(asset_path, ".js") {
			has_js = true
			if !strings.Contains(content_type, "javascript") {
				t.Fatalf("expected javascript content-type for %s, got %q", asset_path, content_type)
			}
		}
		if strings.HasSuffix(asset_path, ".css") {
			has_css = true
			if !strings.Contains(content_type, "text/css") {
				t.Fatalf("expected text/css content-type for %s, got %q", asset_path, content_type)
			}
		}
	}
	if !has_js || !has_css {
		t.Fatalf("expected both js and css assets, got %v", asset_paths)
	}
}

func TestAdminPasswordRevokesOtherSessions(t *testing.T) {
	h, _ := newTestAdminHandler(t)

	recSetup := doAdminReq(t, h, http.MethodPost, "/admin/api/auth/setup", map[string]string{
		"username": "admin", "password": "password123",
	}, nil, false)
	if recSetup.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", recSetup.Code, recSetup.Body.String())
	}
	oldCookies := recSetup.Result().Cookies()

	recLogin := doAdminReq(t, h, http.MethodPost, "/admin/api/auth/login", map[string]string{
		"username": "admin", "password": "password123",
	}, nil, false)
	if recLogin.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", recLogin.Code, recLogin.Body.String())
	}
	currentCookies := recLogin.Result().Cookies()

	recPwd := doAdminReq(t, h, http.MethodPost, "/admin/api/auth/password", map[string]string{
		"old_password": "password123",
		"new_password": "newpassword123",
	}, currentCookies, true)
	if recPwd.Code != http.StatusOK {
		t.Fatalf("update password failed: %d %s", recPwd.Code, recPwd.Body.String())
	}

	recOld := doAdminReq(t, h, http.MethodGet, "/admin/api/overview", nil, oldCookies, false)
	if recOld.Code != http.StatusUnauthorized {
		t.Fatalf("expected old session 401 after password change, got %d", recOld.Code)
	}

	recCurrent := doAdminReq(t, h, http.MethodGet, "/admin/api/overview", nil, currentCookies, false)
	if recCurrent.Code != http.StatusOK {
		t.Fatalf("expected current session 200 after password change, got %d", recCurrent.Code)
	}
}

func TestAdminProxiesCRUDAndAssignment(t *testing.T) {
	h, st := newTestAdminHandler(t)

	recSetup := doAdminReq(t, h, http.MethodPost, "/admin/api/auth/setup", map[string]string{
		"username": "admin", "password": "password123",
	}, nil, false)
	if recSetup.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", recSetup.Code, recSetup.Body.String())
	}
	cookies := recSetup.Result().Cookies()

	recCreate := doAdminReq(t, h, http.MethodPost, "/admin/api/proxies", map[string]any{
		"name":      "us-node",
		"proxy_url": "http://proxyuser:SUPER_SECRET_PASS@127.0.0.1:8080",
	}, cookies, true)
	if recCreate.Code != http.StatusOK {
		t.Fatalf("create proxy failed: %d %s", recCreate.Code, recCreate.Body.String())
	}
	if strings.Contains(recCreate.Body.String(), "SUPER_SECRET_PASS") || strings.Contains(recCreate.Body.String(), "proxyuser") {
		t.Fatalf("proxy create response leaked credentials: %s", recCreate.Body.String())
	}

	recBatch := doAdminReq(t, h, http.MethodPost, "/admin/api/proxies/batch", map[string]any{
		"text": "hk-node|socks5h://u1:PASS_ONE@127.0.0.1:1080\nhttp://proxyuser:SUPER_SECRET_PASS@127.0.0.1:8080\nbad://invalid\n",
	}, cookies, true)
	if recBatch.Code != http.StatusOK {
		t.Fatalf("batch import failed: %d %s", recBatch.Code, recBatch.Body.String())
	}
	var batchResp struct {
		Imported int           `json:"imported"`
		Skipped  int           `json:"skipped"`
		Failed   int           `json:"failed"`
		Proxies  []store.Proxy `json:"proxies"`
	}
	_ = json.Unmarshal(recBatch.Body.Bytes(), &batchResp)
	if batchResp.Imported != 1 || batchResp.Skipped != 1 || batchResp.Failed != 1 || len(batchResp.Proxies) != 2 {
		t.Fatalf("unexpected batch result: %+v", batchResp)
	}
	if strings.Contains(recBatch.Body.String(), "PASS_ONE") || strings.Contains(recBatch.Body.String(), "SUPER_SECRET_PASS") {
		t.Fatalf("batch response leaked credentials: %s", recBatch.Body.String())
	}

	acct1 := &store.Account{Email: "a1@example.com", Provider: "social", BuildStage: "prod", TenantURL: "https://t1.example.com"}
	acct2 := &store.Account{Email: "a2@example.com", Provider: "social", BuildStage: "prod", TenantURL: "https://t2.example.com"}
	_ = st.Save(context.Background(), acct1)
	_ = st.Save(context.Background(), acct2)

	recAssign := doAdminReq(t, h, http.MethodPost, "/admin/api/proxies/assign", map[string]string{
		"mode": "unassigned",
	}, cookies, true)
	if recAssign.Code != http.StatusOK {
		t.Fatalf("auto assign failed: %d %s", recAssign.Code, recAssign.Body.String())
	}
	var assignResp struct {
		Assigned int           `json:"assigned"`
		Accounts []accountView `json:"accounts"`
	}
	_ = json.Unmarshal(recAssign.Body.Bytes(), &assignResp)
	if assignResp.Assigned != 2 || len(assignResp.Accounts) != 2 {
		t.Fatalf("unexpected assign result: %+v", assignResp)
	}
	if assignResp.Accounts[0].ProxyID == 0 || assignResp.Accounts[1].ProxyID == 0 || assignResp.Accounts[0].ProxyID == assignResp.Accounts[1].ProxyID {
		t.Fatalf("expected balanced proxy assignment, got %+v", assignResp.Accounts)
	}

	recBind := doAdminReq(t, h, http.MethodPost, "/admin/api/accounts/1/proxy", map[string]any{
		"proxy_id": 1,
	}, cookies, true)
	if recBind.Code != http.StatusOK {
		t.Fatalf("bind account proxy failed: %d %s", recBind.Code, recBind.Body.String())
	}

	recOAuth := doAdminReq(t, h, http.MethodPost, "/admin/api/accounts/oauth/start", map[string]any{
		"provider": "social",
		"proxy_id": 1,
	}, cookies, true)
	if recOAuth.Code != http.StatusOK {
		t.Fatalf("oauth start with proxy failed: %d %s", recOAuth.Code, recOAuth.Body.String())
	}

	recToggle := doAdminReq(t, h, http.MethodPost, "/admin/api/proxies/1/toggle", nil, cookies, true)
	if recToggle.Code != http.StatusOK {
		t.Fatalf("toggle proxy failed: %d %s", recToggle.Code, recToggle.Body.String())
	}

	recOAuthDisabled := doAdminReq(t, h, http.MethodPost, "/admin/api/accounts/oauth/start", map[string]any{
		"provider": "social",
		"proxy_id": 1,
	}, cookies, true)
	if recOAuthDisabled.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for disabled proxy in oauth start, got %d", recOAuthDisabled.Code)
	}

	recOverview := doAdminReq(t, h, http.MethodGet, "/admin/api/overview", nil, cookies, false)
	if recOverview.Code != http.StatusOK {
		t.Fatalf("overview failed: %d", recOverview.Code)
	}
	var ov struct {
		Service map[string]any `json:"service"`
		Counts  map[string]any `json:"counts"`
	}
	_ = json.Unmarshal(recOverview.Body.Bytes(), &ov)
	for _, k := range []string{"auto_refresh_enabled", "auto_refresh_interval", "complete_grace", "proxy_strict_isolation"} {
		if _, ok := ov.Service[k]; !ok {
			t.Fatalf("missing service field %q in overview", k)
		}
	}
	for _, k := range []string{"proxies_total", "proxies_enabled"} {
		if _, ok := ov.Counts[k]; !ok {
			t.Fatalf("missing counts field %q in overview", k)
		}
	}

	recDel := doAdminReq(t, h, http.MethodDelete, "/admin/api/proxies/1", nil, cookies, true)
	if recDel.Code != http.StatusOK {
		t.Fatalf("delete proxy failed: %d %s", recDel.Code, recDel.Body.String())
	}
	a1After, err := st.Get(context.Background(), 1)
	if err != nil || a1After.ProxyID != 0 {
		t.Fatalf("expected account 1 proxy_id unbound to 0, got %+v err=%v", a1After, err)
	}
}

func TestAdminProxyBatchMaskingSingleTestAndDisplayLabel(t *testing.T) {
	h, st := newTestAdminHandler(t)

	recSetup := doAdminReq(t, h, http.MethodPost, "/admin/api/auth/setup", map[string]string{
		"username": "admin", "password": "password123",
	}, nil, false)
	if recSetup.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", recSetup.Code, recSetup.Body.String())
	}
	cookies := recSetup.Result().Cookies()

	recBatch := doAdminReq(t, h, http.MethodPost, "/admin/api/proxies/batch", map[string]any{
		"text": strings.Join([]string{
			"bad-node|bad://u1:SECRET_BAD_PASS@127.0.0.1:8080",
			"http://u2:SECRET_PORT_PASS@127.0.0.1:99999",
			"127.0.0.1:99999:u3:SECRET_COLON_PASS",
			"good-node|http://127.0.0.1:18080",
		}, "\n"),
	}, cookies, true)
	if recBatch.Code != http.StatusOK {
		t.Fatalf("batch import failed: %d %s", recBatch.Code, recBatch.Body.String())
	}
	batchBody := recBatch.Body.String()
	for _, secret := range []string{"SECRET_BAD_PASS", "SECRET_PORT_PASS", "SECRET_COLON_PASS"} {
		if strings.Contains(batchBody, secret) {
			t.Fatalf("batch error leaked secret %s: %s", secret, batchBody)
		}
	}
	var batchResp struct {
		Imported int                      `json:"imported"`
		Failed   int                      `json:"failed"`
		Errors   []store.BatchImportError `json:"errors"`
		Proxies  []store.Proxy            `json:"proxies"`
	}
	if err := json.Unmarshal(recBatch.Body.Bytes(), &batchResp); err != nil {
		t.Fatal(err)
	}
	if batchResp.Imported != 1 || batchResp.Failed != 3 || len(batchResp.Errors) != 3 {
		t.Fatalf("unexpected batch counts: %+v", batchResp)
	}
	if !strings.Contains(batchResp.Errors[0].Input, "***:***@127.0.0.1:8080") {
		t.Fatalf("expected masked bad scheme input, got %q", batchResp.Errors[0].Input)
	}
	if !strings.Contains(batchResp.Errors[1].Input, "***:***@127.0.0.1:99999") {
		t.Fatalf("expected masked bad port input, got %q", batchResp.Errors[1].Input)
	}
	if !strings.Contains(batchResp.Errors[2].Input, "127.0.0.1:99999:***:***") {
		t.Fatalf("expected masked colon format input, got %q", batchResp.Errors[2].Input)
	}

	p, err := st.GetProxy(context.Background(), batchResp.Proxies[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	label := p.DisplayLabel()
	if strings.Contains(label, "(") || strings.Contains(label, ")") || label != "good-node · 127.0.0.1:18080" {
		t.Fatalf("unexpected display label: %q", label)
	}

	recTest404 := doAdminReq(t, h, http.MethodPost, "/admin/api/proxies/9999/test", nil, cookies, true)
	if recTest404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing proxy test, got %d", recTest404.Code)
	}

	recTest := doAdminReq(t, h, http.MethodPost, "/admin/api/proxies/1/test", nil, cookies, true)
	if recTest.Code != http.StatusOK {
		t.Fatalf("single proxy test failed: %d %s", recTest.Code, recTest.Body.String())
	}
	var testResp struct {
		Proxy   *store.Proxy  `json:"proxy"`
		Proxies []store.Proxy `json:"proxies"`
		Passed  int           `json:"passed"`
		Failed  int           `json:"failed"`
	}
	if err := json.Unmarshal(recTest.Body.Bytes(), &testResp); err != nil {
		t.Fatal(err)
	}
	if testResp.Proxy == nil || len(testResp.Proxies) != 1 || testResp.Passed+testResp.Failed != 1 {
		t.Fatalf("unexpected single proxy test response: %+v", testResp)
	}
}
