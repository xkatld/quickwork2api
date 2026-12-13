// Package accounts selects accounts for rotation and keeps their tokens fresh.
package accounts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"quickwork-openai/internal/config"
	"quickwork-openai/internal/netproxy"
	"quickwork-openai/internal/oauth"
	"quickwork-openai/internal/store"
)

// ErrNoAccounts means the database has no enabled account.
var ErrNoAccounts = errors.New("no accounts configured; run `quickproxy login`")

type refreshBackoff struct {
	failures  int
	nextRetry time.Time
}

// Manager rotates over enabled accounts and refreshes tokens on demand.
type Manager struct {
	store *store.Store
	cfg   *config.Config

	next atomic.Uint64

	mu      sync.Mutex
	locks   map[int64]*sync.Mutex
	backoff map[int64]refreshBackoff
}

func New(st *store.Store, cfg *config.Config) *Manager {
	return &Manager{
		store:   st,
		cfg:     cfg,
		locks:   make(map[int64]*sync.Mutex),
		backoff: make(map[int64]refreshBackoff),
	}
}

func (m *Manager) lockFor(id int64) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.locks[id]
	if l == nil {
		l = &sync.Mutex{}
		m.locks[id] = l
	}
	return l
}

// Next returns the next usable account in round-robin order. Expiring tokens
// are refreshed before the account is returned. Accounts whose refresh fails
// are skipped so one broken login does not take the proxy down.
func (m *Manager) Next(ctx context.Context) (*store.Account, error) {
	return m.NextEligible(ctx, nil, nil)
}

func (m *Manager) NextEligible(ctx context.Context, excluded, tried map[int64]bool) (*store.Account, error) {
	list, err := m.store.Enabled(ctx)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNoAccounts
	}
	start := int(m.next.Add(1)-1) % len(list)
	var errs []string
	for i := range 2 * len(list) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		a := &list[(start+i)%len(list)]
		if excluded[a.ID] || tried[a.ID] != (i >= len(list)) {
			continue
		}
		usable, err := m.ensureFresh(ctx, a)
		if err != nil {
			_ = m.store.SetError(ctx, a.ID, err.Error())
			if excluded != nil {
				excluded[a.ID] = true
			}
			errs = append(errs, fmt.Sprintf("account %d refresh failed", a.ID))
			continue
		}
		if err := m.store.MarkUsed(ctx, usable.ID); err != nil {
			return nil, err
		}
		return usable, nil
	}
	if len(errs) == 0 {
		return nil, ErrNoAccounts
	}
	return nil, fmt.Errorf("no usable account: %s", strings.Join(errs, "; "))
}

// NextPinned returns one specific account, refreshing it when needed. It is
// used to keep a conversation on the account that owns its upstream session.
func (m *Manager) NextPinned(ctx context.Context, id int64) (*store.Account, error) {
	a, err := m.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if a.Disabled {
		return nil, fmt.Errorf("account %d is disabled", id)
	}
	usable, err := m.ensureFresh(ctx, a)
	if err != nil {
		_ = m.store.SetError(ctx, a.ID, err.Error())
		return nil, err
	}
	if err := m.store.MarkUsed(ctx, usable.ID); err != nil {
		return nil, err
	}
	return usable, nil
}

func (m *Manager) ensureFresh(ctx context.Context, a *store.Account) (*store.Account, error) {
	if !a.Expiring(time.Now(), m.cfg.RefreshBefore.Duration()) {
		if a.JWT() == "" {
			return nil, errors.New("account has no access token")
		}
		return a, nil
	}
	lock := m.lockFor(a.ID)
	lock.Lock()
	defer lock.Unlock()

	// Another request may have refreshed it while we waited.
	latest, err := m.store.Get(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	if !latest.Expiring(time.Now(), m.cfg.RefreshBefore.Duration()) {
		if latest.JWT() == "" {
			return nil, errors.New("account has no access token")
		}
		return latest, nil
	}
	return m.refreshLocked(ctx, latest)
}

func (m *Manager) ResolveProxyURL(ctx context.Context, proxyID int64) (string, error) {
	if proxyID <= 0 {
		return "", nil
	}
	strict := m.cfg == nil || m.cfg.ProxyStrictIsolation
	p, err := m.store.GetProxy(ctx, proxyID)
	if err != nil {
		if !strict {
			return "", nil
		}
		if errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("bound proxy %d does not exist", proxyID)
		}
		return "", fmt.Errorf("load bound proxy %d: %w", proxyID, err)
	}
	if !p.Enabled {
		if !strict {
			return "", nil
		}
		return "", fmt.Errorf("bound proxy %d is disabled", proxyID)
	}
	parsed, err := netproxy.ParseProxyURL(p.ProxyURL)
	if err != nil {
		if !strict {
			return "", nil
		}
		return "", fmt.Errorf("invalid bound proxy %d: %w", proxyID, err)
	}
	return parsed.NormalizedURL, nil
}

// refreshLocked refreshes and persists one account. The caller holds its lock.
func (m *Manager) refreshLocked(ctx context.Context, a *store.Account) (*store.Account, error) {
	proxyURL, err := m.ResolveProxyURL(ctx, a.ProxyID)
	if err != nil {
		return nil, err
	}
	refreshed, err := oauth.RefreshWithProxy(ctx, a, proxyURL)
	if err != nil {
		return nil, err
	}
	if err := m.store.Update(ctx, refreshed); err != nil {
		return nil, err
	}
	m.clearBackoff(a.ID)
	return refreshed, nil
}

