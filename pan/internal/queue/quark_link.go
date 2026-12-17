package queue

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"pandl/internal/engine"
)

// An optional LinkSwift URL lives only in memory. The normal share resolver
// continues to work independently of the browser and supplies refresh URLs.
func quarkCDN(raw string) *url.URL {
	u, e := url.Parse(raw)
	if e != nil || len(raw) > 16384 || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Fragment != "" || len(u.Path) < 2 {
		return nil
	}
	h := strings.ToLower(u.Hostname())
	if !strings.HasPrefix(h, "dl-") || !strings.HasSuffix(h, ".drive.quark.cn") {
		return nil
	}
	return u
}

func (m *Manager) CompareQuark(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw != "" && quarkCDN(raw) == nil {
		return errors.New("请粘贴夸克下载助手的 HTTPS 文件直链")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.quarkTimer != nil {
		m.quarkTimer.Stop()
	}
	m.quarkCandidate = raw
	m.quarkUntil = time.Now().Add(10 * time.Minute)
	if raw != "" {
		m.quarkTimer = time.AfterFunc(10*time.Minute, func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			if !time.Now().Before(m.quarkUntil) {
				m.quarkCandidate = ""
			}
		})
	}
	return nil
}

type linkSample struct {
	data    []byte
	crc     string
	elapsed time.Duration
}

func sampleLink(ctx context.Context, c *http.Client, src *engine.Source) *linkSample {
	const n = 256 << 10
	ctx, stop := context.WithTimeout(ctx, 6*time.Second)
	defer stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.URL, nil)
	if err != nil {
		return nil
	}
	for k, v := range src.Header {
		req.Header[k] = append([]string(nil), v...)
	}
	req.Header.Set("Range", "bytes=0-262143")
	client := *c
	client.Jar = nil
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	crc := resp.Header.Get("X-Oss-Hash-Crc64ecma")
	if resp.StatusCode != 206 || resp.Header.Get("Content-Range") != fmt.Sprintf("bytes 0-262143/%d", src.Size) || crc == "" {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, n))
	if len(data) != n || err != nil {
		return nil
	}
	return &linkSample{data, crc, time.Since(start)}
}

func (m *Manager) chooseQuark(ctx context.Context, src *engine.Source) (*engine.Source, string) {
	u := quarkCDN(src.URL)
	if u == nil || src.Size < 2<<20 || src.Verify == nil || src.VerifyName != "CRC64" {
		return src, ""
	}
	m.mu.Lock()
	raw := m.quarkCandidate
	if raw == "" || time.Now().After(m.quarkUntil) || m.settings.SpeedLimitKB > 0 {
		m.mu.Unlock()
		return src, ""
	}
	m.quarkCandidate = ""
	m.mu.Unlock()
	if raw == src.URL {
		return src, "夸克直链一致"
	}
	engine.ReportPhase(ctx, "正在比较夸克直链")
	alt := *src
	alt.URL = raw
	alt.Header = make(http.Header) // never send account cookies to a pasted address
	alt.Header.Set("Referer", "https://pan.quark.cn/")
	a := sampleLink(ctx, m.client, src)
	if a == nil {
		return src, "内置直链无法对照，保留原线路"
	}
	b := sampleLink(ctx, m.client, &alt)
	if b == nil || a.crc != b.crc || !bytes.Equal(a.data, b.data) {
		return src, "助手直链不可用或文件不符，保留原线路"
	}
	note := fmt.Sprintf("内置 %d ms，助手 %d ms", a.elapsed.Milliseconds(), b.elapsed.Milliseconds())
	log.Printf("夸克 256 KiB 直链对比 %s", note)
	if b.elapsed < a.elapsed*8/10 {
		return &alt, note + " · 选用助手"
	}
	return src, note + " · 选用内置"
}
