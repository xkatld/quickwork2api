package proxy

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestResponseEventParity(t *testing.T) {
	for _, model := range []string{"fast", "balanced"} {
		for _, tc := range []struct {
			name   string
			frames []string
		}{
			{"normal", []string{`{"type":"text_delta","payload":{"delta":"answer"}}`, `{"type":"text_complete","payload":{"text":"answer"}}`}},
			{"whitespace_then_complete", []string{`{"type":"text_delta","payload":" \u200b"}`, `{"type":"text_complete","payload":{"text":"answer"}}`}},
			{"nested_text", []string{`{"type":"text_delta","payload":{"delta":{"type":"text_delta","text":"answer"}}}`}},
			{"string_complete", []string{`{"type":"text_complete","payload":"answer"}`}},
			{"missing_suffix", []string{`{"type":"text_delta","payload":"ans"}`, `{"type":"text_complete","payload":{"text":"answer"}}`}},
		} {
			t.Run(model+"/"+tc.name, func(t *testing.T) {
				srv, url := taskServer(t, func(conn *websocket.Conn, mode string) {
					if mode != model {
						t.Errorf("agent_mode=%s want %s", mode, model)
					}
					_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"thinking_delta","payload":{"text":"hidden"}}`))
					for _, frame := range tc.frames {
						_ = conn.WriteMessage(websocket.TextMessage, []byte(frame))
					}
					_ = conn.WriteJSON(map[string]string{"type": "turn_completed"})
				})
				srv.cfg.MaxAttempts = 1
				for _, stream := range []bool{false, true} {
					res, err := http.Post(url, "application/json", taskBody(model, stream))
					if err != nil {
						t.Fatal(err)
					}
					data, err := io.ReadAll(res.Body)
					res.Body.Close()
					if err != nil || res.StatusCode != 200 || strings.Contains(string(data), "hidden") {
						t.Fatalf("response=%d %s err=%v", res.StatusCode, data, err)
					}
					if !stream {
						if !strings.Contains(string(data), `"content":"answer"`) {
							t.Fatal(string(data))
						}
						continue
					}
					var output strings.Builder
					for _, line := range strings.Split(string(data), "\n") {
						if !strings.HasPrefix(line, "data: {") {
							continue
						}
						var chunk struct {
							Choices []struct {
								Delta struct {
									Content string `json:"content"`
								} `json:"delta"`
							} `json:"choices"`
						}
						if err := json.Unmarshal([]byte(line[6:]), &chunk); err != nil {
							t.Fatal(err)
						}
						for _, choice := range chunk.Choices {
							output.WriteString(choice.Delta.Content)
						}
					}
					if output.String() != "answer" {
						t.Fatal(output.String())
					}
				}
			})
		}
	}
}

func TestProgressBeforeEnd(t *testing.T) {
	rec := httptest.NewRecorder()
	d := &debugWriter{start: time.Now(), out: rec, controller: http.NewResponseController(rec), id: "chatcmpl-11111111111111111111111111111111", cancel: func() {}}
	d.recordEvent("session_established")
	d.recordEvent("tool_start")
	d.recordEvent("private_event_name")
	d.problem("failed", 1, errFirstOutputTimeout, STOP)
	out := rec.Body.String()
	for _, expected := range []string{d.id, `"event":"tool_start"`, `"event":"other"`, `"code":"first_output_timeout"`} {
		if !strings.Contains(out, expected) {
			t.Fatal(out)
		}
	}
	if strings.Contains(out, "private_event_name") {
		t.Fatal("unexpected event name exposed")
	}
}
