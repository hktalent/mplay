package media

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Sidecar 是媒体文件旁边同名的歌词/字幕文件。
type Sidecar struct {
	Path string `json:"path"`
	Ext  string `json:"ext"`
	Lang string `json:"lang,omitempty"` // zh / en / ""（未标注）
	Role string `json:"role"`           // lyric | subtitle
}

// Entry 是曲库里的一个条目（音频或视频）。
type Entry struct {
	ID          string    `json:"id"`
	Path        string    `json:"path"`
	Dir         string    `json:"dir"`
	Name        string    `json:"name"`
	Kind        string    `json:"kind"` // audio | video
	Ext         string    `json:"ext"`
	Size        int64     `json:"size"`
	ModTime     int64     `json:"mtime"`
	Title       string    `json:"title"`
	Artist      string    `json:"artist"`
	Album       string    `json:"album,omitempty"`
	AlbumArtist string    `json:"albumArtist,omitempty"`
	Year        string    `json:"year,omitempty"`
	Duration    float64   `json:"duration"`
	MetaSource  string    `json:"metaSource,omitempty"` // id3 / flac / mp4 / filename
	HasCover    bool      `json:"hasCover"`
	CoverMIME   string    `json:"coverMime,omitempty"`
	TagLyrics   bool      `json:"tagLyrics,omitempty"`
	Sidecars    []Sidecar `json:"sidecars,omitempty"`
	LyricSource string    `json:"lyricSource,omitempty"` // sidecar | tag | cache
	// NoLyric 是「确认没有歌词」时的说法（目前只有纯音乐），用于界面提示，
	// 与 LyricSource 互斥：它不算“有歌词”。
	NoLyric  string `json:"noLyric,omitempty"`
	Synced   bool   `json:"synced"`
	CueCount int    `json:"cueCount,omitempty"`
	Bitrate  int    `json:"bitrate,omitempty"`

	// 跨实例（v1.7.0）：Peer 非空表示这一条来自另一台 mplay，ID 形如 p0-ab12cd34ef56，
	// 前半截是本进程里对端的下标。PeerOnline 只在合并列表里出现，用来说明
	// 现在能不能真的放（对端掉线时界面要变灰而不是点了没反应）。
	Peer       string `json:"peer,omitempty"`
	PeerOnline *bool  `json:"peerOnline,omitempty"`

	// Missing 表示这条在磁盘上已经打不开了（文件被删/被移走/无权限）。
	// 界面默认隐藏它、统计里也不计入播放数，但条目与文件都不删；
	// 只有用户点「清除无法播放」时才从曲库索引里摘掉。
	Missing bool `json:"missing,omitempty"`
}

// noLyricNote 是界面里“确认没有歌词”的固定说法。
const noLyricNote = "无歌词，纯音乐"

var (
	audioExts = map[string]bool{
		".mp3": true, ".flac": true, ".m4a": true, ".m4b": true, ".aac": true,
		".ogg": true, ".oga": true, ".opus": true, ".wav": true, ".ape": true,
		".wma": true, ".aiff": true, ".aif": true, ".alac": true,
	}
	videoExts = map[string]bool{
		".mp4": true, ".m4v": true, ".mkv": true, ".webm": true, ".mov": true,
		".avi": true, ".ts": true, ".flv": true, ".wmv": true,
	}
	lyricExts = map[string]bool{".lrc": true, ".elrc": true}
	subExts   = map[string]bool{".srt": true, ".vtt": true, ".ass": true, ".ssa": true}
	langRe    = regexp.MustCompile(`^\.[a-z]{2,3}(?:-[a-z0-9]{2,4})?$`)
)

// KindForExt 返回 audio / video / ""（不重要）。
func KindForExt(ext string) string {
	ext = strings.ToLower(ext)
	if audioExts[ext] {
		return "audio"
	}
	if videoExts[ext] {
		return "video"
	}
	return ""
}

// Library 是曲库索引：启动时从缓存恢复，扫描时增量复用未变化的条目。
type Library struct {
	cfg      interface{ MediaDirsList() []string } // 通过小接口避免包依赖环
	dirs     func() []string
	cacheDir string

	mu       sync.RWMutex
	entries  map[string]*Entry
	byPath   map[string]*Entry
	dirFiles map[string][]string
	// pinned 是扫描根目录之外、由下载/导入明确加进来的文件。扫描时保留它们，
	// 否则下一次全量扫描会把「导入列表里的歌」当成越界条目删掉。
	pinned   map[string]bool
	scanned  time.Time
	scanning atomic.Bool
	errMsg   string
	// 上一轮扫描的「看得见但进不来」计数：找到了多少候选文件、有多少个解析
	// 失败被跳过。曲库明明有文件却搜不到时，这两个数字就是分界线。
	lastFound   int
	lastSkipped int
	lastAdded   int
	lastRemoved int
	lastChanged int
	scanMu      sync.Mutex

	// OnScanned 在每次扫描结束后被调用（server 用它启动后台歌词缓存）。
	OnScanned func()
	// OnScanEvent 在扫描开始/结束以及文件增删时被调用，server 用它推 WebSocket。
	OnScanEvent func(ScanEvent)

	// scanQueue 是「待扫描」信号（容量 1）：连续多次改媒体目录时只排一次，
	// 但保证最后一次改动一定会被扫到，不会被「扫描进行中」直接丢掉。
	scanQueue chan struct{}

	watchMu      sync.Mutex
	watchBuildMu sync.Mutex
	watcher      *fsnotify.Watcher
	watchRoots   string
	watchDirs    int
}

