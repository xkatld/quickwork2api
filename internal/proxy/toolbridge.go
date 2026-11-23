package proxy

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// hasVisibleText reports whether s contains a non-space, non-format rune.
// It treats zero-width and other format characters as empty so an upstream
// response that only emits them is not reported as a successful stop.
func hasVisibleText(s string) bool {
	for _, r := range s {
		if r == 0 || unicode.IsSpace(r) {
			continue
		}
		if unicode.Is(unicode.Cf, r) {
			continue
		}
		return true
	}
	return false
}

// ToolCallReply is a client-side tool call parsed from the model's text.
type ToolCallReply struct {
	ID        string
	Name      string
	Arguments string
}

type toolDefinition struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Parameters  any    `json:"parameters,omitempty"`
}

type toolFunctionEnvelope struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type toolCallEnvelope struct {
	Name       string                `json:"name"`
	Tool       string                `json:"tool"`
	Arguments  json.RawMessage       `json:"arguments"`
	Parameters json.RawMessage       `json:"parameters"`
	Input      json.RawMessage       `json:"input"`
	Args       json.RawMessage       `json:"args"`
	Function   *toolFunctionEnvelope `json:"function"`
}

const (
	clientToolCallOpen   = "<client_tool_call>"
	clientToolCallClose  = "</client_tool_call>"
	genericToolCallOpen  = "<tool_call>"
	genericToolCallClose = "</tool_call>"
	functionCallOpen     = "<function_call>"
	functionCallClose    = "</function_call>"
)

// collectToolDefinitions normalizes the OpenAI tools/functions arrays into one
// list. Later duplicate names are ignored so a tool is defined only once.
func collectToolDefinitions(tools []Tool, functions []ToolFunction) []toolDefinition {
	seen := make(map[string]bool)
	defs := make([]toolDefinition, 0, len(tools)+len(functions))
	add := func(name, description string, parameters any) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			return
		}
		if parameters == nil {
			parameters = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		seen[name] = true
		defs = append(defs, toolDefinition{Name: name, Description: description, Parameters: parameters})
	}
	for _, t := range tools {
		add(t.Function.Name, t.Function.Description, t.Function.Parameters)
	}
	for _, f := range functions {
		add(f.Name, f.Description, f.Parameters)
	}
	return defs
}

func forwardToolDefinitions(req *ChatRequest) string {
	defs := collectToolDefinitions(req.Tools, req.Functions)
	if len(defs) == 0 {
		return ""
	}
	payload := map[string]any{"tools": defs}
	if req.ToolChoice != nil {
		payload["tool_choice"] = req.ToolChoice
	}
	body, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return ""
	}
	return "Available client tools schema:\n" + string(body)
}

func buildToolBridgePrompt(req *ChatRequest, mode, name string, parallel bool) string {
	if mode == "none" {
		return ""
	}
	defs := forwardToolDefinitions(req)
	if defs == "" {
		return ""
	}
	allowedNames := sortedAllowedToolNames(requestedToolNames(req))

	var b strings.Builder
	b.WriteString("<caller_tool_interface>\n")
	b.WriteString("Client workspace tools are declared below and executed by the client host.\n\n")
	if len(allowedNames) > 0 {
		b.WriteString("Allowed tool names: ")
		b.WriteString(strings.Join(allowedNames, ", "))
		b.WriteString("\n\n")
	}
	b.WriteString(defs)
	b.WriteString("\n\nClient tool call format (emit one marker per call without extra prose around markers):\n")
	b.WriteString(`<client_tool_call>{"name":"TOOL_NAME","arguments":{...}}</client_tool_call>`)
	b.WriteString("\nWhen you emit a marker, the client host executes that tool and returns the result in the next turn.\n")
	b.WriteString("Protocol rules:\n")
	b.WriteString("- \"arguments\" must be a JSON object matching the tool parameter schema.\n")
	b.WriteString("- Strictly use only the exact tool names listed in Allowed tool names above. Do not invent, rename, namespace, prefix, or substitute any unlisted or built-in platform tool.\n")
	b.WriteString("- For workspace, file, or command operations, invoke only the client tools declared above.\n")
	b.WriteString("- Do not wrap markers in Markdown code fences.\n")
	b.WriteString("- After receiving a tool result, continue the task with that result.\n")
	b.WriteString("- If no tool is needed, reply in plain text without markers.\n")
	if parallel {
		b.WriteString("- Multiple independent calls may be emitted consecutively in one turn.\n")
	} else {
		b.WriteString("- Emit at most one tool call per turn.\n")
	}
	if mode == "function" && name != "" {
		fmt.Fprintf(&b, "- Required tool for this turn: %q.\n", name)
	}
	if mode == "required" {
		b.WriteString("- At least one declared tool call is required before a final answer.\n")
	}
	b.WriteString("</caller_tool_interface>")
	return b.String()
}

