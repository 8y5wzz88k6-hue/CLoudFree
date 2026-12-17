package engine

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Opt-in wall-clock regression. Exercise actual HTTP ranges, including
// canceling and recreating the helper, without accessing a cloud account.
func TestContinuousHTTP(t *testing.T) {
	if os.Getenv("PANDL_LONG_TEST") != "1" {
		t.Skip("set PANDL_LONG_TEST=1 for a three minute transfer")
	}
	data := randomData(t, 80<<20)
	var slow, finish atomic.Bool
	var pairs, retests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var start, end int
		if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &start, &end); err != nil {
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
		w.WriteHeader(206)
		for start <= end {
			step := 16 << 10
			if slow.Load() {
				step = 5 << 10
			}
			if finish.Load() {
				step = 1 << 20
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
			next := min(start+step, end+1)
			if _, err := w.Write(data[start:next]); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			start = next
		}
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "sample")
	ctx, cancel := context.WithTimeout(context.Background(), 235*time.Second)
	defer cancel()
	begin := time.Now()
	ctx = WithPhaseReporter(ctx, func(s string) {
		t.Logf("%.1fs %s", time.Since(begin).Seconds(), s)
		if strings.Contains(s, "复测") {
			retests.Add(1)
		}
		if s == "正在下载 · 双连接" {
			if pairs.Add(1) == 1 {
				slow.Store(true)
			} else {
				finish.Store(true)
			}
		}
	})
	d := New(Options{Path: path, Conns: 2, Continuous: true, Client: srv.Client()}, func(context.Context, bool) (*Source, error) {
		return &Source{URL: srv.URL, Size: int64(len(data)), MaxConns: 2, ComparePair: true}, nil
	}, State{})
	if err := d.Run(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, data) || pairs.Load() != 2 || retests.Load() != 1 {
		t.Fatal("transfer or retest failed", err)
	}
}

func TestContinuousDropAndRecovery(t *testing.T) {
	now := time.Now()
	stops, starts := 0, 0
	stop := func() { stops++ }
	w := &pairWatch{size: 1 << 30, spawn: func() context.CancelFunc { starts++; return stop }}
	p := &pairTrial{watch: w, decided: true, cancelHelper: stop}
	w.reset(now, 0, 200<<10)
	var total int64
	step := func(kib int64) {
		now = now.Add(30 * time.Second)
		total += kib * 30 << 10
		p.after(total, now, nil)
	}
	for _, v := range []int64{100, 100, 200, 100} {
		step(v)
	}
	if stops != 0 {
		t.Fatal("cooldown or single dip interrupted transfer")
	}
	step(100)
	if stops != 1 || p.decided {
		t.Fatal("did not retest")
	}
	step(100)
	step(105)
	if starts != 1 || !p.stop || !p.decided {
		t.Fatal("pair failed to fall back")
	}
	for range 10 {
		step(100)
	}
	step(100)
	step(160)
	if starts != 2 || !p.decided || p.stop {
		t.Fatal("could not restore pair")
	}
	w.limiter = NewRateLimiter(100 << 10)
	step(120)
	if !p.stop || stops != 3 {
		t.Fatal("speed cap ignored")
	}
}

func TestContinuousRejectChangedSize(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Range", "bytes 0-3/6")
		w.WriteHeader(206)
		w.Write([]byte("abcd"))
	}))
	defer s.Close()
	d := New(Options{Continuous: true, Path: filepath.Join(t.TempDir(), "file"), Client: s.Client()}, func(context.Context, bool) (*Source, error) {
		return &Source{URL: s.URL, Size: 4}, nil
	}, State{})
	if err := d.Run(context.Background()); !IsPermanent(err) || d.Downloaded() != 0 {
		t.Fatalf("changed response accepted: %v", err)
	}
}

func TestContinuousRefreshPreservesRange(t *testing.T) {
	data := []byte("abcdefgh")
	var old, refreshed atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		offset := r.Header.Get("Range")
		if r.URL.Path == "/old" {
			if old.Add(1) == 1 {
				w.Header().Set("Content-Range", "bytes 0-3/8")
				w.WriteHeader(206)
				w.Write(data[:4])
				return
			}
			w.WriteHeader(502)
			return
		}
		if offset != "bytes=4-7" {
			t.Errorf("incorrect resume offset: %s", offset)
		}
		http.ServeContent(w, r, "data", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "file")
	d := New(Options{Continuous: true, Path: path, Client: srv.Client()}, func(_ context.Context, refresh bool) (*Source, error) {
		url := srv.URL + "/old"
		if refresh {
			refreshed.Add(1)
			url = srv.URL + "/new"
		}
		return &Source{URL: url, Size: 8}, nil
	}, State{})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := d.Run(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, data) || refreshed.Load() != 1 {
		t.Fatal("recovery failed", err)
	}
}
