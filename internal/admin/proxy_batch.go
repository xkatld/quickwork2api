package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"quickwork-openai/internal/store"
)

func (h *Handler) handleDeleteFailedProxies(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid_request", "请提交待删除的代理编号列表")
		return
	}
	result, err := h.store.DeleteFailedProxies(r.Context(), req.IDs)
	if errors.Is(err, store.ErrInvalidProxyIDs) {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "批量删除代理失败")
		return
	}
	proxies, err := h.store.ListProxies(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "删除已完成，列表刷新失败，请重新加载页面")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": result.Deleted,
		"skipped": result.Skipped,
		"proxies": proxies,
	})
}
