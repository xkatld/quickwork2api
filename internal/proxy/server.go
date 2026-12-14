package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"quickwork-openai/internal/accounts"
	"quickwork-openai/internal/admin"
	"quickwork-openai/internal/config"
	"quickwork-openai/internal/store"
)

type Server struct {
	cfg      *config.Config
	accounts *accounts.Manager
	store    *store.Store
	tokens   *APIKeyAuth
	upstream *Upstream
	sessions *conversationStore
	admin    http.Handler
}

func NewServer(cfg *config.Config, mgr *accounts.Manager) *Server {
	return NewServerWithStore(cfg, mgr, nil)
}

func NewServerWithStore(cfg *config.Config, mgr *accounts.Manager, st *store.Store) *Server {
	s := &Server{
		cfg:      cfg,
		accounts: mgr,
		store:    st,
		tokens:   NewAPIKeyAuthWithStore(cfg.APIKeys, st),
		upstream: NewUpstream(cfg),
		sessions: newConversationStore(cfg.SessionTTL.Duration(), 256),
	}
	if st != nil && cfg.Admin.Enabled {
		h := admin.NewHandler(cfg, st, mgr)
		h.DebugChat = s.debug_chat
		s.admin = h
	}
	return s
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/v1/models", s.handleModels)
	mux.HandleFunc("/v1/chat/completions", s.handleChat)
	corsHandler := s.withCORS(mux)
	if s.admin == nil {
		return corsHandler
	}
	root := http.NewServeMux()
	root.Handle("/admin", s.admin)
	root.Handle("/admin/", s.admin)
	root.Handle("/", corsHandler)
	return root
}

