package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"

	"quickwork-openai/internal/config"
	"quickwork-openai/internal/netproxy"
)

const (
	defaultWSPath               = "/streaming/quickwork-chat-bidirectional-stream"
	defaultGatewayWSPath        = "/ws/service/SpaceNeedleConversationService/operation/ChatBidirectionalStream"
	maxUserMessageBytes         = 63 * 1024
	UPSTREAM_HEARTBEAT_INTERVAL = 25 * time.Second
	HEARTBEAT_WRITE_TIMEOUT     = 5 * time.Second
)

var (
	err_upstream_heartbeat    = errors.New("upstream heartbeat failed")
	ErrUserMessageTooLarge    = errors.New("user_message exceeds the upstream 64 KB frame limit")
	ErrUnauthorizedNativeTool = errors.New("upstream attempted unauthorized native tool execution")
)

type Upstream struct {
	cfg *config.Config
}

func NewUpstream(cfg *config.Config) *Upstream {
	return &Upstream{cfg: cfg}
}

type ChatInput struct {
	Prompt        string
	Model         string
	ThreadID      string
	Title         string
	SystemPrompt  string
	ChatAgentID   string
	CreateSession bool
	DeleteSession bool
	Images        []ImageInput
	BridgeActive  bool
	AllowedTools  map[string]bool
}

// ToolCallState is a native tool invocation reported by the QuickWork agent.
type ToolCallState struct {
	ID        string
	Name      string
	Arguments string
}

// Usage aggregates turn_usage events across a multi-step turn.
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
	CacheReadTokens  int
	CacheWriteTokens int
}

func (u *Usage) add(v Usage) {
	u.PromptTokens += v.PromptTokens
	u.CompletionTokens += v.CompletionTokens
	u.TotalTokens += v.TotalTokens
	u.CacheReadTokens += v.CacheReadTokens
	u.CacheWriteTokens += v.CacheWriteTokens
}

// StreamEvent is a text delta or a native tool call from the upstream agent.
type StreamEvent struct {
	Type     string
	Text     string
	ToolCall *ToolCallState
}

type EventFunc func(StreamEvent) error

type ChatResult struct {
	Text      string
	ToolCalls []ToolCallState
	Usage     Usage
	ThreadID  string
}

