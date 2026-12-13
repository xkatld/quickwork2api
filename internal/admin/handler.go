package admin

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"quickwork-openai/internal/accounts"
	"quickwork-openai/internal/config"
	"quickwork-openai/internal/netproxy"
	"quickwork-openai/internal/oauth"
	"quickwork-openai/internal/store"
)

//go:embed all:static
var staticFiles embed.FS

const sessionCookieName = "qw_admin_session"

type Handler struct {
	cfg       *config.Config
	store     *store.Store
	accounts  *accounts.Manager
	webFlows  *oauth.WebFlowManager
	staticFS  fs.FS
	DebugChat http.HandlerFunc
}

func NewHandler(cfg *config.Config, st *store.Store, mgr *accounts.Manager) *Handler {
	sub, _ := fs.Sub(staticFiles, "static")
	return &Handler{
		cfg:      cfg,
		store:    st,
		accounts: mgr,
		webFlows: oauth.NewWebFlowManager(st, cfg.AppVersion),
		staticFS: sub,
	}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/admin/api/") || r.URL.Path == "/admin/api" {
		w.Header().Set("Cache-Control", "no-store")
		h.serveAPI(w, r)
		return
	}
	h.serveSPA(w, r)
}

func (h *Handler) serveSPA(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rel := strings.TrimPrefix(r.URL.Path, "/admin")
	rel = strings.TrimPrefix(rel, "/")
	rel = path.Clean("/" + rel)
	rel = strings.TrimPrefix(rel, "/")
	if rel != "" && rel != "." && rel != "index.html" {
		if info, err := fs.Stat(h.staticFS, rel); err == nil && !info.IsDir() {
			http.StripPrefix("/admin/", http.FileServer(http.FS(h.staticFS))).ServeHTTP(w, r)
			return
		}
	}
	data, err := fs.ReadFile(h.staticFS, "index.html")
	if err != nil {
		http.Error(w, "admin ui not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (h *Handler) serveAPI(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/admin/api")
	switch p {
	case "/auth/status":
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w)
			return
		}
		h.handleAuthStatus(w, r)
		return
	case "/auth/setup":
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w)
			return
		}
		h.handleAuthSetup(w, r)
		return
	case "/auth/login":
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w)
			return
		}
		h.handleAuthLogin(w, r)
		return
	}

	user := h.requireSession(w, r)
	if user == nil {
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if !hasCSRFHeader(r) {
			writeError(w, http.StatusForbidden, "csrf_failed", "missing X-Requested-With: fetch header")
			return
		}
	}

	switch {
	case p == "/auth/logout" && r.Method == http.MethodPost:
		h.handleAuthLogout(w, r)
	case p == "/auth/password" && r.Method == http.MethodPost:
		h.handleAuthPassword(w, r, user)
	case p == "/overview" && r.Method == http.MethodGet:
		h.handleOverview(w, r)
	case p == "/debug/chat" && r.Method == http.MethodPost && h.DebugChat != nil:
		h.DebugChat(w, r)
	case p == "/accounts" && r.Method == http.MethodGet:
		h.handleListAccounts(w, r)
	case p == "/accounts/refresh-all" && r.Method == http.MethodPost:
		h.handleRefreshAllAccounts(w, r)
	case p == "/accounts/oauth/start" && r.Method == http.MethodPost:
		h.handleOAuthStart(w, r)
	case p == "/accounts/oauth/submit" && r.Method == http.MethodPost:
		h.handleOAuthSubmit(w, r)
	case strings.HasPrefix(p, "/accounts/"):
		h.routeAccountItem(w, r, strings.TrimPrefix(p, "/accounts/"))
	case p == "/keys" && r.Method == http.MethodGet:
		h.handleListKeys(w, r)
	case p == "/keys" && r.Method == http.MethodPost:
		h.handleCreateKey(w, r)
	case strings.HasPrefix(p, "/keys/"):
		h.routeKeyItem(w, r, strings.TrimPrefix(p, "/keys/"))
	case p == "/proxies" && r.Method == http.MethodGet:
		h.handleListProxies(w, r)
	case p == "/proxies" && r.Method == http.MethodPost:
		h.handleCreateProxy(w, r)
	case p == "/proxies/batch" && r.Method == http.MethodPost:
		h.handleBatchImportProxies(w, r)
	case p == "/proxies/delete-failed" && r.Method == http.MethodPost:
		h.handleDeleteFailedProxies(w, r)
	case p == "/proxies/test" && r.Method == http.MethodPost:
		h.handleTestProxies(w, r)
	case p == "/proxies/assign" && r.Method == http.MethodPost:
		h.handleAssignProxies(w, r)
	case strings.HasPrefix(p, "/proxies/"):
		h.routeProxyItem(w, r, strings.TrimPrefix(p, "/proxies/"))
	default:
		writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
	}
}

