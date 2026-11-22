package oauth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"quickwork-openai/internal/store"
)

var (
	ErrFlowNotFound = errors.New("oauth flow not found or expired")
)

type WebStartResult struct {
	FlowID       string `json:"flow_id"`
	DiscoveryURL string `json:"discovery_url"`
	RedirectURI  string `json:"redirect_uri"`
	Provider     string `json:"provider"`
	Stage        string `json:"stage"`
}

type WebSubmitResult struct {
	Status       string         `json:"status"`
	AuthorizeURL string         `json:"authorize_url,omitempty"`
	RedirectURI  string         `json:"redirect_uri,omitempty"`
	Message      string         `json:"message,omitempty"`
	Account      *store.Account `json:"account,omitempty"`
}

type webFlowEntry struct {
	flow      *loginFlow
	expiresAt time.Time
}

type WebFlowManager struct {
	store      *store.Store
	appVersion string
	ttl        time.Duration

	mu    sync.Mutex
	flows map[string]*webFlowEntry
}

func NewWebFlowManager(st *store.Store, appVersion string) *WebFlowManager {
	if strings.TrimSpace(appVersion) == "" {
		appVersion = "1.2.4660"
	}
	return &WebFlowManager{
		store:      st,
		appVersion: appVersion,
		ttl:        30 * time.Minute,
		flows:      make(map[string]*webFlowEntry),
	}
}

func (m *WebFlowManager) Start(opts LoginOptions) (*WebStartResult, error) {
	if opts.AppVersion == "" {
		opts.AppVersion = m.appVersion
	}
	opts = normalizeLoginOptions(opts)
	f, err := newLoginFlow(opts, m.store, opts.Port)
	if err != nil {
		return nil, err
	}
	flowID, err := randomToken()
	if err != nil {
		return nil, err
	}
	loginURL := discoveryURL(f.provider, f.stage, f.region, f.nonce, f.port, opts.AppVersion)

	now := time.Now()
	m.mu.Lock()
	m.purgeExpiredLocked(now)
	m.flows[flowID] = &webFlowEntry{
		flow:      f,
		expiresAt: now.Add(m.ttl),
	}
	m.mu.Unlock()

	return &WebStartResult{
		FlowID:       flowID,
		DiscoveryURL: loginURL,
		RedirectURI:  f.redirectURI,
		Provider:     f.provider,
		Stage:        f.stage,
	}, nil
}

func (m *WebFlowManager) Submit(ctx context.Context, flowID, callbackURL string) (*WebSubmitResult, error) {
	flowID = strings.TrimSpace(flowID)
	if flowID == "" {
		return nil, errors.New("flow_id is required")
	}

	now := time.Now()
	m.mu.Lock()
	m.purgeExpiredLocked(now)
	entry, ok := m.flows[flowID]
	m.mu.Unlock()
	if !ok {
		return nil, ErrFlowNotFound
	}
	f := entry.flow

	q, err := parseCallbackURL(callbackURL)
	if err != nil {
		return nil, err
	}

	switch classifyCallback(q) {
	case callbackDiscovery, callbackDiscoveryError:
		authURL, err := f.processDiscovery(ctx, q)
		if err != nil {
			return nil, err
		}
		return &WebSubmitResult{
			Status:       "need_authorize",
			AuthorizeURL: authURL,
			RedirectURI:  f.redirectURI,
			Message:      "Discovery complete. Open authorize_url to continue signing in.",
		}, nil
	case callbackCode, callbackCodeError:
		if f.proxyID > 0 {
			p, err := m.store.GetProxy(ctx, f.proxyID)
			if err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return nil, fmt.Errorf("bound proxy %d does not exist", f.proxyID)
				}
				return nil, fmt.Errorf("check bound proxy %d: %w", f.proxyID, err)
			}
			if !p.Enabled {
				return nil, fmt.Errorf("bound proxy %d is disabled", f.proxyID)
			}
		}
		acct, err := f.completeLogin(ctx, q)
		if err != nil {
			return nil, err
		}
		m.mu.Lock()
		delete(m.flows, flowID)
		m.mu.Unlock()
		return &WebSubmitResult{
			Status:  "completed",
			Account: acct,
		}, nil
	case callbackAuthorize:
		if f.discoveryDone {
			return &WebSubmitResult{
				Status:       "need_authorize",
				AuthorizeURL: f.authorizeURL,
				RedirectURI:  f.redirectURI,
				Message:      "Open authorize_url in your browser and paste the final callback URL containing code and state.",
			}, nil
		}
		return nil, errors.New("discovery callback required before authorize URL")
	case callbackStart:
		return nil, errors.New("discovery URL provided instead of callback URL")
	default:
		return nil, errors.New("unrecognized callback URL")
	}
}

func (m *WebFlowManager) purgeExpiredLocked(now time.Time) {
	for id, entry := range m.flows {
		if now.After(entry.expiresAt) {
			delete(m.flows, id)
		}
	}
}
