package engine

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Aria2 schedules a list of bounded objects. The loopback origin translates
// each one-time path to exactly one authenticated Range on the current CDN.
// It never accepts a URL, header, path on disk, or arbitrary range from a client.
type ariaPiece struct {
	start, size int64
	taken       atomic.Bool
	digest      atomic.Pointer[[32]byte]
	committed   bool
}

func (d *Download) planPieces(piece int64, count int) []*ariaPiece {
	d.mu.Lock()
	defer d.mu.Unlock()
	var parts []*ariaPiece
	for _, s := range d.segs {
		for off := s.start + s.done; off < s.end && len(parts) < count; off += piece {
			parts = append(parts, &ariaPiece{start: off, size: min(piece, s.end-off)})
		}
		if len(parts) >= count {
			break
		}
	}
	return parts
}

func (d *Download) servePiece(ctx context.Context, w http.ResponseWriter, part *ariaPiece) error {
	d.active.Add(1)
	defer d.active.Add(-1)
	end := part.start + part.size
	body, err := d.request(ctx, d.src, part.start, end, end, true, false)
	if err != nil {
		return err
	}
	defer body.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(part.size, 10))
	h := sha256.New()
	buf := make([]byte, 64<<10)
	for left := part.size; left > 0; {
		n, rerr := body.Read(buf[:min(int64(len(buf)), left)])
		if n > 0 {
			if d.opts.Limiter != nil {
				if err := d.opts.Limiter.WaitN(ctx, n); err != nil {
					return err
				}
			}
			if d.opts.Counter != nil {
				d.opts.Counter.Add(int64(n))
			}
			h.Write(buf[:n])
			if _, err := w.Write(buf[:n]); err != nil {
				return err
			}
			left -= int64(n)
		}
		if rerr != nil && left > 0 {
			return rerr
		}
	}
	sum := [32]byte(h.Sum(nil))
	part.digest.Store(&sum)
	return nil
}

// The journal only advances once a complete Aria2 output matches the bytes
// read from the origin. Out-of-order completions split the missing interval.
func (d *Download) commitPiece(part *ariaPiece, path string, final bool) error {
	want := part.digest.Load()
	if part.committed || want == nil {
		return nil
	}
	if !fileSizeIs(path, part.size) {
		if final {
			return io.ErrUnexpectedEOF
		}
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil || int64(len(data)) != part.size || sha256.Sum256(data) != *want {
		if final {
			return errors.New("Aria2 分块校验未通过")
		}
		return nil
	}
	if _, err := d.file.WriteAt(data, part.start); err != nil {
		return Permanent(fmt.Errorf("写入下载文件失败：%w", err))
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	end := part.start + part.size
	for _, s := range d.segs {
		pos := s.start + s.done
		if part.start < pos || end > s.end {
			continue
		}
		if part.start == pos {
			s.done += part.size
		} else {
			if end < s.end {
				d.segs = append(d.segs, &segment{start: end, end: s.end})
			}
			s.end = part.start
		}
		d.downloaded.Add(part.size)
		part.committed = true
		return nil
	}
	return Permanent(errors.New("分块与断点记录不匹配，下载已停止"))
}

func (d *Download) ariaRound(parent context.Context, pieces []*ariaPiece, width int) error {
	dir, err := os.MkdirTemp(filepath.Dir(d.opts.Path), ".link-parts-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	var secret [24]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return err
	}
	host := listener.Addr().String()
	route := fmt.Sprintf("/%x/", secret)
	var input strings.Builder
	paths := make([]string, len(pieces))
	for i := range pieces {
		name := fmt.Sprintf("%02d.bin", i)
		paths[i] = filepath.Join(dir, name)
		fmt.Fprintf(&input, "http://%s%s%d\n  out=%s\n", host, route, i, name)
	}
	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, parseErr := strconv.Atoi(strings.TrimPrefix(r.URL.Path, route))
		if r.Method != "GET" || r.Host != host || !strings.HasPrefix(r.URL.Path, route) ||
			parseErr != nil || id < 0 || id >= len(pieces) || !pieces[id].taken.CompareAndSwap(false, true) {
			http.NotFound(w, r)
			return
		}
		if err := d.servePiece(r.Context(), w, pieces[id]); err != nil {
			cancel(err)
		}
	})
	server := http.Server{Handler: mux, BaseContext: func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 3 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 8192}
	go func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			cancel(err)
		}
	}()
	cmd := exec.CommandContext(ctx, d.opts.AriaPath, "--no-conf", "--no-netrc", "--enable-rpc=false",
		"--split=1", "--max-concurrent-downloads="+strconv.Itoa(width), "--max-tries=1",
		"--all-proxy=", "--http-proxy=", "--no-proxy=127.0.0.1", "--timeout=22",
		"--follow-torrent=false", "--follow-metalink=false", "--disk-cache=0", "--file-allocation=none",
		"--auto-file-renaming=false", "--auto-save-interval=0", "--quiet=true", "--input-file=-")
	ariaCommand(cmd)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(input.String())
	// Inherit no proxy variables, cloud credentials or user aria2 configuration.
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "TEMP=" + dir, "TMP=" + dir}
	done := make(chan error, 1)
	go func() { done <- cmd.Run() }()
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	collect := func(final bool) error {
		var failure error
		for i, part := range pieces {
			if err := d.commitPiece(part, paths[i], final); err != nil {
				failure = err
			}
			if final && !part.committed && failure == nil {
				failure = io.ErrUnexpectedEOF
			}
		}
		return failure
	}
	for {
		select {
		case <-ticker.C:
			if err := collect(false); err != nil {
				cancel(err)
			}
		case runErr := <-done:
			// Always join the loopback handlers before native writers resume.
			server.SetKeepAlivesEnabled(false)
			if runErr != nil {
				cancel(runErr)
			}
			_ = server.Shutdown(context.Background())
			commitErr := collect(true)
			if err := context.Cause(ctx); err != nil {
				return err
			}
			return commitErr
		}
	}
}
