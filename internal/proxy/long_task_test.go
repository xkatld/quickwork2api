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
					for {
						_, frame, err := conn.ReadMessage()
						if err != nil {
							return
						}
						check_status_frame(t, frame)
					}
				}
				sendTask(conn, upstream)
			})
			srv.cfg.RequestTimeout = config.Duration(80 * time.Second)
			srv.cfg.FirstOutputTimeout = config.Duration(time.Minute)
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

func check_status_frame(t *testing.T, frame []byte) {
	t.Helper()
	raw, ok := decodeMockClientFrame(frame)
	var event struct {
		Type    string         `json:"type"`
		Payload map[string]any `json:"payload"`
	}
	if !ok || json.Unmarshal([]byte(raw), &event) != nil || event.Type != "federate_status" || event.Payload == nil || len(event.Payload) != 0 {
		t.Error("长任务期间收到非保活业务帧")
	}
}

func TestLongUpstreamHeartbeat(t *testing.T) {
	if os.Getenv("QUICKPROXY_LONG_TEST") != "1" {
		t.Skip("opt-in wall clock test")
	}
	t.Parallel()
	for _, stream := range []bool{true, false} {
		t.Run(fmt.Sprintf("stream_%t", stream), func(t *testing.T) {
			t.Parallel()
			srv, endpoint := taskServer(t, func(conn *websocket.Conn, mode string) {
				if err := conn.WriteJSON(map[string]string{"type": "text_delta", "payload": "begin"}); err != nil {
					t.Error(err)
					return
				}
				for range 4 {
					_ = conn.SetReadDeadline(time.Now().Add(32 * time.Second))
					kind, frame, err := conn.ReadMessage()
					if err != nil || kind != websocket.BinaryMessage {
						t.Errorf("未收到应用层保活帧: %v", err)
						return
					}
					check_status_frame(t, frame)
					if err := conn.WriteJSON(map[string]string{"type": "federate_status"}); err != nil {
						t.Error(err)
						return
					}
				}
				sendTask(conn, mode)
			})
			srv.cfg.RequestTimeout = config.Duration(115 * time.Second)
			srv.cfg.MaxAttempts = 1
			start := time.Now()
			client := http.Client{Timeout: 120 * time.Second}
			response, err := client.Post(endpoint, "application/json", taskBody("fast", stream))
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			out := string(body)
			if err != nil || response.StatusCode != 200 || time.Since(start) <= 95*time.Second || !strings.Contains(out, "begin") || !strings.Contains(out, "fast") || !strings.Contains(out, `"finish_reason":"stop"`) || strings.Contains(out, `"error"`) {
				t.Fatalf("长任务结果异常: %v %s", err, out)
			}
			if stream && strings.Count(out, "data: [DONE]") != 1 || !stream && !json.Valid(body) {
				t.Fatal("长任务响应格式异常")
			}
		})
	}
}

func TestQueueAndFirstOutputBudgets(t *testing.T) {
	for _, tc := range []struct {
		name               string
		queue, first, hold time.Duration
		status             int
		want               string
	}{
		{"separate", 2 * time.Second, 300 * time.Millisecond, 450 * time.Millisecond, 200, "fast"},
		{"queue_limit", 60 * time.Millisecond, time.Second, 300 * time.Millisecond, 504, "session_timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, endpoint := taskServer(t, sendTask)
			srv.cfg.QueueTimeout = config.Duration(tc.queue)
			srv.cfg.FirstOutputTimeout = config.Duration(tc.first)
			req := httptest.NewRequest(http.MethodPost, endpoint, taskBody("fast", false))
			req.Header.Set("X-Conversation-Id", "queued")
			locked, err := srv.sessions.acquire(t.Context(), conversationKey(req, &ChatRequest{}, "", false, nil))
			if err != nil {
				t.Fatal(err)
			}
			released := make(chan struct{})
			time.AfterFunc(tc.hold, func() {
				srv.sessions.release(locked)
				close(released)
			})
			recorder := httptest.NewRecorder()
			srv.Handler().ServeHTTP(recorder, req)
			<-released
			if recorder.Code != tc.status || !strings.Contains(recorder.Body.String(), tc.want) {
				t.Fatalf("排队结果异常: %d %s", recorder.Code, recorder.Body.String())
			}
		})
	}
}