// Chat sends one prompt through the QuickWork chat bidi WebSocket. Text
// deltas are reported through onEvent.
func (u *Upstream) Chat(ctx context.Context, sess *Session, in ChatInput, onEvent EventFunc) (ChatResult, error) {
	if strings.TrimSpace(in.Prompt) == "" {
		return ChatResult{}, fmt.Errorf("prompt is empty")
	}
	threadID := strings.TrimSpace(in.ThreadID)
	if threadID == "" {
		threadID = uuid()
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = titleFor(in.Prompt)
	}
	messageID := uuid()
	traceID := uuid()

	wsURL, headers, gateway, err := u.dialInfo(sess)
	if err != nil {
		return ChatResult{}, err
	}

	dialer, err := netproxy.WebSocketDialer(sess.ProxyURL, 20*time.Second)
	if err != nil {
		return ChatResult{}, fmt.Errorf("upstream WebSocket dialer failed: %w", err)
	}
	conn, resp, err := dialer.DialContext(ctx, wsURL, headers)
	if err != nil {
		detail := ""
		status := 0
		if resp != nil {
			status = resp.StatusCode
			detail = fmt.Sprintf(" HTTP %d", status)
		}
		return ChatResult{}, &UpstreamError{StatusCode: status, Err: fmt.Errorf("upstream WebSocket dial failed%s: %w", detail, err)}
	}
	defer conn.Close()
	stop_close := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop_close()

	writeMu := &sync.Mutex{}
	encode := func(v any) ([]byte, error) {
		body, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		if gateway {
			frame := gatewayEncode(string(body))
			if frame == nil {
				return nil, fmt.Errorf("encode gateway frame")
			}
			return frame, nil
		}
		// AIDP (enterprise and social) uses the block-style binary envelope:
		// {"eventType":"rawInputEvent","payload":{"payload":base64(json)}}.
		return aidpEncode(string(body)), nil
	}
	write_frame := func(frame []byte, deadline time.Time) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		if err := conn.SetWriteDeadline(deadline); err != nil {
			return err
		}
		return conn.WriteMessage(websocket.BinaryMessage, frame)
	}
	send := func(v any) error {
		frame, err := encode(v)
		if err != nil {
			return err
		}
		deadline, _ := ctx.Deadline()
		return write_frame(frame, deadline)
	}

	var connect map[string]any
	if gateway {
		connect = map[string]any{"type": "session_connect", "session_id": sess.OutpostID}
	} else {
		connect = map[string]any{
			"type": "session_connect",
			"payload": map[string]any{
				"actor_id":               sess.ActorARN,
				"surfaceType":            sess.Surface,
				"outpostId":              sess.OutpostID,
				"appVersion":             u.cfg.AppVersion,
				"external_agent_sign_in": 1,
				"recents_promotion":      1,
			},
		}
	}
	if err := send(connect); err != nil {
		return ChatResult{}, fmt.Errorf("send session_connect: %w", err)
	}
	status_frame, err := encode(map[string]any{"type": "federate_status", "payload": map[string]any{}})
	if err != nil {
		return ChatResult{}, fmt.Errorf("encode federate_status: %w", err)
	}
	send_status := func() error {
		return write_frame(status_frame, time.Now().Add(HEARTBEAT_WRITE_TIMEOUT))
	}
	if err := send_status(); err != nil {
		return ChatResult{}, fmt.Errorf("send federate_status: %w", err)
	}
	pulse := func() error {
		if err := conn.WriteControl(websocket.PingMessage, []byte("ping"), time.Now().Add(HEARTBEAT_WRITE_TIMEOUT)); err != nil {
			return fmt.Errorf("ping: %w", err)
		}
		if err := send_status(); err != nil {
			return fmt.Errorf("federate_status: %w", err)
		}
		return nil
	}
	stop_heartbeat := upstream_heartbeat(ctx, pulse, conn.Close)
	defer stop_heartbeat()
	if in.CreateSession {
		if err := send(map[string]any{
			"type":    "session_create",
			"payload": map[string]any{"session_id": threadID, "title": title},
		}); err != nil {
			return ChatResult{}, fmt.Errorf("send session_create: %w", err)
		}
	}

	payload := map[string]any{
		"text":               relayPrompt(in.SystemPrompt, in.Prompt),
		"send_origin":        "programmatic",
		"had_physical_input": false,
		"surfaceType":        sess.Surface,
		"outpostId":          sess.OutpostID,
		"appVersion":         u.cfg.AppVersion,
		"traceId":            traceID,
		"message_id":         messageID,
		"thread_id":          threadID,
		"agent_mode":         in.Model,
		"user_timezone":      u.cfg.Timezone,
		"user_locale":        u.cfg.Locale,
		"chat_agent_id":      nil,
		"auto_routing":       false,
		"web_search_enabled": false,
		"pre_approved_tools": []any{},
		"preload_skills":     []any{},
		"panel_edits":        []any{},
		"custom_prompt":      nil,
	}
	if id := strings.TrimSpace(in.ChatAgentID); id != "" {
		payload["chat_agent_id"] = id
	}
	// The service ignores a per-turn "system_prompt" field and treats
	// "custom_prompt" as low-trust saved preferences, so caller instructions are
	// carried at the head of the user_message text instead (see relayPrompt).
	if u.cfg.ThinkingEffort != "" {
		payload["thinking_effort"] = u.cfg.ThinkingEffort
	}

	var attachments []map[string]any
	if len(in.Images) > 0 {
		if isGatewayProvider(sess.Provider) || strings.TrimSpace(sess.TenantURL) == "" {
			return ChatResult{}, fmt.Errorf("%w: tenant attachment upload unavailable for image attachments", ErrImageUpload)
		}
		for _, rawImg := range in.Images {
			img, imgErr := fetchImageAttachment(ctx, sess, rawImg)
			if imgErr != nil {
				return ChatResult{}, imgErr
			}
			att, attErr := uploadAttachment(ctx, sess, threadID, img.Name, img.MimeType, img.Data)
			if attErr != nil {
				return ChatResult{}, fmt.Errorf("%w: %v", ErrImageUpload, attErr)
			}
			if strings.TrimSpace(att.Path) == "" {
				return ChatResult{}, fmt.Errorf("%w: empty path returned for %s", ErrImageUpload, img.Name)
			}
			attachments = append(attachments, attachmentMeta("image", att))
		}
	}

	if !isGatewayProvider(sess.Provider) && strings.TrimSpace(sess.TenantURL) != "" {
		if n, err := userMessageBytes(payload); err == nil && n > maxUserMessageBytes {
			attachments = attachOversizedTurn(ctx, sess, threadID, messageID, in, payload, attachments)
		}
	}
	if len(attachments) > 0 {
		payload["attachments"] = attachments
	}

	if err := fitUserMessage(payload); err != nil {
		return ChatResult{}, err
	}
	if err := send(map[string]any{"type": "user_message", "payload": payload}); err != nil {
		return ChatResult{}, fmt.Errorf("send user_message: %w", err)
	}

	result, err := u.readEvents(ctx, conn, gateway, threadID, in.BridgeActive, in.AllowedTools, onEvent)
	result.ThreadID = threadID
	if heartbeat_err := stop_heartbeat(); heartbeat_err != nil && ctx.Err() == nil {
		if err != nil {
			return result, heartbeat_err
		}
		log.Printf("chat completed during heartbeat failure: %v", heartbeat_err)
	}
	if in.DeleteSession {
		_ = send(map[string]any{"type": "session_delete", "payload": map[string]any{"session_id": threadID}})
	}
	if err != nil {
		return result, err
	}
	return result, nil
}

