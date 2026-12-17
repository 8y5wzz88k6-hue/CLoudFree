package queue

import (
	"testing"
	"time"
)

func TestBaiduBursts(t *testing.T) {
	var normal, burst speedMeter
	now := time.Now()
	for i := 0; i <= 64; i++ {
		total := int64(min(4, i/8)) * (512 << 10)
		a := normal.sample(total, now, false)
		b := burst.sample(total, now, true)
		if i == 31 && (a != 0 || b != 128<<10) {
			t.Fatalf("normal %v, burst %v", a, b)
		}
		if i >= 56 && b != 0 {
			t.Fatal("actual stall hidden")
		}
		now = now.Add(time.Second / 2)
	}
}
