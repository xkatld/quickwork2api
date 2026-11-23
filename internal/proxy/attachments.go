package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"quickwork-openai/internal/netproxy"
)

const (
	attachmentPromptPrefix  = "prompt-"
	attachmentContextPrefix = "context-"
	attachmentPromptSuffix  = ".txt"
	attachmentMimeType      = "text/plain"
	attachmentMinPromptSize = 8 * 1024
	maxImageAttachmentBytes = 20 << 20
	attachmentPollInterval  = 1500 * time.Millisecond
	attachmentPollAttempts  = 60
)

var ErrImageUpload = errors.New("image attachment upload failed")

// attachmentError marks a failure in the out-of-band path that should fall
// back to the normal frame-trimming behavior instead of failing the request.
type attachmentError struct{ err error }

func (e *attachmentError) Error() string { return e.err.Error() }
func (e *attachmentError) Unwrap() error { return e.err }

func attachErr(format string, args ...any) error {
	return &attachmentError{err: fmt.Errorf(format, args...)}
}

type attachmentRef struct {
	ID       string
	Path     string
	Name     string
	MimeType string
	Size     int
}

func attachmentFileName(prefix, messageID string) string {
	suffix := strings.ReplaceAll(messageID, "-", "")
	if len(suffix) > 8 {
		suffix = suffix[:8]
	}
	if suffix == "" {
		suffix = "00000000"
	}
	return prefix + suffix + attachmentPromptSuffix
}

func attachmentPromptName(messageID string) string {
	return attachmentFileName(attachmentPromptPrefix, messageID)
}

func attachmentContextName(messageID string) string {
	return attachmentFileName(attachmentContextPrefix, messageID)
}

func attachmentMeta(kind string, att attachmentRef) map[string]any {
	mimeType := att.MimeType
	if strings.TrimSpace(mimeType) == "" {
		mimeType = attachmentMimeType
	}
	meta := map[string]any{
		"type":     kind,
		"name":     att.Name,
		"size":     att.Size,
		"mimeType": mimeType,
		"path":     att.Path,
	}
	if att.ID != "" {
		meta["attachmentId"] = att.ID
	}
	return meta
}

func attachmentShortText(name string) string {
	return "The user's full message for this turn is in the attached file " + name + ". Read it and respond to it."
}

func attachmentContextShortText(name string) string {
	return "Background workspace instructions for this turn are in the attached file " + name + ". Read and apply them."
}

// userMessageBytes returns the wire size of one user_message frame. The
// upstream limit is checked against the reassembled inner JSON, not the
// WebSocket envelope.
func userMessageBytes(payload map[string]any) (int, error) {
	body, err := json.Marshal(map[string]any{"type": "user_message", "payload": payload})
	if err != nil {
		return 0, err
	}
	return len(body), nil
}

// shouldAttachPrompt reports whether the prompt is large enough to justify an
// out-of-band upload. Even when the caller's system prompt alone is oversized,
// uploading the prompt is still worthwhile: the short reference leaves more
// room for the system prompt before fitUserMessage has to trim it.
func shouldAttachPrompt(promptSize int) bool {
	return promptSize >= attachmentMinPromptSize
}

func uploadPromptAttachment(ctx context.Context, sess *Session, threadID, name string, data []byte) (attachmentRef, error) {
	return uploadAttachment(ctx, sess, threadID, name, attachmentMimeType, data)
}

func uploadAttachment(ctx context.Context, sess *Session, threadID, name, mimeType string, data []byte) (attachmentRef, error) {
	mimeType = strings.TrimSpace(mimeType)
	if mimeType == "" {
		mimeType = attachmentMimeType
	}
	ref := attachmentRef{Name: name, MimeType: mimeType, Size: len(data)}
	if sess == nil {
		return ref, attachErr("attachment upload: no session")
	}
	base, err := tenantBase(sess.TenantURL)
	if err != nil {
		return ref, err
	}
	token := sess.jwt()
	if token == "" {
		return ref, attachErr("attachment upload: no jwt")
	}
	if len(data) == 0 {
		return ref, attachErr("attachment upload: empty data")
	}
	client, err := netproxy.HTTPClient(sess.ProxyURL, 2*time.Minute)
	if err != nil {
		return ref, attachErr("attachment proxy client: %s", sanitizeErrorText(err, "", sess.ProxyURL))
	}
	ref, err = uploadAttachmentStep1(ctx, client, base, token, ref, data, sess.ProxyURL)
	if err != nil {
		return ref, err
	}

	if ref.ID != "" {
		if err := waitAttachmentDLP(ctx, client, base, token, ref.ID, sess.ProxyURL); err != nil {
			return ref, err
		}
	}
	if ref.Path != "" {
		return ref, nil
	}

	path, err := deliverAttachment(ctx, client, base, token, threadID, ref.ID, sess.ProxyURL)
	if err != nil {
		return ref, err
	}
	ref.Path = path
	return ref, nil
}