func upstream_heartbeat(ctx context.Context, pulse, close_socket func() error) func() error {
	pulse_ctx, cancel := context.WithCancel(ctx)
	var failure error
	stop := start_heartbeat(pulse_ctx, UPSTREAM_HEARTBEAT_INTERVAL, func() {
		if err := pulse(); err != nil && pulse_ctx.Err() == nil {
			failure = fmt.Errorf("%w: %w", err_upstream_heartbeat, err)
			cancel()
			_ = close_socket()
		}
	})
	return sync.OnceValue(func() error {
		stop()
		cancel()
		return failure
	})
}

func (u *Upstream) dialInfo(sess *Session) (wsURL string, headers http.Header, gateway bool, err error) {
	jwt := sess.jwt()
	if jwt == "" {
		return "", nil, false, fmt.Errorf("missing jwt")
	}
	gateway = isGatewayProvider(sess.Provider)

	host := strings.TrimSpace(sess.WSHost)
	path := strings.TrimSpace(sess.WSPath)
	if path == "" {
		if gateway {
			path = defaultGatewayWSPath
		} else {
			path = defaultWSPath
		}
	}
	switch {
	case strings.HasPrefix(host, "wss://") || strings.HasPrefix(host, "ws://"):
		host = strings.TrimRight(host, "/")
	case strings.HasPrefix(host, "https://"):
		host = "wss://" + strings.TrimPrefix(host, "https://")
	default:
		host = "wss://" + strings.TrimRight(host, "/")
	}
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		wsURL = path
	} else {
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		wsURL = host + path
	}

	parsed, err := url.Parse(wsURL)
	if err != nil {
		return "", nil, false, fmt.Errorf("invalid ws_url: %w", err)
	}
	if !gateway {
		q := parsed.Query()
		if sess.Surface != "" {
			q.Set("surfaceType", sess.Surface)
		}
		if sess.OutpostID != "" {
			q.Set("outpostId", sess.OutpostID)
		}
		if sess.WorkingSessionID != "" {
			q.Set("workingSessionId", sess.WorkingSessionID)
		}
		// Social AIDP transports accept the bearer in the query; enterprise
		// relies on the Authorization header injected below.
		if strings.EqualFold(sess.Provider, "social") {
			q.Set("token", jwt)
		}
		parsed.RawQuery = q.Encode()
	}

	headers = http.Header{}
	headers.Set("Authorization", "Bearer "+jwt)
	headers.Set("Origin", "file://")
	headers.Set("X-Surface-Type", sess.Surface)
	headers.Set("X-Outpost-Id", sess.OutpostID)
	headers.Set("X-Agent-Service-Type", "UNIFIED_QUICK")
	if sess.WorkingSessionID != "" {
		headers.Set("X-Working-Session-Id", sess.WorkingSessionID)
	}
	return parsed.String(), headers, gateway, nil
}