func (h *Handler) routeAccountItem(w http.ResponseWriter, r *http.Request, rest string) {
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 1 && r.Method == http.MethodDelete {
		id, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusNotFound, "not_found", "invalid account id")
			return
		}
		h.handleDeleteAccount(w, r, id)
		return
	}
	if len(parts) == 2 && r.Method == http.MethodPost {
		id, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusNotFound, "not_found", "invalid account id")
			return
		}
		switch parts[1] {
		case "refresh":
			h.handleRefreshAccount(w, r, id)
			return
		case "toggle":
			h.handleToggleAccount(w, r, id)
			return
		case "proxy":
			h.handleAssignAccountProxy(w, r, id)
			return
		}
	}
	writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
}

func (h *Handler) routeProxyItem(w http.ResponseWriter, r *http.Request, rest string) {
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 1 {
		id, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusNotFound, "not_found", "invalid proxy id")
			return
		}
		switch r.Method {
		case http.MethodPatch:
			h.handleUpdateProxy(w, r, id)
			return
		case http.MethodDelete:
			h.handleDeleteProxy(w, r, id)
			return
		}
	}
	if len(parts) == 2 && r.Method == http.MethodPost {
		id, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusNotFound, "not_found", "invalid proxy id")
			return
		}
		switch parts[1] {
		case "toggle":
			h.handleToggleProxy(w, r, id)
			return
		case "test":
			h.handleTestProxy(w, r, id)
			return
		}
	}
	writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
}

func (h *Handler) routeKeyItem(w http.ResponseWriter, r *http.Request, rest string) {
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 1 && r.Method == http.MethodDelete {
		id, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusNotFound, "not_found", "invalid key id")
			return
		}
		h.handleDeleteKey(w, r, id)
		return
	}
	if len(parts) == 2 && r.Method == http.MethodPost && parts[1] == "toggle" {
		id, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusNotFound, "not_found", "invalid key id")
			return
		}
		h.handleToggleKey(w, r, id)
		return
	}
	writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
}

func (h *Handler) requireSession(w http.ResponseWriter, r *http.Request) *store.AdminUser {
	c, err := r.Cookie(sessionCookieName)
	if err != nil || strings.TrimSpace(c.Value) == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "admin session required")
		return nil
	}
	user, _, err := h.store.ValidateAdminSession(r.Context(), c.Value)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "invalid or expired session")
		return nil
	}
	return user
}

func isHTTPSRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

func (h *Handler) setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	ttl := h.cfg.Admin.SessionTTL.Duration()
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(ttl.Seconds()),
		HttpOnly: true,
		Secure:   isHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   isHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *Handler) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	initialized, err := h.store.AdminInitialized(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	authenticated := false
	username := ""
	if c, err := r.Cookie(sessionCookieName); err == nil && strings.TrimSpace(c.Value) != "" {
		if user, _, err := h.store.ValidateAdminSession(r.Context(), c.Value); err == nil {
			authenticated = true
			username = user.Username
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"initialized":   initialized,
		"authenticated": authenticated,
		"username":      username,
	})
}

func (h *Handler) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	user, err := h.store.CreateAdminUser(r.Context(), req.Username, req.Password)
	if err != nil {
		if errors.Is(err, store.ErrAdminAlreadyExists) {
			writeError(w, http.StatusConflict, "already_initialized", err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	token, _, err := h.store.CreateAdminSession(r.Context(), user.ID, h.cfg.Admin.SessionTTL.Duration())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	h.setSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"username":      user.Username,
	})
}

func (h *Handler) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	user, err := h.store.AuthenticateAdmin(r.Context(), req.Username, req.Password)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "invalid username or password")
		return
	}
	token, _, err := h.store.CreateAdminSession(r.Context(), user.ID, h.cfg.Admin.SessionTTL.Duration())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	h.setSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"username":      user.Username,
	})
}