func (e toolCallEnvelope) resolved() (string, json.RawMessage) {
	name := strings.TrimSpace(e.Name)
	if name == "" {
		name = strings.TrimSpace(e.Tool)
	}
	args := e.Arguments
	for _, candidate := range []json.RawMessage{e.Parameters, e.Input, e.Args} {
		if len(args) == 0 && len(candidate) > 0 {
			args = candidate
		}
	}
	if e.Function != nil {
		if n := strings.TrimSpace(e.Function.Name); n != "" {
			name = n
		}
		if len(e.Function.Arguments) > 0 {
			args = e.Function.Arguments
		}
	}
	return name, args
}

// resolveToolName tolerates the name shapes models produce: exact names,
// different case, namespace prefixes such as "functions.read_file", and a
// unique suffix after the last dot or slash. It returns "" when the name is
// not one of the caller's tools.
func resolveToolName(name string, allowed map[string]bool) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if allowed[name] {
		return name
	}
	lower := strings.ToLower(name)
	for candidate := range allowed {
		if strings.ToLower(candidate) == lower {
			return candidate
		}
	}
	for _, prefix := range []string{"functions.", "function.", "tools.", "tool."} {
		if strings.HasPrefix(lower, prefix) {
			if resolved := resolveToolName(strings.TrimSpace(name[len(prefix):]), allowed); resolved != "" {
				return resolved
			}
		}
	}
	if i := strings.LastIndexAny(name, "./:"); i >= 0 && i+1 < len(name) {
		if resolved := resolveToolName(strings.TrimSpace(name[i+1:]), allowed); resolved != "" {
			return resolved
		}
	}
	// A unique case-insensitive suffix match catches MCP-style names where the
	// caller declared the bare tool while the model used a server prefix.
	var match string
	for candidate := range allowed {
		suffix := strings.ToLower(strings.TrimSpace(candidate))
		if suffix == "" {
			continue
		}
		if strings.HasSuffix(lower, "."+suffix) || strings.HasSuffix(lower, "/"+suffix) {
			if match != "" && match != candidate {
				return ""
			}
			match = candidate
		}
	}
	return match
}

// parseToolEnvelopes accepts a single object, an array, an OpenAI tool_calls
// wrapper, or a legacy function_call wrapper.
func parseToolEnvelopes(payload string) []toolCallEnvelope {
	payload = strings.TrimSpace(payload)
	if payload == "" {
		return nil
	}
	var arr []toolCallEnvelope
	if strings.HasPrefix(payload, "[") && json.Unmarshal([]byte(payload), &arr) == nil {
		return arr
	}
	var wrapper struct {
		ToolCalls    []toolCallEnvelope `json:"tool_calls"`
		ToolCall     *toolCallEnvelope  `json:"tool_call"`
		FunctionCall *toolCallEnvelope  `json:"function_call"`
		Calls        []toolCallEnvelope `json:"calls"`
	}
	if json.Unmarshal([]byte(payload), &wrapper) == nil {
		if len(wrapper.ToolCalls) > 0 {
			return wrapper.ToolCalls
		}
		if len(wrapper.Calls) > 0 {
			return wrapper.Calls
		}
		if wrapper.ToolCall != nil {
			return []toolCallEnvelope{*wrapper.ToolCall}
		}
		if wrapper.FunctionCall != nil {
			return []toolCallEnvelope{*wrapper.FunctionCall}
		}
	}
	var one toolCallEnvelope
	if json.Unmarshal([]byte(payload), &one) == nil {
		name, args := one.resolved()
		if name != "" || len(args) > 0 {
			return []toolCallEnvelope{one}
		}
	}
	return nil
}

