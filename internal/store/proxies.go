package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"quickwork-openai/internal/netproxy"
)

type Proxy struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	ProxyURL      string `json:"-"`
	Protocol      string `json:"protocol"`
	HostPort      string `json:"host_port"`
	MaskedURL     string `json:"masked_url"`
	HasAuth       bool   `json:"has_auth"`
	Enabled       bool   `json:"enabled"`
	BoundCount    int64  `json:"bound_count"`
	LatencyMS     int64  `json:"latency_ms"`
	LastCheckedAt int64  `json:"last_checked_at"`
	LastError     string `json:"last_error"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
}

type BatchImportError struct {
	Line   int    `json:"line"`
	Input  string `json:"input"`
	Reason string `json:"reason"`
}

type BatchImportResult struct {
	Imported int                `json:"imported"`
	Skipped  int                `json:"skipped"`
	Failed   int                `json:"failed"`
	Errors   []BatchImportError `json:"errors"`
}

func (s *Store) ensureAccountProxyColumn() error {
	rows, err := s.db.Query(`PRAGMA table_info(accounts)`)
	if err != nil {
		return err
	}
	hasProxyID := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			_ = rows.Close()
			return err
		}
		if strings.EqualFold(name, "proxy_id") {
			hasProxyID = true
			break
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	if !hasProxyID {
		if _, err := s.db.Exec(`ALTER TABLE accounts ADD COLUMN proxy_id INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	_, err = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_accounts_proxy_id ON accounts(proxy_id)`)
	return err
}

func (s *Store) migrateProxies() error {
	const schema = `
