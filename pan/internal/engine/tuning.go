package engine

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"
)

// Measure useful bytes written in each window. The best stage needs at
// least 10% improvement to justify keeping the extra sockets.
type widthTrial struct {
	best int
	rate float64
}

func (t *widthTrial) sample(width, ceiling int, rate float64) (int, bool) {
	if t.best == 0 || rate > t.rate*1.10 {
		t.best, t.rate = width, rate
	}
	if width >= ceiling {
		return t.best, true
	}
	return min(ceiling, width*2), false
}

// Only start higher slots after measuring the previous tier. Stop their
// requests on rollback, leaving the written offsets in the normal journal.
func (d *Download) runTuned(parent context.Context, n int, window time.Duration) error {
	ctx, stop := context.WithCancel(parent)
	defer stop()
	results := make(chan error, n)
	cancels := make([]context.CancelFunc, 0, n)
	active := 0
	start := func(width int) {
		for len(cancels) < width {
			slot := len(cancels)
			child, cancel := context.WithCancel(ctx)
			cancels = append(cancels, cancel)
			active++
			go func() {
				if slot == 0 {
					defer d.pool.open()
				}
				err := d.runSlot(child, n, nil, false, slot)
				if child.Err() != nil && errors.Is(err, child.Err()) {
					err = nil
				}
				results <- err
			}()
		}
	}
	shrink := func(width int) {
		for _, cancel := range cancels[width:] {
			cancel()
		}
	}
	width := 8
	fixed := d.opts.TuneRanges && (!d.opts.Adaptive || n <= 8)
	if fixed {
		width = n
	}
	var trial widthTrial
	if fixed {
		ReportPhase(ctx, fmt.Sprintf("正在下载 · 内置高速 %d 路上限", n))
	} else {
		ReportPhase(ctx, "正在下载 · 8路测速")
	}
	start(width)
	t := time.NewTicker(window)
	defer t.Stop()
	ticks := t.C
	last, offset := time.Now(), d.Downloaded()
	var failure error
	var slow int
	var baseline float64
	for active > 0 {
		select {
		case err := <-results:
			active--
			if err != nil && failure == nil {
				failure = err
				ticks = nil
				stop()
			}
		case now := <-ticks:
			d.pool.mu.Lock()
			cap := d.pool.width
			d.pool.mu.Unlock()
			if cap < n || ctx.Err() != nil || (d.opts.Limiter != nil && d.opts.Limiter.Rate() > 0) {
				ticks = nil
				if cap < width {
					shrink(cap)
				}
				continue
			}
			count := d.Downloaded()
			if count <= offset {
				slow = 0
				last = now
				continue
			}
			rate := float64(count-offset) / now.Sub(last).Seconds()
			last, offset = now, count
			if fixed {
				if d.Size()-count < 16<<20 {
					ticks = nil
					continue
				}
				// Let a healthy stream run uninterrupted. Two slow intervals
				// guard against startup latency and brief network dips.
				if rate >= float64(width)*(20<<10) {
					slow = 0
					continue
				}
				slow++
				if slow >= 2 {
					baseline = rate
					ticks = nil
					stop()
				}
				continue
			}
			log.Printf("%s分段测速 %d路 %.0f KiB/s", d.opts.ProviderName, width, rate/1024)
			next, done := trial.sample(width, n, rate)
			if done || d.Size()-count < 16<<20 {
				if d.opts.TuneRanges && d.Size()-count >= 16<<20 {
					fixed, width = true, trial.best
				} else {
					ticks = nil
				}
				shrink(trial.best)
				ReportPhase(ctx, fmt.Sprintf("正在下载 · 优选%d路", trial.best))
				log.Printf("%s分段测速 选用%d路", d.opts.ProviderName, trial.best)
			} else {
				width = next
				ReportPhase(ctx, fmt.Sprintf("正在下载 · %d路测速", width))
				start(width)
			}
		}
	}
	if parent.Err() != nil {
		return parent.Err()
	}
	if baseline > 0 && failure == nil && !d.isComplete() {
		t.Stop()
		return d.runShortRanges(parent, width, n, baseline, window)
	}
	return failure
}