// rawArgumentText returns the JSON text a tool call carries. OpenAI arguments
// are normally a JSON string, but models also emit a bare object or an object
// nested as a string; all three shapes are unwrapped here.
func rawArgumentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(string(raw))
}

func normalizeArguments(raw json.RawMessage) string {
	text := rawArgumentText(raw)
	if text == "" || text == "null" {
		return "{}"
	}
	if !json.Valid([]byte(text)) {
		return "{}"
	}
	var compacted any
	if json.Unmarshal([]byte(text), &compacted) != nil {
		return "{}"
	}
	body, err := json.Marshal(compacted)
	if err != nil || len(body) == 0 || string(body) == "null" {
		return "{}"
	}
	return string(body)
}

func repliesFromEnvelopes(envelopes []toolCallEnvelope, allowed map[string]bool) []ToolCallReply {
	out := make([]ToolCallReply, 0, len(envelopes))
	for _, env := range envelopes {
		name, args := env.resolved()
		name = resolveToolName(name, allowed)
		if name == "" {
			continue
		}
		out = append(out, ToolCallReply{
			ID:        "call_" + strings.ReplaceAll(uuid(), "-", ""),
			Name:      name,
			Arguments: normalizeArguments(args),
		})
	}
	return out
}

func findToolTag(text string) (start int, open, close string) {
	start = -1
	for _, tag := range [][2]string{
		{clientToolCallOpen, clientToolCallClose},
		{genericToolCallOpen, genericToolCallClose},
		{functionCallOpen, functionCallClose},
	} {
		if i := strings.Index(text, tag[0]); i >= 0 && (start < 0 || i < start) {
			start, open, close = i, tag[0], tag[1]
		}
	}
	return start, open, close
}

func extractBalancedJSONEnd(s string) (int, bool) {
	i := 0
	for i < len(s) && unicode.IsSpace(rune(s[i])) {
		i++
	}
	if i >= len(s) {
		return 0, false
	}
	openCh := s[i]
	var closeCh byte
	switch openCh {
	case '{':
		closeCh = '}'
	case '[':
		closeCh = ']'
	default:
		return 0, false
	}
	depth := 0
	inString := false
	escaped := false
	for j := i; j < len(s); j++ {
		ch := s[j]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inString = false
			}
			continue
		}
		if ch == '"' {
			inString = true
			continue
		}
		if ch == openCh {
			depth++
		} else if ch == closeCh {
			depth--
			if depth == 0 {
				return j + 1, true
			}
		}
	}
	return 0, false
}

func extractTaggedToolCalls(text string, allowed map[string]bool) (string, []ToolCallReply) {
	clean, replies, _ := extractTaggedToolCallsWithState(text, allowed)
	return clean, replies
}

func extractTaggedToolCallsWithState(text string, allowed map[string]bool) (string, []ToolCallReply, bool) {
	var clean strings.Builder
	var replies []ToolCallReply
	rest := text
	changed := false
	truncated := false
	for {
		start, open, close := findToolTag(rest)
		if start < 0 || open == "" {
			clean.WriteString(rest)
			break
		}
		bodyStart := start + len(open)
		relEnd := strings.Index(rest[bodyStart:], close)
		if relEnd < 0 {
			if jsonEnd, ok := extractBalancedJSONEnd(rest[bodyStart:]); ok {
				bodyEnd := bodyStart + jsonEnd
				parsed := repliesFromEnvelopes(parseToolEnvelopes(rest[bodyStart:bodyEnd]), allowed)
				clean.WriteString(rest[:start])
				if len(parsed) > 0 {
					replies = append(replies, parsed...)
				}
				rest = rest[bodyEnd:]
				changed = true
				continue
			}
			truncated = true
			clean.WriteString(rest[:start])
			changed = true
			break
		}
		bodyEnd := bodyStart + relEnd
		parsed := repliesFromEnvelopes(parseToolEnvelopes(rest[bodyStart:bodyEnd]), allowed)
		clean.WriteString(rest[:start])
		if len(parsed) > 0 {
			replies = append(replies, parsed...)
		}
		rest = rest[bodyEnd+len(close):]
		changed = true
	}
	if !changed {
		return text, nil, truncated
	}
	return strings.TrimSpace(clean.String()), replies, truncated
}

