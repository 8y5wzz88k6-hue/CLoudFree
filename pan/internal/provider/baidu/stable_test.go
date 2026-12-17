package baidu

import (
	"context"
	"testing"
)

func TestStableConnectionLimit(t *testing.T) {
	_, r, _ := newFakeDrive(t)
	for _, tc := range []struct {
		mode string
		want int
	}{{"stable", 2}, {"auto", 4}} {
		t.Setenv("CLOUDFREE_BAIDU_MODE", tc.mode)
		src, err := r.Resolve(context.Background(), task(80<<20, "222"), false)
		if err != nil {
			t.Fatal(err)
		}
		if !src.ComparePair || src.MaxConns != tc.want {
			t.Fatalf("%s max connections %d", tc.mode, src.MaxConns)
		}
	}
}
