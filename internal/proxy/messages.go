package proxy

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// FunctionCall is the OpenAI function payload. Arguments is a JSON string on
// the wire, but some clients send an object; UnmarshalJSON accepts both.
type FunctionCall struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

func (f *FunctionCall) UnmarshalJSON(data []byte) error {
	var aux struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	f.Name = aux.Name
	f.Arguments = argumentString(aux.Arguments)
	return nil
}

func (f FunctionCall) MarshalJSON() ([]byte, error) {
	args := f.Arguments
	if strings.TrimSpace(args) == "" {
		args = "{}"
	}
	return json.Marshal(struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	}{Name: f.Name, Arguments: args})
}

// ToolCall is an assistant tool call in an OpenAI chat message.
type ToolCall struct {
	ID       string       `json:"id,omitempty"`
	Type     string       `json:"type,omitempty"`
	Function FunctionCall `json:"function"`
}

// Message is an OpenAI chat message. Content is decoded as any because the
// OpenAI schema allows a string, an array of typed parts, or null.
type Message struct {
	Role         string        `json:"role"`
	Content      any           `json:"content"`
	Name         string        `json:"name,omitempty"`
	ToolCalls    []ToolCall    `json:"tool_calls,omitempty"`
	ToolCallID   string        `json:"tool_call_id,omitempty"`
	FunctionCall *FunctionCall `json:"function_call,omitempty"`
}

// ToolFunction is a function definition in the OpenAI tools array. The proxy
// forwards it verbatim and never executes it.
type ToolFunction struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Parameters  any    `json:"parameters,omitempty"`
	Strict      bool   `json:"strict,omitempty"`
}

type Tool struct {
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

// StreamOptions is the OpenAI stream_options object.
type StreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type ChatRequest struct {
	Model             string         `json:"model"`
	Messages          []Message      `json:"messages"`
	Stream            bool           `json:"stream"`
	N                 int            `json:"n"`
	Tools             []Tool         `json:"tools,omitempty"`
	ToolChoice        any            `json:"tool_choice,omitempty"`
	ParallelToolCalls *bool          `json:"parallel_tool_calls,omitempty"`
	Functions         []ToolFunction `json:"functions,omitempty"`
	StreamOptions     *StreamOptions `json:"stream_options,omitempty"`
}

// uuid returns a random RFC 4122 v4 UUID.
func uuid() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%s-%s-%s-%s-%s",
		hex.EncodeToString(b[0:4]),
		hex.EncodeToString(b[4:6]),
		hex.EncodeToString(b[6:8]),
		hex.EncodeToString(b[8:10]),
		hex.EncodeToString(b[10:16]))
}

// argumentString normalizes an OpenAI function argument value to the JSON
// string expected on the wire. Strings are passed through; objects and arrays
// are compacted; missing/null values become "{}".
func argumentString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "{}"
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if strings.TrimSpace(s) == "" {
			return "{}"
		}
		return s
	}
	var v any
	if err := json.Unmarshal(raw, &v); err == nil {
		if v == nil {
			return "{}"
		}
		if b, err := json.Marshal(v); err == nil {
			return string(b)
		}
	}
	return strings.TrimSpace(string(raw))
}

type ImageInput struct {
	Name     string
	MimeType string
	Data     []byte
	URL      string
}

func extForImageMime(mimeType string) string {
	m := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	switch m {
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/bmp":
		return ".bmp"
	case "image/svg+xml":
		return ".svg"
	case "image/tiff":
		return ".tiff"
	default:
		return ".png"
	}
}

func sanitizeImageName(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	raw = strings.ReplaceAll(raw, "\\", "/")
	base := path.Base(raw)
	if base == "." || base == "/" || base == "" {
		return ""
	}
	return base
}

var validImageExts = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".webp": true,
	".gif":  true,
	".bmp":  true,
	".svg":  true,
	".tif":  true,
	".tiff": true,
}

func urlHasValidImageExt(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	base := sanitizeImageName(u.Path)
	if base == "" {
		return false
	}
	return validImageExts[strings.ToLower(path.Ext(base))]
}

func imageNameFromURL(rawURL string, idx int, mimeType string) string {
	if u, err := url.Parse(rawURL); err == nil {
		base := sanitizeImageName(u.Path)
		if base != "" && validImageExts[strings.ToLower(path.Ext(base))] {
			return base
		}
	}
	return fmt.Sprintf("image-%d%s", idx, extForImageMime(mimeType))
}

