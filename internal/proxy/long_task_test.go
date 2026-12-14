package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"quickwork-openai/internal/config"
	"quickwork-openai/internal/store"
)

func TestExplicitConversationWait(t *testing.T) {
	s := newConversationStore(time.Minute, 1)
	const key = "h:explicit"
	first, err := s.acquire(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}
	first.threadID = "original"
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel()
	if other, err := s.acquire(ctx, key); other != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("explicit conversation did not wait: %v", err)
	}
	s.release(first)
	ctx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	resumed, err := s.acquire(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	defer s.release(resumed)
	if resumed.threadID != "original" || resumed.refs != 1 {
		t.Fatal("cancelled waiter affected the active conversation")
	}
}

func TestModelConversationIsolation(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	req := ChatRequest{Model: "smart", Messages: []Message{{Role: "user", Content: "same"}}}
	first := conversationKey(r, &req, "", false, nil)
	req.Model = "fast"
	if first == conversationKey(r, &req, "", false, nil) {
		t.Fatal("different models must not reuse the same implicit thread")
	}
}

func taskServer(t *testing.T, process func(*websocket.Conn, string)) (*Server, string) {
	t.Helper()
	upgrade := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrade.Upgrade(w, r, nil)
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
			var ev struct {
				Type    string `json:"type"`
				Payload struct {
					Mode string `json:"agent_mode"`
				} `json:"payload"`
			}
			if !ok || json.Unmarshal([]byte(raw), &ev) != nil || ev.Type != "user_message" {
				continue
			}
			process(conn, ev.Payload.Mode)
			return
		}
	}))
	t.Cleanup(up.Close)
	srv := retry_server(t, store.Account{WSHost: strings.Replace(up.URL, "http:", "ws:", 1), Provider: "enterprise", IDToken: "mock"})
	host := httptest.NewServer(srv.Handler())
	t.Cleanup(host.Close)
	return srv, host.URL + "/v1/chat/completions"
}

func sendTask(conn *websocket.Conn, mode string) {
	_ = conn.WriteJSON(map[string]string{"type": "text_delta", "payload": mode})
	_ = conn.WriteJSON(map[string]string{"type": "turn_completed"})
}

func taskBody(model string, stream bool) io.Reader {
	return strings.NewReader(fmt.Sprintf(`{"model":%q,"stream":%t,"messages":[{"role":"user","content":"draw an SVG"}]}`, model, stream))
}

func TestParallelDrawing(t *testing.T) {
	for _, model := range []string{"fast", "balanced", "smart"} {
		t.Run(model, func(t *testing.T) {
			hold := make(chan struct{})
			arrived := make(chan struct{}, 1)
			_, endpoint := taskServer(t, func(conn *websocket.Conn, mode string) {
				select {
				case arrived <- struct{}{}:
					<-hold
				default:
				}
				sendTask(conn, mode)
			})
			defer close(hold)
			go func() {
				res, err := http.Post(endpoint, "application/json", taskBody("smart", false))
				if err == nil {
					res.Body.Close()
				}
			}()
			select {
			case <-time.After(2 * time.Second):
				t.Fatal("first task missing")
			case <-arrived:
				arrived <- struct{}{}
			}
			client := http.Client{Timeout: 600 * time.Millisecond}
			res, err := client.Post(endpoint, "application/json", taskBody(model, false))
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			data, err := io.ReadAll(res.Body)
			if err != nil || res.StatusCode != 200 || !strings.Contains(string(data), `"content":"`+model+`"`) {
				t.Fatalf("%s %v", data, err)
			}
		})
	}
}

func TestLongDrawingOverMinute(t *testing.T) {
	if os.Getenv("QUICKPROXY_LONG_TEST") != "1" {
		t.Skip("opt-in wall clock test")
	}
	for _, mode := range []string{"stream", "stream_pause", "json", "json_pause", "json_keepalive"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			stream := strings.HasPrefix(mode, "stream")
			hasText := strings.HasSuffix(mode, "_pause")
			srv, endpoint := taskServer(t, func(conn *websocket.Conn, upstream string) {
				if hasText {
					_ = conn.WriteJSON(map[string]string{"type": "text_delta", "payload": "begin"})
					time.Sleep(63 * time.Second)
				} else {
					_ = conn.WriteJSON(map[string]string{"type": "text_delta", "payload": " \u200b"})
					_ = conn.SetReadDeadline(time.Now().Add(68 * time.Second))
					_, _, _ = conn.ReadMessage()
					return
				}
				sendTask(conn, upstream)
			})
			srv.cfg.RequestTimeout = config.Duration(80 * time.Second)
			client := http.Client{Timeout: 75 * time.Second}
			start := time.Now()
			req, err := http.NewRequest(http.MethodPost, endpoint, taskBody("fast", stream))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			if mode == "json_keepalive" {
				req.Header.Set("X-Quickwork-Keepalive", "1")
			}
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			first := time.Since(start)
			data, err := io.ReadAll(res.Body)
			elapsed := time.Since(start)
			t.Logf("first headers=%s total=%s status=%d", first, elapsed, res.StatusCode)
			if err != nil {
				t.Fatal(err)
			}
			if hasText {
				if res.StatusCode != 200 || !strings.Contains(string(data), "begin") || !strings.Contains(string(data), "fast") || elapsed < 63*time.Second {
					t.Fatal(string(data))
				}
			} else {
				if elapsed < 60*time.Second || elapsed > 65*time.Second || !strings.Contains(string(data), `"code":"upstream_timeout"`) {
					t.Fatalf("unexpected first-output timeout: %s", data)
				}
				if mode == "json" && res.StatusCode != http.StatusGatewayTimeout {
					t.Fatal(res.Status)
				}
			}
			if (stream || mode == "json_keepalive") && first >= 60*time.Second {
				t.Fatal("no early response")
			}
			if stream && (strings.Count(string(data), ": keep-alive") < 5 || !strings.Contains(string(data), "[DONE]")) {
				t.Fatal("stream did not stay active")
			}
			if !stream && !json.Valid(data) {
				t.Fatal("invalid JSON")
			}
		})
	}
}
