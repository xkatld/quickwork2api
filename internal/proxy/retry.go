package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"

	"github.com/gorilla/websocket"

	"quickwork-openai/internal/accounts"
	"quickwork-openai/internal/store"
)

var ErrEmptyResponse = errors.New("upstream returned no visible text or tool calls")

type UpstreamError struct {
	StatusCode int
	Code       string
	Err        error
}

func (e *UpstreamError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return fmt.Sprintf("upstream error %d: %s", e.StatusCode, e.Code)
}

func (e *UpstreamError) Unwrap() error { return e.Err }

func event_error(kind string, frame, payload json.RawMessage) error {
	var code, message string
	var status int
	for _, raw := range []json.RawMessage{frame, payload} {
		var detail struct {
			Code       string          `json:"code"`
			ErrorCode  string          `json:"error_code"`
			Status     int             `json:"status"`
			StatusCode int             `json:"status_code"`
			Message    string          `json:"message"`
			Error      json.RawMessage `json:"error"`
		}
		_ = json.Unmarshal(raw, &detail)
		if code == "" {
			code = detail.Code
			if code == "" {
				code = detail.ErrorCode
			}
		}
		if status == 0 {
			status = detail.StatusCode
			if status == 0 {
				status = detail.Status
			}
		}
		if message == "" {
			message = detail.Message
			if message == "" {
				_ = json.Unmarshal(detail.Error, &message)
			}
		}
	}
	if code == "" {
		code = kind
	}
	return &UpstreamError{StatusCode: status, Code: code, Err: fmt.Errorf("upstream %s [%s]: %s", kind, code, errorText(payload, message, code))}
}

type RetryAction int

const (
	STOP RetryAction = iota
	TEMPORARY
	REFRESH
	NEXT_ACCOUNT
	NEW_SESSION
	INVALID_REQUEST
	CORRECT_TOOL
)

var normalize_code = strings.NewReplacer("_", "", "-", "", ".", "", " ", "")

func retry_action(err error) RetryAction {
	switch {
	case err == nil, errors.Is(err, context.Canceled), errors.Is(err, ErrImageUpload), errors.Is(err, ErrUserMessageTooLarge):
		return STOP
	case errors.Is(err, ErrEmptyResponse):
		return TEMPORARY
	case errors.Is(err, ErrUnauthorizedNativeTool):
		return CORRECT_TOOL
	}
	var upstream *UpstreamError
	if errors.As(err, &upstream) {
		code := normalize_code.Replace(strings.ToLower(strings.TrimSpace(upstream.Code)))
		switch strings.TrimSuffix(code, "exception") {
		case "expiredtoken", "tokenexpired", "invalidtoken", "invalidaccesstoken", "accesstokenexpired", "idtokenexpired", "unauthorized", "unauthenticated", "notauthenticated", "authenticationfailed":
			return REFRESH
		case "accessdenied", "forbidden", "permissiondenied", "insufficientcredits", "insufficientquota", "quotaexceeded", "resourceexhausted", "creditsexhausted", "subscriptionrequired", "paymentrequired":
			return NEXT_ACCOUNT
		case "sessionnotfound", "threadnotfound", "conversationnotfound", "invalidsession", "sessionexpired", "invalidthread", "threadexpired", "sessiondoesnotexist":
			return NEW_SESSION
		case "validation", "validationerror", "invalidargument", "invalidrequest", "invalidrequesterror", "badrequest", "malformedrequest", "prompttoolarge", "messagetoolarge", "requesttoolarge", "contextlengthexceeded":
			return INVALID_REQUEST
		case "throttling", "throttled", "toomanyrequests", "ratelimitexceeded", "ratelimited", "serviceunavailable", "unavailable", "internalservererror", "internalerror", "timeout", "requesttimeout", "gatewaytimeout", "upstreamtimeout", "overloaded", "serverbusy", "temporarilyunavailable":
			return TEMPORARY
		}
		switch upstream.StatusCode {
		case 401:
			return REFRESH
		case 402, 403:
			return NEXT_ACCOUNT
		case 400, 413, 415, 422:
			return INVALID_REQUEST
		case 408, 429:
			return TEMPORARY
		}
		if upstream.StatusCode >= 500 && upstream.StatusCode < 600 {
			return TEMPORARY
		}
		if upstream.StatusCode != 0 {
			return STOP
		}
	}
	var network net.Error
	var closed *websocket.CloseError
	if errors.As(err, &network) && network.Timeout() ||
		errors.As(err, &closed) && websocket.IsCloseError(closed, websocket.CloseAbnormalClosure, websocket.CloseGoingAway, websocket.CloseInternalServerErr, websocket.CloseServiceRestart, websocket.CloseTryAgainLater) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.EPIPE) {
		return TEMPORARY
	}
	return STOP
}

