package engine

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

var errSwitch = errors.New("双引擎测速")

type nativeChoice struct {
	conns int
	rate  float64
}

// Only the checked portable binary next to pan-engine can participate.
// Do not pick an executable from PATH or the download directory.
const ariaDigest = "be2099c214f63a3cb4954b09a0becd6e2e34660b886d4c898d260febfe9d70c2"

func checkedAria(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil || fmt.Sprintf("%x", h.Sum(nil)) != ariaDigest {
		return ""
	}
	return path
}

var bundledPath = sync.OnceValue(func() string {
	exe, err := os.Executable()
	if err != nil || runtime.GOOS != "windows" {
		return ""
	}
	return checkedAria(filepath.Join(filepath.Dir(exe), "aria2", "aria2c.exe"))
})

func BundledAria() string {
	if os.Getenv("CLOUDFREE_PAN_MODE") != "stable" && os.Getenv("CLOUDFREE_BAIDU_MODE") != "stable" {
		return ""
	}
	return bundledPath()
}

func (d *Download) canCompare() bool {
	if d.opts.AriaPath == "" || !d.opts.Continuous || d.opts.Conns < 4 ||
		d.opts.Limiter != nil && d.opts.Limiter.Rate() > 0 {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.src
	return d.ranges && s != nil && s.URL != "" && s.Size >= 64<<20 && s.ComparePair &&
		s.AriaLimit >= 4 && !s.NoRange && s.Decrypt == nil && s.Open == nil && s.Fetch == nil
}

// All native writers have stopped before this method. Each round uses only
// missing bytes. Include child startup, validation and disk I/O in its rate.
func (d *Download) runAlternative(ctx context.Context, native nativeChoice) error {
	width := 4
	base := native.rate
	trial := true
	slow := 0
	bestWidth := 0
	for d.canCompare() && d.Size()-d.Downloaded() >= 4<<20 {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		label := fmt.Sprintf("正在下载 · Aria2 %d路", width)
		if trial {
			label += "测速"
		}
		ReportPhase(ctx, label)
		before, begin := d.Downloaded(), time.Now()
		seconds := 16
		if !trial {
			seconds = 32
		}
		// Limit transient disk usage, including when several jobs are active.
		piece := min(int64(4<<20), max(int64(128<<10), int64(base*float64(seconds)/float64(2*width))))
		if cap := d.src.MaxChunk; cap > 0 {
			piece = min(piece, cap)
		}
		pieces := d.planPieces(piece, 2*width)
		if len(pieces) < width {
			break
		}
		timeout := time.Duration(seconds*2+4) * time.Second
		window, stop := context.WithTimeout(ctx, timeout)
		err := d.ariaRound(window, pieces, width)
		stop()
		d.mu.Lock()
		remaining := d.segs[:0]
		for _, s := range d.segs {
			if s.remaining() > 0 {
				remaining = append(remaining, s)
			}
		}
		d.segs = remaining
		d.mu.Unlock()
		elapsed := time.Since(begin)
		got := d.Downloaded() - before
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if IsPermanent(err) {
				return err
			}
			if classify(err) == kindThrottle {
				ReportPhase(ctx, "服务端繁忙 · 等待重试")
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(max(5*time.Second, throttleWait(err))):
				}
				native.conns = 1
			}
			log.Printf("%s双引擎：Aria2 %d路中止 (%T)，回到原生", d.opts.ProviderName, width, err)
			break
		}
		if got <= 0 {
			break
		}
		rate := float64(got) / elapsed.Seconds()
		if trial {
			log.Printf("%s双引擎：原生 %.0f KiB/s，Aria2 %d路 %.0f KiB/s", d.opts.ProviderName, native.rate/1024, width, rate/1024)
			if rate < base*1.15 {
				if bestWidth == 0 || rate < native.rate*.85 {
					break
				}
				width = bestWidth
			} else {
				base, bestWidth = rate, width
				if width == 4 && min(d.opts.Conns, d.src.AriaLimit) >= 8 && d.Size()-d.Downloaded() >= 32<<20 {
					width = 8
					continue
				}
			}
			trial = false
			log.Printf("%s双引擎：选用 Aria2 %d路", d.opts.ProviderName, width)
		} else if rate < native.rate || rate < base*.65 {
			slow++
			if slow >= 2 {
				break
			}
		} else {
			slow = 0
			base = base*.7 + rate*.3
		}
	}
	if d.isComplete() {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	log.Printf("%s双引擎：原生 %d 路继续", d.opts.ProviderName, native.conns)
	return d.runNative(ctx, 2, native)
}
