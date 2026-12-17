package engine

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"
)

// The first worker verifies the server's Range response before allowing the
// others to start. No separate probe and no extra downloads on plain HTTP 200.
type rangePool struct {
	chunk   atomic.Int64
	pace    *rate.Limiter // initialized before starting short-range workers
	once    sync.Once
	ready   chan struct{}
	mu      sync.Mutex
	width   int
	retryAt time.Time
}

func newRangePool(n int) *rangePool {
	return &rangePool{width: n, ready: make(chan struct{})}
}
func (p *rangePool) open() { p.once.Do(func() { close(p.ready) }) }

func (p *rangePool) enter(ctx context.Context, slot int) bool {
	if slot != 0 {
		select {
		case <-ctx.Done():
			return false
		case <-p.ready:
		}
	}
	if p.chunk.Load() > 0 {
		if err := p.pace.Wait(ctx); err != nil {
			// Wait can reject a reservation just before a deadline expires.
			<-ctx.Done()
			return false
		}
	}
	for {
		p.mu.Lock()
		width, delay := p.width, time.Until(p.retryAt)
		p.mu.Unlock()
		if slot >= width || ctx.Err() != nil {
			return false
		}
		if delay <= 0 {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(delay):
		}
	}
}

func (p *rangePool) throttle(ctx context.Context, delay time.Duration) {
	p.mu.Lock()
	p.chunk.Store(0)
	now := time.Now()
	// Several peers can get 429 at once. Reduce only once per cooldown.
	change := !now.Before(p.retryAt)
	if change {
		p.width = max(1, p.width/2)
	}
	width := p.width
	if until := now.Add(delay); until.After(p.retryAt) {
		p.retryAt = until
	}
	p.mu.Unlock()
	if change {
		ReportPhase(ctx, fmt.Sprintf("正在下载 · 降至%d连接", width))
	}
}

func partCount(size, minSplit int64) int {
	return int(max(1, min(32, size/minSplit)))
}

// Project unfinished ranges onto fixed intervals. Worker reassignment,
// completion and resuming a previous layout never shift the displayed cells.
type PartView struct {
	Done int  `json:"done"` // thousandths
	Busy bool `json:"busy,omitempty"`
}

func (d *Download) Parts() []PartView {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.ranges || d.src == nil || !d.src.Segmented || d.size <= 0 {
		return nil
	}
	n := partCount(d.size, d.opts.MinSplit)
	if n < 2 {
		return nil
	}
	parts := make([]PartView, n)
	width := d.size / int64(n)
	for i := range parts {
		start := int64(i) * width
		end := start + width
		if i == n-1 {
			end = d.size
		}
		var missing int64
		for _, s := range d.segs {
			next := s.start + s.done
			missing += max(0, min(end, s.end)-max(start, next))
			if s.busy && next >= start && next < end && next < s.end {
				parts[i].Busy = true
			}
		}
		parts[i].Done = 1000
		if missing > 0 {
			parts[i].Done = min(999, int(1000*float64(end-start-missing)/float64(end-start)))
		}
	}
	return parts
}
