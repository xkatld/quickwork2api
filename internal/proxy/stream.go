package proxy

import (
	"strings"
	"sync"
	"time"
)

type streamBuffer struct {
	mu      sync.Mutex
	pending strings.Builder
	timer   *time.Timer
	emit    func(string)
	started bool
}

func (b *streamBuffer) push(delta string) {
	if delta == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pending.WriteString(delta)
	if !b.started {
		if !hasVisibleText(delta) {
			return
		}
		b.started = true
		b.flush_locked()
		return
	}
	if b.pending.Len() >= 512 || strings.Contains(delta, "\n") {
		b.flush_locked()
	} else if b.timer == nil {
		b.timer = time.AfterFunc(16*time.Millisecond, b.flush)
	}
}

func (b *streamBuffer) flush() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.flush_locked()
}

func (b *streamBuffer) flush_locked() {
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
	if b.started && b.pending.Len() > 0 {
		b.emit(b.pending.String())
		b.pending.Reset()
	}
}
