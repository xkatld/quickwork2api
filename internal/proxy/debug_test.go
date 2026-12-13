package proxy

import (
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
	synctest.Test(t, func(t *testing.T) {
		parts := make(chan string, 8)
		b := streamBuffer{emit: func(s string) { parts <- s }}
		b.push(" ")
		b.push("首")
		b.push("字")
		b.push("返回")
		if len(parts) != 1 || <-parts != " 首" {
			t.Fatal("首字未及时发出")
		}
		time.Sleep(17 * time.Millisecond)
		synctest.Wait()
		if len(parts) != 1 || <-parts != "字返回" {
			t.Fatal("合并分片未及时发出")
		}
		b.push("换")
		b.push("行\n")
		if len(parts) != 1 || <-parts != "换行\n" {
			t.Fatal("换行未立即发出")
		}
		b.push("尾部")
		b.flush()
		time.Sleep(time.Second)
		synctest.Wait()
		if len(parts) != 1 || <-parts != "尾部" {
			t.Fatal("尾部丢失或重复")
		}
	})
}

func TestDebugChat(t *testing.T) {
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
			if strings.Contains(out, "[DONE]") != tc.stream {
				t.Fatal(out)
			}
		})
	}
	if len(srv.sessions.entries) != 0 {
		t.Fatal("debug session cached")
	}
}
