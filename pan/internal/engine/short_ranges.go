package engine

import (
	"context"
	"fmt"
	"log"
	"time"

	"golang.org/x/time/rate"
)

const smallRange = 32 << 10

// Compare sustained writes, including time spent waiting for requests. Only
// try a larger block if the current one nearly saturates the request budget.
type rangeTrial struct {
	baseline, bestRate float64
	best               int64
	decided            bool
	dips               int
	saturated          int
	rejected           int64
}

func (t *rangeTrial) sample(chunk int64, speed float64, width int) int64 {
	canGrow := chunk < 1<<20 && chunk*2 != t.rejected && speed >= float64(width)*float64(chunk)*0.8
	if t.decided {
		// A recovering connection must not stay capped by the small-block
		// request budget. Recheck only after sustained saturation.
		if canGrow {
			t.saturated++
			if t.saturated >= 2 {
				t.saturated, t.dips = 0, 0
				t.best, t.bestRate, t.decided = chunk, speed, false
				return chunk * 2
			}
		} else {
			t.saturated = 0
		}
		if speed < t.baseline*1.10 {
			t.dips++
			if t.dips >= 2 {
				return 0
			}
		} else {
			t.dips = 0
		}
		return chunk
	}
	if speed > t.baseline*1.2 && speed >= t.bestRate*0.95 {
		t.best, t.bestRate = chunk, speed
		if canGrow {
			return chunk * 2
		}
	} else if t.best != 0 {
		// A bigger block didn't help. Stay with the winner instead of
		// oscillating on every pair of saturated samples.
		t.rejected = chunk
	}
	t.decided = true
	return t.best
}

// All long-range workers have joined and committed their offsets. Reuse the
// same file, journal, HTTP client, throttle state and approved concurrency.
func (d *Download) runShortRanges(ctx context.Context, width, ceiling int, baseline float64, window time.Duration) error {
	p := d.pool
	p.pace = rate.NewLimiter(rate.Limit(width), 2)
	p.mu.Lock()
	if p.width < ceiling || d.opts.Limiter != nil && d.opts.Limiter.Rate() > 0 {
		p.mu.Unlock()
		return d.runParallel(ctx, width)
	}
	p.chunk.Store(smallRange)
	p.mu.Unlock()
	log.Printf("%s分段优化 %d路 长段 %.0f KiB/s", d.opts.ProviderName, width, baseline/1024)
	ReportPhase(ctx, fmt.Sprintf("正在下载 · %d路短段测速", width))

	trial := rangeTrial{baseline: baseline}
	last, offset := time.Now(), d.Downloaded()
	result := make(chan error, 1)
	go func() { result <- d.runParallel(ctx, width) }()
	t := time.NewTicker(window)
	defer t.Stop()
	for {
		select {
		case err := <-result:
			return err
		case now := <-t.C:
			chunk := p.chunk.Load()
			if chunk == 0 || ctx.Err() != nil {
				return <-result
			}
			count := d.Downloaded()
			speed := float64(count-offset) / now.Sub(last).Seconds()
			last, offset = now, count
			wasDecided := trial.decided
			next := trial.sample(chunk, speed, width)
			if d.opts.Limiter != nil && d.opts.Limiter.Rate() > 0 {
				next = 0
			}
			// A concurrent HTTP 429/503 permanently vetoes this trial.
			if !p.chunk.CompareAndSwap(chunk, next) {
				return <-result
			}
			if !wasDecided || next != chunk {
				log.Printf("%s分段优化 %d路 %d KiB 块 %.0f KiB/s，下一块上限 %d KiB（0 为长段）", d.opts.ProviderName, width, chunk/1024, speed/1024, next/1024)
			}
			if next == 0 {
				ReportPhase(ctx, fmt.Sprintf("正在下载 · 内置高速 %d 路上限", width))
				return <-result
			}
			if !trial.decided && next != chunk {
				ReportPhase(ctx, fmt.Sprintf("正在下载 · %d路测速 %d KiB", width, next/1024))
			}
			if trial.decided && !wasDecided {
				ReportPhase(ctx, fmt.Sprintf("正在下载 · %d路优选 %d KiB", width, next/1024))
			}
		}
	}
}
