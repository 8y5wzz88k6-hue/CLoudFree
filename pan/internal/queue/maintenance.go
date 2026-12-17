package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"pandl/internal/share"
)

func nextCleanup(attempt int) int64 {
	delay := min(10*time.Minute, 10*time.Second<<min(max(0, attempt-1), 6))
	return time.Now().Add(delay).UnixMilli()
}

// Compare only provider-owned temporary object identifiers, never a share ID.
func tempKey(provider string, raw json.RawMessage) string {
	var v struct {
		TempFid, TempFsId, TempPath, Temp string
		TempFileId                        int64
	}
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	switch provider {
	case share.Quark:
		return v.TempFid
	case share.Baidu:
		if v.TempFsId != "" {
			return v.TempFsId
		}
		return v.TempPath
	case share.Pan123:
		if v.TempFileId > 0 {
			return fmt.Sprint(v.TempFileId)
		}
	case share.PikPak:
		return v.Temp
	}
	return ""
}

func (m *Manager) tempReferencedLocked(provider string, raw json.RawMessage, self string) bool {
	k := tempKey(provider, raw)
	if k == "" {
		return false
	}
	for _, t := range m.tasks {
		if t.ID != self && !t.Cleaned && t.Provider == provider && tempKey(provider, t.Source) == k {
			return true
		}
	}
	return false
}

type partialCandidate struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	path    string
	info    os.FileInfo
	attempt int
	due     time.Time
}

// Hold a FileInfo obtained from an open file. On Windows an Lstat-only
// snapshot may resolve the file ID lazily, after a path has been reused.
func partialInfo(path string) os.FileInfo {
	if !strings.EqualFold(filepath.Ext(path), partialExt) {
		return nil
	}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		// Reading may be denied by an exclusive handle. Only keep a
		// metadata snapshot if the OS can establish its identity now.
		if os.SameFile(st, st) {
			return st
		}
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	return info
}

func (m *Manager) protectedLocked(path, except string) bool {
	for _, t := range m.tasks {
		if t.FilePath == "" || t.ID == except {
			continue
		}
		base := filepath.Clean(t.FilePath)
		if strings.EqualFold(path, base) || strings.EqualFold(path, base+partialExt) {
			return true
		}
		// A user-selected download directory may be a junction.
		if strings.EqualFold(filepath.Base(path), filepath.Base(base)+partialExt) || strings.EqualFold(filepath.Base(path), filepath.Base(base)) {
			if real, err := filepath.EvalSymlinks(filepath.Dir(base)); err == nil {
				canonical := filepath.Join(real, filepath.Base(base))
				if strings.EqualFold(path, canonical) || strings.EqualFold(path, canonical+partialExt) {
					return true
				}
			}
		}
	}
	return false
}

func (m *Manager) removePartialLocked(t *Task) {
	path := filepath.Clean(t.FilePath + partialExt)
	if m.protectedLocked(path, t.ID) {
		return
	}
	if t.OwnFetch || t.Provider == share.Torrent {
		removePath(path)
		return
	}
	info := partialInfo(path)
	if info == nil {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			log.Printf("临时文件无法确认，请在下载设置中扫描（%s）", t.Provider)
		}
		return
	}
	if err := os.Remove(path); err == nil || os.IsNotExist(err) {
		return
	}
	if m.retryFiles == nil {
		m.retryFiles = make(map[string]partialCandidate)
	}
	m.retryFiles[path] = partialCandidate{path: path, info: info, Size: info.Size(), due: time.Now().Add(500 * time.Millisecond)}
	log.Printf("下载临时文件占用，已安排重试（%s）", t.Provider)
}

// Both manual and timed removal recheck identity and ownership under the
// same lock that reserves a new download path. Never recurse into folders.
func (m *Manager) removeCandidateLocked(c partialCandidate) (removed, retry bool) {
	if m.closed || m.protectedLocked(c.path, "") {
		return false, false
	}
	info := partialInfo(c.path)
	if info == nil {
		_, err := os.Lstat(c.path)
		return false, !os.IsNotExist(err)
	}
	if !os.SameFile(info, c.info) || c.Size != info.Size() || !info.ModTime().Equal(c.info.ModTime()) {
		return false, false
	}
	err := os.Remove(c.path)
	return err == nil, err != nil && !os.IsNotExist(err)
}

func (m *Manager) retryFilesLocked(now time.Time) {
	if m.closed {
		return
	}
	budget := 16
	for path, c := range m.retryFiles {
		if now.Before(c.due) {
			continue
		}
		_, retry := m.removeCandidateLocked(c)
		if retry && c.attempt < 5 {
			c.attempt++
			c.due = now.Add(time.Second << (c.attempt - 1))
			m.retryFiles[path] = c
		} else {
			delete(m.retryFiles, path)
			if retry {
				log.Print("临时文件仍无法删除，请在下载设置中重新扫描")
			}
		}
		budget--
		if budget == 0 {
			break
		}
	}
}

type PartialScan struct {
	Items   []partialCandidate `json:"items"`
	Pending int                `json:"pending"`
	Skipped int                `json:"skipped"`
}

func (m *Manager) ScanPartials(ctx context.Context, dir string) (PartialScan, error) {
	var out PartialScan
	if !filepath.IsAbs(dir) || filepath.Dir(filepath.Clean(dir)) == filepath.Clean(dir) {
		return out, fmt.Errorf("请选择具体的下载文件夹")
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return out, fmt.Errorf("无法访问下载文件夹")
	}
	if filepath.Dir(root) == root {
		return out, fmt.Errorf("请选择具体的下载文件夹")
	}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			out.Skipped++
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if entry.IsDir() {
			if strings.EqualFold(filepath.Ext(path), partialExt) {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.EqualFold(filepath.Ext(path), partialExt) {
			return nil
		}
		m.mu.Lock()
		protected := m.protectedLocked(path, "")
		m.mu.Unlock()
		if protected {
			return nil
		}
		info := partialInfo(path)
		if info == nil {
			out.Skipped++
			return nil
		}
		name, err := filepath.Rel(root, path)
		if err != nil || !filepath.IsLocal(name) {
			out.Skipped++
			return nil
		}
		out.Items = append(out.Items, partialCandidate{ID: newID(), Name: name, Size: info.Size(), path: path, info: info})
		if len(out.Items) >= 500 {
			out.Skipped++
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return PartialScan{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.partials = make(map[string]partialCandidate)
	for _, c := range out.Items {
		m.partials[c.ID] = c
	}
	out.Pending = len(m.cleanups)
	return out, nil
}

func (m *Manager) CleanPartials(ids []string) int {
	removed := 0
	for _, id := range ids {
		m.mu.Lock()
		if c, ok := m.partials[id]; ok {
			delete(m.partials, id)
			if done, _ := m.removeCandidateLocked(c); done {
				removed++
				delete(m.retryFiles, c.path)
			}
		}
		m.mu.Unlock()
	}
	return removed
}
