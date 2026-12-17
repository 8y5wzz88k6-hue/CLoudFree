package queue

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"pandl/internal/config"
	"pandl/internal/engine"
	"pandl/internal/share"
)

func TestScanProtectsExistingAndChangedFiles(t *testing.T) {
	dir := t.TempDir()
	m, err := New(Options{DataDir: t.TempDir(), Defaults: defaultsFor(dir)})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	file := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	file("real.zip")
	file("active.pandl")
	file("paused.pandl")
	file("retry.pandl")
	file("complete.pandl")
	for _, name := range []string{"active", "paused", "retry", "complete.pandl"} {
		m.tasks[name] = &Task{ID: name, FilePath: filepath.Join(dir, name)}
	}
	if err := os.Mkdir(filepath.Join(dir, "folder.pandl"), 0700); err != nil {
		t.Fatal(err)
	}
	file("folder.pandl/nested.pandl")
	orphan := file("orphan.pandl")
	other := file("reused.pandl")
	late := file("late.pandl")
	scan, err := m.ScanPartials(context.Background(), dir)
	if err != nil || len(scan.Items) != 3 {
		t.Fatal(err, scan)
	}
	if err := os.Rename(other, other+".bak"); err != nil {
		t.Fatal(err)
	}
	file("reused.pandl")
	m.tasks["late"] = &Task{ID: "late", FilePath: filepath.Join(dir, "late")}
	ids := []string{other, "..", "made-up"}
	for _, it := range scan.Items {
		ids = append(ids, it.ID)
	}
	if n := m.CleanPartials(ids); n != 1 {
		t.Fatal("removed", n)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatal("orphan remains")
	}
	for _, path := range []string{late, other, filepath.Join(dir, "real.zip"), filepath.Join(dir, "paused.pandl")} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	if m.CleanPartials(ids) != 0 {
		t.Fatal("scan tokens reused")
	}
}

func TestLockedPartialRetry(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows sharing semantics")
	}
	dir := t.TempDir()
	m := &Manager{}
	job := &Task{ID: "a", FilePath: filepath.Join(dir, "test")}
	path := job.FilePath + partialExt
	if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	handle, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	m.removePartialLocked(job)
	handle.Close()
	if len(m.retryFiles) != 1 {
		t.Fatal("not queued")
	}
	m.retryFilesLocked(time.Now().Add(time.Second))
	if _, err := os.Stat(path); !os.IsNotExist(err) || len(m.retryFiles) != 0 {
		t.Fatal("did not clean", err)
	}
}

type waitCancel struct{ ready, release chan struct{} }

func (w waitCancel) Resolve(ctx context.Context, _ json.RawMessage, _ bool) (*engine.Source, error) {
	close(w.ready)
	<-ctx.Done()
	<-w.release
	return nil, ctx.Err()
}

func TestPauseThenDelete(t *testing.T) {
	m := newManager(t, t.TempDir(), t.TempDir(), nil, nil)
	defer m.Close()
	w := waitCancel{make(chan struct{}), make(chan struct{})}
	m.Register(share.Quark, w)
	v, err := m.Add(AddRequest{Provider: share.Quark, Name: "file", Source: json.RawMessage("{}")})
	if err != nil {
		t.Fatal(err)
	}
	<-w.ready
	m.Pause(v.ID)
	m.Remove(v.ID, false)
	close(w.release)
	waitFor(t, "delete wins", func() bool { return len(m.List()) == 0 })
}

func TestTempReferences(t *testing.T) {
	for provider, raw := range map[string]string{share.Quark: "{\"tempFid\":\"123\"}", share.Baidu: "{\"tempFsId\":\"id1\"}", share.Pan123: "{\"tempFileId\":123}", share.PikPak: "{\"temp\":\"id2\"}"} {
		src := json.RawMessage(raw)
		m := Manager{tasks: map[string]*Task{"job": {ID: "job", Provider: provider, Source: src, Status: StatusPaused}}}
		if !m.tempReferencedLocked(provider, src, "") || m.tempReferencedLocked(provider, src, "job") {
			t.Fatal(provider)
		}
	}
}

type encryptedFixture struct{ src *engine.Source }

func (f encryptedFixture) Resolve(_ context.Context, _ json.RawMessage, _ bool) (*engine.Source, error) {
	return f.src, nil
}

func TestFiveRangePolicies(t *testing.T) {
	for _, provider := range []string{share.Baidu, share.Quark, share.Pan123, share.PikPak, share.Mega} {
		s := segmentSource(provider, &engine.Source{Size: 128 << 20, URL: "https://example.invalid/", MaxConns: 4, MaxChunk: 4 << 20})
		if !s.Segmented || s.MaxConns != 4 || s.MaxChunk != 4<<20 {
			t.Fatal(provider)
		}
	}
	t.Setenv("CLOUDFREE_PAN_MODE", "stable")
	data := randBytes(7<<20 + 137)
	block, _ := aes.NewCipher(make([]byte, 16))
	dec := func(pos int64) cipher.Stream { return engine.NewCTRAt(block, make([]byte, 16), pos) }
	encoded := make([]byte, len(data))
	dec(0).XORKeyStream(encoded, data)
	srv := httptest.NewServer(&fileServer{data: encoded})
	defer srv.Close()
	src := &engine.Source{URL: srv.URL, Size: int64(len(data)), Decrypt: dec, VerifyName: "Mega MAC", Verify: func(ctx context.Context, path string) error { return nil }}
	if !segmentSource(share.Mega, src).Segmented || segmentSource(share.PikPak, src).Segmented {
		t.Fatal("unsafe decrypt policy")
	}
	m := newManager(t, t.TempDir(), t.TempDir(), nil, func(s *config.Settings) { s.Segmented = true })
	defer m.Close()
	m.Register(share.Mega, encryptedFixture{src})
	v, err := m.Add(AddRequest{Provider: share.Mega, Name: "file", Source: json.RawMessage("{}")})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "decrypt", func() bool { return status(m, v.ID) == StatusCompleted })
	got, _ := m.Get(v.ID)
	if got.Verified != "Mega MAC" {
		t.Fatal(got.Verified)
	}
	sameFile(t, got.FilePath, data)
}
