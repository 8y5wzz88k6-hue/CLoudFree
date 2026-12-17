package baidu

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"pandl/internal/account"
	"pandl/internal/share"
)

func TestAssistantPaste(t *testing.T) {
	for _, tc := range []struct {
		code     int
		attempts int32
		fail     bool
	}{{0, 1, false}, {113, 2, false}, {118, 1, true}, {-6, 1, true}} {
		t.Run(fmt.Sprint(tc.code), func(t *testing.T) {
			f := newFakeBaidu(t)
			next := f.srv.Config.Handler
			var calls atomic.Int32
			f.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				switch r.URL.Path {
				case "/s/1xyz":
					http.SetCookie(w, &http.Cookie{Name: "BAIDUID", Value: "demo", Path: "/"})
					fmt.Fprint(w, `<script>window.jsToken = "demo-page";</script>`)
					return
				case "/share/tplconfig":
					if calls.Load() == 0 && (q.Get("view_mode") != "1" || q.Get("logid") != "ZGVtbw==" || q.Get("surl") != "1xyz") {
						t.Error("missing share parameters")
					}
				case "/api/sharedownload":
					r.ParseForm()
					if calls.Add(1) == 1 {
						if q.Get("jsToken") != "demo-page" || q.Get("logid") != "ZGVtbw==" || r.PostForm.Has("type") || r.PostForm.Get("product") != "share" {
							t.Error("wrong assistant request")
						}
						if tc.code != 0 {
							fmt.Fprintf(w, `{"errno":%d}`, tc.code)
							return
						}
					} else if q.Has("jsToken") || !r.PostForm.Has("type") {
						t.Error("expected original format")
					}
				}
				next.ServeHTTP(w, r)
			})
			store, err := account.Open(filepath.Join(t.TempDir(), "accounts.dat"), nil)
			if err != nil {
				t.Fatal(err)
			}
			store.Put(account.Account{Provider: share.Baidu, Cookies: map[string]string{"BDUSS": "REAL"}})
			links := share.Detect("链接 https://pan.baidu.com/s/1xyz 提取码：abcd").Shares
			if len(links) != 1 || links[0].Pwd != "abcd" {
				t.Fatal("paste")
			}
			ctx := context.Background()
			s, err := New(f.srv.Client(), store).Open(ctx, links[0], links[0].Pwd)
			if err != nil {
				t.Fatal(err)
			}
			items, err := s.List(ctx, "")
			if err != nil || len(items) != 1 {
				t.Fatal("file list", err)
			}
			raw, err := s.TaskSource(items[0])
			if err != nil {
				t.Fatal(err)
			}
			source, err := NewResolver(f.srv.Client(), store).Resolve(ctx, raw, false)
			if (err != nil) != tc.fail || calls.Load() != tc.attempts {
				t.Fatalf("calls %d err %v", calls.Load(), err)
			}
			if !tc.fail && source.URL != f.srv.URL+"/real/file" {
				t.Fatal("unexpected URL")
			}
		})
	}
}

func TestAssistantNoScriptExecution(t *testing.T) {
	if sharePageToken(strings.NewReader("window.jsToken = compute()")) != "" {
		t.Fatal("expected no token")
	}
}
