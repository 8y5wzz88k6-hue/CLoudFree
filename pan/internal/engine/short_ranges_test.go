package engine

import (
	"bytes"
	"context"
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

func TestRangeTrial(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rates []int
		want  []int64
	}{
		{"no gain", []int{245}, []int64{0}},
		{"slow again", []int{409, 210, 410, 205, 201}, []int64{32, 32, 32, 32, 0}},
		{"keep larger", []int{852, 910}, []int64{64, 64}},
		{"restore smaller", []int{852, 301, 880, 880, 880}, []int64{64, 32, 32, 32, 32}},
		{"recovery", []int{400, 900, 900, 1750, 3300, 3500}, []int64{32, 32, 64, 128, 256, 256}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trial := rangeTrial{baseline: 217 * 1024}
			chunk := int64(smallRange)
			for i, r := range tc.rates {
				chunk = trial.sample(chunk, float64(r)*1024, 31)
				if chunk != tc.want[i]*1024 {
					t.Fatalf("sample %d got %d", i, chunk)
				}
			}
		})
	}
	p := newRangePool(31)
	p.chunk.Store(smallRange)
	p.throttle(context.Background(), time.Minute)
	if p.chunk.Load() != 0 || p.width != 15 {
		t.Fatal("throttle must disable short ranges")
	}
}

// Simulated origin: initial 24 KiB followed by 7 KiB per second on
// each response. These assumptions are not a prediction for a real CDN.
func TestQuarkSlowRangesResume(t *testing.T) {
	if os.Getenv("PANDL_LONG_TEST") != "1" {
		t.Skip("set PANDL_LONG_TEST=1 for the paced HTTP simulation")
	}
	data := randomData(t, 65<<20+89)
	var fast atomic.Bool
	var short atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lo, hi, ok := neatRange(r.Header.Get("Range"), int64(len(data)))
		if !ok {
			t.Error("invalid range")
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", lo, hi-1, len(data)))
		w.WriteHeader(206)
		if fast.Load() {
			w.Write(data[lo:hi])
			return
		}
		if hi-lo == smallRange {
			short.Add(1)
		}
		block := int64(24 << 10)
		for lo < hi {
			end := min(hi, lo+block)
			if _, err := w.Write(data[lo:end]); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			lo = end
			if lo == hi {
				return
			}
			block = 7 << 10
			select {
			case <-r.Context().Done():
				return
			case <-time.After(time.Second):
			}
		}
	}))
	defer srv.Close()
	opts := Options{Path: filepath.Join(t.TempDir(), "data"), Client: srv.Client(), Conns: 31, Continuous: true, TuneRanges: true}
	src := func(context.Context, bool) (*Source, error) {
		return &Source{URL: srv.URL, Size: int64(len(data)), Segmented: true}, nil
	}
	d := New(opts, src, State{})
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	ctx = WithPhaseReporter(ctx, func(phase string) {
		if strings.Contains(phase, "路优选") {
			cancel()
		}
	})
	if err := d.Run(ctx); !errors.Is(err, context.Canceled) || short.Load() == 0 || d.ActiveConns() != 0 || d.Downloaded() == 0 {
		t.Fatal("pause after selection", err, short.Load(), d.ActiveConns(), d.Downloaded())
	}
	st := d.State()
	t.Logf("short requests %d, saved %d bytes", short.Load(), d.Downloaded())
	fast.Store(true)
	resumed := New(opts, src, st)
	ctx2, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	if err := resumed.Run(ctx2); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(opts.Path)
	if err != nil || !bytes.Equal(got, data) || resumed.Downloaded() != int64(len(data)) {
		t.Fatal("resumed file mismatch", err)
	}
}