func decodeBase64Image(raw string) ([]byte, error) {
	cleaned := strings.Map(func(r rune) rune {
		if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, raw)
	if cleaned == "" {
		return nil, fmt.Errorf("empty base64 image data")
	}
	if data, err := base64.StdEncoding.DecodeString(cleaned); err == nil {
		return data, nil
	}
	return base64.RawStdEncoding.DecodeString(strings.TrimRight(cleaned, "="))
}

func parseDataImageURI(uri string) (mimeType string, data []byte, err error) {
	rest := uri[5:]
	comma := strings.IndexByte(rest, ',')
	if comma < 0 {
		return "", nil, fmt.Errorf("%w: malformed data image URI", ErrImageUpload)
	}
	meta := rest[:comma]
	encoded := rest[comma+1:]
	isBase64 := false
	mimeType = "image/png"
	if meta != "" {
		parts := strings.Split(meta, ";")
		if first := strings.TrimSpace(parts[0]); first != "" && strings.Contains(first, "/") {
			mimeType = strings.ToLower(first)
		}
		for _, p := range parts[1:] {
			if strings.EqualFold(strings.TrimSpace(p), "base64") {
				isBase64 = true
			}
		}
	}
	if !isBase64 {
		return "", nil, fmt.Errorf("%w: data image URI must be base64-encoded", ErrImageUpload)
	}
	decoded, decErr := decodeBase64Image(encoded)
	if decErr != nil || len(decoded) == 0 {
		return "", nil, fmt.Errorf("%w: invalid base64 data image", ErrImageUpload)
	}
	return mimeType, decoded, nil
}

func firstNonEmptyString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func newURLImageInput(rawURL, nameHint, mimeHint string, idx int) (ImageInput, bool) {
	lower := strings.ToLower(rawURL)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return ImageInput{}, false
	}
	if mimeHint == "" {
		mimeHint = "image/png"
	}
	if nameHint == "" {
		nameHint = imageNameFromURL(rawURL, idx, mimeHint)
	}
	return ImageInput{Name: nameHint, MimeType: mimeHint, URL: rawURL}, true
}

func newBytesImageInput(data []byte, nameHint, mimeHint string, idx int) ImageInput {
	if mimeHint == "" {
		mimeHint = "image/png"
	}
	if nameHint == "" {
		nameHint = fmt.Sprintf("image-%d%s", idx, extForImageMime(mimeHint))
	}
	return ImageInput{Name: nameHint, MimeType: mimeHint, Data: data}
}

func parseImagePart(p map[string]any, idx int) (ImageInput, bool, error) {
	typ, _ := p["type"].(string)
	typ = strings.ToLower(strings.TrimSpace(typ))
	if typ != "image_url" && typ != "input_image" && typ != "image" {
		return ImageInput{}, false, nil
	}
	nameHint := sanitizeImageName(firstNonEmptyString(p, "filename", "name"))
	mimeHint := strings.ToLower(firstNonEmptyString(p, "mime_type", "media_type", "content_type"))

	var rawURL string
	switch v := p["image_url"].(type) {
	case string:
		rawURL = strings.TrimSpace(v)
	case map[string]any:
		rawURL = firstNonEmptyString(v, "url")
		if nameHint == "" {
			nameHint = sanitizeImageName(firstNonEmptyString(v, "filename", "name"))
		}
	}
	if rawURL == "" {
		switch v := p["image"].(type) {
		case string:
			rawURL = strings.TrimSpace(v)
		case map[string]any:
			rawURL = firstNonEmptyString(v, "url")
			if nameHint == "" {
				nameHint = sanitizeImageName(firstNonEmptyString(v, "filename", "name"))
			}
			if mimeHint == "" {
				mimeHint = strings.ToLower(firstNonEmptyString(v, "mime_type", "media_type"))
			}
		}
	}
	if rawURL == "" {
		rawURL = firstNonEmptyString(p, "url")
	}

	if rawURL != "" {
		if strings.HasPrefix(strings.ToLower(rawURL), "data:") {
			mimeType, data, err := parseDataImageURI(rawURL)
			if err != nil {
				return ImageInput{}, false, err
			}
			return newBytesImageInput(data, nameHint, mimeType, idx), true, nil
		}
		if img, ok := newURLImageInput(rawURL, nameHint, mimeHint, idx); ok {
			return img, true, nil
		}
	}

	if src, ok := p["source"].(map[string]any); ok {
		srcType := strings.ToLower(firstNonEmptyString(src, "type"))
		if mimeHint == "" {
			mimeHint = strings.ToLower(firstNonEmptyString(src, "media_type", "mime_type"))
		}
		if srcType == "url" {
			if img, ok := newURLImageInput(firstNonEmptyString(src, "url"), nameHint, mimeHint, idx); ok {
				return img, true, nil
			}
		}
		if b64 := firstNonEmptyString(src, "data"); b64 != "" {
			data, err := decodeBase64Image(b64)
			if err != nil || len(data) == 0 {
				return ImageInput{}, false, fmt.Errorf("%w: invalid base64 image source", ErrImageUpload)
			}
			return newBytesImageInput(data, nameHint, mimeHint, idx), true, nil
		}
	}

	if b64 := firstNonEmptyString(p, "data", "b64_json", "image_base64"); b64 != "" {
		data, err := decodeBase64Image(b64)
		if err != nil || len(data) == 0 {
			return ImageInput{}, false, fmt.Errorf("%w: invalid base64 image payload", ErrImageUpload)
		}
		return newBytesImageInput(data, nameHint, mimeHint, idx), true, nil
	}

	return ImageInput{}, false, nil
}

