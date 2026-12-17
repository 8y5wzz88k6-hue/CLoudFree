package baidu

import (
	"encoding/base64"
	"errors"
	"io"
	"net/url"
	"regexp"
)

// Follow the LinkSwift 1.1.4 Baidu share flow with the app's own session.
// No browser profile, script execution, local listener or persistent link cache.
var errShareFormat = errors.New("百度分享参数不兼容")

// Only accept a literal value supplied by the share page. Never evaluate page JS.
var shareTokenLiteral = regexp.MustCompile(`(?:window\.jsToken\s*=|["']jsToken["']\s*:)\s*["']([A-Za-z0-9._%+/=-]+)["']`)

func sharePageToken(body io.Reader) string {
	data, err := io.ReadAll(io.LimitReader(body, 4<<20))
	if err == nil {
		if m := shareTokenLiteral.FindSubmatch(data); len(m) == 2 && len(m[1]) <= 2048 {
			return string(m[1])
		}
	}
	return ""
}

func (v *visit) shareParams(q url.Values, download bool) {
	if v.bdstoken != "" {
		q.Set("bdstoken", v.bdstoken)
	}
	if download && v.pageToken != "" {
		q.Set("jsToken", v.pageToken)
	}
	if u, err := url.Parse(baseURL + "/"); err == nil && v.c.Jar != nil {
		for _, c := range v.c.Jar.Cookies(u) {
			if c.Name == "BAIDUID" && c.Value != "" {
				q.Set("logid", base64.StdEncoding.EncodeToString([]byte(c.Value)))
				break
			}
		}
	}
}