func uploadAttachmentStep1(ctx context.Context, client *http.Client, base, token string, ref attachmentRef, data []byte, proxyURL string) (attachmentRef, error) {
	q := url.Values{}
	q.Set("name", ref.Name)
	q.Set("contentType", ref.MimeType)
	q.Set("contentLength", strconv.Itoa(len(data)))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		base+"/integration/quick-work/upload-attachment?"+q.Encode(), bytes.NewReader(data))
	if err != nil {
		return ref, attachErr("attachment upload request: %s", sanitizeErrorText(err, "", proxyURL))
	}
	setAttachmentHeaders(req, token)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := client.Do(req)
	if err != nil {
		return ref, attachErr("attachment upload: %s", sanitizeErrorText(err, "", proxyURL))
	}
	body, readErr := readLimited(resp.Body, 1<<20)
	resp.Body.Close()
	if readErr != nil {
		return ref, attachErr("attachment upload read: %s", sanitizeErrorText(readErr, "", proxyURL))
	}
	if resp.StatusCode >= 400 {
		return ref, attachErr("attachment upload HTTP %d: %s", resp.StatusCode, snippet(body))
	}
	var up struct {
		AttachmentID string      `json:"attachmentId"`
		Path         string      `json:"path"`
		Files        []pathEntry `json:"files"`
	}
	if err := json.Unmarshal(body, &up); err != nil {
		return ref, attachErr("attachment upload decode: %v", err)
	}
	ref.ID = strings.TrimSpace(up.AttachmentID)
	ref.Path = firstPath(up.Path, up.Files)
	if ref.ID == "" && ref.Path == "" {
		return ref, attachErr("attachment upload returned no attachment id or path")
	}
	return ref, nil
}

func sanitizeURLForError(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "[invalid-url]"
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func redactSecretsInText(msg string, rawURLs ...string) string {
	for _, raw := range rawURLs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		safe := sanitizeURLForError(raw)
		msg = strings.ReplaceAll(msg, raw, safe)
		if u, err := url.Parse(raw); err == nil {
			msg = strings.ReplaceAll(msg, u.Redacted(), safe)
			if u.User != nil {
				if pass, ok := u.User.Password(); ok && pass != "" {
					msg = strings.ReplaceAll(msg, pass, "***")
				}
				if user := u.User.Username(); user != "" {
					msg = strings.ReplaceAll(msg, user+":***@", "")
				}
				msg = strings.ReplaceAll(msg, u.User.String()+"@", "")
			}
			if u.RawQuery != "" {
				msg = strings.ReplaceAll(msg, "?"+u.RawQuery, "")
			}
		}
	}
	return msg
}

func sanitizeErrorText(err error, rawURL, proxyURL string) string {
	if err == nil {
		return ""
	}
	return redactSecretsInText(err.Error(), rawURL, proxyURL)
}

func detectImageMime(data []byte, declaredMime string) (string, bool) {
	if len(data) == 0 {
		return "", false
	}
	declared := strings.ToLower(strings.TrimSpace(strings.Split(declaredMime, ";")[0]))
	detected := strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(data), ";")[0]))
	if strings.HasPrefix(detected, "image/") {
		return detected, true
	}
	if len(data) >= 4 && ((data[0] == 'I' && data[1] == 'I' && data[2] == 42 && data[3] == 0) ||
		(data[0] == 'M' && data[1] == 'M' && data[2] == 0 && data[3] == 42)) {
		return "image/tiff", true
	}
	if declared == "image/svg+xml" {
		trimmed := strings.ToLower(strings.TrimSpace(string(data)))
		if strings.HasPrefix(trimmed, "<svg") || (strings.HasPrefix(trimmed, "<?xml") && strings.Contains(trimmed, "<svg")) {
			return "image/svg+xml", true
		}
	}
	return "", false
}

