package queue

import (
	"encoding/json"
	"hash/crc64"
	"net/http"
	"net/http/httptest"
	"os"
	"pandl/internal/config"
	"pandl/internal/engine"
	"pandl/internal/share"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

type segmentedRecorder struct {
	*recorder
	sampled atomic.Bool
}

func (r *segmentedRecorder) Progress(p Progress) {
	for _, it := range p.Items {
		if len(it.Parts) == 32 && it.Conns > 1 && it.Conns <= 8 {
			for _, cell := range it.Parts {
				if cell.Busy && cell.Done > 0 && cell.Done < 1000 {
					r.sampled.Store(true)
				}
			}
		}
	}
}

func TestSegmentsQueue(t *testing.T) {
	t.Setenv("CLOUDFREE_PAN_MODE", "stable")
	data := randBytes(64 << 20)
	srv := httptest.NewServer(&fileServer{data: data, slow: 6 * time.Millisecond})
	defer srv.Close()
	events := &segmentedRecorder{recorder: newRecorder()}
	m := newManager(t, t.TempDir(), t.TempDir(), events, func(s *config.Settings) { s.Segmented = true; s.ConnsPerTask = 8 })
	defer m.Close()
	m.Register(share.Quark, driveFixture{srv.URL})
	task, err := m.Add(AddRequest{Provider: share.Quark, Source: json.RawMessage("{}"), Name: "test", Size: int64(len(data))})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "segments", func() bool { return status(m, task.ID) == StatusCompleted || status(m, task.ID) == StatusFailed })
	v, _ := m.Get(task.ID)
	if !events.sampled.Load() || v.Status != StatusCompleted || v.Verified != "文件大小" {
		t.Fatal("expected sampled progress and verified output", v.Error)
	}
	sameFile(t, v.FilePath, data)
}

func TestSegmentsDriveLimits(t *testing.T) {
	original := &engine.Source{URL: "https://example.invalid", Size: 500 << 20, ComparePair: true, MaxConns: 2, AriaLimit: 4, MaxChunk: 4 << 20}
	src := segmentSource(share.Baidu, original)
	if src.MaxConns != 4 || src.MaxChunk != 4<<20 || src.ComparePair || !src.Segmented || original.MaxConns != 2 {
		t.Fatal("wrong baidu policy")
	}
	original.MaxConns = 1
	if segmentSource(share.Baidu, original).Segmented {
		t.Fatal("overrode single-connection policy")
	}
	original.MaxConns = 8
	if segmentSource(share.PikPak, original).MaxConns != 8 {
		t.Fatal("overrode upstream cap")
	}
	original.NoRange = true
	if segmentSource(share.Quark, original).Segmented {
		t.Fatal("no range")
	}
}

// The previous desktop version could leave a paused external relay task,
// with a received-byte count but no local file or usable range journal.
func TestDesktopInternalResume(t *testing.T) {
	t.Setenv("CLOUDFREE_PAN_MODE", "stable")
	t.Setenv("CLOUDFREE_BAIDU_MODE", "stable")
	dir, save := t.TempDir(), t.TempDir()
	cfg := config.DesktopDefaults(save)
	for _, id := range []string{share.Quark, share.Baidu, share.Pan123, share.PikPak, share.Mega} {
		if driveEngine(id, cfg) != "segments" {
			t.Fatal("external default", id)
		}
	}
	size := int64(64 << 20)
	old := Task{ID: "legacy", Provider: share.Quark, Name: "旧外部任务.bin", SaveDir: save, Size: size,
		Downloaded: 15673773, Status: StatusPaused, Neat: true, Source: json.RawMessage("{}"), State: engine.State{Size: -1}}
	b, _ := json.Marshal(map[string]any{"tasks": []Task{old}})
	if err := os.WriteFile(filepath.Join(dir, "tasks.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	data := randBytes(int(size))
	file := &fileServer{data: data, slow: 12 * time.Millisecond}
	var active, peak atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := active.Add(1)
		defer active.Add(-1)
		for prior := peak.Load(); n > prior; prior = peak.Load() {
			if peak.CompareAndSwap(prior, n) {
				break
			}
		}
		if r.Header.Get("Range") == "" {
			t.Error("expected direct ranges")
		}
		file.ServeHTTP(w, r)
	}))
	defer srv.Close()
	src := &engine.Source{URL: srv.URL, Size: size, VerifyName: "CRC64", Verify: engine.VerifyCRC64(crc64.Checksum(data, crc64.MakeTable(crc64.ECMA)))}
	open := func() *Manager {
		m, err := New(Options{DataDir: dir, Defaults: cfg})
		if err != nil {
			t.Fatal(err)
		}
		m.Register(share.Quark, neatSource{src})
		m.Start()
		return m
	}
	m := open()
	defer func() { m.Close() }()
	if v, _ := m.Get(old.ID); v.Status != StatusPaused || !v.Neat || v.Downloaded != old.Downloaded {
		t.Fatal("legacy job was modified")
	}
	if err := m.Resume(old.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "32 native ranges", func() bool {
		v, _ := m.Get(old.ID)
		return !v.Neat && peak.Load() == 32 && v.Downloaded > 0
	})
	if err := m.Pause(old.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "paused", func() bool { return status(m, old.ID) == StatusPaused })
	paused, _ := m.Get(old.ID)
	if paused.Downloaded <= 0 || paused.Downloaded >= size {
		t.Fatalf("checkpoint %d", paused.Downloaded)
	}
	m.Close()
	m = open()
	restored, _ := m.Get(old.ID)
	if restored.Downloaded != paused.Downloaded || restored.Neat {
		t.Fatal("lost built-in checkpoint")
	}
	if err := m.Resume(old.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "verified", func() bool { return status(m, old.ID) == StatusCompleted })
	v, _ := m.Get(old.ID)
	if v.Verified != "CRC64" || v.Neat || v.FilePath != filepath.Join(save, old.Name) {
		t.Fatal(v.Status, v.Verified, v.Error)
	}
	sameFile(t, v.FilePath, data)
	t.Logf("Internal only, peak %d, checkpoint %d, verified %d bytes", peak.Load(), paused.Downloaded, v.Downloaded)
}