func (m *Manager) StartAutoRefresh(ctx context.Context) {
	if m.cfg == nil || !m.cfg.AutoRefreshEnabled {
		return
	}
	interval := m.cfg.AutoRefreshInterval.Duration()
	if interval <= 0 {
		interval = time.Minute
	}
	m.runAutoRefreshPass(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.runAutoRefreshPass(ctx)
		}
	}
}

func (m *Manager) runAutoRefreshPass(ctx context.Context) {
	list, err := m.store.Enabled(ctx)
	if err != nil {
		return
	}
	now := time.Now()
	before := m.cfg.RefreshBefore.Duration()
	var due []store.Account
	for i := range list {
		a := list[i]
		if strings.TrimSpace(a.RefreshToken) == "" {
			continue
		}
		if !a.Expiring(now, before) {
			continue
		}
		if m.inBackoff(a.ID, now) {
			continue
		}
		due = append(due, a)
	}
	if len(due) == 0 {
		return
	}
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i := range due {
		if ctx.Err() != nil {
			break
		}
		a := due[i]
		sem <- struct{}{}
		wg.Add(1)
		go func(acct store.Account) {
			defer wg.Done()
			defer func() { <-sem }()
			if _, err := m.refreshIfExpiring(ctx, acct.ID); err != nil {
				m.recordBackoff(acct.ID, time.Now())
				log.Printf("auto_refresh account=%d failed: %v", acct.ID, err)
				return
			}
			m.clearBackoff(acct.ID)
		}(a)
	}
	wg.Wait()
}

func (m *Manager) refreshIfExpiring(ctx context.Context, id int64) (*store.Account, error) {
	lock := m.lockFor(id)
	lock.Lock()
	defer lock.Unlock()
	a, err := m.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.RefreshToken) == "" {
		return a, nil
	}
	if !a.Expiring(time.Now(), m.cfg.RefreshBefore.Duration()) {
		return a, nil
	}
	refreshed, err := m.refreshLocked(ctx, a)
	if err != nil {
		_ = m.store.SetError(ctx, id, err.Error())
		return nil, err
	}
	return refreshed, nil
}

func (m *Manager) inBackoff(id int64, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.backoff[id]
	return ok && now.Before(b.nextRetry)
}

func (m *Manager) clearBackoff(id int64) {
	m.mu.Lock()
	delete(m.backoff, id)
	m.mu.Unlock()
}

func (m *Manager) recordBackoff(id int64, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b := m.backoff[id]
	b.failures++
	delay := time.Minute << min(b.failures-1, 5)
	if delay > 30*time.Minute {
		delay = 30 * time.Minute
	}
	b.nextRetry = now.Add(delay)
	m.backoff[id] = b
}

func (m *Manager) RefreshOne(ctx context.Context, id int64) (*store.Account, error) {
	return m.refresh_account(ctx, id, nil)
}

func (m *Manager) RefreshRejected(ctx context.Context, rejected *store.Account) (*store.Account, error) {
	return m.refresh_account(ctx, rejected.ID, rejected)
}

func (m *Manager) refresh_account(ctx context.Context, id int64, rejected *store.Account) (*store.Account, error) {
	lock := m.lockFor(id)
	lock.Lock()
	defer lock.Unlock()
	a, err := m.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if rejected != nil {
		if a.Disabled {
			return nil, ErrNoAccounts
		}
		if a.JWT() != rejected.JWT() && a.JWT() != "" {
			return a, nil
		}
	}
	refreshed, err := m.refreshLocked(ctx, a)
	if err != nil {
		_ = m.store.SetError(ctx, id, err.Error())
		return nil, err
	}
	return refreshed, nil
}

// RefreshResult is one account's outcome from RefreshAll.
type RefreshResult struct {
	Account *store.Account
	Err     error
}

// RefreshAll refreshes every stored account that has a refresh token.
func (m *Manager) RefreshAll(ctx context.Context) ([]RefreshResult, error) {
	list, err := m.store.List(ctx)
	if err != nil {
		return nil, err
	}
	results := make([]RefreshResult, 0, len(list))
	for i := range list {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		a := &list[i]
		if strings.TrimSpace(a.RefreshToken) == "" {
			results = append(results, RefreshResult{Account: a, Err: oauth.ErrNoRefreshToken})
			_ = m.store.SetError(ctx, a.ID, oauth.ErrNoRefreshToken.Error())
			continue
		}
		refreshed, err := m.RefreshOne(ctx, a.ID)
		if refreshed == nil {
			refreshed = a
		}
		results = append(results, RefreshResult{Account: refreshed, Err: err})
	}
	return results, nil
}

func (m *Manager) ReportSuccess(ctx context.Context, id int64) {
	_ = m.store.SetError(ctx, id, "")
}

// ReportFailure records an upstream failure for an account.
func (m *Manager) ReportFailure(ctx context.Context, id int64, err error) {
	if err == nil {
		return
	}
	_ = m.store.SetError(ctx, id, err.Error())
}

// EnabledCount returns the number of accounts in rotation.
func (m *Manager) EnabledCount(ctx context.Context) (int, error) {
	list, err := m.store.Enabled(ctx)
	if err != nil {
		return 0, err
	}
	return len(list), nil
}