func fetchImageAttachment(ctx context.Context, sess *Session, img ImageInput) (ImageInput, error) {
	if len(img.Data) > 0 {
		if len(img.Data) > maxImageAttachmentBytes {
			return img, fmt.Errorf("%w: image %s exceeds 20MB limit", ErrImageUpload, img.Name)
		}
		mimeType, ok := detectImageMime(img.Data, img.MimeType)
		if !ok {
			return img, fmt.Errorf("%w: image %s has invalid image bytes", ErrImageUpload, img.Name)
		}
		img.MimeType = mimeType
		return img, nil
	}
	if strings.TrimSpace(img.URL) == "" {
		return img, fmt.Errorf("%w: image %s has no data or url", ErrImageUpload, img.Name)
	}
	safeURL := sanitizeURLForError(img.URL)
	proxyURL := ""
	if sess != nil {
		proxyURL = sess.ProxyURL
	}
	client, err := netproxy.HTTPClient(proxyURL, 2*time.Minute)
	if err != nil {
		return img, fmt.Errorf("%w: image proxy client: %s", ErrImageUpload, sanitizeErrorText(err, img.URL, proxyURL))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, img.URL, nil)
	if err != nil {
		return img, fmt.Errorf("%w: image request: %s", ErrImageUpload, sanitizeErrorText(err, img.URL, proxyURL))
	}
	resp, err := client.Do(req)
	if err != nil {
		return img, fmt.Errorf("%w: fetch image %s: %s", ErrImageUpload, safeURL, sanitizeErrorText(err, img.URL, proxyURL))
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return img, fmt.Errorf("%w: fetch image %s HTTP %d", ErrImageUpload, safeURL, resp.StatusCode)
	}
	data, err := readLimited(resp.Body, maxImageAttachmentBytes+1)
	if err != nil {
		return img, fmt.Errorf("%w: read image %s: %s", ErrImageUpload, safeURL, sanitizeErrorText(err, img.URL, proxyURL))
	}
	if len(data) == 0 {
		return img, fmt.Errorf("%w: image %s is empty", ErrImageUpload, safeURL)
	}
	if len(data) > maxImageAttachmentBytes {
		return img, fmt.Errorf("%w: image %s exceeds 20MB limit", ErrImageUpload, img.Name)
	}
	headerMime := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	mimeType, ok := detectImageMime(data, headerMime)
	if !ok {
		return img, fmt.Errorf("%w: remote resource %s is not a valid image (%q)", ErrImageUpload, safeURL, headerMime)
	}
	img.Data = data
	img.MimeType = mimeType
	ext := extForImageMime(mimeType)
	if img.Name == "" {
		img.Name = "image" + ext
	} else if !validImageExts[strings.ToLower(path.Ext(img.Name))] {
		img.Name = strings.TrimSuffix(img.Name, ".") + ext
	} else if !urlHasValidImageExt(img.URL) && strings.HasPrefix(img.Name, "image-") {
		img.Name = strings.TrimSuffix(img.Name, path.Ext(img.Name)) + ext
	}
	return img, nil
}