// ErrScanBusy 表示已有扫描在跑。
var ErrScanBusy = errors.New("扫描正在进行中")

// ErrScanPaused 表示今日扫描额度用完，进度已落盘，下次继续。
var ErrScanPaused = errors.New("扫描已达到今日限额，进度已保存，下次继续")

const (
	// scanDailyBudget 是扫描每天最多占用的时间：标签解析很吃 IO/CPU，
	// 大曲库一天跑不完就第二天接着跑，不和日常使用抢资源。
	scanDailyBudget = 20 * time.Minute
	scanStateFile   = "scan-state.json"
)

// scanState 是断点续扫的落盘状态：今天已用时间、待解析文件、解析进度和
// 已解析出的条目。全部放在一个 JSON 里，暂停时一次写入，完成后删除。
type scanState struct {
	Day       string              `json:"day"`       // 本地日期 2006-01-02
	WorkedSec int64               `json:"workedSec"` // 当天累计扫描秒数
	Roots     []string            `json:"roots"`
	Files     []scanFile          `json:"files"`
	Index     int                 `json:"index"`
	DirFiles  map[string][]string `json:"dirFiles"`
	Entries   []*Entry            `json:"entries"`
	Added     int                 `json:"added"`
	Changed   int                 `json:"changed"`
	Reused    int                 `json:"reused"`
	UpdatedAt int64               `json:"updatedAt"`
}

type scanFile struct {
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
}

// ScanEvent 是一次曲库扫描的增量快照。前端只需要知道“变了什么”，
// 再按自己的分页参数重新拉一次列表，不把整库条目塞进 WebSocket。
type ScanEvent struct {
	Type     string `json:"type"` // scan-start / scan-done
	At       int64  `json:"at"`
	Scanning bool   `json:"scanning"`
	Total    int    `json:"total"`
	Added    int    `json:"added"`
	Removed  int    `json:"removed"`
	Changed  int    `json:"changed"`
	Found    int    `json:"found"`
	Skipped  int    `json:"skipped"`
	Roots    int    `json:"roots"`
	Error    string `json:"error,omitempty"`
}

type libraryCache struct {
	Version   int      `json:"version"`
	ScannedAt int64    `json:"scannedAt"`
	Entries   []*Entry `json:"entries"`
	Pinned    []string `json:"pinned,omitempty"`
}

// NewLibrary 创建索引。dirs 是动态取媒体目录的函数（配置热改后自动生效）。
func NewLibrary(cacheDir string, dirs func() []string) *Library {
	l := &Library{
		dirs:      dirs,
		cacheDir:  cacheDir,
		entries:   map[string]*Entry{},
		byPath:    map[string]*Entry{},
		dirFiles:  map[string][]string{},
		pinned:    map[string]bool{},
		scanQueue: make(chan struct{}, 1),
	}
	l.loadCache()
	go l.scanWorker()
	go l.ensureWatch(l.dirs())
	return l
}

// RequestScan 请求一次后台扫描：不阻塞调用方；如果已有扫描在跑，
// 会把请求排队并在当前扫描结束后立刻补扫一次。
func (l *Library) RequestScan() {
	select {
	case l.scanQueue <- struct{}{}:
	default: // 队列里已经有待扫请求，合并
	}
}

func (l *Library) scanWorker() {
	for range l.scanQueue {
		for {
			err := l.runScanSafely()
			if err == nil {
				break
			}
			if errors.Is(err, ErrScanPaused) {
				// 今日额度用完：等到下一个 03:30 再续扫（额度按自然日重置）。
				d := nextScanResumeDelay(time.Now())
				fmt.Fprintf(os.Stderr, "[mplay] 扫描今日额度用完，%s 后继续\n", d.Round(time.Second))
				time.Sleep(d)
				continue
			}
			if errors.Is(err, ErrScanBusy) {
				// 别的扫描（例如启动扫描）还在跑，稍等再补扫，不能直接丢弃。
				time.Sleep(300 * time.Millisecond)
				continue
			}
			fmt.Fprintf(os.Stderr, "[mplay] 后台扫描失败: %v\n", err)
			break
		}
	}
}

func (l *Library) indexPath() string { return filepath.Join(l.cacheDir, "library.json") }

func (l *Library) loadCache() {
	data, err := os.ReadFile(l.indexPath())
	if err != nil {
		return
	}
	var c libraryCache
	if json.Unmarshal(data, &c) != nil || c.Version != 1 {
		return
	}
	for _, e := range c.Entries {
		if e == nil || e.ID == "" || e.Path == "" {
			continue
		}
		l.entries[e.ID] = e
		l.byPath[e.Path] = e
	}
	for _, p := range c.Pinned {
		if p != "" {
			l.pinned[filepath.Clean(p)] = true
		}
	}
	if c.ScannedAt > 0 {
		l.scanned = time.Unix(c.ScannedAt, 0)
	}
}

