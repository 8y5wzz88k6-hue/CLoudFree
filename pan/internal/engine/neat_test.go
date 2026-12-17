package engine

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNeatInstalled(t *testing.T) {
	if os.Getenv("NEAT_LOCAL_TEST") != "1" {
		t.Skip("NDM integration test")
	}
	ws, err := openNeat(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	t.Log("Verified NDM executable, peer and WebSocket handshake")
}
func TestNeatRelay(t *testing.T) {
	data := randomData(t, 2<<20)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "internal=only" || r.Header.Get("Range") == "" {
			t.Error("missing source context")
		}
		http.ServeContent(w, r, "source", time.Time{}, bytes.NewReader(data))
	}))
	defer src.Close()
	s := &Source{URL: src.URL + "/private", Size: int64(len(data)), Header: http.Header{"Cookie": {"internal=only"}}, MaxChunk: 256 << 10}
	d := New(Options{Client: src.Client(), Continuous: true, Conns: 16}, nil, State{})
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	var address string
	sent, err := d.relayNeat(ctx, s, "中文 文件.zip", func(u string) error {
		address = u
		msg := neatMessage(u, s.Size)
		if strings.Contains(msg, "private") || strings.Contains(msg, "internal") || !strings.Contains(msg, "\r\n6:normal\r\n") {
			t.Fatal("invalid message")
		}
		for _, tc := range []struct {
			method, part string
			code         int
			start, end   int
		}{
			{"HEAD", "", 200, 0, 0}, {"GET", "bytes=0-1,3-4", 416, 0, 0}, {"GET", "bytes=-10", 206, len(data) - 10, len(data)},
			{"GET", "bytes=1048576-", 206, 1 << 20, len(data)}, {"GET", "bytes=0-1048575", 206, 0, 1 << 20},
		} {
			req, _ := http.NewRequestWithContext(ctx, tc.method, u, nil)
			if tc.part != "" {
				req.Header.Set("Range", tc.part)
			}
			resp, err := src.Client().Do(req)
			if err != nil {
				return err
			}
			b, e := io.ReadAll(resp.Body)
			resp.Body.Close()
			if e != nil || resp.StatusCode != tc.code || !bytes.Equal(b, data[tc.start:tc.end]) {
				t.Fatalf("range %s: %d %d %v", tc.part, resp.StatusCode, len(b), e)
			}
		}
		return nil
	})
	if err != nil || !sent || d.Downloaded() != s.Size {
		t.Fatal(sent, err, d.Downloaded())
	}
	if resp, e := src.Client().Get(address); e == nil {
		resp.Body.Close()
		t.Fatal("relay survived completion")
	}
}

func TestTrialChoice(t *testing.T) {
	for _, tc := range []struct {
		rates []float64
		best  int
	}{{[]float64{100, 107, 99}, 8}, {[]float64{100, 130, 134}, 16}, {[]float64{100, 130, 200}, 32}} {
		var tr widthTrial
		width := 8
		for _, rate := range tc.rates {
			width, _ = tr.sample(width, 32, rate)
		}
		if width != tc.best {
			t.Fatal(width)
		}
	}
}

func TestTuneTransfer(t *testing.T) {
	data := randomData(t, 32<<20)
	var active, peak atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old; old = peak.Load() {
			if peak.CompareAndSwap(old, n) {
				break
			}
		}
		lo, hi, ok := neatRange(r.Header.Get("Range"), int64(len(data)))
		if !ok {
			t.Error("bad range")
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", lo, hi-1, len(data)))
		w.WriteHeader(206)
		for off := lo; off < hi; off += 32 << 10 {
			if _, e := w.Write(data[off:min(hi, off+(32<<10))]); e != nil {
				return
			}
			time.Sleep(17 * time.Millisecond)
		}
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "out")
	d := New(Options{Path: path, Client: server.Client(), Conns: 32, BufSize: 32 << 10}, nil, State{})
	d.src = &Source{URL: server.URL, Size: int64(len(data)), Segmented: true}
	if err := d.prepare(d.src.Size, true); err != nil {
		t.Fatal(err)
	}
	defer d.closeFile()
	d.pool = newRangePool(32)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if err := d.runTuned(ctx, 32, 130*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	b, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(b, data) || peak.Load() != 32 || !d.isComplete() {
		t.Fatal("tuning", peak.Load(), e, d.Downloaded())
	}
}
