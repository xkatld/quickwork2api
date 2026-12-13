package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func newProxyBatchStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "proxies.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestDeleteFailedProxies(t *testing.T) {
	s := newProxyBatchStore(t)
	ctx := t.Context()
	_, err := s.db.Exec(`
INSERT INTO proxies(id, proxy_url, last_checked_at, latency_ms, last_error) VALUES
	(1, 'http://localhost:1001', 1, 0, 'timeout'),
	(2, 'http://localhost:1002', 1, 0, 'timeout'),
	(3, 'http://localhost:1003', 0, 0, 'never checked'),
	(4, 'http://localhost:1004', 1, 0, 'timeout'),
	(5, 'http://localhost:1005', 1, 0, 'timeout'),
	(6, 'http://localhost:1006', 1, 10, 'stale'),
	(7, 'http://localhost:1007', 1, 0, '  '),
	(8, 'http://localhost:1008', 1, 0, '');
INSERT INTO accounts(email,proxy_id) VALUES ('test@example.com',2);`)
	if err != nil {
		t.Fatal(err)
	}
	for _, ids := range [][]int64{nil, {}, {1, 0}, {-1}} {
		if _, err := s.DeleteFailedProxies(ctx, ids); !errors.Is(err, ErrInvalidProxyIDs) {
			t.Fatalf("ids=%v err=%v", ids, err)
		}
	}
	if err := s.UpdateProxyCheck(ctx, 4, 33, ""); err != nil {
		t.Fatal(err)
	}
	result, err := s.DeleteFailedProxies(ctx, []int64{1, 1, 2, 3, 4, 6, 7, 8, 999})
	if err != nil || result.Deleted != 1 || result.Skipped != 7 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	rows, err := s.ListProxies(ctx)
	if err != nil || len(rows) != 7 || rows[0].ID != 2 || rows[0].BoundCount != 1 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
}

func TestDeleteFailedProxiesRollback(t *testing.T) {
	s := newProxyBatchStore(t)
	_, err := s.db.Exec(`
INSERT INTO proxies(id,proxy_url,last_checked_at,last_error) VALUES
	(1, 'http://localhost:1001', 1, 'timeout'), (2, 'http://localhost:1002', 1, 'timeout');
CREATE TRIGGER fail_delete BEFORE DELETE ON proxies WHEN OLD.id=2
BEGIN SELECT RAISE(ABORT, 'rollback'); END;`)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.DeleteFailedProxies(t.Context(), []int64{1, 2})
	if err == nil || result.Deleted != 0 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if n, _, err := s.CountProxies(t.Context()); err != nil || n != 2 {
		t.Fatalf("count=%d err=%v", n, err)
	}
}

func TestProxyBatchStaleChecks(t *testing.T) {
	s := newProxyBatchStore(t)
	ctx := t.Context()
	p, err := s.CreateProxy(ctx, "node", "http://localhost:1001", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateProxyCheckIfCurrent(ctx, p, 0, "timeout"); err != nil {
		t.Fatal(err)
	}
	name := "updated"
	failed, err := s.UpdateProxy(ctx, p.ID, &name, &p.ProxyURL, nil)
	if err != nil || failed.LastCheckedAt == 0 || failed.LastError != "timeout" {
		t.Fatalf("failed=%+v err=%v", failed, err)
	}
	url := "http://localhost:1002"
	updated, err := s.UpdateProxy(ctx, p.ID, nil, &url, nil)
	if err != nil || updated.LastCheckedAt != 0 || updated.LastError != "" || updated.LatencyMS != 0 {
		t.Fatalf("updated=%+v err=%v", updated, err)
	}
	if err := s.UpdateProxyCheckIfCurrent(ctx, p, 0, "stale URL"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("stale URL err=%v", err)
	}
	if err := s.UpdateProxyCheckIfCurrent(ctx, updated, 42, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateProxyCheckIfCurrent(ctx, updated, 0, "late failure"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("late failure err=%v", err)
	}
	if result, err := s.DeleteFailedProxies(ctx, []int64{p.ID}); err != nil || result.Skipped != 1 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	reset, err := s.UpdateProxy(ctx, p.ID, nil, &p.ProxyURL, nil)
	if err != nil || reset.LatencyMS != 0 || reset.LastCheckedAt != 0 {
		t.Fatalf("reset=%+v err=%v", reset, err)
	}
}