func (s *Server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Api-Key, X-Thread-Id, X-Conversation-Id, X-Quickwork-Keepalive")
		w.Header().Set("Access-Control-Expose-Headers", "X-Request-Id")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "service": "quickwork-openai"})
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET required")
		return
	}
	if !s.tokens.Allowed(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid_api_key", "invalid proxy API key")
		return
	}
	created := time.Now().Unix()
	data := make([]map[string]any, 0, len(s.cfg.Models))
	for _, id := range s.cfg.Models {
		data = append(data, map[string]any{
			"id":       id,
			"object":   "model",
			"created":  created,
			"owned_by": "quickwork",
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	if !s.tokens.Allowed(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid_api_key", "invalid proxy API key")
		return
	}

	var req ChatRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<20))
	if err := dec.Decode(&req); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid JSON body: "+err.Error())
		return
	}
	if req.N > 1 {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "n > 1 is not supported")
		return
	}

	prompt, err := formatPrompt(req.Messages)
	if err != nil {
		code := "invalid_request_error"
		if errors.Is(err, ErrImageUpload) {
			code = "image_upload_error"
		}
		writeOpenAIError(w, http.StatusBadRequest, code, err.Error())
		return
	}
	model := s.mapModel(req.Model)
	allowedTools := requestedToolNames(&req)
	choiceMode, choiceName := parseToolChoice(req.ToolChoice)
	if choiceMode == "function" && choiceName != "" {
		allowedTools[choiceName] = true
	}
	parallelTools := true
	if req.ParallelToolCalls != nil {
		parallelTools = *req.ParallelToolCalls
	}
	bridgePrompt := buildToolBridgePrompt(&req, choiceMode, choiceName, parallelTools)
	bridgeActive := bridgePrompt != ""
	systemPromptText := systemPrompt(req.Messages, bridgePrompt)
	instructions := ""
	if bridgeActive || hasCallerInstructions(req.Messages) {
		instructions = systemPromptText
	}
	toolSig := toolSignature(bridgeActive, allowedTools)

	debug := debug_from(r.Context())
	startedAt := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout.Duration())
	defer cancel()
	ctx, cancelFirst := context.WithCancelCause(ctx)
	firstTimer := time.AfterFunc(firstOutputLimit, func() { cancelFirst(errFirstOutputTimeout) })
	defer firstTimer.Stop()
	id := "chatcmpl-" + strings.ReplaceAll(uuid(), "-", "")
	if debug != nil {
		id = debug.id
	}
	w.Header().Set("X-Request-Id", id)
	conv := &conversation{}
	reuse := s.cfg.SessionReuse && debug == nil
	if reuse {
		cached, err := s.sessions.acquire(ctx, conversationKey(r, &req, systemPromptText, bridgeActive, allowedTools))
		if err != nil {
			log.Printf("chat %s queue ended model=%s elapsed=%s error=%v", id, model, time.Since(startedAt), context.Cause(ctx))
			if context.Cause(ctx) == errFirstOutputTimeout {
				writeOpenAIError(w, http.StatusGatewayTimeout, "upstream_timeout", errFirstOutputTimeout.Error())
			} else if r.Context().Err() == nil {
				writeOpenAIError(w, http.StatusGatewayTimeout, "session_timeout", "timed out waiting for conversation")
			}
			return
		}
		if cached == nil {
			reuse = false
		} else {
			conv = cached
			defer s.sessions.release(conv)
		}
	}
	queueTime := time.Since(startedAt)

	fullImages, err := extractImages(req.Messages)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "image_upload_error", err.Error())
		return
	}
	images := fullImages
	resume := false
	promptText := prompt
	if reuse && conv.systemPrompt == systemPromptText && conv.toolSignature == toolSig {
		if delta, ok := conv.delta(req.Messages); ok {
			offset := countMessageImages(conv.messages)
			if deltaPrompt, err := formatPromptFrom(delta, offset); err == nil && hasVisibleText(deltaPrompt) {
				if deltaImages, imgErr := extractImagesFrom(delta, offset); imgErr == nil {
					promptText = deltaPrompt
					images = deltaImages
					resume = true
				}
			}
		}
	}

	threadID := strings.TrimSpace(r.Header.Get("X-Thread-Id"))
	if debug != nil {
		threadID = ""
	}
	created := time.Now().Unix()
	in := ChatInput{
		Prompt:        promptText,
		Model:         model,
		ThreadID:      threadID,
		Title:         titleFor(lastUserText(req.Messages)),
		SystemPrompt:  instructions,
		ChatAgentID:   s.cfg.ChatAgentID,
		CreateSession: true,
		DeleteSession: !reuse && !s.cfg.KeepSessions,
		Images:        images,
		BridgeActive:  bridgeActive,
		AllowedTools:  allowedTools,
	}
	if resume {
		in.ThreadID = conv.threadID
		in.CreateSession = false
	}

	requestedModel := strings.TrimSpace(req.Model)
	if requestedModel == "" {
		requestedModel = "(default)"
	}
	log.Printf("chat %s start model=%q upstream_model=%s stream=%t messages=%d prompt_chars=%d system_chars=%d reuse=%t queue=%s timeout=%s",
		id, requestedModel, model, req.Stream, len(req.Messages), len(promptText), len(systemPromptText), resume, queueTime.Round(time.Millisecond), s.cfg.RequestTimeout.Duration())

	resetToFullSession := func() {
		conv.reset()
		resume = false
		in.ThreadID = ""
		in.CreateSession = true
		in.Prompt = prompt
		in.Images = fullImages
	}

	pinned := int64(0)
	if resume {
		pinned = conv.accountID
	}
	_, ok := w.(http.Flusher)
	if req.Stream && !ok {
		writeOpenAIError(w, http.StatusInternalServerError, "streaming_unavailable", "response writer does not support flushing")
		return
	}
	controller := http.NewResponseController(w)
	var writeMu sync.Mutex
	jsonHeartbeat := !req.Stream && debug == nil && ok && r.Header.Get("X-Quickwork-Keepalive") == "1"
	lastWrite := time.Now()
	started := false
	write_failed := false
	write_frame := func(prefix string, body []byte) {
		if write_failed || r.Context().Err() != nil {
			return
		}
		_, err := fmt.Fprintf(w, "%s%s\n\n", prefix, body)
		if err == nil {
			err = controller.Flush()
		}
		if err != nil {
			write_failed = true
			cancel()
		}
		lastWrite = time.Now()
	}
	committed := false
	commit := func() {
		if committed {
			return
		}
		committed = true
		if jsonHeartbeat {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
		} else {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		}
		w.Header().Set("Cache-Control", "no-cache, no-transform")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")
		if threadID != "" {
			w.Header().Set("X-Thread-Id", threadID)
		}
		w.WriteHeader(http.StatusOK)
	}
	write_data := func(body []byte) {
		writeMu.Lock()
		defer writeMu.Unlock()
		commit()
		write_frame("data: ", body)
	}
	writeRaw := func(payload map[string]any) {
		body, _ := json.Marshal(payload)
		write_data(body)
	}
	stop_waiting := func() {}
	if req.Stream || jsonHeartbeat {
		stop_waiting = wait_heartbeat(ctx, func() {
			writeMu.Lock()
			defer writeMu.Unlock()
			if time.Since(lastWrite) < 5*time.Second {
				return
			}
			if debug != nil {
				_ = debug.event("heartbeat", []byte("{}"))
				return
			}
			commit()
			if jsonHeartbeat {
				write_frame("", nil)
			} else {
				write_frame(": ", []byte("keep-alive"))
			}
		})
		defer stop_waiting()
	}
	ensureStarted := func() {
		if started {
			return
		}
		started = true
		writeRaw(map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   model,
			"choices": []map[string]any{{
				"index":         0,
				"delta":         map[string]any{"role": "assistant"},
				"finish_reason": nil,
			}},
		})
	}
	writePayload := func(payload map[string]any) {
		ensureStarted()
		writeRaw(payload)
	}
	writeChunk := func(delta map[string]any, finish any) {
		writePayload(map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   model,
			"choices": []map[string]any{{
				"index":         0,
				"delta":         delta,
				"finish_reason": finish,
			}},
		})
	}

	var res ChatResult
	var text string
	var outTools []ToolCall
	run := func(sess *Session) (bool, error) {
		stream_filter := newStreamToolFilter()
		var buffer streamBuffer
		buffer.emit = func(delta string) {
			firstTimer.Stop()
			if req.Stream && ctx.Err() == nil {
				writeChunk(map[string]any{"content": delta}, nil)
				if debug != nil && ctx.Err() == nil {
					debug.record_sent(len(delta))
				}
			}
		}
		emit := func(ev StreamEvent) error {
			if ev.Type == "text" && (req.Stream || !buffer.started) {
				buffer.push(stream_filter.push(ev.Text))
			}
			return ctx.Err()
		}
		var attempt_err error
		res, attempt_err = s.upstream.Chat(ctx, sess, in, emit)
		if attempt_err == nil && (req.Stream || !buffer.started) {
			buffer.push(stream_filter.flush())
		}
		if attempt_err != nil {
			return started, attempt_err
		}
		if bridgeActive {
			var replies []ToolCallReply
			var truncated bool
			text, replies, truncated = parseClientToolCallsWithState(res.Text, allowedTools)
			if len(replies) == 0 {
				replies = nativeToolReplies(res.ToolCalls, allowedTools)
			}
			outTools = replyToolCalls(limitToolReplies(replies, choiceMode, choiceName, parallelTools))
			if len(outTools) == 0 && (truncated || req.Stream && stream_filter.truncated) {
				return started, errors.New("upstream tool call truncated")
			}
		} else if !req.Stream {
			text = stripToolTags(res.Text)
		}
		if !started && len(outTools) == 0 && (req.Stream || !hasVisibleText(text)) {
			return false, ErrEmptyResponse
		}
		firstTimer.Stop()
		return started, nil
	}
	usedAccount, attempts, lastErr := s.run_chat(ctx, id, pinned, &in, resetToFullSession, run)
	firstTimer.Stop()
	if context.Cause(ctx) == errFirstOutputTimeout {
		lastErr = errFirstOutputTimeout
	}
	stop_waiting()
	writeResult := func(status int, payload any) {
		if committed {
			_ = json.NewEncoder(w).Encode(payload)
		} else {
			writeJSON(w, status, payload)
		}
	}
	if lastErr != nil {
		debug.problem("failed", attempts, lastErr, STOP)
		conv.reset()
		switch {
		case r.Context().Err() != nil:
			log.Printf("chat %s downstream_closed elapsed=%s attempts=%d", id, time.Since(startedAt), attempts)
			return
		case write_failed:
			log.Printf("chat %s downstream_write_failed elapsed=%s attempts=%d", id, time.Since(startedAt), attempts)
			return
		case ctx.Err() == context.DeadlineExceeded:
			log.Printf("chat %s request_timeout elapsed=%s attempts=%d", id, time.Since(startedAt), attempts)
		}
		if !committed || !req.Stream {
			status, code := chat_error_status(lastErr)
			logChatDone(id, startedAt, in, usedAccount, attempts, "failed", "", res.Usage, 0, lastErr)
			writeResult(status, errorBody(code, lastErr.Error()))
			return
		}
		logChatDone(id, startedAt, in, usedAccount, attempts, "failed", "", res.Usage, 0, lastErr)
		_, code := chat_error_status(lastErr)
		write_data_body, _ := json.Marshal(errorBody(code, lastErr.Error()))
		write_data(write_data_body)
		write_data([]byte("[DONE]"))
		return
	}
	if reuse && res.ThreadID != "" {
		conv.threadID = res.ThreadID
		conv.accountID = usedAccount.ID
		conv.messages = append([]Message(nil), req.Messages...)
		conv.systemPrompt = systemPromptText
		conv.toolSignature = toolSig
	}
	finish := "stop"
	if len(outTools) > 0 {
		finish = "tool_calls"
	}
	if !req.Stream {
		message := map[string]any{"role": "assistant", "content": nil}
		if hasVisibleText(text) {
			message["content"] = text
		}
		if len(outTools) > 0 {
			message["tool_calls"] = outTools
		}
		logChatDone(id, startedAt, in, usedAccount, attempts, "ok", finish, res.Usage, len(outTools), nil)
		writeResult(http.StatusOK, map[string]any{
			"id": id, "object": "chat.completion", "created": created, "model": model,
			"choices": []map[string]any{{"index": 0, "message": message, "finish_reason": finish}},
			"usage":   usageMap(res.Usage),
		})
		return
	}
	for i, tc := range outTools {
		writeChunk(map[string]any{"tool_calls": []map[string]any{{
			"index": i,
			"id":    tc.ID,
			"type":  "function",
			"function": map[string]any{
				"name":      tc.Function.Name,
				"arguments": tc.Function.Arguments,
			},
		}}}, nil)
	}
	writeChunk(map[string]any{}, finish)
	logChatDone(id, startedAt, in, usedAccount, attempts, "ok", finish, res.Usage, len(outTools), nil)
	if req.StreamOptions != nil && req.StreamOptions.IncludeUsage {
		writePayload(map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   model,
			"choices": []any{},
			"usage":   usageMap(res.Usage),
		})
	}
	write_data([]byte("[DONE]"))
}