func (h *Handler) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookieName); err == nil && strings.TrimSpace(c.Value) != "" {
		_ = h.store.DeleteAdminSession(r.Context(), c.Value)
	}
	clearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) handleAuthPassword(w http.ResponseWriter, r *http.Request, user *store.AdminUser) {
	var req struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if err := h.store.UpdateAdminPassword(r.Context(), user.ID, req.OldPassword, req.NewPassword); err != nil {
		if errors.Is(err, store.ErrInvalidCredentials) {
			writeError(w, http.StatusUnauthorized, "invalid_credentials", "old password is incorrect")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	currentToken := ""
	if c, err := r.Cookie(sessionCookieName); err == nil {
		currentToken = strings.TrimSpace(c.Value)
	}
	if err := h.store.DeleteOtherAdminSessions(r.Context(), user.ID, currentToken); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) handleOverview(w http.ResponseWriter, r *http.Request) {
	list, err := h.store.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	totalKeys, enabledKeys, err := h.store.CountAPIKeys(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	totalProxies, enabledProxies, err := h.store.CountProxies(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	now := time.Now().Unix()
	var readyCount, disabledCount, expiredCount int
	for i := range list {
		switch accountStatus(&list[i], now) {
		case "disabled":
			disabledCount++
		case "expired":
			expiredCount++
		default:
			readyCount++
		}
	}
	staticCount := countStaticKeys(h.cfg.APIKeys)
	writeJSON(w, http.StatusOK, map[string]any{
		"service": map[string]any{
			"addr":                   h.cfg.Addr,
			"default_model":          h.cfg.DefaultModel,
			"models":                 h.cfg.Models,
			"request_timeout":        h.cfg.RequestTimeout.String(),
			"refresh_before":         h.cfg.RefreshBefore.String(),
			"max_attempts":           h.cfg.MaxAttempts,
			"keep_sessions":          h.cfg.KeepSessions,
			"session_reuse":          h.cfg.SessionReuse,
			"session_ttl":            h.cfg.SessionTTL.String(),
			"auto_refresh_enabled":   h.cfg.AutoRefreshEnabled,
			"auto_refresh_interval":  h.cfg.AutoRefreshInterval.String(),
			"complete_grace":         h.cfg.CompleteGrace.String(),
			"proxy_strict_isolation": h.cfg.ProxyStrictIsolation,
			"oauth_provider":         h.cfg.OAuth.Provider,
			"oauth_stage":            h.cfg.OAuth.BuildStage,
			"admin_session_ttl":      h.cfg.Admin.SessionTTL.String(),
		},
		"counts": map[string]any{
			"accounts_total":    len(list),
			"accounts_ready":    readyCount,
			"accounts_disabled": disabledCount,
			"accounts_expired":  expiredCount,
			"api_keys_total":    totalKeys,
			"api_keys_enabled":  enabledKeys,
			"proxies_total":     totalProxies,
			"proxies_enabled":   enabledProxies,
			"static_api_keys":   staticCount,
			"auth_enabled":      staticCount > 0 || totalKeys > 0,
		},
	})
}

type accountView struct {
	ID           int64  `json:"id"`
	Email        string `json:"email"`
	DisplayName  string `json:"display_name"`
	Provider     string `json:"provider"`
	BuildStage   string `json:"build_stage"`
	Region       string `json:"region"`
	TenantURL    string `json:"tenant_url"`
	WSHost       string `json:"ws_host"`
	ActorARN     string `json:"actor_arn"`
	AWSAccountID string `json:"aws_account_id"`
	AccountName  string `json:"account_name"`
	ExpiresAt    int64  `json:"expires_at"`
	ObtainedAt   int64  `json:"obtained_at"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
	LastUsedAt   int64  `json:"last_used_at"`
	UseCount     int64  `json:"use_count"`
	Disabled     bool   `json:"disabled"`
	LastError    string `json:"last_error"`
	Status       string `json:"status"`
	ProxyID      int64  `json:"proxy_id"`
	ProxyLabel   string `json:"proxy_label"`
}

func accountStatus(a *store.Account, now int64) string {
	if a.Disabled {
		return "disabled"
	}
	if a.ExpiresAt > 0 && a.ExpiresAt <= now {
		return "expired"
	}
	return "ready"
}

func toAccountView(a *store.Account, now int64, proxyLabel string) accountView {
	return accountView{
		ID:           a.ID,
		Email:        a.Email,
		DisplayName:  a.DisplayName,
		Provider:     a.Provider,
		BuildStage:   a.BuildStage,
		Region:       a.Region,
		TenantURL:    a.TenantURL,
		WSHost:       a.WSHost,
		ActorARN:     a.ActorARN,
		AWSAccountID: a.AWSAccountID,
		AccountName:  a.AccountName,
		ExpiresAt:    a.ExpiresAt,
		ObtainedAt:   a.ObtainedAt,
		CreatedAt:    a.CreatedAt,
		UpdatedAt:    a.UpdatedAt,
		LastUsedAt:   a.LastUsedAt,
		UseCount:     a.UseCount,
		Disabled:     a.Disabled,
		LastError:    a.LastError,
		Status:       accountStatus(a, now),
		ProxyID:      a.ProxyID,
		ProxyLabel:   proxyLabel,
	}
}

func (h *Handler) proxyLabelsMap(ctx context.Context) map[int64]string {
	proxies, err := h.store.ListProxies(ctx)
	if err != nil {
		return nil
	}
	m := make(map[int64]string, len(proxies))
	for i := range proxies {
		m[proxies[i].ID] = proxies[i].DisplayLabel()
	}
	return m
}

func (h *Handler) proxyLabelFor(ctx context.Context, proxyID int64) string {
	if proxyID <= 0 {
		return ""
	}
	p, err := h.store.GetProxy(ctx, proxyID)
	if err != nil {
		return ""
	}
	return p.DisplayLabel()
}

func (h *Handler) accountViewsList(ctx context.Context) ([]accountView, error) {
	list, err := h.store.List(ctx)
	if err != nil {
		return nil, err
	}
	labels := h.proxyLabelsMap(ctx)
	now := time.Now().Unix()
	views := make([]accountView, 0, len(list))
	for i := range list {
		views = append(views, toAccountView(&list[i], now, labels[list[i].ProxyID]))
	}
	return views, nil
}

func (h *Handler) handleListAccounts(w http.ResponseWriter, r *http.Request) {
	views, err := h.accountViewsList(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": views})
}

func (h *Handler) handleRefreshAccount(w http.ResponseWriter, r *http.Request, id int64) {
	acct, err := h.accounts.RefreshOne(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "account not found")
			return
		}
		writeError(w, http.StatusBadGateway, "refresh_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"account": toAccountView(acct, time.Now().Unix(), h.proxyLabelFor(r.Context(), acct.ProxyID)),
	})
}

func (h *Handler) handleRefreshAllAccounts(w http.ResponseWriter, r *http.Request) {
	results, err := h.accounts.RefreshAll(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	labels := h.proxyLabelsMap(r.Context())
	now := time.Now().Unix()
	out := make([]map[string]any, 0, len(results))
	for _, res := range results {
		item := map[string]any{}
		if res.Account != nil {
			item["account"] = toAccountView(res.Account, now, labels[res.Account.ProxyID])
		}
		if res.Err != nil {
			item["error"] = res.Err.Error()
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": out})
}

func (h *Handler) handleToggleAccount(w http.ResponseWriter, r *http.Request, id int64) {
	acct, err := h.store.Get(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "account not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if err := h.store.SetDisabled(r.Context(), id, !acct.Disabled); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	updated, err := h.store.Get(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"account": toAccountView(updated, time.Now().Unix(), h.proxyLabelFor(r.Context(), updated.ProxyID)),
	})
}

func (h *Handler) handleAssignAccountProxy(w http.ResponseWriter, r *http.Request, id int64) {
	var req struct {
		ProxyID int64 `json:"proxy_id"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if req.ProxyID < 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "proxy_id must be >= 0")
		return
	}
	if err := h.store.AssignAccountProxy(r.Context(), id, req.ProxyID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "account or proxy not found")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	updated, err := h.store.Get(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"account": toAccountView(updated, time.Now().Unix(), h.proxyLabelFor(r.Context(), updated.ProxyID)),
	})
}

func (h *Handler) handleDeleteAccount(w http.ResponseWriter, r *http.Request, id int64) {
	ok, err := h.store.Delete(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "account not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

func (h *Handler) handleOAuthStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider string `json:"provider"`
		Stage    string `json:"stage"`
		Region   string `json:"region"`
		Port     int    `json:"port"`
		ProxyID  int64  `json:"proxy_id"`
	}
	if r.Body != nil {
		_ = decodeJSONBody(w, r, &req)
	}
	if strings.TrimSpace(req.Provider) == "" {
		req.Provider = h.cfg.OAuth.Provider
	}
	if strings.TrimSpace(req.Stage) == "" {
		req.Stage = h.cfg.OAuth.BuildStage
	}
	if strings.TrimSpace(req.Region) == "" {
		req.Region = h.cfg.OAuth.Region
	}
	if req.Port <= 0 {
		req.Port = h.cfg.OAuth.CallbackPort
	}
	var proxyURL string
	if req.ProxyID > 0 {
		p, err := h.store.GetProxy(r.Context(), req.ProxyID)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_proxy", "selected proxy not found")
			return
		}
		if !p.Enabled {
			writeError(w, http.StatusBadRequest, "invalid_proxy", "selected proxy is disabled")
			return
		}
		proxyURL = p.ProxyURL
	}
	res, err := h.webFlows.Start(oauth.LoginOptions{
		Provider:   req.Provider,
		Stage:      req.Stage,
		Region:     req.Region,
		Port:       req.Port,
		Timeout:    h.cfg.OAuth.Timeout.Duration(),
		AppVersion: h.cfg.AppVersion,
		ProxyID:    req.ProxyID,
		ProxyURL:   proxyURL,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, "oauth_start_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) handleOAuthSubmit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		FlowID      string `json:"flow_id"`
		CallbackURL string `json:"callback_url"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	res, err := h.webFlows.Submit(r.Context(), req.FlowID, req.CallbackURL)
	if err != nil {
		if errors.Is(err, oauth.ErrFlowNotFound) {
			writeError(w, http.StatusNotFound, "flow_not_found", err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, "oauth_submit_failed", err.Error())
		return
	}
	payload := map[string]any{
		"status": res.Status,
	}
	if res.AuthorizeURL != "" {
		payload["authorize_url"] = res.AuthorizeURL
	}
	if res.RedirectURI != "" {
		payload["redirect_uri"] = res.RedirectURI
	}
	if res.Message != "" {
		payload["message"] = res.Message
	}
	if res.Account != nil {
		payload["account"] = toAccountView(res.Account, time.Now().Unix(), h.proxyLabelFor(r.Context(), res.Account.ProxyID))
	}
	writeJSON(w, http.StatusOK, payload)
}

func (h *Handler) handleListKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := h.store.ListAPIKeys(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	staticMasked := make([]string, 0, len(h.cfg.APIKeys))
	for _, raw := range h.cfg.APIKeys {
		if m := store.MaskKey(raw); m != "" {
			staticMasked = append(staticMasked, m)
		}
	}
	authEnabled := len(staticMasked) > 0 || len(keys) > 0
	writeJSON(w, http.StatusOK, map[string]any{
		"auth_enabled": authEnabled,
		"static_keys":  staticMasked,
		"keys":         keys,
	})
}

func (h *Handler) handleCreateKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	plaintext, key, err := h.store.CreateAPIKey(r.Context(), req.Name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"key":           key,
		"plaintext_key": plaintext,
	})
}

func (h *Handler) handleToggleKey(w http.ResponseWriter, r *http.Request, id int64) {
	key, err := h.store.ToggleAPIKey(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "api key not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": key})
}

func (h *Handler) handleDeleteKey(w http.ResponseWriter, r *http.Request, id int64) {
	ok, err := h.store.DeleteAPIKey(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "api key not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

func (h *Handler) handleListProxies(w http.ResponseWriter, r *http.Request) {
	proxies, err := h.store.ListProxies(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"proxies": proxies})
}

func (h *Handler) handleCreateProxy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string `json:"name"`
		ProxyURL string `json:"proxy_url"`
		Enabled  *bool  `json:"enabled"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	p, err := h.store.CreateProxy(r.Context(), req.Name, req.ProxyURL, enabled)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"proxy": p})
}

