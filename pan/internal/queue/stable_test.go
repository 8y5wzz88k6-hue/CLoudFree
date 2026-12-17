package queue

import (
	"pandl/internal/engine"
	"strings"
	"testing"
	"time"
)

func TestStableDisplay(t *testing.T) {
	var old speedMeter
	var meter displayMeter
	now := time.Now()
	var total int64
	lo, hi, prevLo, prevHi := int64(1<<32), int64(0), int64(1<<32), int64(0)
	for i := 0; i <= 180; i++ {
		// 512 KiB arrives in bursts every five seconds.
		if i > 0 && i%10 == 0 {
			total += 512 << 10
		}
		speed := old.sample(total, now, true)
		meter.sample(total, now)
		if i >= 60 {
			if meter.stalled {
				t.Fatal("false stall")
			}
			lo, hi = min(lo, meter.speed), max(hi, meter.speed)
			prevLo, prevHi = min(prevLo, speed), max(prevHi, speed)
		}
		now = now.Add(time.Second / 2)
	}
	t.Logf("12s %d..%d B/s, 30s %d..%d B/s", prevLo, prevHi, lo, hi)
	if (hi-lo) >= (prevHi-prevLo) || hi != (3<<20)/30 {
		t.Fatal("incorrect rolling average")
	}
	m := &Manager{}
	j := &job{dl: &engine.Download{}, display: &meter, phase: "正在下载 · 双连接", speed: 1234}
	task := &Task{Provider: "baidu"}
	if j.visibleSpeed() != hi || j.speed != 1234 || !strings.Contains(m.phaseLocked(task, j), "30秒均速") {
		t.Fatal("wrong display")
	}
	for i := 1; i <= 24; i++ {
		meter.sample(total, now)
		if (i == 24) != meter.stalled {
			t.Fatalf("wrong stall detection %d", i)
		}
		now = now.Add(time.Second / 2)
	}
	if j.visibleSpeed() != 0 || !strings.Contains(m.phaseLocked(task, j), "等待数据") {
		t.Fatal("stall hidden")
	}
	meter.sample(total+1024, now)
	if meter.stalled || meter.speed <= 0 {
		t.Fatal("did not recover")
	}
	meter.sample(0, now.Add(time.Second))
	if meter.speed != 0 || meter.stalled {
		t.Fatal("counter reset")
	}
	j.display = nil
	if j.visibleSpeed() != 1234 || m.phaseLocked(task, j) != j.phase {
		t.Fatal("other tasks affected")
	}
}
