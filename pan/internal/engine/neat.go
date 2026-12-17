package engine

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/websocket"
)

func connectNeat(ctx context.Context, exe string) (*websocket.Conn, error) {
	var dial net.Dialer
	dial.Timeout = time.Second
	conn, err := dial.DialContext(ctx, "tcp4", "127.0.0.1:10007")
	if err != nil {
		return nil, err
	}
	if !neatPeer(conn, exe) {
		conn.Close()
		return nil, errors.New("NDM 端口归属无法确认")
	}
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	cfg, _ := websocket.NewConfig("ws://127.0.0.1:10007/download", "http://127.0.0.1")
	cfg.Protocol = []string{"neatextension.v1"}
	ws, err := websocket.NewClient(cfg, conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	ws.MaxPayloadBytes = 1024
	var version string
	if websocket.Message.Receive(ws, &version) != nil || !strings.HasPrefix(version, "WinVersion") {
		ws.Close()
		return nil, errors.New("NDM 接口版本无法确认")
	}
	return ws, nil
}

var launchNeat sync.Mutex

func openNeat(ctx context.Context) (*websocket.Conn, error) {
	launchNeat.Lock()
	defer launchNeat.Unlock()
	exe := NeatPath()
	if exe == "" {
		return nil, errors.New("未找到已验证的 NDM")
	}
	ws, err := connectNeat(ctx, exe)
	if err == nil {
		return ws, nil
	}
	var op *net.OpError
	if !errors.As(err, &op) || op.Op != "dial" || ctx.Err() != nil {
		return nil, err
	}
	cmd := exec.Command(exe)
	cmd.Dir = filepath.Dir(exe)
	ariaCommand(cmd)
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	go cmd.Wait()
	for i := 0; i < 20; i++ {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
		ws, err = connectNeat(ctx, exe)
		if err == nil {
			return ws, nil
		}
	}
	return nil, err
}

func neatMessage(address string, size int64) string {
	return fmt.Sprintf("1:GET\r\n2:%s\r\n6:normal\r\n8:application/octet-stream\r\n7:%d\r\n", address, size)
}

func neatRange(raw string, size int64) (int64, int64, bool) {
	if raw == "" {
		return 0, size, true
	}
	if !strings.HasPrefix(raw, "bytes=") {
		return 0, 0, false
	}
	a, b, ok := strings.Cut(raw[6:], "-")
	if !ok {
		return 0, 0, false
	}
	if a == "" {
		n, err := strconv.ParseInt(b, 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, false
		}
		return max(0, size-n), size, true
	}
	lo, err := strconv.ParseInt(a, 10, 64)
	if err != nil || lo < 0 || lo >= size {
		return 0, 0, false
	}
	if b == "" {
		return lo, size, true
	}
	high, err := strconv.ParseInt(b, 10, 64)
	if err != nil || high < lo {
		return 0, 0, false
	}
	return lo, min(high, size-1) + 1, true
}

type neatRelay struct {
	d                *Download
	host, path, name string
	slots            chan struct{}
	last             atomic.Int64
	once             sync.Once
	mu               sync.Mutex
	missing          [][2]int64
}

func (r *neatRelay) mark(lo, hi int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// Count each byte once, even with overlapping probes and retries.
	for i := len(r.missing) - 1; i >= 0; i-- {
		a, b := r.missing[i][0], r.missing[i][1]
		l, h := max(a, lo), min(b, hi)
		if l >= h {
			continue
		}
		r.d.downloaded.Add(h - l)
		if l == a && h == b {
			r.missing = append(r.missing[:i], r.missing[i+1:]...)
		} else if l == a {
			r.missing[i][0] = h
		} else {
			r.missing[i][1] = l
			if h < b {
				r.missing = append(r.missing, [2]int64{h, b})
			}
		}
	}
	r.last.Store(time.Now().UnixNano())
}

func (r *neatRelay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Host != r.host || req.URL.Path != r.path || req.URL.RawQuery != "" || req.Header.Get("Origin") != "" || (req.Method != "GET" && req.Method != "HEAD") {
		http.NotFound(w, req)
		return
	}
	d := r.d
	size := d.Size()
	raw := req.Header.Get("Range")
	lo, hi, ok := neatRange(raw, size)
	if !ok {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
		w.WriteHeader(416)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": r.name}))
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Length", strconv.FormatInt(hi-lo, 10))
	if raw != "" {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", lo, hi-1, size))
		w.WriteHeader(206)
	} else {
		w.WriteHeader(200)
	}
	if req.Method == "HEAD" {
		return
	}
	// Let NDM discover range support before it schedules more connections.
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()
	select {
	case r.slots <- struct{}{}:
	case <-ctx.Done():
		return
	}
	defer func() { <-r.slots }()
	r.once.Do(func() { ReportPhase(ctx, "正在下载 · NDM 中转") })
	d.active.Add(1)
	defer d.active.Add(-1)
	timer := time.AfterFunc(45*time.Second, cancel)
	defer timer.Stop()
	buf := make([]byte, 64<<10)
	for lo < hi && ctx.Err() == nil {
		d.mu.Lock()
		src, gen := d.src, d.srcGen
		d.mu.Unlock()
		end := hi
		if src.MaxChunk > 0 && end-lo > src.MaxChunk {
			end = lo + src.MaxChunk
		}
		body, err := d.request(ctx, src, lo, end, end, true, lo == 0 && end == size)
		if err != nil {
			if classify(err) == kindRefresh && d.refresh(ctx, gen) == nil {
				continue
			}
			if classify(err) == kindThrottle {
				delay := max(5*time.Second, throttleWait(err))
				select {
				case <-ctx.Done():
					return
				case <-time.After(delay):
				}
			}
			return
		}
		for lo < end {
			n, e := body.Read(buf[:min(int64(len(buf)), end-lo)])
			if n > 0 {
				if d.opts.Limiter != nil && d.opts.Limiter.WaitN(ctx, n) != nil {
					body.Close()
					return
				}
				if d.opts.Counter != nil {
					d.opts.Counter.Add(int64(n))
				}
				m, writeErr := w.Write(buf[:n])
				if writeErr != nil || m != n {
					body.Close()
					return
				}
				r.mark(lo, lo+int64(n))
				lo += int64(n)
				timer.Reset(45 * time.Second)
			}
			if e != nil && lo < end {
				body.Close()
				return
			}
		}
		body.Close()
	}
}

// NDM owns its output. A successful handoff means all byte ranges have
// been served. Never publish a local path or claim a verified disk write.
func (d *Download) Neat(ctx context.Context, src *Source, name string) (bool, error) {
	if src.Size <= 0 || src.NoRange || src.Decrypt != nil || src.Fetch != nil || src.Open != nil || src.URL == "" || d.opts.Conns < 1 {
		return false, nil
	}
	probeCtx, stop := context.WithTimeout(ctx, 7*time.Second)
	info, err := Probe(probeCtx, d.opts.Client, src.URL, src.Header)
	stop()
	if err != nil || info.Size != src.Size || !info.Ranges {
		return false, errors.New("未能确认分段支持")
	}
	ws, err := openNeat(ctx)
	if err != nil {
		return false, err
	}
	defer ws.Close()
	return d.relayNeat(ctx, src, name, func(address string) error {
		return websocket.Message.Send(ws, neatMessage(address, src.Size))
	})
}

func (d *Download) relayNeat(parent context.Context, src *Source, name string, send func(string) error) (bool, error) {
	limit := min(32, d.opts.Conns)
	if src.MaxConns > 0 {
		limit = min(limit, src.MaxConns)
	}
	d.mu.Lock()
	d.src = src
	d.srcGen++
	d.size = src.Size
	d.mu.Unlock()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return false, err
	}
	defer listener.Close()
	var key [24]byte
	rand.Read(key[:])
	name = filepath.Base(name)
	r := &neatRelay{d: d, host: listener.Addr().String(), path: fmt.Sprintf("/%x/%s", key, name), name: name, slots: make(chan struct{}, limit), missing: [][2]int64{{0, src.Size}}}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	srv := &http.Server{Handler: r, BaseContext: func(net.Listener) context.Context { return ctx }, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 16384}
	defer srv.Close()
	go func() {
		if e := srv.Serve(listener); e != nil && e != http.ErrServerClosed {
			cancel()
		}
	}()
	address := (&url.URL{Scheme: "http", Host: r.host, Path: r.path}).String()
	r.last.Store(time.Now().UnixNano())
	ReportPhase(ctx, "请在 NDM 确认保存位置")
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err := send(address); err != nil {
		return true, Permanent(errors.New("NDM 接收状态不明，请先检查 NDM 列表"))
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return true, ctx.Err()
		case <-ticker.C:
			if d.Downloaded() == src.Size && d.ActiveConns() == 0 {
				wait, stop := context.WithTimeout(context.Background(), 3*time.Second)
				defer stop()
				if srv.Shutdown(wait) != nil {
					return true, Permanent(errors.New("请在 NDM 确认文件是否接收完整"))
				}
				return true, nil
			}
			if time.Since(time.Unix(0, r.last.Load())) > 3*time.Minute {
				return true, Permanent(errors.New("NDM 超过 3 分钟没有接收数据，请检查 NDM 后再重试"))
			}
		}
	}
}
