package proxy

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

const firstOutputLimit = 60 * time.Second

var errFirstOutputTimeout = fmt.Errorf("no visible output within %s: %w", firstOutputLimit, context.DeadlineExceeded)

type streamBuffer struct {
	prefix  strings.Builder
	emit    func(string)
	started bool
}

func (b *streamBuffer) push(delta string) {
	if delta == "" {
		return
	}
	if !b.started {
		if !hasVisibleText(delta) {
			b.prefix.WriteString(delta)
			return
		}
		b.started = true
		delta = b.prefix.String() + delta
		b.prefix.Reset()
	}
	b.emit(delta)
}

func wait_heartbeat(ctx context.Context, pulse func()) func() {
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-stop:
				return
			case <-tick.C:
				pulse()
			}
		}
	}()
	return sync.OnceFunc(func() {
		close(stop)
		<-done
	})
}
