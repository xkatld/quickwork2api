package proxy

import (
	"context"
	"net/http"
	"strings"

	"quickwork-openai/internal/store"
)

type APIKeyAuth struct {
	keys  map[string]bool
	store *store.Store
}

func NewAPIKeyAuth(keys []string) *APIKeyAuth {
	return NewAPIKeyAuthWithStore(keys, nil)
}

func NewAPIKeyAuthWithStore(keys []string, st *store.Store) *APIKeyAuth {
	set := make(map[string]bool, len(keys))
	for _, key := range keys {
		if key = strings.TrimSpace(key); key != "" {
			set[key] = true
		}
	}
	return &APIKeyAuth{keys: set, store: st}
}

func tokenFromRequest(r *http.Request) string {
	if h := r.Header.Get("Authorization"); h != "" {
		if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
			return strings.TrimSpace(h[7:])
		}
	}
	if h := r.Header.Get("X-Api-Key"); h != "" {
		return strings.TrimSpace(h)
	}
	return ""
}

func (a *APIKeyAuth) Allowed(r *http.Request) bool {
	return a.AllowedContext(r.Context(), r)
}

func (a *APIKeyAuth) AllowedContext(ctx context.Context, r *http.Request) bool {
	token := tokenFromRequest(r)
	if len(a.keys) > 0 && token != "" && a.keys[token] {
		return true
	}
	if a.store == nil {
		return len(a.keys) == 0
	}
	if token != "" {
		ok, err := a.store.ValidateAndUseAPIKey(ctx, token)
		if err == nil && ok {
			return true
		}
	}
	total, _, err := a.store.CountAPIKeys(ctx)
	if err != nil {
		return false
	}
	return len(a.keys) == 0 && total == 0
}