// SaveIndex 把索引写到缓存目录（原子写）。
func (l *Library) SaveIndex() error {
	l.mu.RLock()
	entries := make([]*Entry, 0, len(l.entries))
	for _, e := range l.entries {
		cp := *e
		entries = append(entries, &cp)
	}
	scanned := l.scanned
	pinned := make([]string, 0, len(l.pinned))
	for p := range l.pinned {
		pinned = append(pinned, p)
	}
	l.mu.RUnlock()

	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	sort.Strings(pinned)
	c := libraryCache{Version: 1, ScannedAt: scanned.Unix(), Entries: entries, Pinned: pinned}
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(l.cacheDir, 0o755); err != nil {
		return err
	}
	// 用唯一临时文件再 rename：固定 .tmp 名字在两份索引同时落盘时会互相踩，
	// 后者 rename 时源文件已被前者挪走 → no such file or directory。
	tmp, err := os.CreateTemp(l.cacheDir, ".library-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, l.indexPath())
}

// Scan 遍历所有媒体目录，重建索引。
// runScanSafely 给后台扫描兜一层 recover：worker 是常驻 goroutine，
// 里面任何 panic（畸形媒体文件、第三方解析器越界）都会直接带走整个进程。
// UpdateLyricInfo 在后台补到歌词后更新条目的歌词标记（只动索引，不重扫文件）。
// MarkNoLyric 把条目标成「确认没有歌词（纯音乐）」，同时清掉歌词来源，
// 免得它继续出现在「还没歌词、值得去问一遍」的待缓存列表里。
func (l *Library) MarkNoLyric(id, note string) bool {
	l.mu.Lock()
	e, ok := l.entries[id]
	if ok {
		if note == "" {
			note = noLyricNote
		}
		e.NoLyric = note
		e.LyricSource = ""
		e.CueCount = 0
		e.Synced = false
	}
	l.mu.Unlock()
	if ok {
		_ = l.SaveIndex()
	}
	return ok
}

func (l *Library) UpdateLyricInfo(id, source string, synced bool, cues int) bool {
	l.mu.Lock()
	e, ok := l.entries[id]
	if ok {
		if e.LyricSource == "" || source == "manual" {
			e.LyricSource = source
		}
		if cues > 0 {
			e.CueCount = cues
		}
		e.Synced = synced
	}
	l.mu.Unlock()
	if ok {
		_ = l.SaveIndex()
	}
	return ok
}

func (l *Library) runScanSafely() (err error) {
	defer func() {
		if r := recover(); r != nil {
			l.scanning.Store(false)
			fmt.Fprintf(os.Stderr, "[mplay] 扫描过程中发生异常（已跳过，服务继续运行）: %v\n", r)
			err = fmt.Errorf("扫描异常: %v", r)
		}
	}()
	return l.Scan(context.Background())
}

func (l *Library) Scan(ctx context.Context) error {
	if ctx == nil { // 调用方传 nil 时给个空 context：下面 WalkDir 回调会调 ctx.Err()
		ctx = context.Background()
	}
	if !l.scanning.CompareAndSwap(false, true) {
		return ErrScanBusy
	}
	defer l.scanning.Store(false)
	l.scanMu.Lock()
	defer l.scanMu.Unlock()

	roots := l.dirs()
	sendStart := func() {
		if hook := l.OnScanEvent; hook != nil {
			hook(ScanEvent{Type: "scan-start", At: time.Now().UnixMilli(), Scanning: true, Roots: len(roots)})
		}
	}
	if len(roots) == 0 {
		sendStart()
		l.mu.Lock()
		l.entries = map[string]*Entry{}
		l.byPath = map[string]*Entry{}
		l.dirFiles = map[string][]string{}
		l.scanned = time.Now()
		l.errMsg = ""
		l.lastFound, l.lastSkipped, l.lastAdded, l.lastRemoved, l.lastChanged = 0, 0, 0, 0, 0
		l.mu.Unlock()
		_ = l.SaveIndex()
		l.emitDone(0, 0, 0, 0, 0, 0, "")
		if hook := l.OnScanned; hook != nil {
			hook()
		}
		return nil
	}
	sendStart()
	started := time.Now()
	today := scanDayKey(started)
	st := l.loadScanState(roots, today)
	worked := int64(0)
	if st != nil && st.Day == today {
		worked = st.WorkedSec
	}
	// 今日额度已经用完：不重新走路，直接返回，等下一次调度（次日）继续。
	if worked >= int64(scanDailyBudget.Seconds()) {
		l.emitDone(0, 0, 0, 0, 0, 0, ErrScanPaused.Error())
		return ErrScanPaused
	}
	remaining := scanDailyBudget - time.Duration(worked)*time.Second
	deadline := started.Add(remaining)

	var files []scanFile
	var dirFiles map[string][]string
	if st != nil {
		files, dirFiles = st.Files, st.DirFiles
	} else {
		files = make([]scanFile, 0, 4096)
		dirFiles = map[string][]string{}
		for _, root := range roots {
			root = filepath.Clean(root)
			if st2, err := os.Stat(root); err != nil || !st2.IsDir() {
				continue
			}
			err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return nil // 单个目录不可读（权限/断链）不应中断整次扫描
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if d.IsDir() {
					name := d.Name()
					if name == "." || name == ".." {
						return nil
					}
					if strings.HasPrefix(name, ".") && path != root {
						return fs.SkipDir
					}
					switch strings.ToLower(name) {
					case "node_modules", "$recycle.bin", "system volume information", "@eadir":
						return fs.SkipDir
					}
					return nil
				}
				if !d.Type().IsRegular() {
					return nil
				}
				ext := strings.ToLower(filepath.Ext(path))
				if lyricExts[ext] || subExts[ext] {
					dirFiles[filepath.Dir(path)] = append(dirFiles[filepath.Dir(path)], path)
				}
				if !audioExts[ext] && !videoExts[ext] {
					return nil
				}
				info, err := d.Info()
				if err != nil {
					return nil
				}
				files = append(files, scanFile{Path: path, Size: info.Size(), Mtime: info.ModTime().UnixNano()})
				return nil
			})
			if err != nil && ctx.Err() == nil {
				l.setErr(err.Error())
			}
		}
		// 走路可能就把额度用掉大半：还没开始解析就先落盘。
		if time.Now().After(deadline) {
			l.saveScanState(&scanState{Day: today, WorkedSec: worked + int64(time.Since(started).Seconds()), Roots: roots, Files: files, DirFiles: dirFiles})
			l.emitDone(0, 0, 0, len(files), 0, 0, ErrScanPaused.Error())
			return ErrScanPaused
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// 目录里歌词/字幕文件的集合。只有它变了才需要重建这个目录下音频的 sidecar；
	// 否则未变化的音频直接复用旧 Entry，不再 stat、不再找同名歌词。
	lyricSig := func(paths []string) string {
		var b strings.Builder
		for _, p := range paths {
			ext := strings.ToLower(filepath.Ext(p))
			if lyricExts[ext] || subExts[ext] {
				b.WriteString(p)
				b.WriteByte('\n')
			}
		}
		return b.String()
	}
	newDirSig := make(map[string]string, len(dirFiles))
	for dir, paths := range dirFiles {
		newDirSig[dir] = lyricSig(paths)
	}

	oldByPath := map[string]*Entry{}
	oldDirSig := map[string]string{}
	pinned := map[string]bool{}
	l.mu.RLock()
	for p, e := range l.byPath {
		oldByPath[p] = e
	}
	for p := range l.pinned {
		pinned[p] = true
	}
	for dir, paths := range l.dirFiles {
		oldDirSig[dir] = lyricSig(paths)
	}
	l.mu.RUnlock()

	workers := runtime.NumCPU()
	if workers < 2 {
		workers = 2
	}
	if workers > 8 {
		workers = 8
	}
	type job struct {
		path string
		prev *Entry
		sib  []string
		fi   int
	}
	type result struct{ entry *Entry }
	jobs := make(chan job, workers*2)
	out := make(chan result, workers*2)

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				if e := buildEntrySafely(j.path, j.prev, j.sib, l.cacheDir); e != nil {
					out <- result{entry: e}
				}
			}
		}()
	}

	newEntries := make(map[string]*Entry, len(files))
	newByPath := make(map[string]*Entry, len(files))
	reused := 0
	startIdx := 0
	if st != nil {
		for _, e := range st.Entries {
			newEntries[e.ID] = e
			newByPath[e.Path] = e
		}
		reused = st.Reused
		startIdx = st.Index
	}
	var todo []job
	for fi := startIdx; fi < len(files); fi++ {
		f := files[fi]
		prev := oldByPath[f.Path]
		if prev != nil && prev.Size == f.Size && prev.ModTime == f.Mtime &&
			oldDirSig[filepath.Dir(f.Path)] == newDirSig[filepath.Dir(f.Path)] {
			// 文件与目录里的歌词集合都没变：直接复用，跳过标签解析。
			newEntries[prev.ID] = prev
			newByPath[prev.Path] = prev
			reused++
			continue
		}
		todo = append(todo, job{path: f.Path, prev: prev, sib: dirFiles[filepath.Dir(f.Path)], fi: fi})
	}
	// 发送 job 必须与接收结果并发，否则 worker 在 out 写满后会阻塞，主协程又卡在 jobs。
	// 到今日额度就停发，已发出的 job 仍然跑完，保证状态一致。
	feedDone := make(chan int, 1)
	go func() {
		resumeAt := len(files)
		for _, j := range todo {
			if time.Now().After(deadline) {
				resumeAt = j.fi
				break
			}
			jobs <- j
		}
		close(jobs)
		feedDone <- resumeAt
	}()
	go func() {
		wg.Wait()
		close(out)
	}()
	for r := range out {
		if r.entry == nil {
			continue
		}
		newEntries[r.entry.ID] = r.entry
		newByPath[r.entry.Path] = r.entry
	}
	resumeAt := <-feedDone
	added, changed := 0, 0
	for p := range newByPath {
		if _, ok := oldByPath[p]; !ok {
			added++
		} else {
			changed++
		}
	}
	changed -= reused
	if changed < 0 {
		changed = 0
	}
	// 额度用完：保存断点（已解析条目 + 下一个文件下标），下次从这继续。
	if resumeAt < len(files) {
		elapsed := int64(time.Since(started).Seconds())
		_ = l.saveScanState(&scanState{
			Day: today, WorkedSec: worked + elapsed, Roots: roots,
			Files: files, DirFiles: dirFiles, Index: resumeAt,
			Entries: entriesOf(newByPath), Reused: reused,
		})
		l.mu.Lock()
		l.lastFound, l.lastSkipped = len(files), reused
		l.mu.Unlock()
		l.emitDone(added, 0, changed, len(files), reused, len(newByPath), ErrScanPaused.Error())
		return ErrScanPaused
	}

	// 扫描根目录外的固定条目（下载 / 导入列表）只要文件还在就继续留在曲库里。
	for p := range pinned {
		if _, ok := newByPath[p]; ok {
			continue
		}
		st, err := os.Stat(p)
		if err != nil || st.IsDir() {
			delete(pinned, p) // 文件已被移走/删除，解除固定
			continue
		}
		siblings := readDirPaths(filepath.Dir(p))
		e := buildEntrySafely(p, oldByPath[p], siblings, l.cacheDir)
		if e == nil {
			continue
		}
		newEntries[e.ID] = e
		newByPath[e.Path] = e
	}
	removed := 0
	for p := range oldByPath {
		if _, ok := newByPath[p]; !ok {
			removed++
		}
	}

	l.mu.Lock()
	l.entries = newEntries
	l.byPath = newByPath
	l.pinned = pinned
	l.byPath = newByPath
	l.dirFiles = dirFiles
	l.scanned = time.Now()
	l.errMsg = ""
	skipped := reused
	l.lastFound = len(files)
	l.lastSkipped = skipped
	l.lastAdded = added
	l.lastRemoved = removed
	l.lastChanged = changed
	errMsg := l.errMsg
	l.mu.Unlock()
	l.emitDone(added, removed, changed, len(files), skipped, len(newByPath), errMsg)
	err := l.SaveIndex()
	_ = os.Remove(l.scanStatePath())
	// 扫描结束通知上层（server 据此启动后台歌词缓存）；放在锁外，避免回调里再读库时死锁。
	if hook := l.OnScanned; hook != nil {
		hook()
	}
	l.ensureWatch(roots)
	return err
}