func chat_error_status(err error) (int, string) {
	switch {
	case errors.Is(err, accounts.ErrNoAccounts):
		return http.StatusUnauthorized, "upstream_session_unavailable"
	case errors.Is(err, ErrUserMessageTooLarge):
		return http.StatusBadRequest, "request_too_large"
	case errors.Is(err, ErrImageUpload):
		return http.StatusBadRequest, "image_upload_error"
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout, "upstream_timeout"
	case retry_action(err) == INVALID_REQUEST:
		return http.StatusBadRequest, "invalid_request_error"
	default:
		return http.StatusBadGateway, "upstream_error"
	}
}

func retry_delay(ctx context.Context, attempt int) error {
	delay := min(200*time.Millisecond<<min(attempt-1, 4), 2*time.Second)
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (s *Server) run_chat(ctx context.Context, id string, pinned int64, in *ChatInput, reset func(), run func(*Session) (bool, error)) (*store.Account, int, error) {
	limit := max(1, s.cfg.MaxAttempts)
	debug := debug_from(ctx)
	excluded := make(map[int64]bool)
	tried := make(map[int64]bool)
	refreshed := make(map[int64]bool)
	corrected := false
	var last, next *store.Account
	var failure error
	attempts := 0
	for attempts < limit {
		if err := ctx.Err(); err != nil {
			return last, attempts, err
		}
		account := next
		next = nil
		if pinned != 0 {
			var err error
			account, err = s.accounts.NextPinned(ctx, pinned)
			if err != nil {
				excluded[pinned] = true
				reset()
			}
			pinned = 0
		}
		if account == nil {
			var err error
			account, err = s.accounts.NextEligible(ctx, excluded, tried)
			if err != nil {
				if failure == nil || ctx.Err() != nil {
					failure = err
				}
				break
			}
		}
		debug.trace(debugEvent{Stage: "account", Attempt: attempts + 1, AccountID: account.ID, ProxyID: account.ProxyID})
		sess := SessionFromAccount(account, s.cfg)
		proxy, err := s.accounts.ResolveProxyURL(ctx, account.ProxyID)
		code := "proxy_error"
		if err == nil {
			err = sess.validate()
			code = "invalid_session"
		}
		if err != nil {
			debug.trace(debugEvent{Stage: "retry", Attempt: attempts + 1, Code: code, Action: "next_account"})
			s.accounts.ReportFailure(ctx, account.ID, err)
			excluded[account.ID] = true
			failure = err
			reset()
			continue
		}
		sess.ProxyURL = proxy
		last = account
		tried[account.ID] = true
		attempts++
		started, err := run(sess)
		if ctx.Err() != nil {
			return last, attempts, ctx.Err()
		}
		if err == nil {
			if account.LastError != "" {
				s.accounts.ReportSuccess(ctx, account.ID)
			}
			return last, attempts, nil
		}
		failure = err
		action := retry_action(err)
		log.Printf("chat %s attempt=%d/%d account=%d started=%t error=%v", id, attempts, limit, account.ID, started, err)
		if action != CORRECT_TOOL && action != INVALID_REQUEST && !errors.Is(err, ErrUserMessageTooLarge) && !errors.Is(err, ErrImageUpload) {
			s.accounts.ReportFailure(ctx, account.ID, err)
			account.LastError = err.Error()
		}
		if started || attempts == limit || action == STOP || action == INVALID_REQUEST || action == CORRECT_TOOL && corrected {
			break
		}
		if action == REFRESH && refreshed[account.ID] || action == NEW_SESSION && in.CreateSession {
			action = NEXT_ACCOUNT
		}
		debug.problem("retry", attempts, err, action)
		switch action {
		case TEMPORARY:
			if err := retry_delay(ctx, attempts); err != nil {
				return last, attempts, err
			}
		case REFRESH:
			refreshed[account.ID] = true
			next, err = s.accounts.RefreshRejected(ctx, account)
			if err == nil {
				debug.trace(debugEvent{Stage: "refresh", Attempt: attempts})
				continue
			}
			debug.trace(debugEvent{Stage: "refresh", Attempt: attempts, Code: "refresh_failed"})
			excluded[account.ID] = true
		case NEW_SESSION:
			next = account
		case NEXT_ACCOUNT:
			excluded[account.ID] = true
		case CORRECT_TOOL:
			corrected = true
			in.SystemPrompt = appendCorrectionPrompt(in.SystemPrompt, unauthorizedToolCorrectionPrompt(in.AllowedTools))
			next = account
		default:
			return last, attempts, err
		}
		reset()
		debug.trace(debugEvent{Stage: "reset", Attempt: attempts})
	}
	return last, attempts, failure
}