func waitAttachmentDLP(ctx context.Context, client *http.Client, base, token, attachmentID, proxyURL string) error {
	query := "/integration/quick-work/attachment-dlp-status?attachmentId=" + url.QueryEscape(attachmentID)
	for attempt := range attachmentPollAttempts {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return attachErr("attachment DLP: %v", ctx.Err())
			case <-time.After(attachmentPollInterval):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+query, nil)
		if err != nil {
			return attachErr("attachment DLP request: %s", sanitizeErrorText(err, "", proxyURL))
		}
		setAttachmentHeaders(req, token)
		resp, err := client.Do(req)
		if err != nil {
			return attachErr("attachment DLP: %s", sanitizeErrorText(err, "", proxyURL))
		}
		body, readErr := readLimited(resp.Body, 1<<20)
		resp.Body.Close()
		if readErr != nil {
			return attachErr("attachment DLP read: %s", sanitizeErrorText(readErr, "", proxyURL))
		}
		if resp.StatusCode >= 400 {
			return attachErr("attachment DLP HTTP %d: %s", resp.StatusCode, snippet(body))
		}
		var out struct {
			DLPJobStatus string `json:"dlpJobStatus"`
			PolicyAction string `json:"policyAction"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			return attachErr("attachment DLP decode: %v", err)
		}
		status := strings.ToUpper(strings.TrimSpace(out.DLPJobStatus))
		action := strings.ToUpper(strings.TrimSpace(out.PolicyAction))
		switch action {
		case "ALLOW":
			return nil
		case "BLOCK", "DENY", "REJECT", "WARN":
			return attachErr("attachment blocked by DLP (%s)", action)
		}
		switch status {
		case "SKIPPED", "NOT_APPLICABLE", "DISABLED":
			return nil
		case "FAILED", "ERROR":
			return attachErr("attachment DLP scan failed (%s)", status)
		case "COMPLETED":
			// The job finished without an explicit allow verdict.
			return attachErr("attachment DLP completed without an allow verdict")
		}
	}
	return attachErr("attachment DLP scan did not settle")
}

func deliverAttachment(ctx context.Context, client *http.Client, base, token, threadID, attachmentID, proxyURL string) (string, error) {
	// The envelope's body is the already-decoded JSON document: the DataPlane
	// deserializes invokeAgent verbatim (buildInvokeAgentEnvelope in the desktop
	// main process parses the renderer's body string before sending it).
	event := map[string]any{
		"eventType": "invokeAgent",
		"eventBody": map[string]any{"invokeAgent": map[string]any{
			"path":        "files/upload/" + url.PathEscape(threadID),
			"queryParams": map[string]any{"_method": "POST"},
			"body":        map[string]any{"attachmentId": attachmentID},
		}},
	}
	raw, err := json.Marshal(event)
	if err != nil {
		return "", attachErr("attachment deliver encode: %v", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		base+"/integration/quick-work/qbs-event", bytes.NewReader(raw))
	if err != nil {
		return "", attachErr("attachment deliver request: %s", sanitizeErrorText(err, "", proxyURL))
	}
	setAttachmentHeaders(req, token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", attachErr("attachment deliver: %s", sanitizeErrorText(err, "", proxyURL))
	}
	body, readErr := readLimited(resp.Body, 2<<20)
	resp.Body.Close()
	if readErr != nil {
		return "", attachErr("attachment deliver read: %s", sanitizeErrorText(readErr, "", proxyURL))
	}
	if resp.StatusCode >= 400 {
		return "", attachErr("attachment deliver HTTP %d: %s", resp.StatusCode, snippet(body))
	}
	path := extractAttachmentPath(body)
	if path == "" {
		return "", attachErr("attachment deliver returned no path: %s", snippet(body))
	}
	return path, nil
}

func tenantBase(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", attachErr("no tenant_url for attachment upload")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return "", attachErr("invalid tenant_url for attachment upload")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func setAttachmentHeaders(req *http.Request, token string) {
	req.Header.Set("Authorization", "Bearer "+token)
	// The DataPlane routes are browser-facing; the desktop app always sends
	// this Origin.
	req.Header.Set("Origin", "https://quick.aws.com")
}

func firstPath(path string, files []pathEntry) string {
	if strings.TrimSpace(path) != "" {
		return path
	}
	if len(files) > 0 {
		return strings.TrimSpace(files[0].Path)
	}
	return ""
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	return io.ReadAll(io.LimitReader(r, limit))
}

func snippet(body []byte) string {
	s := strings.TrimSpace(string(body))
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// extractAttachmentPath pulls {path} or {files:[{path}]} out of the qbs-event
// response. The renderer receives it nested as
// eventResponse.invokeAgentResponse -> {type:"api_response", body:"<json>"}.
func extractAttachmentPath(raw []byte) string {
	var top struct {
		Path          string          `json:"path"`
		Files         []pathEntry     `json:"files"`
		EventResponse json.RawMessage `json:"eventResponse"`
	}
	if err := json.Unmarshal(raw, &top); err != nil {
		return ""
	}
	if p := firstPath(top.Path, top.Files); p != "" {
		return p
	}
	if len(top.EventResponse) == 0 {
		return extractFromAPIResponse(raw)
	}
	var ev struct {
		InvokeAgentResponse json.RawMessage `json:"invokeAgentResponse"`
	}
	if err := json.Unmarshal(top.EventResponse, &ev); err != nil || len(ev.InvokeAgentResponse) == 0 {
		return extractFromAPIResponse(raw)
	}
	var encoded string
	if err := json.Unmarshal(ev.InvokeAgentResponse, &encoded); err == nil {
		return extractFromAPIResponse([]byte(encoded))
	}
	return extractFromAPIResponse(ev.InvokeAgentResponse)
}

type pathEntry struct {
	Path string `json:"path"`
}

func extractFromAPIResponse(raw []byte) string {
	var api struct {
		Body string `json:"body"`
	}
	if err := json.Unmarshal(raw, &api); err == nil {
		if api.Body != "" {
			if p := extractFromPathBody([]byte(api.Body)); p != "" {
				return p
			}
		}
	}
	// Some responses carry body as an object instead of a JSON string.
	var withObjectBody struct {
		Body json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(raw, &withObjectBody); err == nil && len(withObjectBody.Body) > 0 {
		if p := extractFromPathBody(withObjectBody.Body); p != "" {
			return p
		}
	}
	var direct struct {
		Path  string      `json:"path"`
		Files []pathEntry `json:"files"`
	}
	if err := json.Unmarshal(raw, &direct); err == nil {
		if p := firstPath(direct.Path, direct.Files); p != "" {
			return p
		}
	}
	return ""
}

func extractFromPathBody(raw []byte) string {
	var v struct {
		Path  string      `json:"path"`
		Files []pathEntry `json:"files"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return ""
	}
	return firstPath(v.Path, v.Files)
}