// nextScanResumeDelay 返回距离下一个 03:30 的时长；跨天后续扫。
func nextScanResumeDelay(now time.Time) time.Duration {
	at := time.Date(now.Year(), now.Month(), now.Day(), 3, 30, 0, 0, now.Location())
	if !at.After(now) {
		at = at.Add(24 * time.Hour)
	}
	return at.Sub(now)
}

func scanDayKey(t time.Time) string { return t.Format("2006-01-02") }

func (l *Library) scanStatePath() string { return filepath.Join(l.cacheDir, scanStateFile) }

func entriesOf(m map[string]*Entry) []*Entry {
	out := make([]*Entry, 0, len(m))
	for _, e := range m {
		out = append(out, e)
	}
	return out
}

// loadScanState 读取上一轮的断点；根目录变了或文件损坏就返回 nil，从零开始。
func (l *Library) loadScanState(roots []string, today string) *scanState {
	b, err := os.ReadFile(l.scanStatePath())
	if err != nil {
		return nil
	}
	var st scanState
	if json.Unmarshal(b, &st) != nil || len(st.Files) == 0 {
		return nil
	}
	if !sameStringSlice(st.Roots, roots) {
		return nil
	}
	if st.Day != today {
		// 跨天：额度重置，但断点保留，从上次的位置继续。
		st.WorkedSec = 0
		st.Day = today
	}
	return &st
}

func sameStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (l *Library) saveScanState(st *scanState) error {
	st.UpdatedAt = time.Now().Unix()
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	path := l.scanStatePath()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (l *Library) emitDone(added, removed, changed, found, skipped, total int, errMsg string) {
	if hook := l.OnScanEvent; hook != nil {
		hook(ScanEvent{
			Type: "scan-done", At: time.Now().UnixMilli(), Scanning: false,
			Total: total, Added: added, Removed: removed, Changed: changed,
			Found: found, Skipped: skipped, Roots: len(l.dirs()), Error: errMsg,
		})
	}
}

// buildEntrySafely 保证单个文件解析失败只丢这一个条目，不影响整次扫描。
// readDirPaths 列出目录里的普通文件绝对路径，给扫描根目录外的固定条目找同名歌词用。
func readDirPaths(dir string) []string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(ents))
	for _, de := range ents {
		if de.Type().IsRegular() {
			out = append(out, filepath.Join(dir, de.Name()))
		}
	}
	return out
}

func buildEntrySafely(path string, old *Entry, siblings []string, cacheDir string) (e *Entry) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "[mplay] 跳过无法解析的文件 %s: %v\n", path, r)
			e = nil
		}
	}()
	return buildEntry(path, old, siblings, cacheDir)
}

func (l *Library) setErr(msg string) {
	l.mu.Lock()
	l.errMsg = msg
	l.mu.Unlock()
}

func makeID(path string) string {
	sum := sha1.Sum([]byte(path))
	return hex.EncodeToString(sum[:])[:12]
}

