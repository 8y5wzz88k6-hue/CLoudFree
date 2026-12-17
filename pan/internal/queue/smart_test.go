package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"pandl/internal/config"
	"pandl/internal/engine"
	"pandl/internal/share"
)

func TestSmartSelection(t *testing.T) {
	t.Setenv("CLOUDFREE_PAN_MODE", "stable")
	now := time.Now()
	m := &Manager{order: []string{"a", "b", "c"}, tasks: map[string]*Task{
		"a": {Provider: share.Quark, Status: StatusRunning},
		"b": {Provider: share.Quark, Status: StatusQueued},
		"c": {Provider: share.Pan123, Status: StatusQueued},
	}, jobs: map[string]*job{}}
	j := &job{display: &displayMeter{speed: 500 << 10}, dl: &engine.Download{}, started: now}
	m.jobs["a"] = j
	if m.nextLocked(now) != m.tasks["c"] {
		t.Fatal("new drive not preferred")
	}
	m.tasks["c"].Status = StatusPaused
	if m.nextLocked(now) != nil {
		t.Fatal("ignored warmup")
	}
	j.started = now.Add(-time.Minute)
	if m.nextLocked(now) != m.tasks["b"] {
		t.Fatal("second slot not released")
	}
	j.display.speed = 90 << 10
	if m.nextLocked(now) != nil {
		t.Fatal("slow drive contention")
	}
	j.display.speed = 500 << 10
	m.settings.SpeedLimitKB = 100
	j.speed = 95 << 10
	if m.nextLocked(now) != nil {
		t.Fatal("ignored global capacity")
	}
}

type recoveringDrive struct {
	calls atomic.Int32
	url   string
}

func (r *recoveringDrive) Resolve(_ context.Context, _ json.RawMessage, refresh bool) (*engine.Source, error) {
	r.calls.Add(1)
	if !refresh {
		return nil, fmt.Errorf("temporary disconnect")
	}
	return &engine.Source{URL: r.url, Size: 4}, nil
}

func TestSmartRetryAfterRestart(t *testing.T) {
	t.Setenv("CLOUDFREE_PAN_MODE", "stable")
	srv := httptest.NewServer(&fileServer{data: []byte("test")})
	defer srv.Close()
	r := &recoveringDrive{url: srv.URL}
	dir, out := t.TempDir(), t.TempDir()
	m := newManager(t, dir, out, nil, nil)
	m.Register(share.Quark, r)
	v, err := m.Add(AddRequest{Provider: share.Quark, Source: json.RawMessage("{}"), Name: "test", Size: 4})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "retry armed", func() bool { v, _ := m.Get(v.ID); return v.RetryAt > 0 })
	m.Close()
	m, err = New(Options{DataDir: dir, Defaults: config.Defaults(out)})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.Register(share.Quark, r)
	m.Start()
	if status(m, v.ID) != StatusFailed {
		t.Fatal("restart ignored retry delay")
	}
	waitFor(t, "recovered", func() bool { return status(m, v.ID) == StatusCompleted })
	final, _ := m.Get(v.ID)
	if r.calls.Load() != 2 || final.Verified != "文件大小" {
		t.Fatal("recovery or length check missing")
	}
	sameFile(t, final.FilePath, []byte("test"))
}

func TestSmartLength(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	m := &Manager{}
	for _, tt := range []*Task{{Size: 4, Downloaded: 4}, {Size: 3, Downloaded: 2}} {
		if m.checkLength(tt, path, true) == nil || tt.Verified != "" {
			t.Fatal("partial file passed")
		}
	}
}
