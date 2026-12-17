package queue

import (
	"fmt"
	"os"
	"time"

	"pandl/internal/engine"
)

// Caller holds m.mu. Keep FIFO inside a drive. A busy drive cannot consume
// every free slot while another provider is waiting for its first.
func (m *Manager) nextLocked(now time.Time) *Task {
	count := map[string]int{}
	busy := map[string]bool{}
	var speed int64
	for id, j := range m.jobs {
		speed += j.speed
		if j.display == nil {
			continue
		}
		p := m.tasks[id].Provider
		count[p]++
		if now.Sub(j.started) < 20*time.Second || j.display.speed < 256<<10 ||
			j.display.stalled || j.dl == nil {
			busy[p] = true
		}
	}
	cap := m.settings.SpeedLimitKB * 1024
	var next *Task
	best := 100
	for _, id := range m.order {
		t := m.tasks[id]
		if t.Status != StatusQueued {
			continue
		}
		if !stableDrive(t.Provider) {
			if next == nil {
				return t
			}
			break
		}
		n := count[t.Provider]
		if n >= 2 || busy[t.Provider] || (n > 0 && cap > 0 && speed >= cap*9/10) {
			continue
		}
		score := 2 * n
		if t.Provider == m.lastDrive {
			score++
		}
		if score < best {
			next, best = t, score
			if score == 0 {
				break
			}
		}
	}
	return next
}

// A preallocated sparse file may have the correct length even when not all
// ranges were written. Check both counters before publishing the file.
func (m *Manager) checkLength(t *Task, path string, record bool) error {
	info, err := os.Stat(path)
	if err != nil {
		return engine.Permanent(fmt.Errorf("无法检查下载文件：%w", err))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !info.Mode().IsRegular() || info.Size() != t.Downloaded || (t.Size >= 0 && info.Size() != t.Size) {
		t.State = engine.State{Size: -1}
		t.Downloaded = 0
		return fmt.Errorf("文件大小校验失败：实际 %d 字节，预期 %d 字节，需重新下载", info.Size(), t.Size)
	}
	if record && t.Size >= 0 {
		t.Verified = "文件大小"
	}
	return nil
}