func stripToolTags(text string) string {
	var clean strings.Builder
	rest := text
	changed := false
	for {
		start, open, close := findToolTag(rest)
		if start < 0 || open == "" {
			clean.WriteString(rest)
			break
		}
		bodyStart := start + len(open)
		relEnd := strings.Index(rest[bodyStart:], close)
		if relEnd < 0 {
			if jsonEnd, ok := extractBalancedJSONEnd(rest[bodyStart:]); ok {
				bodyEnd := bodyStart + jsonEnd
				if len(parseToolEnvelopes(rest[bodyStart:bodyEnd])) > 0 {
					clean.WriteString(rest[:start])
					rest = rest[bodyEnd:]
					changed = true
					continue
				}
				clean.WriteString(rest[:bodyEnd])
				rest = rest[bodyEnd:]
				continue
			}
			trimmedTail := strings.TrimSpace(rest[bodyStart:])
			if strings.HasPrefix(trimmedTail, "{") || strings.HasPrefix(trimmedTail, "[") {
				clean.WriteString(rest[:start])
				changed = true
				break
			}
			clean.WriteString(rest[:bodyStart])
			rest = rest[bodyStart:]
			continue
		}
		bodyEnd := bodyStart + relEnd
		if len(parseToolEnvelopes(rest[bodyStart:bodyEnd])) > 0 {
			clean.WriteString(rest[:start])
			rest = rest[bodyEnd+len(close):]
			changed = true
			continue
		}
		clean.WriteString(rest[:bodyEnd+len(close)])
		rest = rest[bodyEnd+len(close):]
	}
	if !changed {
		return text
	}
	return dropEmptyFences(strings.TrimSpace(clean.String()))
}

var toolOpenTags = []string{clientToolCallOpen, genericToolCallOpen, functionCallOpen}

type streamToolFilter struct {
	buf         string
	inTag       bool
	activeOpen  string
	activeClose string
	truncated   bool
	raw         strings.Builder
}

func newStreamToolFilter() *streamToolFilter {
	return &streamToolFilter{}
}

func (f *streamToolFilter) push(delta string) string {
	if delta == "" {
		return ""
	}
	f.raw.WriteString(delta)
	f.buf += delta
	var out strings.Builder
	for f.buf != "" {
		if f.inTag {
			trimmed := strings.TrimLeftFunc(f.buf, unicode.IsSpace)
			if trimmed == "" {
				break
			}
			if trimmed[0] != '{' && trimmed[0] != '[' {
				out.WriteString(f.activeOpen)
				f.inTag = false
				f.activeOpen = ""
				f.activeClose = ""
				continue
			}
			if idx := strings.Index(f.buf, f.activeClose); idx >= 0 {
				if len(parseToolEnvelopes(f.buf[:idx])) == 0 {
					out.WriteString(f.activeOpen)
					out.WriteString(f.buf[:idx+len(f.activeClose)])
				}
				f.buf = f.buf[idx+len(f.activeClose):]
				f.inTag = false
				f.activeOpen = ""
				f.activeClose = ""
				continue
			}
			if jsonEnd, ok := extractBalancedJSONEnd(f.buf); ok {
				tail := strings.TrimLeftFunc(f.buf[jsonEnd:], unicode.IsSpace)
				if tail == "" || strings.HasPrefix(f.activeClose, tail) {
					break
				}
				if len(parseToolEnvelopes(f.buf[:jsonEnd])) == 0 {
					out.WriteString(f.activeOpen)
					out.WriteString(f.buf[:jsonEnd])
				}
				f.buf = f.buf[jsonEnd:]
				f.inTag = false
				f.activeOpen = ""
				f.activeClose = ""
				continue
			}
			break
		}
		start, open, close := findToolTag(f.buf)
		if start >= 0 {
			out.WriteString(f.buf[:start])
			f.buf = f.buf[start+len(open):]
			f.inTag = true
			f.activeOpen = open
			f.activeClose = close
			continue
		}
		prefixStart := partialToolTagStart(f.buf)
		if prefixStart >= 0 {
			out.WriteString(f.buf[:prefixStart])
			f.buf = f.buf[prefixStart:]
			break
		}
		out.WriteString(f.buf)
		f.buf = ""
	}
	return out.String()
}

