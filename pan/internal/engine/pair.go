package engine

import (
	"context"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"
)

func retryAfter(value string, now time.Time) time.Duration {
	if secs, err := strconv.ParseUint(value, 10, 32); err == nil {
		return time.Duration(secs) * time.Second
	}
	if when, err := http.ParseTime(value); err == nil && when.After(now) {
		return when.Sub(now)
	}
	return 0
}

// Each step compares actual writes, including request overhead. All workers
// use the usual range allocator, checkpoint and integrity checks.
type pairTrial struct {
	compare       func(nativeChoice)
	watch         *pairWatch
	provider      string
	mu            sync.Mutex
	ready         chan struct{}
	extraReady    chan struct{}
	cancelExtra   context.CancelFunc
	double        float64
	start         time.Time
	initial       int64
	single        float64
	warmed        bool
	stop, decided bool
	retryAt       time.Time
	cancelHelper  context.CancelFunc
	phase         func(string)
}

func (d *Download) runPair(ctx context.Context, limit int) error {
	return d.runNative(ctx, limit, nativeChoice{})
}

func (d *Download) runNative(ctx context.Context, limit int, resume nativeChoice) error {
	wctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	hctx, stopHelper := context.WithCancel(wctx)
	defer stopHelper()
	extraCtx, stopExtra := context.WithCancel(hctx)
	defer stopExtra()
	p := &pairTrial{provider: d.opts.ProviderName, start: time.Now(), initial: d.Downloaded(), ready: make(chan struct{}),
		cancelHelper: stopHelper, phase: func(s string) { ReportPhase(wctx, s) }}
	var workers sync.WaitGroup
	if d.opts.Continuous && limit == 2 {
		p.watch = &pairWatch{size: d.Size(), limiter: d.opts.Limiter}
		p.watch.spawn = func() context.CancelFunc {
			next, stop := context.WithCancel(wctx)
			workers.Add(1)
			go func() {
				defer workers.Done()
				if err := d.worker(next, limit, p, true); err != nil && next.Err() == nil {
					cancel(err)
				}
			}()
			return stop
		}
	}
	if limit >= 4 && d.Size()-p.initial >= 32<<20 {
		p.extraReady, p.cancelExtra = make(chan struct{}), stopExtra
	}
	var choice nativeChoice
	gate := p.ready
	if resume.rate > 0 {
		p.decided, p.warmed = true, true
		p.watch.reset(p.start, p.initial, resume.rate)
		if resume.conns == 2 {
			close(p.ready)
			p.ready = nil
			p.phase("正在下载 · 原生双连接")
		} else {
			p.useSingle()
		}
	} else {
		if p.watch != nil && d.canCompare() {
			p.compare = func(c nativeChoice) {
				if d.Size()-d.Downloaded() >= 16<<20 && wctx.Err() == nil {
					choice = c
					cancel(errSwitch)
				}
			}
		}
		p.phase("正在下载 · 单连接测速")
	}
	// A single HTTP range can last over a minute. Also sample while it is in flight.
	sampled := make(chan struct{})
	go func() {
		defer close(sampled)
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-wctx.Done():
				return
			case <-ticker.C:
				p.after(d.Downloaded(), time.Now(), nil)
				p.mu.Lock()
				finished := p.watch == nil && (p.stop || p.decided)
				p.mu.Unlock()
				if finished {
					return
				}
			}
		}
	}()
	helper := func(workerCtx context.Context, gate <-chan struct{}) {
		defer workers.Done()
		select {
		case <-workerCtx.Done():
			return
		case <-gate:
		}
		if err := d.worker(workerCtx, limit, p, true); err != nil && workerCtx.Err() == nil {
			cancel(err)
		}
	}
	if resume.conns != 1 {
		workers.Add(1)
		go helper(hctx, gate)
	}
	if p.extraReady != nil {
		workers.Add(2)
		go helper(extraCtx, p.extraReady)
		go helper(extraCtx, p.extraReady)
	}
	err := d.worker(wctx, limit, p, false)
	cancel(err)
	<-sampled
	workers.Wait()
	if context.Cause(wctx) == errSwitch {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return d.runAlternative(ctx, choice)
	}
	if err != nil {
		return context.Cause(wctx)
	}
	return nil
}