// accountLogLabel identifies an account in request logs without exposing
// tokens. Format: id:provider:email.
func accountLogLabel(a *store.Account) string {
	if a == nil {
		return "none"
	}
	name := strings.TrimSpace(a.Email)
	if name == "" {
		name = strings.TrimSpace(a.DisplayName)
	}
	if name == "" {
		name = "-"
	}
	return fmt.Sprintf("%d:%s:%s", a.ID, a.Provider, name)
}

// logChatDone emits one completion line per chat request with the outcome,
// selected account, mapped model, token usage, finish reason, and error.
func logChatDone(id string, startedAt time.Time, in ChatInput, acct *store.Account, attempts int, status, finish string, u Usage, toolCalls int, err error) {
	if finish == "" {
		finish = "-"
	}
	line := fmt.Sprintf("chat %s done status=%s account=%s model=%s attempts=%d elapsed=%s tokens{prompt=%d completion=%d total=%d cache_read=%d cache_write=%d} finish=%s tool_calls=%d",
		id, status, accountLogLabel(acct), in.Model, attempts, time.Since(startedAt).Round(time.Millisecond),
		u.PromptTokens, u.CompletionTokens, u.TotalTokens, u.CacheReadTokens, u.CacheWriteTokens, finish, toolCalls)
	if err != nil {
		log.Printf("%s error=%v", line, err)
		return
	}
	log.Print(line)
}