func (f *streamToolFilter) flush() string {
	if f.inTag {
		var out strings.Builder
		trimmed := strings.TrimLeftFunc(f.buf, unicode.IsSpace)
		if trimmed != "" && (trimmed[0] == '{' || trimmed[0] == '[') {
			if jsonEnd, ok := extractBalancedJSONEnd(f.buf); ok {
				if len(parseToolEnvelopes(f.buf[:jsonEnd])) == 0 {
					out.WriteString(f.activeOpen)
					out.WriteString(f.buf[:jsonEnd])
				}
				out.WriteString(stripToolTags(f.buf[jsonEnd:]))
			} else {
				f.truncated = true
			}
		} else {
			out.WriteString(f.activeOpen)
			out.WriteString(f.buf)
		}
		f.buf = ""
		f.inTag = false
		f.activeOpen = ""
		f.activeClose = ""
		return out.String()
	}
	if f.buf == "" {
		return ""
	}
	rem := stripToolTags(f.buf)
	f.buf = ""
	return rem
}

func (f *streamToolFilter) fullText() string {
	return f.raw.String()
}

func partialToolTagStart(s string) int {
	lastLT := strings.LastIndexByte(s, '<')
	if lastLT < 0 {
		return -1
	}
	tail := s[lastLT:]
	for _, tag := range toolOpenTags {
		if strings.HasPrefix(tag, tail) {
			return lastLT
		}
	}
	return -1
}

// dropEmptyFences removes a Markdown fence that only wrapped a tool marker.
// Fences around real content are preserved.
func dropEmptyFences(s string) string {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "```") || !strings.HasSuffix(t, "```") || len(t) < 6 {
		return s
	}
	inner := t[3 : len(t)-3]
	if i := strings.IndexByte(inner, '\n'); i >= 0 {
		inner = inner[i+1:]
	}
	if hasVisibleText(inner) {
		return s
	}
	return ""
}

// extractFencedToolCalls accepts a tool call inside a Markdown fence anywhere
// in the message. Fences that do not contain one of the caller's tools are
// left untouched.
func extractFencedToolCalls(text string, allowed map[string]bool) (string, []ToolCallReply) {
	var clean strings.Builder
	var replies []ToolCallReply
	rest := text
	for {
		start := strings.Index(rest, "```")
		if start < 0 {
			clean.WriteString(rest)
			break
		}
		afterOpen := start + 3
		nl := strings.IndexByte(rest[afterOpen:], '\n')
		if nl < 0 {
			clean.WriteString(rest)
			break
		}
		bodyStart := afterOpen + nl + 1
		relEnd := strings.Index(rest[bodyStart:], "```")
		if relEnd < 0 {
			clean.WriteString(rest)
			break
		}
		bodyEnd := bodyStart + relEnd
		parsed := repliesFromEnvelopes(parseToolEnvelopes(strings.TrimSpace(rest[bodyStart:bodyEnd])), allowed)
		if len(parsed) == 0 {
			clean.WriteString(rest[:bodyEnd+3])
			rest = rest[bodyEnd+3:]
			continue
		}
		clean.WriteString(rest[:start])
		replies = append(replies, parsed...)
		rest = rest[bodyEnd+3:]
	}
	if len(replies) == 0 {
		return text, nil
	}
	return dropEmptyFences(strings.TrimSpace(clean.String())), replies
}

