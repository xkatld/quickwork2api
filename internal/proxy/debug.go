package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type debugKey struct{}

type debugEvent struct {
	Stage     string `json:"stage"`
	MS        int64  `json:"ms"`
	Attempt   int    `json:"attempt,omitempty"`
	AccountID int64  `json:"account_id,omitempty"`
	ProxyID   int64  `json:"proxy_id,omitempty"`
	Status    int    `json:"status,omitempty"`
	Code      string `json:"code,omitempty"`
	Action    string `json:"action,omitempty"`
	Bytes     int    `json:"bytes,omitempty"`
	Count     int    `json:"count,omitempty"`
	Event     string `json:"event,omitempty"`
}

type timingSample struct {
	MS    int64 `json:"ms"`
	Bytes int   `json:"bytes"`
}

type streamTimings struct {
	Source           []timingSample `json:"upstream"`
	Sent             []timingSample `json:"sent"`
	SourceCount      int            `json:"upstream_count"`
	SentCount        int            `json:"sent_count"`
	EventsBeforeText int            `json:"events_before_text"`
	EmptyDeltas      int            `json:"empty_deltas"`
	CompleteOnly     bool           `json:"complete_only"`
	FirstMS          *int64         `json:"first_ms"`
	LastMS           int64          `json:"last_ms"`
}

type debugWriter struct {
	mu         sync.Mutex
	out        http.ResponseWriter
	controller *http.ResponseController
	cancel     context.CancelFunc
	start      time.Time
	id         string
	status     int
	requested  bool
	header     http.Header
	failed     bool
	count      int
	size       int
	timings    streamTimings
	events     map[string]int
}

func (d *debugWriter) recordEvent(kind string) {
	if d == nil {
		return
	}
	switch kind {
	case "session_established", "connected", "status", "federate_auth_status", "session_created", "message_start", "task_list_update", "runs_updated", "title_generated", "session_summary_updated", "keepalive", "ping", "thinking_delta", "text_delta", "text_complete", "message_complete", "tool_start", "tool_progress", "tool_arguments", "tool_result", "tool_call", "tool_complete", "turn_usage", "turn_completed", "turn_aborted", "artifacts_saved", "run_artifacts_saved", "invalid_json", "empty_delta", "error", "session_error", "stream_error", "turn_failed":
	default:
		kind = "other"
	}
	if d.events == nil {
		d.events = make(map[string]int)
	}
	d.events[kind]++
	n := d.events[kind]
	if n == 1 || (d.timings.FirstMS == nil && n%5 == 0 && n <= 25) {
		d.trace(debugEvent{Stage: "upstream_event", Event: kind, Count: n})
	}
}

func (d *debugWriter) record_text(delta string, complete bool) {
	if d == nil {
		return
	}
	ms := time.Since(d.start).Milliseconds()
	t := &d.timings
	if t.FirstMS == nil && hasVisibleText(delta) {
		t.FirstMS = &ms
		t.CompleteOnly = complete
		d.trace(debugEvent{Stage: "first_text", Bytes: len(delta)})
	}
	t.LastMS = ms
	t.SourceCount++
	if len(t.Source) < 256 {
		t.Source = append(t.Source, timingSample{MS: ms, Bytes: len(delta)})
	}
}

func (d *debugWriter) record_sent(size int) {
	t := &d.timings
	t.SentCount++
	if len(t.Sent) < 256 {
		t.Sent = append(t.Sent, timingSample{MS: time.Since(d.start).Milliseconds(), Bytes: size})
	}
}

func debug_from(ctx context.Context) *debugWriter {
	d, _ := ctx.Value(debugKey{}).(*debugWriter)
	return d
}

func (d *debugWriter) event(kind string, data []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := fmt.Fprintf(d.out, "event: %s\ndata: %s\n\n", kind, data)
	if err == nil {
		err = d.controller.Flush()
	}
	if err != nil {
		d.cancel()
	}
	return err
}

func (d *debugWriter) trace(e debugEvent) {
	if d == nil {
		return
	}
	if !d.requested {
		d.requested = true
		data, _ := json.Marshal(map[string]any{"stage": "request", "ms": 0, "request_id": d.id})
		_ = d.event("trace", data)
	}
	e.MS = time.Since(d.start).Milliseconds()
	if e.Stage == "failed" {
		d.failed = true
	}
	data, _ := json.Marshal(e)
	_ = d.event("trace", data)
}

func (d *debugWriter) Header() http.Header    { return d.header }
func (d *debugWriter) WriteHeader(status int) { d.status = status }
func (d *debugWriter) Flush()                 {}

func (d *debugWriter) Write(p []byte) (int, error) {
	body := bytes.TrimSpace(bytes.TrimPrefix(p, []byte("data: ")))
	if d.status >= 400 || d.failed {
		var envelope struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &envelope) == nil && envelope.Error.Code != "" {
			code := envelope.Error.Code
			if !d.failed {
				d.trace(debugEvent{Stage: "failed", Status: d.status, Code: code})
			}
			body, _ = json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": code}})
		}
	}
	if err := d.event("response", body); err != nil {
		return 0, err
	}
	d.count++
	d.size += len(body)
	return len(p), nil
}

func (s *Server) debug_chat(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	d := &debugWriter{out: w, controller: http.NewResponseController(w), cancel: cancel, start: time.Now(), id: "chatcmpl-" + strings.ReplaceAll(uuid(), "-", ""), header: make(http.Header), status: 200}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Cache-Control", "no-store, no-transform")
	s.handleChat(d, r.WithContext(context.WithValue(ctx, debugKey{}, d)))
	if !d.failed {
		d.trace(debugEvent{Stage: "complete", Status: d.status, Bytes: d.size, Count: d.count})
	}
	data, _ := json.Marshal(map[string]any{"request_id": d.id, "status": d.status, "ms": time.Since(d.start).Milliseconds(), "timings": d.timings})
	_ = d.event("end", data)
}

func (d *debugWriter) problem(stage string, attempts int, err error, decision RetryAction) {
	if d == nil {
		return
	}
	action := retry_action(err)
	status, code := chat_error_status(err)
	var upstream *UpstreamError
	var closed *websocket.CloseError
	if errors.As(err, &upstream) && upstream.StatusCode > 0 {
		status = upstream.StatusCode
	}
	switch {
	case errors.Is(err, errFirstOutputTimeout):
		code = "first_output_timeout"
	case errors.Is(err, ErrEmptyResponse):
		code = "empty_response"
	case errors.Is(err, context.Canceled):
		code = "canceled"
	case errors.As(err, &closed):
		code = "connection_closed"
	case upstream != nil && upstream.Code == "turn_aborted":
		code = "turn_aborted"
	case status == 429:
		code = "rate_limited"
	case action == REFRESH:
		code = "authentication_failed"
	case action == NEW_SESSION:
		code = "invalid_session"
	case action == CORRECT_TOOL:
		code = "tool_error"
	case upstream != nil && upstream.Code == "" && upstream.StatusCode == 0:
		code = "connection_failed"
	}
	var label string
	if stage == "retry" {
		label = map[RetryAction]string{TEMPORARY: "temporary", REFRESH: "refresh", NEXT_ACCOUNT: "next_account", NEW_SESSION: "new_session", CORRECT_TOOL: "correct_tool"}[decision]
	}
	d.trace(debugEvent{Stage: stage, Attempt: attempts, Status: status, Code: code, Action: label})
}