// buildEntry 组合标签 / 文件名 / 同名歌词字幕。
// prev 命中（size+mtime 未变）时复用标签解析结果，避免每次启动重新读几千个文件。
func buildEntry(path string, prev *Entry, dirFiles []string, cacheDir string) *Entry {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return nil
	}
	ext := strings.ToLower(filepath.Ext(path))
	kind := KindForExt(ext)
	if kind == "" {
		return nil
	}
	e := &Entry{
		ID:      makeID(path),
		Path:    path,
		Dir:     filepath.Dir(path),
		Name:    filepath.Base(path),
		Kind:    kind,
		Ext:     ext,
		Size:    st.Size(),
		ModTime: st.ModTime().UnixNano(),
	}
	if prev != nil && prev.Size == e.Size && prev.ModTime == e.ModTime {
		e.Title = prev.Title
		e.Artist = prev.Artist
		e.Album = prev.Album
		e.AlbumArtist = prev.AlbumArtist
		e.Year = prev.Year
		e.Duration = prev.Duration
		e.MetaSource = prev.MetaSource
		e.HasCover = prev.HasCover
		e.CoverMIME = prev.CoverMIME
		e.TagLyrics = prev.TagLyrics
		e.Bitrate = prev.Bitrate
	} else {
		tags := ReadTags(path, ext)
		e.Title = strings.TrimSpace(tags.Title)
		e.Artist = strings.TrimSpace(tags.Artist)
		e.Album = strings.TrimSpace(tags.Album)
		e.AlbumArtist = strings.TrimSpace(tags.AlbumArtist)
		e.Year = strings.TrimSpace(tags.Year)
		e.Duration = tags.Duration
		e.HasCover = len(tags.Cover) > 0
		e.CoverMIME = tags.CoverMIME
		e.TagLyrics = tags.Lyrics != "" || tags.SyncedLyrics != ""
		e.MetaSource = tags.Source
		if e.Title == "" || e.Artist == "" {
			ft, fa := ParseFilename(path)
			if e.Title == "" {
				e.Title = ft
			}
			if e.Artist == "" && fa != "" {
				e.Artist = fa
			}
			if tags.Source == "" {
				e.MetaSource = "filename"
			} else {
				e.MetaSource += "+filename"
			}
			if e.Title == "" {
				e.Title = baseNoExt(path)
			}
		}
	}

	e.Sidecars = findSidecars(path, dirFiles)
	// 文件里没有内嵌封面时，看看是不是之前刮削存过一张在缓存里。
	if !e.HasCover {
		if m, ok := cachedCover(cacheDir, e.ID); ok {
			e.HasCover = true
			e.CoverMIME = m
		}
	}
	// 歌词优先级：同名 lrc > 同名字幕 > 容器内嵌 > 远端缓存
	hasLRC := false
	var firstSub *Sidecar
	for i := range e.Sidecars {
		sc := &e.Sidecars[i]
		if sc.Role == "lyric" {
			hasLRC = true
			break
		}
		if firstSub == nil && sc.Role == "subtitle" {
			firstSub = sc
		}
	}
	switch {
	case hasLRC:
		e.LyricSource = "sidecar"
		e.Synced, e.CueCount = sniffLyricFile(findRole(e.Sidecars, "lyric"))
	case firstSub != nil:
		e.LyricSource = "sidecar"
		e.Synced, e.CueCount = sniffLyricFile(firstSub.Path)
	case e.TagLyrics:
		e.LyricSource = "tag"
		e.Synced = true
	default:
		// 先看「没有歌词」结论：纯音乐不该被当成有歌词，也不该反复去问歌词库。
		if _, err := os.Stat(filepath.Join(cacheDir, "lyrics", e.ID+".nolyric.json")); err == nil {
			e.NoLyric = noLyricNote
		} else if _, err := os.Stat(filepath.Join(cacheDir, "lyrics", e.ID+".json")); err == nil {
			e.LyricSource = "cache"
			e.Synced = true
		}
	}
	return e
}

func findRole(list []Sidecar, role string) string {
	for _, s := range list {
		if s.Role == role {
			return s.Path
		}
	}
	return ""
}

// sniffLyricFile 快速判断是否是「带时间戳」的歌词，并数一下行数。
// 只读前 256KB，扫描上千个文件也不会慢。
func sniffLyricFile(path string) (synced bool, cues int) {
	f, err := os.Open(path)
	if err != nil {
		return false, 0
	}
	defer f.Close()
	buf := make([]byte, 256<<10)
	n, _ := f.Read(buf)
	buf = buf[:n]
	text := decodeText(buf)

	if strings.Contains(text, "-->") {
		return true, strings.Count(text, "-->") // SRT/VTT 的条数
	}
	// LRC：数真正的时间戳（[offset:0]、[ti:...] 这类元信息不算）
	stamps := lrcStampRe.FindAllString(text, -1)
	if len(stamps) > 0 {
		return true, len(stamps)
	}
	return false, strings.Count(text, "\n")
}

var lrcStampRe = regexp.MustCompile(`\[\s*\d{1,3}:\d{1,2}(?::\d{1,2})?(?:[.,]\d{1,3})?\s*\]`)

// findSidecars 在媒体文件同目录里找同名歌词/字幕，支持 xxx.zh.srt、xxx.en.lrc 这种语言后缀。
func findSidecars(mediaPath string, dirFiles []string) []Sidecar {
	base := baseNoExt(mediaPath)
	baseLower := strings.ToLower(base)
	var out []Sidecar
	for _, p := range dirFiles {
		if p == mediaPath {
			continue
		}
		ext := strings.ToLower(filepath.Ext(p))
		if lyricExts[ext] || subExts[ext] {
			nb := baseNoExt(p)
			lb := strings.ToLower(nb)
			lang := ""
			switch {
			case lb == baseLower:
			case strings.HasPrefix(lb, baseLower+".") && langRe.MatchString(lb[len(baseLower):]):
				lang = strings.TrimPrefix(lb[len(baseLower):], ".")
			default:
				continue
			}
			role := "subtitle"
			if lyricExts[ext] {
				role = "lyric"
			}
			out = append(out, Sidecar{Path: p, Ext: ext, Lang: lang, Role: role})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		// lrc 优先，其次无语言后缀的，最后按名字
		ri, rj := out[i].Role == "lyric", out[j].Role == "lyric"
		if ri != rj {
			return ri
		}
		if (out[i].Lang == "") != (out[j].Lang == "") {
			return out[i].Lang == ""
		}
		return out[i].Path < out[j].Path
	})
	return out
}

// List 返回快照，按标题排序。
func (l *Library) List() []Entry {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]Entry, 0, len(l.entries))
	for _, e := range l.entries {
		cp := *e
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Title), strings.ToLower(out[j].Title)
		if a == b {
			return out[i].Artist < out[j].Artist
		}
		return a < b
	})
	return out
}

