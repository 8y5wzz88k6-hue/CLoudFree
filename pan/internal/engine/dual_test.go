package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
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

func testAria(t *testing.T) string {
	t.Helper()
	path := os.Getenv("PANDL_ARIA_TEST")
	if path == "" {
		t.Skip("set PANDL_ARIA_TEST to verified aria2c.exe")
	}
	if checkedAria(path) == "" {
		t.Fatal("binary checksum mismatch")
	}
	return path
}

func TestDualRound(t *testing.T) {
	path := testAria(t)
	data := randomData(t, 8<<20)
	var active, peak atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Demo") != "private" {
			t.Error("lost auth")
		}
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old; old = peak.Load() {
			if peak.CompareAndSwap(old, n) {
				break
			}
		}
		time.Sleep(60 * time.Millisecond)
		http.ServeContent(w, r, "x", time.Time{}, bytes.NewReader(data))
	}))
	defer server.Close()
	d := New(Options{Path: filepath.Join(t.TempDir(), "下载 样本"), Client: server.Client(), Conns: 4, Continuous: true, AriaPath: path}, nil, State{})
	d.src = &Source{Size: int64(len(data)), URL: server.URL, Header: http.Header{"X-Demo": {"private"}}}
	if err := d.prepare(d.src.Size, true); err != nil {
		t.Fatal(err)
	}
	defer d.closeFile()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := d.ariaRound(ctx, d.planPieces(1<<20, 8), 4); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(d.opts.Path)
	if err != nil || !bytes.Equal(got, data) || !d.isComplete() || peak.Load() != 4 || d.ActiveConns() != 0 {
		t.Fatalf("bad round: peak=%d got=%d err=%v", peak.Load(), d.Downloaded(), err)
	}
	t.Logf("verified %d bytes, %d simultaneous requests", len(data), peak.Load())
}

func TestDualEligibility(t *testing.T) {
	d := New(Options{Continuous: true, Conns: 4, AriaPath: "example"}, nil, State{})
	d.src = &Source{URL: "https://example.invalid/file", Size: 64 << 20, AriaLimit: 4, ComparePair: true}
	d.ranges = true
	if !d.canCompare() {
		t.Fatal("eligible source skipped")
	}
	d.opts.Limiter = NewRateLimiter(1024)
	if d.canCompare() {
		t.Fatal("ignored limiter")
	}
	d.opts.Limiter = nil
	d.src.AriaLimit = 2
	if d.canCompare() {
		t.Fatal("exceeded cap")
	}
	d.src.AriaLimit = 4
	d.src.NoRange = true
	if d.canCompare() {
		t.Fatal("no range")
	}
}

func TestDualJournal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal")
	d := New(Options{Path: path, Conns: 1}, nil, State{})
	if err := d.prepare(20, true); err != nil {
		t.Fatal(err)
	}
	defer d.closeFile()
	p := &ariaPiece{start: 5, size: 5}
	digest := sha256.Sum256([]byte("12345"))
	p.digest.Store(&digest)
	if err := os.WriteFile(path+".piece", []byte("54321"), 0600); err != nil {
		t.Fatal(err)
	}
	if d.commitPiece(p, path+".piece", true) == nil || d.Downloaded() != 0 {
		t.Fatal("corrupt data accepted")
	}
	if err := os.WriteFile(path+".piece", []byte("12345"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := d.commitPiece(p, path+".piece", true); err != nil {
		t.Fatal(err)
	}
	st := d.Checkpoint()
	if len(st.Segments) != 2 || st.Segments[0].End != 5 || st.Segments[1].Start != 10 || d.Downloaded() != 5 {
		t.Fatal("checkpoint lost range", st)
	}
}

func TestDualTransfer(t *testing.T) {
	path := testAria(t)
	data := randomData(t, 112<<20)
	for _, mode := range []string{"scale", "reject", "pause", "capped", "eight"} {
		t.Run(mode, func(t *testing.T) {
			var alternative, back, chosen, eight atomic.Bool
			var count atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var start, end int
				if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &start, &end); err != nil || end-start+1 > 4<<20 {
					t.Errorf("bad range %s", r.Header.Get("Range"))
					w.WriteHeader(400)
					return
				}
				if alternative.Load() && !back.Load() {
					if mode == "reject" {
						w.WriteHeader(502)
						return
					}
					if mode == "capped" {
						time.Sleep(900 * time.Millisecond)
					}
				}
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
				w.WriteHeader(206)
				for start <= end {
					next := min(start+128<<10, end+1)
					select {
					case <-r.Context().Done():
						return
					case <-time.After(15 * time.Millisecond):
					}
					if _, err := w.Write(data[start:next]); err != nil {
						return
					}
					start = next
				}
				count.Add(1)
			}))
			defer srv.Close()
			file := filepath.Join(t.TempDir(), "transfer")
			src := func(context.Context, bool) (*Source, error) {
				cap := 4
				if mode == "eight" {
					cap = 8
				}
				return &Source{URL: srv.URL, Size: int64(len(data)), MaxChunk: 4 << 20, MaxConns: 2, AriaLimit: cap, ComparePair: true}, nil
			}
			opts := Options{Path: file, Client: srv.Client(), AriaPath: path, Conns: 8, Continuous: true}
			d := New(opts, src, State{})
			ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
			defer stop()
			ctx = WithPhaseReporter(ctx, func(phase string) {
				t.Log(phase)
				if strings.Contains(phase, "Aria2") {
					if strings.Contains(phase, "8路") {
						eight.Store(true)
					}
					alternative.Store(true)
					if !strings.Contains(phase, "测速") {
						chosen.Store(true)
					}
					if mode == "pause" {
						time.AfterFunc(220*time.Millisecond, stop)
					}
				} else if alternative.Load() {
					back.Store(true)
				}
			})
			err := d.Run(ctx)
			if mode == "pause" {
				if !errors.Is(err, context.Canceled) || d.Downloaded() == 0 {
					t.Fatal("pause failed", err)
				}
				opts.AriaPath = ""
				d = New(opts, src, d.State())
				err = d.Run(context.Background())
			}
			if err != nil || !alternative.Load() {
				t.Fatalf("transfer failed: %v", err)
			}
			if mode != "eight" && eight.Load() {
				t.Fatal("exceeded provider limit")
			}
			if mode == "eight" && !eight.Load() {
				t.Fatal("8-way trial not attempted")
			}
			if mode == "scale" && !chosen.Load() {
				t.Fatal("faster scheduler not chosen")
			}
			if (mode == "reject" || mode == "capped") && (!back.Load() || chosen.Load()) {
				t.Fatal("fallback failed")
			}
			got, err := os.ReadFile(file)
			if err != nil || !bytes.Equal(got, data) {
				t.Fatal("bad output", err)
			}
			if entries, _ := os.ReadDir(filepath.Dir(file)); len(entries) != 1 {
				t.Fatalf("scratch not cleaned %v", entries)
			}
			t.Log("file verified, requests", count.Load())
		})
	}
}