func (p *pairTrial) useSingle() {
	p.stop = true
	p.ready = nil
	if p.cancelHelper != nil {
		p.cancelHelper()
	}
	if p.phase != nil {
		p.phase("正在下载 · 单连接")
	}
}

func (p *pairTrial) before(ctx context.Context, helper bool) bool {
	p.mu.Lock()
	stop, delay := p.stop, time.Until(p.retryAt)
	p.mu.Unlock()
	if helper && stop || ctx.Err() != nil {
		return false
	}
	if delay > 0 {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(delay):
		}
	}
	return true
}

func (p *pairTrial) after(total int64, now time.Time, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err != nil {
		if classify(err) == kindThrottle {
			p.retryAt = now.Add(max(5*time.Second, throttleWait(err)))
		}
		if !p.stop {
			log.Printf("%s下载助手：请求异常，本次使用单连接", p.provider)
			p.useSingle()
		}
		if p.watch != nil {
			p.decided = true
			p.watch.reset(now, total, 0)
		}
		return
	}
	if p.watch != nil && p.decided {
		p.observe(now, total)
		return
	}
	if p.stop || p.decided || total <= p.initial {
		return
	}
	elapsed := now.Sub(p.start)
	if elapsed <= 0 {
		return
	}
	rate := float64(total-p.initial) / elapsed.Seconds()
	if p.single == 0 {
		// Exclude the first connection handshake and first chunk from a slow
		// transfer's baseline. Otherwise startup latency alone can make two
		// connections look faster even under a shared bandwidth cap.
		if !p.warmed && elapsed < 3*time.Second && total-p.initial < 256<<10 {
			p.warmed, p.initial, p.start = true, total, now
			return
		}
		if total-p.initial < 256<<10 || (elapsed < 12*time.Second && total-p.initial < 4<<20) {
			return
		}
		p.single, p.start, p.initial = rate, now, total
		log.Printf("%s下载助手：单连接 %.0f KiB/s，用时 %.1f 秒，开始比较双连接", p.provider, rate/1024, elapsed.Seconds())
		if p.phase != nil {
			p.phase("正在下载 · 双连接测速")
		}
		if p.ready != nil {
			close(p.ready)
			p.ready = nil
		} else {
			p.cancelHelper = p.watch.spawn()
		}
		return
	}
	// Give the last step a longer window to average out short bursts.
	window := 24 * time.Second
	if p.double != 0 {
		window = 36 * time.Second
	}
	if elapsed < window && total-p.initial < 16<<20 {
		return
	}
	if p.double != 0 {
		p.decided = true
		conns := 4
		if rate < p.double*1.15 {
			p.cancelExtra()
			conns = 2
		}
		if p.phase != nil {
			if conns == 4 {
				p.phase("正在下载 · 四连接")
			} else {
				p.phase("正在下载 · 双连接")
			}
		}
		log.Printf("%s下载助手：双连接 %.0f KiB/s，四连接 %.0f KiB/s，选用 %d 条连接", p.provider, p.double/1024, rate/1024, conns)
		return
	}
	if p.extraReady != nil && rate >= p.single*1.15 {
		p.double, p.initial, p.start = rate, total, now
		log.Printf("%s下载助手：单连接 %.0f KiB/s，双连接 %.0f KiB/s，开始比较四连接", p.provider, p.single/1024, rate/1024)
		if p.phase != nil {
			p.phase("正在下载 · 四连接测速")
		}
		close(p.extraReady)
		return
	}
	p.decided = true
	conns := 2
	if rate < p.single*1.15 {
		conns = 1
		p.useSingle()
	} else if p.phase != nil {
		p.phase("正在下载 · 双连接")
	}
	if p.watch != nil {
		p.watch.reset(now, total, rate)
		if p.stop {
			p.watch.baseline = p.single
		}
	}
	log.Printf("%s下载助手：单连接 %.0f KiB/s，双连接 %.0f KiB/s，选用 %d 条连接", p.provider, p.single/1024, rate/1024, conns)
	if p.compare != nil && rate >= p.single*.85 {
		p.compare(nativeChoice{rate: p.watch.baseline, conns: conns})
	}
}
