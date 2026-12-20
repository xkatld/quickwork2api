package proxy

import (
	"context"
	"strings"
	"sync"
	"time"
)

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
	return start_heartbeat(ctx, 5*time.Second, pulse)
}

func start_heartbeat(ctx context.Context, interval time.Duration, pulse func()) func() {
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-stop:
				return
			case <-tick.C:
				if ctx.Err() != nil {
					return
				}
				pulse()
			}
		}
	}()
	return sync.OnceFunc(func() {
		close(stop)
		<-done
	})
}
