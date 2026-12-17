package queue

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"pandl/internal/config"
	"pandl/internal/engine"
	"pandl/internal/share"
)

var otherDrives = []string{share.Quark, share.Pan123, share.Mega, share.PikPak}

func TestDriveMode(t *testing.T) {
	t.Setenv("CLOUDFREE_PAN_MODE", "stable")
	t.Setenv("CLOUDFREE_BAIDU_MODE", "auto")
	for _, id := range []string{share.Baidu, share.Torrent, share.Direct, "telegram", "unknown"} {
		if stableDrive(id) {
			t.Fatalf("changed unrelated provider %q", id)
		}
	}
	for _, id := range otherDrives {
		if !stableDrive(id) {
			t.Fatal(id)
		}
		original := &engine.Source{URL: "https://example.invalid", Size: 64 << 20, MaxConns: 8, ReconnectSlow: true,
			Persist: json.RawMessage("{}"), Verify: func(context.Context, string) error { return nil }}
		s := stableSource(id, original)
		if s.AriaLimit != 8 {
			t.Fatal("lost upstream connection limit")
		}
		if s.MaxConns != 2 || !s.ComparePair || s.ReconnectSlow || s.Verify == nil || string(s.Persist) != "{}" ||
			original.MaxConns != 8 || !original.ReconnectSlow {
			t.Fatalf("wrong policy for %q", id)
		}
		original.MaxConns = 1
		if s = stableSource(id, original); s.MaxConns != 1 || s.ComparePair || s.AriaLimit != 1 {
			t.Fatal("provider limit")
		}
		original.MaxConns = 0
		original.NoRange = true
		if stableSource(id, original).ComparePair {
			t.Fatal("no range")
		}
		original.NoRange = false
		original.Size = 2 << 20
		if stableSource(id, original).ComparePair {
			t.Fatal("small file")
		}
	}
	t.Setenv("CLOUDFREE_PAN_MODE", "auto")
	t.Setenv("CLOUDFREE_BAIDU_MODE", "stable")
	if !stableDrive(share.Baidu) {
		t.Fatal("lost Baidu preference")
	}
	for _, id := range otherDrives {
		if stableDrive(id) {
			t.Fatal("did not restore native mode")
		}
	}
}

type driveFixture struct{ url string }

// Build the test executable next to a verified aria2/aria2c.exe to exercise
// discovery, settings, scheduling, phase reports, and the final file rename.
func TestDualQueue(t *testing.T) {
	if os.Getenv("PANDL_QUEUE_INTEGRATION") != "1" {
		t.Skip("requires bundled aria2")
	}
	t.Setenv("CLOUDFREE_PAN_MODE", "stable")
	if engine.BundledAria() == "" {
		t.Fatal("portable binary missing")
	}
	data := randBytes(64 << 20)
	srv := httptest.NewServer(&fileServer{data: data, slow: 3 * time.Millisecond})
	defer srv.Close()
	for _, native := range []bool{false, true} {
		m := newManager(t, t.TempDir(), t.TempDir(), nil, func(s *config.Settings) { s.NativeOnly = native })
		m.Register(share.Quark, driveFixture{srv.URL})
		v, err := m.Add(AddRequest{Provider: share.Quark, Name: "file", Source: json.RawMessage("{}"), Size: int64(len(data))})
		if err != nil {
			m.Close()
			t.Fatal(err)
		}
		seen := false
		waitFor(t, "download", func() bool {
			it, _ := m.Get(v.ID)
			if strings.Contains(it.Phase, "Aria2") {
				seen = true
			}
			return it.Status == StatusCompleted || it.Status == StatusFailed
		})
		it, _ := m.Get(v.ID)
		m.Close()
		if it.Status != StatusCompleted || seen == native || it.Verified != "文件大小" {
			t.Fatal("queue mode", native, seen, it.Status, it.Error)
		}
		sameFile(t, it.FilePath, data)
		t.Logf("nativeOnly=%t ariaObserved=%t verified %d bytes", native, seen, it.Downloaded)
	}
}

func (r driveFixture) Resolve(context.Context, json.RawMessage, bool) (*engine.Source, error) {
	return &engine.Source{URL: r.url, Size: 64 << 20, MaxConns: 8}, nil
}

func TestDriveModeTransfers(t *testing.T) {
	t.Setenv("CLOUDFREE_PAN_MODE", "stable")
	data := randBytes(64 << 20)
	srv := httptest.NewServer(&fileServer{data: data, slow: time.Millisecond})
	defer srv.Close()
	for _, id := range otherDrives {
		t.Run(id, func(t *testing.T) {
			m := newManager(t, t.TempDir(), t.TempDir(), newRecorder(), nil)
			defer m.Close()
			m.Register(id, driveFixture{srv.URL})
			v, err := m.Add(AddRequest{Provider: id, Name: "stable.bin", Size: int64(len(data)), Source: json.RawMessage("{}")})
			if err != nil {
				t.Fatal(err)
			}
			waitFor(t, "稳定模式启动", func() bool {
				item, _ := m.Get(v.ID)
				return strings.Contains(item.Phase, "单连接测速") && item.Conns == 1
			})
			m.mu.Lock()
			display := m.jobs[v.ID] != nil && m.jobs[v.ID].display != nil
			m.mu.Unlock()
			if !display {
				t.Fatal("missing rolling display")
			}
			waitFor(t, "文件完成", func() bool {
				item, _ := m.Get(v.ID)
				if item.Conns > 2 || item.Status == StatusFailed {
					t.Fatalf("status %v connections %d", item.Status, item.Conns)
				}
				return item.Status == StatusCompleted
			})
			item, _ := m.Get(v.ID)
			sameFile(t, item.FilePath, data)
		})
	}
}

func TestDriveSlowHint(t *testing.T) {
	m := &Manager{}
	j := &job{phase: "正在下载 · 双连接", dl: &engine.Download{}, display: &displayMeter{}}
	j.slow.slow = true
	for _, id := range []string{share.Mega, share.PikPak} {
		if !strings.Contains(m.phaseLocked(&Task{Provider: id}, j), "代理") {
			t.Fatal("slow hint lost")
		}
	}
	j.display.stalled = true
	if !strings.Contains(m.phaseLocked(&Task{Provider: share.Mega}, j), "等待数据") {
		t.Fatal("stall hidden")
	}
}
