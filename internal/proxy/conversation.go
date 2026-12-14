package proxy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type conversation struct {
	gate          chan struct{}
	refs          int
	threadID      string
	accountID     int64
	messages      []Message
	systemPrompt  string
	toolSignature string
	lastUsed      atomic.Int64
}

func (c *conversation) touch() {
	c.lastUsed.Store(time.Now().UnixNano())
}

func (c *conversation) idle() time.Duration {
	n := c.lastUsed.Load()
	if n == 0 {
		return 0
	}
	return time.Since(time.Unix(0, n))
}

func (c *conversation) reset() {
	c.threadID = ""
	c.accountID = 0
	c.messages = nil
	c.systemPrompt = ""
	c.toolSignature = ""
}

// delta returns the messages added since the last forwarded turn. A false
// result means the history was edited or there is nothing new, so the caller
// must start a fresh upstream session with the full transcript.
func (c *conversation) delta(msgs []Message) ([]Message, bool) {
	if c.threadID == "" || len(c.messages) == 0 {
		return nil, false
	}
	if len(msgs) <= len(c.messages) {
		return nil, false
	}
	for i := range c.messages {
		if !reflect.DeepEqual(c.messages[i], msgs[i]) {
			return nil, false
		}
	}
	return msgs[len(c.messages):], true
}

type conversationStore struct {
	mu      sync.Mutex
	entries map[string]*conversation
	ttl     time.Duration
	max     int
}

func newConversationStore(ttl time.Duration, max int) *conversationStore {
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	if max < 1 {
		max = 256
	}
	return &conversationStore{entries: make(map[string]*conversation), ttl: ttl, max: max}
}

func (s *conversationStore) acquire(ctx context.Context, key string) (*conversation, error) {
	s.mu.Lock()
	for k, c := range s.entries {
		if c.refs == 0 && c.idle() > s.ttl {
			delete(s.entries, k)
		}
	}
	if s.entries[key] == nil && len(s.entries) >= s.max {
		var oldestKey string
		var oldest time.Time
		for k, c := range s.entries {
			if c.refs != 0 {
				continue
			}
			used := time.Unix(0, c.lastUsed.Load())
			if oldestKey == "" || used.Before(oldest) {
				oldestKey, oldest = k, used
			}
		}
		if oldestKey != "" {
			delete(s.entries, oldestKey)
		}
	}
	c := s.entries[key]
	if c == nil {
		c = &conversation{gate: make(chan struct{}, 1)}
		s.entries[key] = c
	}
	// A shared first prompt is a reuse hint, not an explicit thread.
	if c.refs > 0 && strings.HasPrefix(key, "c:") {
		s.mu.Unlock()
		return nil, nil
	}
	c.refs++
	s.mu.Unlock()

	select {
	case c.gate <- struct{}{}:
		if err := ctx.Err(); err != nil {
			s.release(c)
			return nil, err
		}
		return c, nil
	case <-ctx.Done():
		s.mu.Lock()
		c.refs--
		s.mu.Unlock()
		return nil, ctx.Err()
	}
}

func (s *conversationStore) release(c *conversation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c.touch()
	c.refs--
	<-c.gate
}

func toolSignature(bridgeActive bool, allowedTools map[string]bool) string {
	if !bridgeActive || len(allowedTools) == 0 {
		return "no-tools"
	}
	names := make([]string, 0, len(allowedTools))
	for name, ok := range allowedTools {
		if ok && strings.TrimSpace(name) != "" {
			names = append(names, strings.TrimSpace(name))
		}
	}
	if len(names) == 0 {
		return "no-tools"
	}
	sort.Strings(names)
	return "tools:" + strings.Join(names, ",")
}

func conversationKey(r *http.Request, req *ChatRequest, fullSystemPrompt string, bridgeActive bool, allowedTools map[string]bool) string {
	sig := toolSignature(bridgeActive, allowedTools)
	for _, header := range []string{"X-Conversation-Id", "X-Thread-Id"} {
		if id := strings.TrimSpace(r.Header.Get(header)); id != "" {
			return "h:" + id + "|" + sig
		}
	}
	h := sha256.New()
	h.Write([]byte(r.Header.Get("Authorization")))
	h.Write([]byte{0})
	h.Write([]byte(r.Header.Get("X-Api-Key")))
	h.Write([]byte{0})
	h.Write([]byte(sig))
	h.Write([]byte{0})
	h.Write([]byte(strings.ToLower(strings.TrimSpace(req.Model))))
	h.Write([]byte{0})
	h.Write([]byte(fullSystemPrompt))
	for _, m := range req.Messages {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role == "system" || role == "developer" {
			continue
		}
		h.Write([]byte{0})
		h.Write([]byte(role))
		h.Write([]byte{0})
		h.Write([]byte(contentText(m.Content)))
		return "c:" + hex.EncodeToString(h.Sum(nil))
	}
	for _, m := range req.Messages {
		h.Write([]byte{0})
		h.Write([]byte(m.Role))
		h.Write([]byte(contentText(m.Content)))
	}
	return "c:" + hex.EncodeToString(h.Sum(nil))
}
