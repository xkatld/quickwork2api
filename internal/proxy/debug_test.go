package proxy

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gorilla/websocket"
	"quickwork-openai/internal/accounts"
	"quickwork-openai/internal/config"
	"quickwork-openai/internal/store"
)

func TestStreamBuffer(t *testing.T) {
	var parts []string
	b := streamBuffer{emit: func(s string) { parts = append(parts, s) }}
	b.push(" ")
	if len(parts) != 0 {
		t.Fatal(parts)
	}
	for i, delta := range []string{"首", "字", "返回", "\n", "尾部"} {
		b.push(delta)
		if len(parts) != i+1 {
			t.Fatal("分片未即时发出", parts)
		}
	}
	if strings.Join(parts, "") != " 首字返回\n尾部" {
		t.Fatal(parts)
	}
}

func TestWaitingHeartbeat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pulses := make(chan struct{}, 8)
		stop := wait_heartbeat(t.Context(), func() { pulses <- struct{}{} })
		time.Sleep(11 * time.Second)
		synctest.Wait()
		stop()
		stop()
		time.Sleep(11 * time.Second)
		synctest.Wait()
		if len(pulses) != 2 {
			t.Fatal("保活次数错误", len(pulses))
		}
	})
}

func TestDebugChat(t *testing.T) {
	ack := make(chan struct{})
	stop := make(chan struct{})
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			if !ok || !strings.Contains(raw, `"type":"user_message"`) {
				continue
			}
			if strings.Contains(raw, "gate_stream") {
				for _, part := range []string{"第一段", "第二段"} {
					if err := conn.WriteJSON(map[string]string{"type": "text_delta", "payload": part}); err != nil {
						return
					}
					select {
					case <-ack:
					case <-stop:
						return
					case <-time.After(3 * time.Second):
						t.Error("客户端在上游结束前没有收到正文")
						return
					}
				}
				_ = conn.WriteJSON(map[string]string{"type": "turn_completed"})
				return
			}
			if strings.Contains(raw, "fail_test") {
				_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"turn_aborted","message":"PRIVATE_DETAIL"}`))
				return
			}
			for _, event := range []string{`{"type":"text_delta","payload":"甲"}`, `{"type":"text_delta","payload":"乙"}`, `{"type":"turn_usage","payload":{"input_tokens":2,"output_tokens":1,"total_tokens":3}}`, `{"type":"turn_completed"}`} {
				_ = conn.WriteMessage(websocket.TextMessage, []byte(event))
			}
			return
		}
	}))
	defer up.Close()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.Save(t.Context(), &store.Account{Email: "private@example.org", Provider: "enterprise", WSHost: strings.Replace(up.URL, "http:", "ws:", 1), IDToken: "test-token"}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Admin.Enabled = true
	cfg.APIKeys = []string{"test-key"}
	cfg.RequestTimeout = config.Duration(4 * time.Second)
	srv := NewServerWithStore(&cfg, accounts.New(db, &cfg), db)
	host := httptest.NewServer(srv.Handler())
	defer host.Close()
	client := host.Client()
	setup, err := client.Post(host.URL+"/admin/api/auth/setup", "application/json", strings.NewReader(`{"username":"admin","password":"test-only-password"}`))
	if err != nil {
		t.Fatal(err)
	}
	setup.Body.Close()
	if len(setup.Cookies()) != 1 {
		t.Fatal(setup.Status)
	}
	cookie := setup.Cookies()[0]
	defer close(stop)
	for _, path := range []string{"/admin/api/debug/chat", "/v1/chat/completions"} {
		t.Run(path, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, host.URL+path, strings.NewReader(`{"stream":true,"messages":[{"role":"user","content":"gate_stream"}]}`))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer test-key")
			req.Header.Set("X-Requested-With", "fetch")
			req.AddCookie(cookie)
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
				t.Fatal(res.Status)
			}
			parts := []string{"第一段", "第二段"}
			scanner := bufio.NewScanner(res.Body)
			var done int
			for scanner.Scan() {
				line := scanner.Text()
				if line == "data: [DONE]" {
					done++
				}
				if !strings.Contains(line, `"content":`) {
					continue
				}
				if len(parts) == 0 || !strings.Contains(line, parts[0]) || done > 0 {
					t.Fatal(line)
				}
				parts = parts[1:]
				select {
				case ack <- struct{}{}:
				case <-time.After(time.Second):
					t.Fatal("分片确认超时")
				}
			}
			if scanner.Err() != nil || len(parts) > 0 || done != 1 {
				t.Fatalf("未完整接收 %v %v %d", scanner.Err(), parts, done)
			}
		})
	}
	if len(srv.sessions.entries) != 1 {
		t.Fatal("调试会话污染了普通请求缓存")
	}
	for _, tc := range []struct {
		name                      string
		login, csrf, auth, stream bool
		status                    int
		want                      string
	}{
		{"session", false, true, true, true, 401, ""},
		{"csrf", true, false, true, true, 403, "csrf_failed"},
		{"key", true, true, false, false, 200, "invalid_api_key"},
		{"fail_test", true, true, true, true, 200, "turn_aborted"},
		{"stream", true, true, true, true, 200, "甲"},
		{"json", true, true, true, false, 200, "甲乙"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"stream":%t,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"%s"}]}`, tc.stream, tc.name)
			req, err := http.NewRequest(http.MethodPost, host.URL+"/admin/api/debug/chat", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			if tc.login {
				req.AddCookie(cookie)
			}
			if tc.csrf {
				req.Header.Set("X-Requested-With", "fetch")
			}
			if tc.auth {
				req.Header.Set("Authorization", "Bearer test-key")
			}
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			data, err := io.ReadAll(res.Body)
			if err != nil {
				t.Fatal(err)
			}
			out := string(data)
			if res.StatusCode != tc.status || !strings.Contains(out, tc.want) {
				t.Fatalf("%s %s", res.Status, out)
			}
			for _, private := range []string{"PRIVATE_DETAIL", "private@example.org", "test-token", "test-key", cookie.Value} {
				if strings.Contains(out, private) {
					t.Fatal("private diagnostic data")
				}
			}
			if res.StatusCode != 200 {
				return
			}
			if strings.Count(out, "event: end") != 1 || !strings.Contains(out, `"stage":"request"`) {
				t.Fatal(out)
			}
			if tc.name == "key" || tc.name == "fail_test" {
				if !strings.Contains(out, `"stage":"failed"`) || strings.Contains(out, `"stage":"complete"`) {
					t.Fatal(out)
				}
				return
			}
			for _, value := range []string{"account", "connect", "connected", "sent", "first_event", "first_text", "complete", "乙", `"total_tokens":3`} {
				if !strings.Contains(out, value) {
					t.Fatal(out)
				}
			}
			if tc.stream && (!strings.Contains(out, `"upstream_count":2`) || !strings.Contains(out, `"sent_count":2`)) {
				t.Fatal(out)
			}
			if strings.Contains(out, "[DONE]") != tc.stream {
				t.Fatal(out)
			}
		})
	}
	if len(srv.sessions.entries) != 1 {
		t.Fatal("debug session cached")
	}
}
