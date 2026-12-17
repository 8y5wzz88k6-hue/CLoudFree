package engine

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestSegmentsTransfer(t *testing.T) {
	data := randomData(t, 40<<20+113)
	for _, tc := range []struct {
		name               string
		conns, limit, peak int
	}{{"eight", 8, 0, 8}, {"sixteen", 16, 0, 16}, {"thirty-two", 32, 0, 32}, {"provider", 32, 4, 4}} {
		t.Run(tc.name, func(t *testing.T) {
			var active, peak atomic.Int32
			var requests atomic.Int32
			gate := make(chan struct{})
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := active.Add(1)
				defer active.Add(-1)
				for old := peak.Load(); n > old; old = peak.Load() {
					if peak.CompareAndSwap(old, n) {
						break
					}
				}
				if requests.Add(1) == int32(tc.peak) {
					close(gate)
				}
				w.Header().Set("Content-Type", "application/octet-stream")
				http.ServeContent(&gateResponse{ResponseWriter: w, gate: gate}, r, "data", time.Time{}, bytes.NewReader(data))
			}))
			defer s.Close()
			file := filepath.Join(t.TempDir(), "file")
			src := func(context.Context, bool) (*Source, error) {
				return &Source{URL: s.URL, Size: int64(len(data)), MaxConns: tc.limit, Segmented: true}, nil
			}
			opts := Options{Path: file, Client: s.Client(), Conns: tc.conns, Continuous: true}
			d := New(opts, src, State{})
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- d.Run(ctx) }()
			select {
			case <-gate:
			case <-ctx.Done():
				t.Fatal("workers did not start", peak.Load())
			}
			parts := d.Parts()
			if len(parts) != 32 {
				t.Fatal("expected 32 display parts", len(parts))
			}
			if tc.name == "eight" {
				for d.Downloaded() == 0 && ctx.Err() == nil {
					time.Sleep(2 * time.Millisecond)
				}
				cancel()
				err := <-done
				if !errors.Is(err, context.Canceled) || d.Downloaded() <= 0 || d.Downloaded() >= int64(len(data)) {
					t.Fatalf("pause failed %v %d", err, d.Downloaded())
				}
				// A canceled client's Run may return before httptest has
				// unwound the old handlers. Keep both phases independent.
				deadline := time.Now().Add(5 * time.Second)
				for active.Load() != 0 && time.Now().Before(deadline) {
					time.Sleep(time.Millisecond)
				}
				if active.Load() != 0 {
					t.Fatal("requests still active after pause", active.Load())
				}
				st := d.State()
				d = New(opts, src, st)
				ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel2()
				go func() { done <- d.Run(ctx2) }()
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(file)
			if err != nil || !bytes.Equal(got, data) {
				t.Fatal("file mismatch", err, len(got))
			}
			if int(peak.Load()) != tc.peak {
				t.Fatal("wrong parallelism", peak.Load(), "expected", tc.peak)
			}
			for _, p := range d.Parts() {
				if p.Done != 1000 || p.Busy {
					t.Fatal(p)
				}
			}
			t.Logf("verified %d bytes, 32 parts, %d concurrent requests", len(data), peak.Load())
		})
	}
}

type gateResponse struct {
	http.ResponseWriter
	gate   chan struct{}
	waited bool
}

func (g *gateResponse) WriteHeader(code int) {
	g.ResponseWriter.WriteHeader(code)
	g.ResponseWriter.(http.Flusher).Flush()
}
func (g *gateResponse) Write(data []byte) (int, error) {
	if !g.waited {
		g.waited = true
		select {
		case <-g.gate:
		case <-time.After(4 * time.Second):
		}
		time.Sleep(30 * time.Millisecond)
	}
	return g.ResponseWriter.Write(data)
}

func TestSegmentsFallback(t *testing.T) {
	data := randomData(t, 4<<20)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Write(data)
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "out")
	d := New(Options{Path: file, Client: srv.Client(), Conns: 32, Continuous: true}, func(context.Context, bool) (*Source, error) {
		return &Source{URL: srv.URL, Size: int64(len(data)), Segmented: true}, nil
	}, State{})
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := d.Run(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(data, got) || len(d.Parts()) > 0 || requests.Load() != 2 {
		t.Fatal("fallback", err, requests.Load())
	}
}

func TestSegmentsThrottle(t *testing.T) {
	p := newRangePool(8)
	p.open()
	p.throttle(context.Background(), time.Minute)
	p.throttle(context.Background(), time.Minute)
	if p.width != 4 || p.enter(context.Background(), 4) {
		t.Fatal("wrong cooldown")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if p.enter(ctx, 0) {
		t.Fatal("cancellation ignored")
	}
}

func TestSegmentsSnapshot(t *testing.T) {
	d := New(Options{MinSplit: 1}, nil, State{})
	d.src = &Source{Segmented: true}
	d.ranges = true
	d.size = 320
	d.segs = []*segment{{start: 0, end: 10, done: 2, busy: true}, {start: 22, end: 24}, {start: 27, end: 29}}
	s := d.Parts()
	if len(s) != 32 || s[0].Done != 200 || !s[0].Busy || s[1].Done != 1000 || s[2].Done != 600 {
		t.Fatal(s)
	}
}
