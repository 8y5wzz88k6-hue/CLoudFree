package engine

import (
	"context"
	"time"
)

// Protected by pairTrial.mu. Windows include connection setup and idle time.
type pairWatch struct {
	size, bytes    int64
	since, changed time.Time
	baseline       float64
	slow           int
	limiter        *RateLimiter
	spawn          func() context.CancelFunc
}

func (w *pairWatch) reset(now time.Time, total int64, rate float64) {
	w.bytes, w.since, w.changed, w.baseline, w.slow = total, now, now, rate, 0
}

func (p *pairTrial) observe(now time.Time, total int64) {
	w := p.watch
	if w.limiter != nil && w.limiter.Rate() > 0 {
		if !p.stop {
			p.useSingle()
		}
		w.reset(now, total, 0)
		return
	}
	elapsed := now.Sub(w.since)
	if elapsed < 30*time.Second || w.size-total < 16<<20 {
		return
	}
	rate := float64(total-w.bytes) / elapsed.Seconds()
	w.bytes, w.since = total, now
	if rate <= 0 || now.Before(p.retryAt) {
		w.slow = 0
		return // stalled links are handled by the retry controller
	}
	if rate < w.baseline*0.70 {
		w.slow++
	} else {
		w.slow = 0
		w.baseline = max(w.baseline, rate)
	}
	age := now.Sub(w.changed)
	if age < 2*time.Minute || (w.slow < 2 && !(p.stop && age >= 5*time.Minute)) {
		return
	}
	// Stop only the auxiliary range. Its committed bytes remain in the allocator.
	if !p.stop {
		p.cancelHelper()
	}
	p.stop, p.decided, p.single, p.start, p.initial = false, false, 0, now, total
	p.warmed = true
	if p.phase != nil {
		p.phase("正在下载 · 单连接复测")
	}
}