func (h *Handler) handleBatchImportProxies(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text    string `json:"text"`
		Enabled *bool  `json:"enabled"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	res, err := h.store.BatchImportProxies(r.Context(), req.Text, enabled)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	proxies, err := h.store.ListProxies(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"imported": res.Imported,
		"skipped":  res.Skipped,
		"failed":   res.Failed,
		"errors":   res.Errors,
		"proxies":  proxies,
	})
}

func (h *Handler) handleTestProxy(w http.ResponseWriter, r *http.Request, id int64) {
	p, err := h.store.GetProxy(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "proxy not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	ms, probeErr := netproxy.ProbeProxy(r.Context(), p.ProxyURL)
	passed, failed := 0, 0
	errMsg := ""
	if probeErr != nil {
		failed = 1
		errMsg = probeErr.Error()
		ms = 0
	} else {
		passed = 1
	}
	if err := h.store.UpdateProxyCheckIfCurrent(r.Context(), p, ms, errMsg); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusConflict, "proxy_changed", "代理状态已变化，请重新测速")
		} else {
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		}
		return
	}
	updated, err := h.store.GetProxy(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	proxies, err := h.store.ListProxies(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"proxy":   updated,
		"proxies": proxies,
		"passed":  passed,
		"failed":  failed,
	})
}

func (h *Handler) handleTestProxies(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSONBody(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
	}
	all, err := h.store.ListProxies(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	var targets []store.Proxy
	requested := len(all)
	if len(req.IDs) == 0 {
		targets = all
	} else {
		want := make(map[int64]bool, len(req.IDs))
		for _, id := range req.IDs {
			want[id] = true
		}
		requested = len(want)
		for _, p := range all {
			if want[p.ID] {
				targets = append(targets, p)
			}
		}
	}

	type testOutcome struct {
		latencyMS int64
		errMsg    string
	}
	outcomes := make([]testOutcome, len(targets))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, p := range targets {
		sem <- struct{}{}
		wg.Add(1)
		go func(idx int, item store.Proxy) {
			defer wg.Done()
			defer func() { <-sem }()
			ms, err := netproxy.ProbeProxy(r.Context(), item.ProxyURL)
			if err != nil {
				outcomes[idx] = testOutcome{errMsg: err.Error()}
				return
			}
			outcomes[idx] = testOutcome{latencyMS: ms}
		}(i, p)
	}
	wg.Wait()

	var passed, failed int
	for i, out := range outcomes {
		if err := h.store.UpdateProxyCheckIfCurrent(r.Context(), &targets[i], out.latencyMS, out.errMsg); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		if out.errMsg == "" {
			passed++
		} else {
			failed++
		}
	}
	proxies, err := h.store.ListProxies(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"proxies": proxies,
		"passed":  passed,
		"failed":  failed,
		"skipped": requested - passed - failed,
	})
}

func (h *Handler) handleAssignProxies(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode string `json:"mode"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	assigned, err := h.store.AutoAssignProxies(r.Context(), req.Mode)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	views, err := h.accountViewsList(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"assigned": assigned,
		"accounts": views,
	})
}

func (h *Handler) handleUpdateProxy(w http.ResponseWriter, r *http.Request, id int64) {
	var req struct {
		Name     *string `json:"name"`
		ProxyURL *string `json:"proxy_url"`
		Enabled  *bool   `json:"enabled"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	p, err := h.store.UpdateProxy(r.Context(), id, req.Name, req.ProxyURL, req.Enabled)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "proxy not found")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"proxy": p})
}

func (h *Handler) handleToggleProxy(w http.ResponseWriter, r *http.Request, id int64) {
	p, err := h.store.ToggleProxy(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "proxy not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"proxy": p})
}

func (h *Handler) handleDeleteProxy(w http.ResponseWriter, r *http.Request, id int64) {
	ok, err := h.store.DeleteProxy(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "proxy not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

func countStaticKeys(keys []string) int {
	n := 0
	for _, k := range keys {
		if strings.TrimSpace(k) != "" {
			n++
		}
	}
	return n
}

func hasCSRFHeader(r *http.Request) bool {
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Requested-With")), "fetch")
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	})
}

func writeMethodNotAllowed(w http.ResponseWriter) {
	writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
}
