package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"quickwork-openai/internal/accounts"
	"quickwork-openai/internal/config"
	"quickwork-openai/internal/store"
)

func retry_server(t *testing.T, account store.Account) *Server {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Save(t.Context(), &account); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Admin.Enabled = false
	cfg.RequestTimeout = config.Duration(5 * time.Second)
	return NewServerWithStore(&cfg, accounts.New(db, &cfg), db)
}

func TestChatRecovery(t *testing.T) {
	const partial = `{"type":"text_delta","payload":{"delta":"partial"}}`
	const done = `{"type":"turn_completed"}`
	const idle = `{"type":"error","payload":{"code":"IDLE_TIMEOUT"}}`
	for _, tc := range []struct {
		name     string
		stream   bool
		first    []string
		status   int
		attempts int32
		want     string
	}{
		{"empty", false, []string{done}, 200, 2, "recovered"},
		{"space", true, []string{`{"type":"text_delta","payload":" \u200b"}`, done}, 200, 2, "recovered"},
		{"early_disconnect", false, []string{partial}, 200, 2, "recovered"},
		{"late_disconnect", true, []string{partial}, 200, 1, "upstream_error"},
		{"idle_after_text", true, []string{partial, idle}, 200, 1, "upstream_idle_timeout"},
		{"idle_nonstream", false, []string{partial, idle}, 504, 1, "upstream_idle_timeout"},
		{"aborted", false, []string{partial, `{"type":"turn_aborted"}`}, 502, 1, "turn_aborted"},
		{"throttled", true, []string{`{"type":"error","payload":{"status_code":429}}`}, 200, 2, "recovered"},
		{"bad_request", true, []string{`{"type":"turn_failed","payload":{"error_code":"ValidationException"}}`}, 400, 1, "invalid_request_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.Close()
				for {
					_, frame, err := conn.ReadMessage()
					if err != nil {
						return
					}
					raw, ok := decodeMockClientFrame(frame)
					var event struct {
						Type string `json:"type"`
					}
					if ok && json.Unmarshal([]byte(raw), &event) == nil && event.Type == "user_message" {
						break
					}
				}
				events := tc.first
				if calls.Add(1) > 1 {
					events = []string{`{"type":"text_delta","payload":"recovered"}`, done}
				}
				for _, event := range events {
					if err := conn.WriteMessage(websocket.TextMessage, []byte(event)); err != nil {
						t.Error(err)
						return
					}
				}
			}))
			defer upstream.Close()
			srv := retry_server(t, store.Account{Provider: "enterprise", WSHost: strings.Replace(upstream.URL, "http:", "ws:", 1), IDToken: "fake"})
			body := fmt.Sprintf(`{"stream":%t,"messages":[{"role":"user","content":"hi"}]}`, tc.stream)
			request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
			recorder := httptest.NewRecorder()
			srv.Handler().ServeHTTP(recorder, request)
			output := recorder.Body.String()
			if calls.Load() != tc.attempts || recorder.Code != tc.status || !strings.Contains(output, tc.want) {
				t.Fatalf("calls=%d status=%d output=%s", calls.Load(), recorder.Code, output)
			}
			if tc.attempts > 1 && (strings.Contains(output, "partial") || strings.Contains(output, "\u200b")) {
				t.Fatal(output)
			}
			if tc.stream && tc.status == 200 && strings.Count(output, "[DONE]") != 1 {
				t.Fatal(output)
			}
		})
	}
}

func TestChatRefreshOnce(t *testing.T) {
	var refreshes atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			refreshes.Add(1)
			fmt.Fprint(w, `{"access_token":"new-access","id_token":"fresh","expires_in":3600}`)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer provider.Close()
	srv := retry_server(t, store.Account{Provider: "enterprise", WSHost: "test", TenantURL: provider.URL, TokenEndpoint: provider.URL + "/token", IDToken: "old", RefreshToken: "fake", ActorARN: "actor"})
	var tokens []string
	_, attempts, err := srv.run_chat(t.Context(), "test", 0, &ChatInput{}, func() {}, func(sess *Session) (bool, error) {
		tokens = append(tokens, sess.JWT)
		if sess.ActorARN != "actor" {
			t.Fatal("lost actor")
		}
		return false, &UpstreamError{StatusCode: 401}
	})
	if err == nil || attempts != 2 || refreshes.Load() != 1 || strings.Join(tokens, ",") != "old,fresh" {
		t.Fatalf("attempts=%d refreshes=%d err=%v", attempts, refreshes.Load(), err)
	}
}

func TestChatRetryBoundaries(t *testing.T) {
	srv := retry_server(t, store.Account{WSHost: "test", IDToken: "fake"})
	a, err := srv.accounts.Next(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	in := ChatInput{ThreadID: "old", Prompt: "delta"}
	reset := func() { in = ChatInput{CreateSession: true, Prompt: "full"} }
	_, attempts, err := srv.run_chat(t.Context(), "test", a.ID, &in, reset, func(sess *Session) (bool, error) {
		if in.ThreadID == "old" {
			return false, &UpstreamError{Code: "SessionNotFoundException"}
		}
		if !in.CreateSession || in.Prompt != "full" {
			t.Fatal(in)
		}
		return false, nil
	})
	if err != nil || attempts != 2 {
		t.Fatalf("attempts=%d err=%v", attempts, err)
	}
	srv.cfg.MaxAttempts = 1
	_, attempts, err = srv.run_chat(t.Context(), "test", 0, &in, reset, func(*Session) (bool, error) { return false, ErrEmptyResponse })
	if attempts != 1 || !errors.Is(err, ErrEmptyResponse) {
		t.Fatalf("attempts=%d err=%v", attempts, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(retry_delay(ctx, 1), context.Canceled) {
		t.Fatal("retry ignored cancellation")
	}
}

func TestBinaryErrorClassification(t *testing.T) {
	frame := eventStreamEncode(map[string]string{":message-type": "exception", ":exception-type": "ExpiredTokenException"}, nil)
	for _, decode := range []func([]byte) ([]string, error){aidpDecode, gatewayDecode} {
		_, err := decode(frame)
		if retry_action(err) != REFRESH {
			t.Fatal(err)
		}
	}
}
