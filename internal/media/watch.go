package media

// 文件监听：媒体目录一有增删改名就自动排一次扫描，不再依赖用户点「重新扫描」。
// 事件只做「去抖 + RequestScan」，真正的增删判定仍由 Scan 统一完成，
// 避免 watcher 与扫描各维护一套状态导致列表漂移。

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

const watchDebounce = 900 * time.Millisecond

// WatchStatus 给前端看的监听概况，不暴露绝对路径。
type WatchStatus struct {
	Enabled     bool `json:"enabled"`
	Roots       int  `json:"roots"`
	Directories int  `json:"directories"`
	DebounceMS  int  `json:"debounceMs"`
}

// ensureWatch 只在媒体目录集合发生变化时重建 watcher；平时扫描结束后复用。
func (l *Library) ensureWatch(roots []string) {
	clean := make([]string, 0, len(roots))
	for _, r := range roots {
		r = filepath.Clean(strings.TrimSpace(r))
		if r != "" {
			clean = append(clean, r)
		}
	}
	sort.Strings(clean)
	key := strings.Join(clean, "\x00")

	l.watchMu.Lock()
	same := l.watcher != nil && l.watchRoots == key
	l.watchMu.Unlock()
	if same {
		return
	}

	// 遍历媒体目录（可能挂在 SMB/外置盘上）不能持有 watchMu：否则
	// /api/config 的 WatchStatus 会跟着卡几分钟，设置页的「添加目录」
	// 看起来就像点了没反应。构建期间旧 watcher 继续工作，最后再原子替换。
	l.watchBuildMu.Lock()
	defer l.watchBuildMu.Unlock()
	l.watchMu.Lock()
	same = l.watcher != nil && l.watchRoots == key
	l.watchMu.Unlock()
	if same {
		return
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[mplay] 文件监听不可用: %v\n", err)
		return
	}
	dirs := 0
	for _, root := range clean {
		dirs += l.addWatchTree(w, root)
	}
	l.watchMu.Lock()
	old := l.watcher
	l.watcher, l.watchRoots, l.watchDirs = w, key, dirs
	l.watchMu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	go l.watchLoop(w)
}

func (l *Library) addWatchTree(w *fsnotify.Watcher, root string) int {
	added := 0
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		name := strings.ToLower(d.Name())
		if path != root && (strings.HasPrefix(d.Name(), ".") ||
			name == "node_modules" || name == "$recycle.bin" ||
			name == "system volume information" || name == "@eadir") {
			return fs.SkipDir
		}
		if filepath.Clean(path) == filepath.Clean(l.cacheDir) {
			return fs.SkipDir
		}
		if err := w.Add(path); err == nil {
			added++
		}
		return nil
	})
	return added
}

// WatchStatus 返回当前自动监听是否就绪。监听本身在 NewLibrary 就启动，
// 扫描结束后只会按媒体目录集合重建，不依赖用户点「重新扫描」。
func (l *Library) WatchStatus() WatchStatus {
	l.watchMu.Lock()
	defer l.watchMu.Unlock()
	roots := 0
	if l.watchRoots != "" {
		roots = len(strings.Split(l.watchRoots, "\x00"))
	}
	return WatchStatus{
		Enabled:     l.watcher != nil && l.watchDirs > 0,
		Roots:       roots,
		Directories: l.watchDirs,
		DebounceMS:  int(watchDebounce / time.Millisecond),
	}
}

func (l *Library) watchLoop(w *fsnotify.Watcher) {
	var timer *time.Timer
	var timerC <-chan time.Time
	trigger := func() {
		if timer == nil {
			timer = time.NewTimer(watchDebounce)
			timerC = timer.C
			return
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(watchDebounce)
	}
	for {
		select {
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			if l.ignoredWatchPath(ev.Name) {
				continue
			}
			if ev.Op&fsnotify.Create != 0 {
				if st, err := os.Stat(ev.Name); err == nil && st.IsDir() {
					l.addWatchTree(w, ev.Name)
					trigger()
					continue
				}
			}
			if !watchRelevant(ev) {
				continue
			}
			trigger()
		case err, ok := <-w.Errors:
			if !ok {
				return
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "[mplay] 文件监听错误: %v\n", err)
			}
		case <-timerC:
			timerC = nil
			timer = nil
			l.RequestScan()
		}
	}
}

func (l *Library) ignoredWatchPath(path string) bool {
	clean := filepath.Clean(path)
	if l.cacheDir != "" {
		cache := filepath.Clean(l.cacheDir)
		if clean == cache || strings.HasPrefix(clean, cache+string(filepath.Separator)) {
			return true
		}
	}
	base := filepath.Base(clean)
	if strings.HasPrefix(base, ".") && base != "." {
		return true
	}
	switch strings.ToLower(base) {
	case "node_modules", "$recycle.bin", "system volume information", "@eadir":
		return true
	}
	return false
}

func watchRelevant(ev fsnotify.Event) bool {
	if ev.Op&fsnotify.Chmod != 0 && ev.Op == fsnotify.Chmod {
		return false
	}
	if st, err := os.Stat(ev.Name); err == nil && st.IsDir() {
		return ev.Op&(fsnotify.Create|fsnotify.Remove|fsnotify.Rename) != 0
	}
	ext := strings.ToLower(filepath.Ext(ev.Name))
	if ext == "" && ev.Op&(fsnotify.Remove|fsnotify.Rename) != 0 {
		return true // 整个目录被移走/删除，里面可能全是媒体
	}
	return audioExts[ext] || videoExts[ext] || lyricExts[ext] || subExts[ext]
}