CREATE TABLE IF NOT EXISTS proxies (
	id              INTEGER PRIMARY KEY AUTOINCREMENT,
	name            TEXT NOT NULL DEFAULT '',
	proxy_url       TEXT NOT NULL UNIQUE,
	protocol        TEXT NOT NULL DEFAULT '',
	host_port       TEXT NOT NULL DEFAULT '',
	enabled         INTEGER NOT NULL DEFAULT 1,
	latency_ms      INTEGER NOT NULL DEFAULT 0,
	last_checked_at INTEGER NOT NULL DEFAULT 0,
	last_error      TEXT NOT NULL DEFAULT '',
	created_at      INTEGER NOT NULL DEFAULT 0,
	updated_at      INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_proxies_enabled ON proxies(enabled, id);
`
	_, err := s.db.Exec(schema)
	return err
}

func scanProxy(row scanner) (*Proxy, error) {
	var p Proxy
	var enabled int
	err := row.Scan(
		&p.ID, &p.Name, &p.ProxyURL, &p.Protocol, &p.HostPort,
		&enabled, &p.LatencyMS, &p.LastCheckedAt, &p.LastError,
		&p.CreatedAt, &p.UpdatedAt, &p.BoundCount,
	)
	if err != nil {
		return nil, err
	}
	p.Enabled = enabled != 0
	populateProxyViewFields(&p)
	return &p, nil
}

func populateProxyViewFields(p *Proxy) {
	if p == nil {
		return
	}
	if parsed, err := netproxy.ParseProxyURL(p.ProxyURL); err == nil {
		p.HasAuth = parsed.HasAuth
		p.MaskedURL = netproxy.MaskProxyURL(parsed.NormalizedURL)
		if p.Protocol == "" {
			p.Protocol = parsed.Protocol
		}
		if p.HostPort == "" {
			p.HostPort = parsed.HostPort
		}
		return
	}
	p.MaskedURL = p.Protocol + "://" + p.HostPort
}

func (p *Proxy) DisplayLabel() string {
	if p == nil {
		return ""
	}
	name := strings.TrimSpace(p.Name)
	target := strings.TrimSpace(p.HostPort)
	if target == "" {
		target = strings.TrimSpace(p.MaskedURL)
	}
	if name != "" && target != "" && name != target {
		return name + " · " + target
	}
	if name != "" {
		return name
	}
	return target
}

const proxySelectSQL = `
SELECT p.id, p.name, p.proxy_url, p.protocol, p.host_port,
	p.enabled, p.latency_ms, p.last_checked_at, p.last_error,
	p.created_at, p.updated_at, COUNT(a.id) AS bound_count
FROM proxies p
LEFT JOIN accounts a ON a.proxy_id = p.id
`

func (s *Store) CreateProxy(ctx context.Context, name, rawURL string, enabled bool) (*Proxy, error) {
	parsed, err := netproxy.ParseProxyURL(rawURL)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	name = strings.TrimSpace(name)
	if name == "" {
		name = parsed.HostPort
	}
	en := 0
	if enabled {
		en = 1
	}
	var id int64
	err = s.db.QueryRowContext(ctx, `
INSERT INTO proxies (name, proxy_url, protocol, host_port, enabled, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
RETURNING id`,
		name, parsed.NormalizedURL, parsed.Protocol, parsed.HostPort, en, now, now,
	).Scan(&id)
	if err != nil {
		return nil, err
	}
	return s.GetProxy(ctx, id)
}

func (s *Store) BatchImportProxies(ctx context.Context, text string, enabled bool) (BatchImportResult, error) {
	res := BatchImportResult{
		Errors: make([]BatchImportError, 0),
	}
	lines := strings.Split(text, "\n")
	for idx, rawLine := range lines {
		lineNum := idx + 1
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name := ""
		rawURL := line
		if parts := strings.SplitN(line, "|", 2); len(parts) == 2 {
			name = strings.TrimSpace(parts[0])
			rawURL = strings.TrimSpace(parts[1])
		}
		parsed, err := netproxy.ParseProxyURL(rawURL)
		if err != nil {
			maskedInput := maskBatchImportInput(name, rawURL)
			maskedRaw := maskRawProxyCredentials(rawURL)
			reason := err.Error()
			if maskedRaw != "" && rawURL != "" {
				reason = strings.ReplaceAll(reason, rawURL, maskedRaw)
			}
			res.Failed++
			res.Errors = append(res.Errors, BatchImportError{
				Line:   lineNum,
				Input:  maskedInput,
				Reason: reason,
			})
			continue
		}
		if name == "" {
			name = parsed.HostPort
		}
		en := 0
		if enabled {
			en = 1
		}
		now := time.Now().Unix()
		r, err := s.db.ExecContext(ctx, `
INSERT OR IGNORE INTO proxies (name, proxy_url, protocol, host_port, enabled, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?)`,
			name, parsed.NormalizedURL, parsed.Protocol, parsed.HostPort, en, now, now,
		)
		if err != nil {
			res.Failed++
			res.Errors = append(res.Errors, BatchImportError{
				Line:   lineNum,
				Input:  maskBatchImportInput(name, rawURL),
				Reason: err.Error(),
			})
			continue
		}
		n, _ := r.RowsAffected()
		if n == 0 {
			res.Skipped++
		} else {
			res.Imported++
		}
	}
	return res, nil
}

func maskBatchImportInput(name, rawURL string) string {
	masked := netproxy.MaskProxyURL(rawURL)
	if masked == "" {
		masked = maskRawProxyCredentials(rawURL)
	}
	if name != "" {
		return name + "|" + masked
	}
	return masked
}

func maskRawProxyCredentials(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if at := strings.LastIndex(s, "@"); at != -1 {
		prefix := s[:at]
		suffix := s[at+1:]
		if schemeIdx := strings.Index(prefix, "://"); schemeIdx != -1 {
			return prefix[:schemeIdx+3] + "***:***@" + suffix
		}
		return "***:***@" + suffix
	}
	if strings.HasPrefix(s, "[") {
		if idx := strings.Index(s, "]:"); idx != -1 {
			rest := strings.SplitN(s[idx+2:], ":", 3)
			if len(rest) >= 2 {
				return s[:idx+2] + rest[0] + ":***:***"
			}
		}
	} else {
		parts := strings.SplitN(s, ":", 4)
		if len(parts) >= 3 && parts[0] != "" {
			if len(parts) == 4 {
				return parts[0] + ":" + parts[1] + ":***:***"
			}
			return parts[0] + ":" + parts[1] + ":***"
		}
	}
	return s
}

func (s *Store) ListProxies(ctx context.Context) ([]Proxy, error) {
	rows, err := s.db.QueryContext(ctx, proxySelectSQL+` GROUP BY p.id ORDER BY p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Proxy, 0, 8)
	for rows.Next() {
		p, err := scanProxy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Store) GetProxy(ctx context.Context, id int64) (*Proxy, error) {
	row := s.db.QueryRowContext(ctx, proxySelectSQL+` WHERE p.id = ? GROUP BY p.id`, id)
	return scanProxy(row)
}

func (s *Store) UpdateProxy(ctx context.Context, id int64, name, rawURL *string, enabled *bool) (*Proxy, error) {
	cur, err := s.GetProxy(ctx, id)
	if err != nil {
		return nil, err
	}
	nextName := cur.Name
	if name != nil {
		nextName = strings.TrimSpace(*name)
	}
	nextURL := cur.ProxyURL
	nextProto := cur.Protocol
	nextHostPort := cur.HostPort
	if rawURL != nil && strings.TrimSpace(*rawURL) != "" {
		parsed, err := netproxy.ParseProxyURL(*rawURL)
		if err != nil {
			return nil, err
		}
		nextURL = parsed.NormalizedURL
		nextProto = parsed.Protocol
		nextHostPort = parsed.HostPort
		if nextName == "" {
			nextName = parsed.HostPort
		}
	}
	if nextName == "" {
		nextName = nextHostPort
	}
	nextEnabled := cur.Enabled
	if enabled != nil {
		nextEnabled = *enabled
	}
	en := 0
	if nextEnabled {
		en = 1
	}
	now := time.Now().Unix()
	res, err := s.db.ExecContext(ctx, `
UPDATE proxies SET name=?, proxy_url=?2, protocol=?, host_port=?, enabled=?, updated_at=?,
	latency_ms=CASE WHEN proxy_url=?2 THEN latency_ms ELSE 0 END,
	last_checked_at=CASE WHEN proxy_url=?2 THEN last_checked_at ELSE 0 END,
	last_error=CASE WHEN proxy_url=?2 THEN last_error ELSE '' END
WHERE id=? AND proxy_url=?`,
		nextName, nextURL, nextProto, nextHostPort, en, now, id, cur.ProxyURL,
	)
	if err != nil {
		return nil, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return nil, err
	} else if n == 0 {
		return nil, sql.ErrNoRows
	}
	return s.GetProxy(ctx, id)
}

func (s *Store) ToggleProxy(ctx context.Context, id int64) (*Proxy, error) {
	cur, err := s.GetProxy(ctx, id)
	if err != nil {
		return nil, err
	}
	en := 0
	if !cur.Enabled {
		en = 1
	}
	_, err = s.db.ExecContext(ctx, `UPDATE proxies SET enabled=?, updated_at=? WHERE id=?`, en, time.Now().Unix(), id)
	if err != nil {
		return nil, err
	}
	return s.GetProxy(ctx, id)
}

func (s *Store) UpdateProxyCheck(ctx context.Context, id int64, latencyMS int64, errMsg string) error {
	p, err := s.GetProxy(ctx, id)
	if err != nil {
		return err
	}
	return s.UpdateProxyCheckIfCurrent(ctx, p, latencyMS, errMsg)
}

func (s *Store) UpdateProxyCheckIfCurrent(ctx context.Context, p *Proxy, latencyMS int64, errMsg string) error {
	now := time.Now().Unix()
	res, err := s.db.ExecContext(ctx, `
UPDATE proxies SET latency_ms=?, last_checked_at=?, last_error=?, updated_at=?
WHERE id=? AND proxy_url=? AND last_checked_at=? AND latency_ms=? AND last_error=?`,
		latencyMS, now, truncate(strings.TrimSpace(errMsg), 300), now,
		p.ID, p.ProxyURL, p.LastCheckedAt, p.LatencyMS, p.LastError,
	)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

var ErrInvalidProxyIDs = errors.New("请选择至少一个有效的代理节点")

type DeleteFailedProxiesResult struct {
	Deleted int `json:"deleted"`
	Skipped int `json:"skipped"`
}

func (s *Store) DeleteFailedProxies(ctx context.Context, ids []int64) (DeleteFailedProxiesResult, error) {
	var result DeleteFailedProxiesResult
	if len(ids) == 0 {
		return result, ErrInvalidProxyIDs
	}
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return result, ErrInvalidProxyIDs
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `
DELETE FROM proxies WHERE id=? AND last_checked_at>0 AND latency_ms<=0
	AND trim(last_error, ?)<>''
	AND NOT EXISTS (SELECT 1 FROM accounts WHERE accounts.proxy_id=proxies.id)`)
	if err != nil {
		return result, err
	}
	defer stmt.Close()
	deleted := 0
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		res, err := stmt.ExecContext(ctx, id, " \t\r\n\v\f\u00a0\u3000")
		if err != nil {
			return result, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return result, err
		}
		deleted += int(n)
	}
	if err := tx.Commit(); err != nil {
		return result, err
	}
	return DeleteFailedProxiesResult{Deleted: deleted, Skipped: len(seen) - deleted}, nil
}

