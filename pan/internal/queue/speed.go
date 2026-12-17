package queue

import "time"

// Separate UI samples from the rate limiter and the connection trials.
// With 500 ms ticks the oldest of 60 previous totals is ~30 seconds old.
type displayMeter struct {
	points [60]struct {
		at    time.Time
		total int64
	}
	next             int
	lastData         time.Time
	lastTotal, speed int64
	stalled          bool
}

func (m *displayMeter) sample(total int64, now time.Time) {
	if total < m.lastTotal || m.lastData.IsZero() {
		*m = displayMeter{lastData: now}
	}
	if total > m.lastTotal {
		m.lastData = now
	}
	m.lastTotal = total
	m.stalled = now.Sub(m.lastData) >= 12*time.Second
	old := m.points[m.next]
	if old.at.IsZero() {
		old = m.points[0]
	}
	m.speed = 0
	if span := now.Sub(old.at); !m.stalled && !old.at.IsZero() && span > 0 {
		m.speed = int64(float64(total-old.total) / span.Seconds())
	}
	m.points[m.next].at, m.points[m.next].total = now, total
	m.next = (m.next + 1) % len(m.points)
}

const (
	slowWindow = 20 * time.Second
	slowSpeed  = 20 << 10 // 每秒 20 KB
)

// slowMeter 每 slowWindow 看一次这段时间的平均速度，判断是不是慢得离谱。
type slowMeter struct {
	from time.Time
	got  int64
	slow bool
}

// sample 传入累计接收字节数；on 为假（还没开始下、正在校验）时重新计时。
func (s *slowMeter) sample(total int64, now time.Time, on bool) {
	if !on {
		*s = slowMeter{}
		return
	}
	if s.from.IsZero() {
		s.from, s.got = now, total
		return
	}
	if d := now.Sub(s.from); d >= slowWindow {
		s.slow = float64(total-s.got)/d.Seconds() < slowSpeed
		s.from, s.got = now, total
	}
}

// 每半秒采样一次，普通任务取 3 秒，百度的间歇传输取 12 秒。
type speedMeter struct {
	lastBytes int64
	lastTime  time.Time
	samples   [24]struct {
		bytes int64
		dur   time.Duration
	}
	i, n int
}

// splitLimit 把总限速分给两边：自己下载数据的平台（BT 种子，own）和走引擎的下载（网盘、Telegram，eng）。
// 只有一边在下时全归它；两边都在下时按任务数分，一边用不完的归另一边（它现在的速度由 ownSpeed / engSpeed 给出）。
func splitLimit(total int64, ownTasks, engTasks int, ownSpeed, engSpeed int64) (own, eng int64) {
	if total <= 0 || ownTasks == 0 || engTasks == 0 {
		return total, total
	}
	fair := total * int64(ownTasks) / int64(ownTasks+engTasks)
	return max(fair, total-engSpeed), max(total-fair, total-ownSpeed)
}

// sample 传入累计接收字节数，返回当前速度（字节/秒）。
func (s *speedMeter) sample(total int64, now time.Time, bursty bool) int64 {
	window := 6
	if bursty {
		window = len(s.samples)
	}
	if s.lastTime.IsZero() {
		s.lastBytes, s.lastTime = total, now
		return 0
	}
	s.samples[s.i].bytes = total - s.lastBytes
	s.samples[s.i].dur = now.Sub(s.lastTime)
	s.i = (s.i + 1) % window
	if s.n < window {
		s.n++
	}
	s.lastBytes, s.lastTime = total, now
	var b int64
	var d time.Duration
	for k := 0; k < s.n; k++ {
		b += s.samples[k].bytes
		d += s.samples[k].dur
	}
	if d <= 0 {
		return 0
	}
	return int64(float64(b) / d.Seconds())
}