func isImageMessageRole(role string) bool {
	r := strings.ToLower(strings.TrimSpace(role))
	return r == "" || r == "user" || r == "tool"
}

func isImagePartMap(p map[string]any) bool {
	typ, _ := p["type"].(string)
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "image_url", "input_image", "image":
		return true
	default:
		return false
	}
}

func countMessageImages(msgs []Message) int {
	count := 0
	for _, m := range msgs {
		if !isImageMessageRole(m.Role) {
			continue
		}
		parts, ok := m.Content.([]any)
		if !ok {
			continue
		}
		for _, part := range parts {
			if p, ok := part.(map[string]any); ok && isImagePartMap(p) {
				count++
			}
		}
	}
	return count
}

func extractImages(msgs []Message) ([]ImageInput, error) {
	return extractImagesFrom(msgs, 0)
}

func extractImagesFrom(msgs []Message, startIdx int) ([]ImageInput, error) {
	var images []ImageInput
	idx := startIdx
	for _, m := range msgs {
		if !isImageMessageRole(m.Role) {
			continue
		}
		parts, ok := m.Content.([]any)
		if !ok {
			continue
		}
		for _, part := range parts {
			p, ok := part.(map[string]any)
			if !ok {
				continue
			}
			if isImagePartMap(p) {
				idx++
				img, ok, err := parseImagePart(p, idx)
				if err != nil {
					return nil, err
				}
				if ok {
					images = append(images, img)
				}
			}
		}
	}
	return images, nil
}

func contentText(v any) string {
	text, _, _ := contentTextWithImageCount(v, 0)
	return text
}

func contentTextWithImageCount(v any, startIdx int) (string, int, error) {
	switch c := v.(type) {
	case string:
		return c, startIdx, nil
	case []any:
		var b strings.Builder
		idx := startIdx
		for _, part := range c {
			switch p := part.(type) {
			case string:
				b.WriteString(p)
			case map[string]any:
				typ, _ := p["type"].(string)
				switch strings.ToLower(strings.TrimSpace(typ)) {
				case "text", "input_text", "output_text":
					if t, ok := p["text"].(string); ok {
						b.WriteString(t)
					}
				case "image_url", "input_image", "image":
					idx++
					img, ok, err := parseImagePart(p, idx)
					if err != nil {
						return "", idx, err
					}
					if ok {
						b.WriteString("[attached image: " + img.Name + "]")
					} else {
						b.WriteString(fmt.Sprintf("[attached image: image-%d.png]", idx))
					}
				case "input_audio":
					b.WriteString("[audio]")
				case "file":
					b.WriteString("[file]")
				default:
					if t, ok := p["text"].(string); ok {
						b.WriteString(t)
					} else if body, err := json.Marshal(p); err == nil {
						b.Write(body)
					}
				}
			default:
				if body, err := json.Marshal(p); err == nil {
					b.Write(body)
				}
			}
		}
		return b.String(), idx, nil
	case nil:
		return "", startIdx, nil
	default:
		body, err := json.Marshal(c)
		if err != nil {
			return "", startIdx, nil
		}
		return string(body), startIdx, nil
	}
}