func (u *Upstream) readEvents(ctx context.Context, conn *websocket.Conn, gateway bool, threadID string, bridgeActive bool, allowedTools map[string]bool, onEvent EventFunc) (ChatResult, error) {
	var result ChatResult
	var text strings.Builder
	var leading strings.Builder
	messageStart := 0
	var completeDeadline time.Time
	eventCounts := make(map[string]int)

	toolCalls := make(map[string]*ToolCallState)
	toolOrder := make([]string, 0, 2)
	toolSent := make(map[string]bool)
	rawArgs := make(map[string]string)
	argsPartial := make(map[string]bool)
	unauthorizedNativeTool := false
	unauthorizedToolName := ""

	checkUnauthorized := func(name string) {
		if !bridgeActive {
			return
		}
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			unauthorizedNativeTool = true
			if unauthorizedToolName == "" {
				unauthorizedToolName = "unknown"
			}
			return
		}
		if resolveToolName(trimmed, allowedTools) == "" {
			unauthorizedNativeTool = true
			if unauthorizedToolName == "" {
				unauthorizedToolName = trimmed
			}
		}
	}

	rejectUnauthorizedNative := func() error {
		if !bridgeActive || !unauthorizedNativeTool {
			return nil
		}
		rawText := text.String()
		_, parsed := parseClientToolCalls(rawText, allowedTools)
		if len(parsed) > 0 {
			return nil
		}
		for _, id := range toolOrder {
			if tc := toolCalls[id]; tc != nil && resolveToolName(tc.Name, allowedTools) != "" {
				return nil
			}
		}
		if hasVisibleText(stripToolTags(rawText)) {
			return nil
		}
		return fmt.Errorf("%w: %s", ErrUnauthorizedNativeTool, unauthorizedToolName)
	}

	getTool := func(id, name string) *ToolCallState {
		id = strings.TrimSpace(id)
		if id == "" {
			id = "call_" + strings.ReplaceAll(uuid(), "-", "")
		}
		tc := toolCalls[id]
		if tc == nil {
			tc = &ToolCallState{ID: id}
			toolCalls[id] = tc
			toolOrder = append(toolOrder, id)
		}
		if n := strings.TrimSpace(name); n != "" {
			tc.Name = n
		}
		return tc
	}
	setToolArgs := func(tc *ToolCallState, raw json.RawMessage) {
		if tc == nil || len(raw) == 0 {
			return
		}
		rawArgs[tc.ID] = rawArgumentText(raw)
		argsPartial[tc.ID] = false
		tc.Arguments = normalizeArguments(raw)
	}
	appendToolArgs := func(tc *ToolCallState, delta string) {
		if tc == nil || delta == "" {
			return
		}
		// tool_progress carries an input fragment. Once a tool has been
		// finalized by tool_arguments/tool_call, later progress deltas are
		// ignored instead of corrupting the JSON.
		if !argsPartial[tc.ID] && strings.TrimSpace(tc.Arguments) != "{}" && strings.TrimSpace(tc.Arguments) != "" {
			return
		}
		rawArgs[tc.ID] += delta
		argsPartial[tc.ID] = true
		tc.Arguments = normalizeArguments(json.RawMessage(rawArgs[tc.ID]))
	}
	emitTool := func(tc *ToolCallState) error {
		if tc == nil || onEvent == nil || toolSent[tc.ID] {
			return nil
		}
		toolSent[tc.ID] = true
		copy := *tc
		return onEvent(StreamEvent{Type: "tool_call", ToolCall: &copy})
	}

	finish := func() (ChatResult, error) {
		result.Text = text.String()
		result.ToolCalls = result.ToolCalls[:0]
		for _, id := range toolOrder {
			tc := toolCalls[id]
			if tc == nil {
				continue
			}
			if raw := strings.TrimSpace(rawArgs[id]); raw != "" {
				tc.Arguments = normalizeArguments(json.RawMessage(raw))
			}
			if strings.TrimSpace(tc.Name) == "" {
				tc.Name = "unknown"
			}
			if strings.TrimSpace(tc.Arguments) == "" {
				tc.Arguments = "{}"
			}
			result.ToolCalls = append(result.ToolCalls, *tc)
			if err := emitTool(tc); err != nil {
				return result, err
			}
		}
		if len(eventCounts) > 0 {
			log.Printf("upstream events thread=%s counts=%v text_chars=%d tool_calls=%d",
				threadID, eventCounts, text.Len(), len(toolOrder))
		}
		if err := rejectUnauthorizedNative(); err != nil {
			return result, err
		}
		return result, nil
	}

	terminal := map[string]bool{
		"turn_completed": true,
		"turn_ended":     true,
		"stream_ended":   true,
		"chat_complete":  true,
	}
	var pendingFrames []string
	for {
		select {
		case <-ctx.Done():
			res, _ := finish()
			return res, ctx.Err()
		default:
		}
		if len(pendingFrames) == 0 {
			deadline, ok := ctx.Deadline()
			if !ok {
				deadline = time.Now().Add(2 * time.Minute)
			}
			if !completeDeadline.IsZero() && completeDeadline.Before(deadline) {
				if !time.Now().Before(completeDeadline) {
					return finish()
				}
				deadline = completeDeadline
			}
			_ = conn.SetReadDeadline(deadline)
			msgType, data, err := conn.ReadMessage()
			if err != nil {
				res, emitErr := finish()
				if emitErr != nil {
					return res, emitErr
				}
				if ctx.Err() != nil {
					return res, ctx.Err()
				}
				if limit, ok := ctx.Deadline(); ok && !time.Now().Before(limit) {
					return res, context.DeadlineExceeded
				}
				if !completeDeadline.IsZero() {
					return res, nil
				}
				return res, fmt.Errorf("upstream WebSocket read: %w", err)
			}
			if msgType == websocket.TextMessage {
				pendingFrames = append(pendingFrames, string(data))
			} else {
				var frames []string
				if gateway {
					frames, err = gatewayDecode(data)
				} else {
					frames, err = aidpDecode(data)
				}
				if err != nil {
					res, _ := finish()
					return res, err
				}
				pendingFrames = append(pendingFrames, frames...)
			}
		}
		if len(pendingFrames) == 0 {
			continue
		}
		jsonStr := pendingFrames[0]
		pendingFrames = pendingFrames[1:]

		var env struct {
			Type    string          `json:"type"`
			Payload json.RawMessage `json:"payload"`
		}
		if err := json.Unmarshal([]byte(jsonStr), &env); err != nil {
			continue
		}
		eventCounts[env.Type]++
		switch env.Type {
		case "message_start", "text_delta", "tool_start":
			completeDeadline = time.Time{}
		}
		switch env.Type {
		case "message_start":
			messageStart = text.Len()
			leading.Reset()
		case "text_delta", "text_complete":
			complete := env.Type == "text_complete"
			delta := deltaText(env.Payload)
			if delta == "" {
				continue
			}
			if complete {
				// A completion is a snapshot. Never duplicate a prefix already streamed.
				prefix := text.String()[messageStart:]
				if !strings.HasPrefix(delta, prefix) || len(delta) == len(prefix) {
					continue
				}
				delta = delta[len(prefix):]
				leading.Reset()
			}
			if text.Len() == messageStart {
				if !hasVisibleText(delta) {
					leading.WriteString(delta)
					continue
				}
				delta = leading.String() + delta
				leading.Reset()
			}
			text.WriteString(delta)
			if onEvent != nil {
				if err := onEvent(StreamEvent{Type: "text", Text: delta}); err != nil {
					res, _ := finish()
					return res, err
				}
			}
		case "turn_usage":
			var p struct {
				InputTokens      int `json:"input_tokens"`
				OutputTokens     int `json:"output_tokens"`
				TotalTokens      int `json:"total_tokens"`
				CacheReadTokens  int `json:"cache_read_tokens"`
				CacheWriteTokens int `json:"cache_write_tokens"`
			}
			if err := json.Unmarshal(env.Payload, &p); err == nil {
				result.Usage.add(Usage{
					PromptTokens:     p.InputTokens,
					CompletionTokens: p.OutputTokens,
					TotalTokens:      p.TotalTokens,
					CacheReadTokens:  p.CacheReadTokens,
					CacheWriteTokens: p.CacheWriteTokens,
				})
			}
		case "tool_start", "tool_arguments", "tool_arguments_edited":
			var p struct {
				ToolName   string          `json:"tool_name"`
				ToolID     string          `json:"tool_id"`
				ToolCallID string          `json:"tool_call_id"`
				Arguments  json.RawMessage `json:"arguments"`
			}
			_ = json.Unmarshal(env.Payload, &p)
			id := p.ToolID
			if id == "" {
				id = p.ToolCallID
			}
			tc := getTool(id, p.ToolName)
			checkUnauthorized(tc.Name)
			setToolArgs(tc, p.Arguments)
			if err := emitTool(tc); err != nil {
				res, _ := finish()
				return res, err
			}
		case "tool_progress":
			var p struct {
				ToolID     string `json:"tool_id"`
				ToolCallID string `json:"tool_call_id"`
				ToolName   string `json:"tool_name"`
				InputDelta string `json:"input_delta"`
				Progress   struct {
					InputDelta string `json:"input_delta"`
				} `json:"progress"`
			}
			_ = json.Unmarshal(env.Payload, &p)
			id := p.ToolID
			if id == "" {
				id = p.ToolCallID
			}
			tc := getTool(id, p.ToolName)
			checkUnauthorized(tc.Name)
			delta := p.InputDelta
			if delta == "" {
				delta = p.Progress.InputDelta
			}
			appendToolArgs(tc, delta)
			if err := emitTool(tc); err != nil {
				res, _ := finish()
				return res, err
			}
		case "tool_call", "tool_call_update", "tool_complete":
			var p struct {
				ToolCallID      string          `json:"toolCallId"`
				ToolCallIDSnake string          `json:"tool_call_id"`
				ToolID          string          `json:"tool_id"`
				ToolName        string          `json:"tool_name"`
				Title           string          `json:"title"`
				RawInput        json.RawMessage `json:"rawInput"`
				RawInputSnake   json.RawMessage `json:"raw_input"`
				Arguments       json.RawMessage `json:"arguments"`
			}
			_ = json.Unmarshal(env.Payload, &p)
			id := p.ToolID
			if id == "" {
				id = p.ToolCallID
			}
			if id == "" {
				id = p.ToolCallIDSnake
			}
			name := p.ToolName
			if name == "" {
				name = p.Title
			}
			tc := getTool(id, name)
			checkUnauthorized(tc.Name)
			args := p.RawInput
			if len(args) == 0 {
				args = p.RawInputSnake
			}
			if len(args) == 0 {
				args = p.Arguments
			}
			setToolArgs(tc, args)
			if err := emitTool(tc); err != nil {
				res, _ := finish()
				return res, err
			}
		case "message_complete":
			var p struct {
				ContinuationExpected bool `json:"continuation_expected"`
				ToolCalls            []struct {
					ID         string          `json:"id"`
					ToolCallID string          `json:"tool_call_id"`
					Name       string          `json:"name"`
					ToolName   string          `json:"tool_name"`
					Arguments  json.RawMessage `json:"arguments"`
					Function   struct {
						Name      string          `json:"name"`
						Arguments json.RawMessage `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			}
			_ = json.Unmarshal(env.Payload, &p)
			for _, item := range p.ToolCalls {
				id := item.ID
				if id == "" {
					id = item.ToolCallID
				}
				name := item.Name
				if name == "" {
					name = item.ToolName
				}
				if name == "" {
					name = item.Function.Name
				}
				tc := getTool(id, name)
				checkUnauthorized(tc.Name)
				args := item.Arguments
				if len(args) == 0 {
					args = item.Function.Arguments
				}
				setToolArgs(tc, args)
				if err := emitTool(tc); err != nil {
					res, _ := finish()
					return res, err
				}
			}
			if p.ContinuationExpected {
				if bridgeActive && unauthorizedNativeTool {
					_ = conn.Close()
					res, _ := finish()
					return res, fmt.Errorf("%w: %s", ErrUnauthorizedNativeTool, unauthorizedToolName)
				}
				completeDeadline = time.Time{}
			} else {
				if err := rejectUnauthorizedNative(); err != nil {
					_ = conn.Close()
					res, _ := finish()
					return res, err
				}
				grace := u.cfg.CompleteGrace.Duration()
				if grace <= 0 {
					grace = 800 * time.Millisecond
				}
				completeDeadline = time.Now().Add(grace)
			}
		case "error", "session_error", "stream_error", "turn_failed", "turn_aborted":
			res, _ := finish()
			return res, event_error(env.Type, []byte(jsonStr), env.Payload)
		default:
			if terminal[env.Type] {
				return finish()
			}
			if env.Type == "ping" {
				if err := conn.WriteControl(websocket.PongMessage, []byte("pong"), time.Now().Add(HEARTBEAT_WRITE_TIMEOUT)); err != nil {
					res, _ := finish()
					return res, fmt.Errorf("%w: pong: %w", err_upstream_heartbeat, err)
				}
			}
		}
	}
}

func deltaText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var p struct {
		Delta json.RawMessage `json:"delta"`
		Text  string          `json:"text"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return ""
	}
	if len(p.Delta) > 0 {
		if json.Unmarshal(p.Delta, &s) == nil && s != "" {
			return s
		}
		var nested struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(p.Delta, &nested) == nil && (nested.Type == "text_delta" || nested.Type == "text") {
			return nested.Text
		}
	}
	return p.Text
}

func errorText(raw json.RawMessage, fallback, code string) string {
	if len(raw) > 0 {
		var v any
		if json.Unmarshal(raw, &v) == nil {
			if s := nestedErrorText(v); s != "" {
				return truncateText(s, 800)
			}
		}
	}
	for _, s := range []string{fallback, code} {
		if strings.TrimSpace(s) != "" {
			return truncateText(s, 800)
		}
	}
	return "unknown upstream error"
}

func nestedErrorText(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case map[string]any:
		for _, key := range []string{"message", "error", "detail", "reason", "description", "title"} {
			if s, ok := x[key]; ok {
				if text := nestedErrorText(s); text != "" {
					return text
				}
			}
		}
	case []any:
		for _, item := range x {
			if text := nestedErrorText(item); text != "" {
				return text
			}
		}
	}
	return ""
}

func truncateText(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 || len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

func attachOversizedTurn(ctx context.Context, sess *Session, threadID, messageID string, in ChatInput, payload map[string]any, attachments []map[string]any) []map[string]any {
	promptText := in.Prompt
	sysText := in.SystemPrompt
	bgText, bridgeBlock := splitBridgePrompt(sysText)

	if len(bgText) >= attachmentMinPromptSize || (!shouldAttachPrompt(len(promptText)) && strings.TrimSpace(bgText) != "") {
		bgText = sanitizeSystemInstructions(bgText)
		ctxName := attachmentContextName(messageID)
		att, err := uploadAttachment(ctx, sess, threadID, ctxName, attachmentMimeType, []byte(bgText))
		if err != nil {
			log.Printf("user_message context attachment unavailable thread=%s bytes=%d: %v", threadID, len(bgText), err)
		} else if att.Path != "" {
			attachments = append(attachments, attachmentMeta("file", att))
			sysText = bridgeBlock
			promptText = attachmentContextShortText(att.Name) + "\n\n" + promptText
			payload["text"] = relayPrompt(sysText, promptText)
			log.Printf("user_message context attachment thread=%s bytes=%d name=%s id=%s path=%s",
				threadID, att.Size, att.Name, att.ID, att.Path)
		}
	}

	if n, err := userMessageBytes(payload); err == nil && n > maxUserMessageBytes && shouldAttachPrompt(len(promptText)) {
		name := attachmentPromptName(messageID)
		att, err := uploadAttachment(ctx, sess, threadID, name, attachmentMimeType, []byte(promptText))
		if err != nil {
			log.Printf("user_message attachment unavailable thread=%s bytes=%d: %v", threadID, len(promptText), err)
		} else if att.Path != "" {
			attachments = append(attachments, attachmentMeta("file", att))
			payload["text"] = relayPrompt(sysText, attachmentShortText(att.Name))
			log.Printf("user_message attachment thread=%s bytes=%d name=%s id=%s path=%s",
				threadID, att.Size, att.Name, att.ID, att.Path)
		}
	}
	return attachments
}

func fitUserMessage(payload map[string]any) error {
	wrap := func() ([]byte, error) {
		return json.Marshal(map[string]any{"type": "user_message", "payload": payload})
	}
	body, err := wrap()
	if err != nil {
		return err
	}
	if len(body) <= maxUserMessageBytes {
		return nil
	}
	original := len(body)
	text, _ := payload["text"].(string)

	if len(text) > 4096 {
		payload["text"] = shrinkPreservingBridge(text, func(s string) ([]byte, error) {
			payload["text"] = s
			return wrap()
		})
		if body, err = wrap(); err != nil {
			return err
		}
	}

	text, _ = payload["text"].(string)
	if len(body) > maxUserMessageBytes && text != "" {
		payload["text"] = shrinkPreservingBridge(text, func(s string) ([]byte, error) {
			payload["text"] = s
			return wrap()
		})
		if body, err = wrap(); err != nil {
			return err
		}
	}

	if len(body) > maxUserMessageBytes {
		return fmt.Errorf("%w: %d bytes after trimming the prompt", ErrUserMessageTooLarge, len(body))
	}
	log.Printf("user_message trimmed %d -> %d bytes (limit %d)", original, len(body), maxUserMessageBytes)
	return nil
}

func shrinkPreservingBridge(s string, wrap func(string) ([]byte, error)) string {
	const openTag = "<caller_tool_interface>"
	const closeTag = "</caller_tool_interface>"
	closeIdx := strings.LastIndex(s, closeTag)
	if closeIdx < 0 {
		return shrinkToLimit(s, wrap, textTrimMarker)
	}
	start := strings.LastIndex(s[:closeIdx], openTag)
	if start < 0 {
		return shrinkToLimit(s, wrap, textTrimMarker)
	}
	end := closeIdx + len(closeTag)
	bridge := s[start:end]
	prefix := s[:start]
	suffix := s[end:]

	out := s
	for range 6 {
		body, err := wrap(out)
		if err != nil || len(body) <= maxUserMessageBytes {
			return out
		}
		over := len(body) - maxUserMessageBytes
		if len(suffix) > 512 {
			nextSuffix := shrinkMiddleWithMinKeep(suffix, over, textTrimMarker, 512)
			if nextSuffix != suffix {
				suffix = nextSuffix
				out = prefix + bridge + suffix
				continue
			}
		}
		if len(prefix) > 256 {
			nextPrefix := shrinkMiddleWithMinKeep(prefix, over, textTrimMarker, 256)
			if nextPrefix != prefix {
				prefix = nextPrefix
				out = prefix + bridge + suffix
				continue
			}
		}
		return out
	}
	return out
}

const textTrimMarker = "\n\n[earlier conversation trimmed to fit the upstream 64 KB frame limit]\n\n"

// shrinkToLimit removes bytes from the middle of s until wrap(s) fits. It
// preserves the beginning and the end, so recent context and trailing
// authority notices survive.
func shrinkToLimit(s string, wrap func(string) ([]byte, error), marker string) string {
	out := s
	for range 6 {
		body, err := wrap(out)
		if err != nil || len(body) <= maxUserMessageBytes {
			return out
		}
		over := len(body) - maxUserMessageBytes
		next := shrinkMiddle(out, over, marker)
		if next == out {
			return out
		}
		out = next
	}
	return out
}

func shrinkMiddle(s string, remove int, marker string) string {
	return shrinkMiddleWithMinKeep(s, remove, marker, 4096)
}

func shrinkMiddleWithMinKeep(s string, remove int, marker string, minKeep int) string {
	target := len(s) - remove - len(marker)
	if target < minKeep {
		target = minKeep
	}
	if target >= len(s) {
		return s
	}
	head := target / 4
	if head > len(s) {
		head = len(s)
	}
	for head > 0 && !utf8.RuneStart(s[head]) {
		head--
	}
	tailStart := len(s) - (target - head)
	if tailStart < head {
		tailStart = head
	}
	for tailStart < len(s) && !utf8.RuneStart(s[tailStart]) {
		tailStart++
	}
	return s[:head] + marker + s[tailStart:]
}

func titleFor(prompt string) string {
	clean := strings.Join(strings.Fields(prompt), " ")
	if len(clean) > 60 {
		clean = clean[:60] + "…"
	}
	if clean == "" {
		clean = "New Conversation"
	}
	return clean
}