// MissingEntries 返回当前被标记为「打不开」的条目，供界面提示与清理用。
func (l *Library) MissingEntries() []Entry {
	l.mu.RLock()
	defer l.mu.RUnlock()
	var out []Entry
	for _, e := range l.entries {
		if e.Missing {
			out = append(out, *e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// playableFile 判断文件现在能不能读：不存在、是目录、0 字节，
// 或者没权限打开（chmod 000、挂载只读且无读权限）都算打不开。
// 只看 os.Stat 不够——权限不足时 Stat 仍会成功，但播放必然失败。
func playableFile(path string) bool {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() || st.Size() == 0 {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

// ProbeMissing 逐个确认条目在磁盘上还能不能打开，只改索引里的 Missing 标记：
// 不删文件、不删条目。文件回来了（重新挂载、权限修好）会把标记清掉。
// 返回 (打不开的数量, 检查的总数)。
func (l *Library) ProbeMissing() (int, int) {
	l.mu.RLock()
	type probe struct {
		id   string
		path string
	}
	list := make([]probe, 0, len(l.entries))
	for id, e := range l.entries {
		list = append(list, probe{id: id, path: e.Path})
	}
	l.mu.RUnlock()

	bad := make(map[string]bool, 8)
	for _, p := range list {
		if p.path == "" || !playableFile(p.path) {
			bad[p.id] = true
		}
	}

	l.mu.Lock()
	changed := false
	for _, p := range list {
		e, ok := l.entries[p.id]
		if !ok {
			continue
		}
		want := bad[p.id]
		if e.Missing != want {
			e.Missing = want
			changed = true
		}
	}
	missing := len(bad)
	l.mu.Unlock()
	if changed {
		_ = l.SaveIndex()
	}
	return missing, len(list)
}

// MarkMissing 把单条标成打不开（拉流时 404 / 打开失败会走到这里），
// 只改索引，不动文件。返回是否命中条目。
func (l *Library) MarkMissing(id string) bool {
	l.mu.Lock()
	e, ok := l.entries[id]
	changed := false
	if ok && !e.Missing {
		e.Missing = true
		changed = true
	}
	l.mu.Unlock()
	if changed {
		_ = l.SaveIndex()
	}
	return ok
}

// ClearMissing 把已确认打不开的条目从曲库索引里摘掉（文件原地不动，
// 路径也解除「固定」，下次扫描如果文件又出现会当成新文件重新入库）。
// 返回摘掉的条数。
func (l *Library) ClearMissing() int {
	l.mu.Lock()
	n := 0
	for id, e := range l.entries {
		if !e.Missing {
			continue
		}
		delete(l.entries, id)
		if e.Path != "" {
			delete(l.byPath, e.Path)
			delete(l.pinned, filepath.Clean(e.Path))
		}
		n++
	}
	l.mu.Unlock()
	if n > 0 {
		_ = l.SaveIndex()
	}
	return n
}

// Get 按 ID 取条目。
func (l *Library) Get(id string) (Entry, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	e, ok := l.entries[id]
	if !ok {
		return Entry{}, false
	}
	cp := *e
	return cp, true
}

// UpdateMeta 用识别结果更新条目元信息（只改内存索引与缓存，不动用户文件）。
// 返回是否命中条目。
func (l *Library) UpdateMeta(id, title, artist, album string) bool {
	return l.UpdateMetaFrom(id, title, artist, album, "ai")
}

// UpdateMetaFrom 同 UpdateMeta，但记下这次元信息是谁给的（ai / lrclib / manual）。
func (l *Library) UpdateMetaFrom(id, title, artist, album, source string) bool {
	return l.UpdateMetaYear(id, title, artist, album, "", source)
}

// UpdateMetaYear 在 UpdateMetaFrom 的基础上再写年份（在线刮削会带回来）。
func (l *Library) UpdateMetaYear(id, title, artist, album, year, source string) bool {
	title = strings.TrimSpace(title)
	artist = strings.TrimSpace(artist)
	album = strings.TrimSpace(album)
	year = strings.TrimSpace(year)
	if len(year) > 4 {
		year = year[:4]
	}
	if title == "" && artist == "" {
		return false
	}
	l.mu.Lock()
	e, ok := l.entries[id]
	if ok {
		if title != "" {
			e.Title = title
		}
		if artist != "" {
			e.Artist = artist
		}
		if album != "" {
			e.Album = album
		}
		if year != "" {
			e.Year = year
		}
		e.MetaSource = source
	}
	l.mu.Unlock()
	if ok {
		_ = l.SaveIndex()
	}
	return ok
}

// UpdateDuration 记录前端实测出来的时长（服务端无法解码时很有用）。
func (l *Library) UpdateDuration(id string, d float64) {
	if d <= 0 || d > 86400 {
		return
	}
	l.mu.Lock()
	if e, ok := l.entries[id]; ok {
		e.Duration = d
	}
	l.mu.Unlock()
	_ = l.SaveIndex()
}

// Stats 返回曲库概览。
//
// 口径（界面上的四个数字）：
//   - total      全部音视频数
//   - audio      音频数
//   - audioWithLyric  音频里有歌词的条数（纯音乐结论不算有歌词）
//   - pending    音频里既没歌词、也没有「无歌词」结论的条数（= 需要配词）
//
// withLyric 保留为「所有条目里有歌词的总数」（视频字幕也算），老代码还在用。
func (l *Library) Stats() map[string]any {
	l.mu.RLock()
	defer l.mu.RUnlock()
	var total, audio, video, withLyric, audioWithLyric, noLyric, pending int
	var bytes int64
	for _, e := range l.entries {
		total++
		if e.Kind == "video" {
			video++
		} else {
			audio++
			switch {
			case e.LyricSource != "":
				audioWithLyric++
			case e.NoLyric != "":
				noLyric++
			default:
				pending++
			}
		}
		if e.LyricSource != "" {
			withLyric++
		}
		bytes += e.Size
	}
	return map[string]any{
		"total":          total,
		"audio":          audio,
		"video":          video,
		"withLyric":      withLyric,
		"audioWithLyric": audioWithLyric,
		"noLyric":        noLyric,
		"pending":        pending,
		"bytes":          bytes,
		"roots":          len(l.dirs()),
		"scannedAt":      l.scanned.Unix(),
		"scanFound":      l.lastFound,
		"scanSkipped":    l.lastSkipped,
		"scanAdded":      l.lastAdded,
		"scanRemoved":    l.lastRemoved,
		"scanChanged":    l.lastChanged,
		"scanning":       l.scanning.Load(),
		"error":          l.errMsg,
	}
}

// Scanning 报告是否正在扫描。
func (l *Library) Scanning() bool { return l.scanning.Load() }

// CacheDir 暴露缓存目录给上层写歌词缓存。
func (l *Library) CacheDir() string { return l.cacheDir }

// Cover 取出内嵌封面字节；第一次读会落盘缓存，之后直接读文件。
func (l *Library) Cover(e Entry) (data []byte, mime string, err error) {
	cacheBase := filepath.Join(l.cacheDir, "covers", e.ID)
	candidates, _ := filepath.Glob(cacheBase + ".*")
	for _, p := range candidates {
		if b, err := os.ReadFile(p); err == nil {
			return b, sniffImage(b), nil
		}
	}
	tags := ReadTags(e.Path, e.Ext)
	if len(tags.Cover) == 0 {
		return nil, "", os.ErrNotExist
	}
	mime = tags.CoverMIME
	if mime == "" {
		mime = sniffImage(tags.Cover)
	}
	if err := os.MkdirAll(filepath.Dir(cacheBase), 0o755); err == nil {
		_ = os.WriteFile(cacheBase+extForMIME(mime), tags.Cover, 0o644)
	}
	return tags.Cover, mime, nil
}

// SetCover 保存在线刮削拿到的封面：只写缓存目录，不动媒体文件本身
// （给 mp3/flac 写图片标签各格式差异太大，缓存已经足够且可随时重取）。
func (l *Library) SetCover(id string, data []byte, mime string) bool {
	if id == "" || len(data) == 0 {
		return false
	}
	dir := filepath.Join(l.cacheDir, "covers")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false
	}
	if err := os.WriteFile(filepath.Join(dir, id+extForMIME(mime)), data, 0o644); err != nil {
		return false
	}
	l.mu.Lock()
	e, ok := l.entries[id]
	if ok {
		e.HasCover = true
		e.CoverMIME = mime
	}
	l.mu.Unlock()
	if ok {
		_ = l.SaveIndex()
	}
	return ok
}

// cachedCover 检查缓存目录里是否已经有这张封面（刮削下来的图不在文件标签里，
// 重扫时不能因为标签没图就把 HasCover 丢掉）。
func cachedCover(cacheDir, id string) (mime string, ok bool) {
	if cacheDir == "" || id == "" {
		return "", false
	}
	matches, _ := filepath.Glob(filepath.Join(cacheDir, "covers", id) + ".*")
	for _, p := range matches {
		switch strings.ToLower(filepath.Ext(p)) {
		case ".jpg", ".jpeg":
			return "image/jpeg", true
		case ".png":
			return "image/png", true
		case ".webp":
			return "image/webp", true
		}
	}
	return "", false
}

// FindByPath 供 web 模式把外部路径映射成条目（仅本机使用时）。
func (l *Library) FindByPath(path string) (Entry, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	e, ok := l.byPath[filepath.Clean(path)]
	if !ok {
		return Entry{}, false
	}
	cp := *e
	return cp, true
}

// AddFile 把「扫描之外新出现的一个文件」立刻编进曲库并写索引（v2.0.0）。
//
// 场景：在线下载落盘后要马上能在曲库里播、能被其它实例看到，不能等下一次
// 全量扫描。这里只处理单个文件：复用 buildEntry（标签/封面/同名歌词都走同一
// 套逻辑），写完索引就返回条目。
func (l *Library) AddFile(path string) (Entry, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Entry{}, err
	}
	abs = filepath.Clean(abs)
	if abs == "" {
		return Entry{}, errors.New("路径为空")
	}
	if st, err := os.Stat(abs); err != nil {
		return Entry{}, err
	} else if st.IsDir() {
		return Entry{}, errors.New("不是文件")
	}

	dir := filepath.Dir(abs)
	l.mu.RLock()
	old := l.byPath[abs]
	siblings := append([]string(nil), l.dirFiles[dir]...)
	l.mu.RUnlock()
	// 把新文件也算进去，同名歌词/字幕才能被配到。
	siblings = append(siblings, abs)

	e := buildEntrySafely(abs, old, siblings, l.cacheDir)
	if e == nil {
		return Entry{}, errors.New("无法解析该媒体文件")
	}

	l.mu.Lock()
	l.entries[e.ID] = e
	l.byPath[abs] = e
	l.pinned[abs] = true
	found := false
	for _, p := range l.dirFiles[dir] {
		if p == abs {
			found = true
			break
		}
	}
	if !found {
		l.dirFiles[dir] = append(l.dirFiles[dir], abs)
	}
	l.lastFound = len(l.byPath)
	l.mu.Unlock()

	if err := l.SaveIndex(); err != nil {
		fmt.Fprintf(os.Stderr, "[mplay] 写曲库索引失败（下次扫描会补上）: %v\n", err)
	}
	cp := *e
	return cp, nil
}