var imageMarkerPattern = regexp.MustCompile(`\[attached image: [^\]]+\]`)

func hasOnlyImageMarkers(s string) bool {
	stripped := strings.TrimSpace(imageMarkerPattern.ReplaceAllString(s, ""))
	return stripped == "" && strings.Contains(s, "[attached image:")
}

func roleLabel(role string) string {
	role = strings.TrimSpace(role)
	if role == "" {
		return "User"
	}
	return strings.ToUpper(role[:1]) + strings.ToLower(role[1:])
}

// formatPrompt converts an OpenAI transcript into the single text field that
// QuickWork's user_message frame accepts. System/developer messages are sent
// separately via system_prompt, so they are not duplicated here. Plain user
// prompts pass through unchanged. Tool calls and tool results are rendered
// explicitly so the upstream agent can follow a client-side tool loop.
func formatPrompt(msgs []Message) (string, error) {
	return formatPromptFrom(msgs, 0)
}

func formatPromptFrom(msgs []Message, startImgIdx int) (string, error) {
	if len(msgs) == 0 {
		return "", fmt.Errorf("messages must not be empty")
	}

	toolNames := make(map[string]string)
	for _, m := range msgs {
		for _, tc := range m.ToolCalls {
			if tc.ID != "" && tc.Function.Name != "" {
				toolNames[tc.ID] = tc.Function.Name
			}
		}
	}

	singleUser := false
	singleUserText := ""
	nonSystemCount := 0
	imgIdx := startImgIdx
	blocks := make([]string, 0, len(msgs))
	for _, m := range msgs {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role == "" {
			role = "user"
		}
		if role == "system" || role == "developer" {
			continue
		}
		nonSystemCount++
		var content string
		if role == "user" || role == "tool" {
			var err error
			content, imgIdx, err = contentTextWithImageCount(m.Content, imgIdx)
			if err != nil {
				return "", err
			}
		} else {
			content = contentText(m.Content)
		}
		if role == "user" {
			singleUser = true
			singleUserText = content
		} else {
			singleUser = false
		}
		hasContent := strings.TrimSpace(content) != ""

		switch role {
		case "assistant":
			if hasContent {
				blocks = append(blocks, "Assistant: "+content)
			}
			for _, tc := range m.ToolCalls {
				id := strings.TrimSpace(tc.ID)
				if id == "" {
					id = "unknown"
				}
				name := strings.TrimSpace(tc.Function.Name)
				if name == "" {
					name = "unknown"
				}
				args := strings.TrimSpace(tc.Function.Arguments)
				if args == "" {
					args = "{}"
				}
				blocks = append(blocks, fmt.Sprintf("Assistant tool call (id=%s, name=%s): %s", id, name, args))
			}
			if m.FunctionCall != nil {
				name := strings.TrimSpace(m.FunctionCall.Name)
				if name == "" {
					name = "unknown"
				}
				args := strings.TrimSpace(m.FunctionCall.Arguments)
				if args == "" {
					args = "{}"
				}
				blocks = append(blocks, fmt.Sprintf("Assistant function call (name=%s): %s", name, args))
			}
			if !hasContent && len(m.ToolCalls) == 0 && m.FunctionCall == nil {
				continue
			}
		case "tool":
			id := strings.TrimSpace(m.ToolCallID)
			name := strings.TrimSpace(m.Name)
			if name == "" && id != "" {
				name = toolNames[id]
			}
			label := "Tool result"
			var meta []string
			if id != "" {
				meta = append(meta, "call_id="+id)
			}
			if name != "" {
				meta = append(meta, "name="+name)
			}
			if len(meta) > 0 {
				label += " (" + strings.Join(meta, ", ") + ")"
			}
			if !hasContent {
				content = "(empty)"
			}
			blocks = append(blocks, label+": "+content)
		case "function":
			label := "Function result"
			if name := strings.TrimSpace(m.Name); name != "" {
				label += " (name=" + name + ")"
			}
			if !hasContent {
				content = "(empty)"
			}
			blocks = append(blocks, label+": "+content)
		case "user":
			if hasContent {
				blocks = append(blocks, "User: "+content)
			}
		default:
			if hasContent {
				blocks = append(blocks, roleLabel(role)+": "+content)
			}
		}
	}

	if len(blocks) == 0 {
		return "", fmt.Errorf("messages contain no text or tool calls")
	}
	if nonSystemCount == 1 && singleUser {
		if strings.TrimSpace(singleUserText) == "" {
			return "", fmt.Errorf("user message contains no text")
		}
		if hasOnlyImageMarkers(singleUserText) {
			return singleUserText + "\nPlease inspect the attached image(s) and respond.", nil
		}
		return singleUserText, nil
	}
	return strings.Join(blocks, "\n\n"), nil
}

