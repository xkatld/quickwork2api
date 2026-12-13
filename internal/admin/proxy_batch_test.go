package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"quickwork-openai/internal/store"
)

func TestAdminProxyBatchDeleteFailed(t *testing.T) {
	h, st := newTestAdminHandler(t)
	setup := doAdminReq(t, h, http.MethodPost, "/admin/api/auth/setup", map[string]string{
		"username": "admin", "password": "password123",
	}, nil, false)
	if setup.Code != http.StatusOK {
		t.Fatal(setup.Body.String())
	}
	cookies := setup.Result().Cookies()
	const path = "/admin/api/proxies/delete-failed"
	ctx := t.Context()
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer local.Close()
	first, err := st.CreateProxy(ctx, "selected", local.URL, true)
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.CreateProxy(ctx, "other", "http://localhost:1002", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateProxyCheck(ctx, second.ID, 25, ""); err != nil {
		t.Fatal(err)
	}
	ids := map[string][]int64{"ids": {first.ID, first.ID, 999}}
	probe := doAdminReq(t, h, http.MethodPost, "/admin/api/proxies/test", ids, cookies, true)
	var checked struct {
		Proxies []store.Proxy `json:"proxies"`
		Failed  int           `json:"failed"`
		Skipped int           `json:"skipped"`
	}
	if probe.Code != http.StatusOK || json.Unmarshal(probe.Body.Bytes(), &checked) != nil || checked.Failed != 1 || checked.Skipped != 1 || len(checked.Proxies) != 2 {
		t.Fatal(probe.Body.String())
	}
	if checked.Proxies[0].LastError == "" || checked.Proxies[0].LastCheckedAt <= 0 || checked.Proxies[1].LatencyMS != 25 {
		t.Fatalf("unexpected probe: %+v", checked.Proxies)
	}
	if rec := doAdminReq(t, h, http.MethodPost, path, ids, cookies, false); rec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF: %d", rec.Code)
	}
	for _, body := range []any{nil, map[string]any{}, map[string]any{"ids": nil}, map[string]any{"ids": []int64{}}, map[string]any{"ids": []int64{first.ID, 0}}, map[string]any{"ids": "all"}} {
		rec := doAdminReq(t, h, http.MethodPost, path, body, cookies, true)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body=%v status=%d", body, rec.Code)
		}
	}
	ids["ids"] = []int64{first.ID, second.ID, first.ID}
	rec := doAdminReq(t, h, http.MethodPost, path, ids, cookies, true)
	var result struct {
		Deleted int           `json:"deleted"`
		Skipped int           `json:"skipped"`
		Proxies []store.Proxy `json:"proxies"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &result) != nil || result.Deleted != 1 || result.Skipped != 1 {
		t.Fatal(rec.Body.String())
	}
	if len(result.Proxies) != 1 || result.Proxies[0].ID != second.ID || result.Proxies[0].LatencyMS != 25 {
		t.Fatalf("unexpected survivors: %+v", result.Proxies)
	}
}
