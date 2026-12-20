package proxy

import (
	"bufio"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gorilla/websocket"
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

func TestStreamDelivery(t *testing.T) {
	ack := make(chan struct{})
	stop := make(chan struct{})
	defer close(stop)
	srv, endpoint := taskServer(t, func(conn *websocket.Conn, _ string) {
		for _, part := range []string{"第一段", "第二段"} {
			if err := conn.WriteJSON(map[string]string{"type": "text_delta", "payload": part}); err != nil {
				t.Error(err)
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
		if err := conn.WriteJSON(map[string]string{"type": "turn_completed"}); err != nil {
			t.Error(err)
		}
	})
	srv.tokens = NewAPIKeyAuthWithStore([]string{"test-key"}, srv.store)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint, taskBody("fast", true))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer test-key")
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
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
	if len(srv.sessions.entries) != 1 {
		t.Fatal("普通请求会话未缓存")
	}
}

func TestUpstreamHeartbeatFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		attempts, closes := 0, 0
		stop := upstream_heartbeat(t.Context(), func() error {
			attempts++
			return io.ErrClosedPipe
		}, func() error {
			closes++
			return nil
		})
		time.Sleep(3 * UPSTREAM_HEARTBEAT_INTERVAL)
		synctest.Wait()
		err := stop()
		status, code := chat_error_status(err)
		if !errors.Is(err, io.ErrClosedPipe) || stop() != err || attempts != 1 || closes != 1 || status != 502 || code != "upstream_heartbeat_failed" {
			t.Fatalf("保活错误未正确传递: %v %d %d %d %s", err, attempts, closes, status, code)
		}
	})
}