// extractBareToolCall accepts a whole-message JSON tool call, optionally
// wrapped in a Markdown fence.
func extractBareToolCall(text string, allowed map[string]bool) (string, []ToolCallReply) {
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "```") {
		if i := strings.Index(trimmed, "\n"); i >= 0 {
			trimmed = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(trimmed[i+1:]), "```"))
		}
	}
	if !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") {
		return text, nil
	}
	replies := repliesFromEnvelopes(parseToolEnvelopes(trimmed), allowed)
	if len(replies) == 0 {
		return text, nil
	}
	return "", replies
}

func parseClientToolCalls(text string, allowed map[string]bool) (string, []ToolCallReply) {
	clean, replies, _ := parseClientToolCallsWithState(text, allowed)
	return clean, replies
}

func parseClientToolCallsWithState(text string, allowed map[string]bool) (string, []ToolCallReply, bool) {
	clean, replies, truncated := extractTaggedToolCallsWithState(text, allowed)
	if len(replies) > 0 || truncated {
		return dropEmptyFences(clean), replies, truncated
	}
	clean, replies = extractFencedToolCalls(text, allowed)
	if len(replies) > 0 {
		return clean, replies, false
	}
	clean, replies = extractBareToolCall(text, allowed)
	return clean, replies, false
}

// limitToolReplies enforces tool_choice/parallel_tool_calls limits.
func limitToolReplies(replies []ToolCallReply, mode, name string, parallel bool) []ToolCallReply {
	out := make([]ToolCallReply, 0, len(replies))
	for _, reply := range replies {
		if mode == "function" && name != "" && reply.Name != name {
			continue
		}
		out = append(out, reply)
		if !parallel {
			break
		}
	}
	return out
}

func replyToolCalls(replies []ToolCallReply) []ToolCall {
	out := make([]ToolCall, 0, len(replies))
	for _, r := range replies {
		out = append(out, ToolCall{
			ID:   r.ID,
			Type: "function",
			Function: FunctionCall{
				Name:      r.Name,
				Arguments: r.Arguments,
			},
		})
	}
	return out
}

// nativeToolReplies maps upstream-native tool events to client tool calls.
// Only names the caller declared are exposed.
func nativeToolReplies(calls []ToolCallState, allowed map[string]bool) []ToolCallReply {
	out := make([]ToolCallReply, 0, len(calls))
	for _, call := range calls {
		name := resolveToolName(call.Name, allowed)
		if name == "" {
			continue
		}
		id := strings.TrimSpace(call.ID)
		if id == "" {
			id = "call_" + strings.ReplaceAll(uuid(), "-", "")
		}
		args := strings.TrimSpace(call.Arguments)
		if args == "" || !json.Valid([]byte(args)) {
			args = "{}"
		}
		out = append(out, ToolCallReply{ID: id, Name: name, Arguments: args})
	}
	return out
}

func requestedToolNames(req *ChatRequest) map[string]bool {
	names := make(map[string]bool)
	for _, t := range req.Tools {
		if name := strings.TrimSpace(t.Function.Name); name != "" {
			names[name] = true
		}
	}
	for _, f := range req.Functions {
		if name := strings.TrimSpace(f.Name); name != "" {
			names[name] = true
		}
	}
	return names
}

func sortedAllowedToolNames(allowed map[string]bool) []string {
	if len(allowed) == 0 {
		return nil
	}
	names := make([]string, 0, len(allowed))
	for name, ok := range allowed {
		if ok && strings.TrimSpace(name) != "" {
			names = append(names, strings.TrimSpace(name))
		}
	}
	sort.Strings(names)
	return names
}

func parseToolChoice(v any) (mode, name string) {
	switch x := v.(type) {
	case string:
		return strings.ToLower(strings.TrimSpace(x)), ""
	case map[string]any:
		if fn, ok := x["function"].(map[string]any); ok {
			if n, ok := fn["name"].(string); ok {
				return "function", strings.TrimSpace(n)
			}
		}
		if n, ok := x["name"].(string); ok {
			return "function", strings.TrimSpace(n)
		}
		if t, ok := x["type"].(string); ok {
			return strings.ToLower(strings.TrimSpace(t)), ""
		}
	}
	return "auto", ""
}
