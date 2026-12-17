package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"hash/crc64"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pandl/internal/config"
	"pandl/internal/engine"
	"pandl/internal/share"
)

type neatSource struct{ s *engine.Source }

func (n neatSource) Resolve(context.Context, json.RawMessage, bool) (*engine.Source, error) {
	return n.s, nil
}

func TestLocalNeatQueue(t *testing.T) {
	dir := os.Getenv("NEAT_SAMPLE_DIR")
	if dir == "" {
		t.Skip("manual opt-in only")
	}
	t.Setenv("CLOUDFREE_PAN_MODE", "stable")
	data := bytes.Repeat([]byte("CloudFree queue test.\r\n"), 262144)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "demo", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	s := &engine.Source{URL: srv.URL, Size: int64(len(data)), VerifyName: "CRC64", Verify: engine.VerifyCRC64(crc64.Checksum(data, crc64.MakeTable(crc64.ECMA)))}
	m := newManager(t, t.TempDir(), dir, nil, func(s *config.Settings) { s.Segmented = true; s.ConnsPerTask = 32; s.Engines.Quark = "ndm" })
	defer m.Close()
	m.Register(share.Quark, neatSource{s})
	name := "CloudFree-queue-check.txt"
	if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
		t.Fatal("test file exists")
	}
	v, err := m.Add(AddRequest{Provider: share.Quark, Name: name, Source: json.RawMessage("{}"), Size: s.Size})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "NDM", func() bool {
		it, _ := m.Get(v.ID)
		return it.Status == StatusCompleted || it.Status == StatusFailed
	})
	it, _ := m.Get(v.ID)
	t.Log(it.Neat, it.Status, it.Verified, it.Downloaded)
	if !it.Neat || it.Status != StatusCompleted || it.Verified != "CRC64" || it.FilePath != filepath.Join(dir, name) {
		t.Fatal("hand-off or verification failed", it.Error)
	}
	sameFile(t, it.FilePath, data)
}

type compareTransport struct{ t *testing.T }

func (c compareTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Path == "/builtin" {
		time.Sleep(40 * time.Millisecond)
	} else if req.Header.Get("Cookie") != "" {
		c.t.Error("cookie on optional link")
	}
	if req.Header.Get("Range") != "bytes=0-262143" {
		c.t.Error("unexpected range")
	}
	return &http.Response{StatusCode: 206, Header: http.Header{"Content-Range": {"bytes 0-262143/8388608"}, "X-Oss-Hash-Crc64ecma": {"42"}}, Body: io.NopCloser(strings.NewReader(strings.Repeat("a", 256<<10)))}, nil
}
func TestQuarkCandidate(t *testing.T) {
	m := &Manager{client: &http.Client{Transport: compareTransport{t}}}
	for _, u := range []string{"http://dl-pc-zb.drive.quark.cn/f", "https://dl-pc-zb.drive.quark.cn.evil.invalid/f", "https://127.0.0.1/f", "https://a@dl-foo.drive.quark.cn/f"} {
		if m.CompareQuark(u) == nil {
			t.Fatalf("accepted %s", u)
		}
	}
	alt := "https://dl-pc-zb.drive.quark.cn/other?key=temp"
	if m.CompareQuark(alt) != nil {
		t.Fatal("candidate rejected")
	}
	defer m.quarkTimer.Stop()
	s := &engine.Source{URL: "https://dl-pc-zb.drive.quark.cn/builtin", Size: 8 << 20, VerifyName: "CRC64", Verify: engine.VerifyCRC64(42), Header: http.Header{"Cookie": {"internal=only"}}}
	got, note := m.chooseQuark(context.Background(), s)
	if got.URL != alt || got.Header.Get("Cookie") != "" || m.quarkCandidate != "" || strings.Contains(note, "temp") {
		t.Fatal("comparison", note)
	}
}

func TestDriveEngines(t *testing.T) {
	s := config.Settings{Segmented: true, Engines: config.DriveEngines{Baidu: "dual", Quark: "ndm", Pan123: "native"}}
	for provider, want := range map[string]string{"baidu": "dual", "quark": "ndm", "pan123": "native", "pikpak": "segments"} {
		if got := driveEngine(provider, s); got != want {
			t.Fatal(provider, got)
		}
	}
}