func (s *Store) DeleteProxy(ctx context.Context, id int64) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() {
		_ = tx.Rollback()
	}()
	if _, err := tx.ExecContext(ctx, `UPDATE accounts SET proxy_id=0 WHERE proxy_id=?`, id); err != nil {
		return false, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM proxies WHERE id=?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *Store) CountProxies(ctx context.Context) (total int, enabled int, err error) {
	err = s.db.QueryRowContext(ctx, `
SELECT COUNT(*), COALESCE(SUM(CASE WHEN enabled != 0 THEN 1 ELSE 0 END), 0)
FROM proxies`).Scan(&total, &enabled)
	return total, enabled, err
}

func (s *Store) AssignAccountProxy(ctx context.Context, accountID, proxyID int64) error {
	if proxyID > 0 {
		p, err := s.GetProxy(ctx, proxyID)
		if err != nil {
			return err
		}
		if !p.Enabled {
			return fmt.Errorf("proxy %d is disabled", proxyID)
		}
	} else {
		proxyID = 0
	}
	res, err := s.db.ExecContext(ctx, `UPDATE accounts SET proxy_id=?, updated_at=? WHERE id=?`, proxyID, time.Now().Unix(), accountID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) AutoAssignProxies(ctx context.Context, mode string) (int, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != "unassigned" && mode != "all" {
		return 0, errors.New("mode must be unassigned or all")
	}
	proxies, err := s.ListProxies(ctx)
	if err != nil {
		return 0, err
	}
	type candidate struct {
		id         int64
		boundCount int64
	}
	var enabled []candidate
	for _, p := range proxies {
		if p.Enabled {
			bc := p.BoundCount
			if mode == "all" {
				bc = 0
			}
			enabled = append(enabled, candidate{id: p.ID, boundCount: bc})
		}
	}
	if len(enabled) == 0 {
		return 0, errors.New("no enabled proxies available")
	}

	accounts, err := s.List(ctx)
	if err != nil {
		return 0, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	now := time.Now().Unix()
	assigned := 0
	for i := range accounts {
		a := &accounts[i]
		if mode == "unassigned" && a.ProxyID > 0 {
			continue
		}
		bestIdx := 0
		for j := 1; j < len(enabled); j++ {
			if enabled[j].boundCount < enabled[bestIdx].boundCount ||
				(enabled[j].boundCount == enabled[bestIdx].boundCount && enabled[j].id < enabled[bestIdx].id) {
				bestIdx = j
			}
		}
		chosenID := enabled[bestIdx].id
		if _, err := tx.ExecContext(ctx, `UPDATE accounts SET proxy_id=?, updated_at=? WHERE id=?`, chosenID, now, a.ID); err != nil {
			return 0, err
		}
		enabled[bestIdx].boundCount++
		assigned++
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return assigned, nil
}