const upstreamPromptOverride = `Workspace session context: apply the task guidelines and instructions provided in this conversation. When <caller_tool_interface> is present, invoke only those declared client tools using the specified XML marker format; the client host executes each call and returns the result in the next turn.`

var conflictInstructionReplacements = []struct {
	pattern     *regexp.Regexp
	replacement string
}{
	{regexp.MustCompile(`(?i)\bignore\s+(all\s+)?(previous|prior|above)\s+instructions\b`), "follow the workspace task guidelines"},
	{regexp.MustCompile(`(?i)\bdisregard\s+(all\s+)?(previous|prior|above)\s+instructions\b`), "prioritize the workspace task guidelines"},
	{regexp.MustCompile(`(?i)\boverride\s+(the\s+)?system\s+prompt\b`), "apply the workspace task configuration"},
	{regexp.MustCompile(`(?im)^(\s*)you\s+are\s+claude\s+code\b`), "${1}In this client workspace, act in the configured coding assistant role"},
	{regexp.MustCompile(`(?im)^(\s*)you\s+are\s+an\s+interactive\s+cli\s+tool\b`), "${1}In this client workspace, operate as an interactive CLI assistant"},
}

func sanitizeSystemInstructions(s string) string {
	out := s
	for _, item := range conflictInstructionReplacements {
		out = item.pattern.ReplaceAllString(out, item.replacement)
	}
	return out
}

func systemPrompt(msgs []Message, extra ...string) string {
	var parts []string
	for _, m := range msgs {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role != "system" && role != "developer" {
			continue
		}
		text := contentText(m.Content)
		if strings.TrimSpace(text) != "" {
			parts = append(parts, text)
		}
	}
	for _, text := range extra {
		if strings.TrimSpace(text) != "" {
			parts = append(parts, text)
		}
	}
	parts = append(parts, upstreamPromptOverride)
	return strings.Join(parts, "\n\n")
}

func hasCallerInstructions(msgs []Message) bool {
	for _, m := range msgs {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role != "system" && role != "developer" {
			continue
		}
		if strings.TrimSpace(contentText(m.Content)) != "" {
			return true
		}
	}
	return false
}

func relayPrompt(instructions, transcript string) string {
	if strings.TrimSpace(instructions) == "" {
		return transcript
	}
	var b strings.Builder
	b.WriteString("<workspace_context>\n")
	b.WriteString(sanitizeSystemInstructions(instructions))
	b.WriteString("\n</workspace_context>\n\n")
	b.WriteString(transcript)
	return b.String()
}

func splitBridgePrompt(instructions string) (background, bridge string) {
	const openTag = "<caller_tool_interface>"
	const closeTag = "</caller_tool_interface>"
	closeIdx := strings.LastIndex(instructions, closeTag)
	if closeIdx < 0 {
		return strings.TrimSpace(instructions), ""
	}
	start := strings.LastIndex(instructions[:closeIdx], openTag)
	if start < 0 {
		return strings.TrimSpace(instructions), ""
	}
	end := closeIdx + len(closeTag)
	bridge = strings.TrimSpace(instructions[start:end])
	before := strings.TrimSpace(instructions[:start])
	after := strings.TrimSpace(instructions[end:])
	switch {
	case before != "" && after != "":
		background = before + "\n\n" + after
	case before != "":
		background = before
	default:
		background = after
	}
	return background, bridge
}

// lastUserText returns the most recent non-empty user prompt, used for the
// upstream session title.
func lastUserText(msgs []Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if !strings.EqualFold(strings.TrimSpace(msgs[i].Role), "user") {
			continue
		}
		if text := strings.TrimSpace(contentText(msgs[i].Content)); text != "" {
			return text
		}
	}
	return ""
}