func (s *Server) mapModel(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	m = strings.TrimPrefix(m, "quickwork/")
	m = strings.TrimPrefix(m, "qw-")
	switch m {
	case "smart", "fast", "balanced", "auto":
		return m
	case "":
		return s.cfg.DefaultModel
	default:
		log.Printf("unknown model %q, using %s", model, s.cfg.DefaultModel)
		return s.cfg.DefaultModel
	}
}

func usageMap(u Usage) map[string]any {
	completion := u.CompletionTokens
	total := u.TotalTokens
	if total == 0 {
		total = u.PromptTokens + u.CacheReadTokens + u.CacheWriteTokens + completion
	}
	prompt := total - completion
	if prompt < 0 {
		prompt = u.PromptTokens + u.CacheReadTokens + u.CacheWriteTokens
	}
	m := map[string]any{
		"prompt_tokens":     prompt,
		"completion_tokens": completion,
		"total_tokens":      total,
	}
	if u.CacheReadTokens > 0 {
		m["prompt_tokens_details"] = map[string]any{"cached_tokens": u.CacheReadTokens}
	}
	return m
}

func unauthorizedToolCorrectionPrompt(allowedTools map[string]bool) string {
	names := sortedAllowedToolNames(allowedTools)
	if len(names) == 0 {
		return "Correction: do not invoke any built-in or platform tools. Reply using plain text only."
	}
	return "Correction: a previous attempt tried to invoke an unavailable built-in tool. Use ONLY these declared client tools via <client_tool_call> markers: " + strings.Join(names, ", ") + ". Do not invoke any other tools."
}

func appendCorrectionPrompt(base, correction string) string {
	if strings.TrimSpace(base) == "" {
		return correction
	}
	return base + "\n\n" + correction
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeOpenAIError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorBody(code, message))
}

func errorBody(code, message string) map[string]any {
	return map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    code,
			"code":    code,
		},
	}
}
