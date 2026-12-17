package engine

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// Stop with four ranges active, reload the persisted state, and hash the result.
func TestQuadResume(t *testing.T) {
	data := randomData(t, 64<<20)
	var pending atomic.Int32
	four := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count := pending.Add(1)
		defer pending.Add(-1)
		if count == 4 {
			select {
			case four <- struct{}{}:
			default:
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(80 * time.Millisecond):
		}
		http.ServeContent(w, r, "data.bin", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	src := func(context.Context, bool) (*Source, error) {
		return &Source{URL: srv.URL, Size: int64(len(data)), MaxChunk: 1 << 20, MaxConns: 4, ComparePair: true}, nil
	}
	opts := Options{Path: filepath.Join(t.TempDir(), "resume.bin"), Client: testClient(t), Conns: 8}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	initial, stop := context.WithCancel(ctx)
	defer stop()
	first := New(opts, src, State{})
	done := make(chan error, 1)
	go func() { done <- first.Run(initial) }()
	select {
	case <-four:
		stop()
	case err := <-done:
		t.Fatalf("did not reach four connections: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("pause: %v", err)
	}
	if first.Downloaded() < 20<<20 {
		t.Fatal("four connections started before the first two stages completed")
	}
	resumed := New(opts, src, first.State())
	if resumed.Downloaded() != first.Downloaded() {
		t.Fatal("checkpoint mismatch")
	}
	if err := resumed.Run(ctx); err != nil {
		t.Fatal(err)
	}
	checkFile(t, opts.Path, data)
}
