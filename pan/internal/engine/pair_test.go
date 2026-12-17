package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Slow transfers that cannot complete their first 4 MiB request during the trial.
func TestPairInFlight(t *testing.T) {
	for _, tc := range []struct {
		cap, limit int
		want       string
	}{
		{1, 4, "单连接"}, {2, 2, "双连接"}, {2, 4, "双连接"}, {4, 4, "四连接"},
	} {
		t.Run(fmt.Sprintf("cap=%d-limit=%d", tc.cap, tc.limit), func(t *testing.T) {
			t.Parallel()
			const size = 80 << 20
			var live atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var a, b int64
				if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &a, &b); err != nil || b-a+1 != 4<<20 {
					http.Error(w, "unexpected range", 400)
					return
				}
				live.Add(1)
				defer live.Add(-1)
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", a, b, size))
				w.WriteHeader(206)
				buf := make([]byte, 24<<10)
				ticker := time.NewTicker(500 * time.Millisecond)
				defer ticker.Stop()
				for {
					select {
					case <-r.Context().Done():
						return
					case <-ticker.C:
						n := len(buf)
						if count := int(live.Load()); count > tc.cap {
							n = n * tc.cap / count
						}
						if _, err := w.Write(buf[:n]); err != nil {
							return
						}
						w.(http.Flusher).Flush()
					}
				}
			}))
			defer srv.Close()
			ctx, stop := context.WithTimeout(context.Background(), 85*time.Second)
			defer stop()
			begin := time.Now()
			var trial, quad time.Duration
			final := ""
			ctx = WithPhaseReporter(ctx, func(phase string) {
				t.Logf("%.1fs %s", time.Since(begin).Seconds(), phase)
				if strings.Contains(phase, "双连接测速") {
					trial = time.Since(begin)
				}
				if strings.Contains(phase, "四连接测速") {
					quad = time.Since(begin)
				}
				if !strings.Contains(phase, "测速") {
					final = phase
					stop()
				}
			})
			opts := Options{Path: filepath.Join(t.TempDir(), "file"), Client: testClient(t), Conns: tc.limit}
			d := New(opts, func(context.Context, bool) (*Source, error) {
				return &Source{URL: srv.URL, Size: size, MaxChunk: 4 << 20, MaxConns: 4, ComparePair: true}, nil
			}, State{})
			err := d.Run(ctx)
			want := "正在下载 · " + tc.want
			if tc.limit >= 4 && tc.cap >= 2 {
				if quad < 36*time.Second || quad > 41*time.Second || time.Since(begin)-quad < 36*time.Second {
					t.Fatalf("quad trial %v", quad)
				}
			} else if quad != 0 {
				t.Fatal("unexpected quad trial")
			}
			if !errors.Is(err, context.Canceled) || trial < 12*time.Second || trial > 16*time.Second || final != want || d.Downloaded() >= 4<<20*int64(tc.limit) {
				t.Fatalf("trial=%v phase=%s bytes=%d err=%v", trial, final, d.Downloaded(), err)
			}
		})
	}
}

func TestPairDecision(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		got  int64
		stop bool
	}{{8 << 20, false}, {4 << 20, true}} {
		p := &pairTrial{ready: make(chan struct{}), start: now, initial: 10 << 20}
		p.after(14<<20, now.Add(32*time.Second), nil)
		if p.single != 128<<10 {
			t.Fatalf("baseline %v", p.single)
		}
		p.after(14<<20+tc.got, now.Add(64*time.Second), nil)
		if !p.decided || p.stop != tc.stop {
			t.Fatal("incorrect decision")
		}
		p.after(24<<20, now, &ThrottleError{Wait: 60 * time.Second})
		if !p.stop || p.retryAt.Before(now.Add(60*time.Second)) {
			t.Fatal("throttle ignored")
		}
	}
}

func TestPairRangeResume(t *testing.T) {
	for _, tc := range []struct {
		name   string
		conns  int
		reject bool
	}{{"one", 1, false}, {"two", 8, false}, {"fallback", 8, true}} {
		t.Run(tc.name, func(t *testing.T) {
			var active, peak, denied atomic.Int32
			s := &testServer{data: randomData(t, 12<<20)}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := active.Add(1)
				if n > 1 && tc.reject {
					active.Add(-1)
					denied.Add(1)
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				if n > peak.Load() {
					peak.Store(n)
				}
				select {
				case <-r.Context().Done():
					active.Add(-1)
					return
				case <-time.After(50 * time.Millisecond):
					active.Add(-1)
				}
				http.ServeContent(w, r, "test.bin", time.Time{}, bytes.NewReader(s.data))
			}))
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			src := func(context.Context, bool) (*Source, error) {
				return &Source{URL: srv.URL, Size: int64(len(s.data)), MaxChunk: 1 << 20, MaxConns: 2, ComparePair: true}, nil
			}
			opts := Options{Path: filepath.Join(t.TempDir(), "file"), Client: testClient(t), Conns: tc.conns}
			var st State
			if tc.name == "two" {
				d := New(opts, src, st)
				part, stop := context.WithCancel(ctx)
				defer stop()
				done := make(chan error, 1)
				go func() { done <- d.Run(part) }()
				for d.Downloaded() < 2<<20 && ctx.Err() == nil {
					time.Sleep(5 * time.Millisecond)
				}
				stop()
				if err := <-done; !errors.Is(err, context.Canceled) {
					t.Fatalf("pause: %v", err)
				}
				st = d.State()
				// The server may still be draining a cancelled request from the previous run.
				for active.Load() > 0 && ctx.Err() == nil {
					time.Sleep(time.Millisecond)
				}
				if !st.Started || d.Downloaded() == 0 {
					t.Fatal("empty checkpoint")
				}
			}
			start := time.Now()
			if err := New(opts, src, st).Run(ctx); err != nil {
				t.Fatal(err)
			}
			t.Logf("elapsed %s, peak %d, rejected %d", time.Since(start), peak.Load(), denied.Load())
			if tc.reject && denied.Load() != 1 {
				t.Fatal("did not fall back once")
			}
			if !tc.reject && peak.Load() != int32(min(2, tc.conns)) {
				t.Fatal("wrong concurrency")
			}
			checkFile(t, opts.Path, s.data)
		})
	}
}
