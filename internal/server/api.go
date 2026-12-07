package server

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hktalent/mplay/internal/config"
	"github.com/hktalent/mplay/internal/desktop"
	"github.com/hktalent/mplay/internal/keepawake"
	"github.com/hktalent/mplay/internal/lyrics"
	"github.com/hktalent/mplay/internal/media"
	"github.com/hktalent/mplay/internal/music"
	"github.com/hktalent/mplay/internal/netguard"
)

// ---------- 健康检查 / 配置 ----------

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	var stats any = map[string]any{}
	if s.o.Lib != nil {
		stats = s.o.Lib.Stats()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"version":  s.o.Version,
		"desktop":  s.o.Desktop,
		"platform": config.Platform(),
		"uptime":   time.Since(s.start).Round(time.Second).String(),
		"stats":    stats,
		// 健康检查是对外开放的（监控用），不能顺手把媒体目录的绝对路径送出去
		"roots": len(s.o.Cfg.MediaDirs),
	})
}

// vizDirPublic 在非本机直连时隐去绝对路径，只保留「是否配置」。
func vizDirPublic(dir string, local bool) string {
	dir = strings.TrimSpace(dir)
	if dir == "" || local {
		return dir
	}
	return ""
}

func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"version": s.o.Version, "api": "mplay/v1"})
}

// publicConfig 是给前端看的配置快照。
// 非本机直连（公网/反代）时隐去绝对路径与音源请求头，避免把用户主目录布局
// 和自建音源的凭据顺手送出去。
func (s *Server) publicConfig(local bool) map[string]any {
	cfg := s.o.Cfg
	cfgPath := ""
	if local {
		cfgPath = cfg.Path()
	}
	mediaDirs := cfg.MediaDirs
	watch := map[string]any{"enabled": false, "roots": 0, "directories": 0, "debounceMs": 900}
	if s.o.Lib != nil {
		watch = map[string]any{}
		st := s.o.Lib.WatchStatus()
		watch["enabled"], watch["roots"] = st.Enabled, st.Roots
		watch["directories"], watch["debounceMs"] = st.Directories, st.DebounceMS
	}
	sources := cfg.Sources
	if !local {
		mediaDirs = baseNames(cfg.MediaDirs)
		sources = redactSources(cfg.Sources)
	}
	awakeActive, awakeErr := false, ""
	if s.o.Awake != nil {
		awakeActive, awakeErr = s.o.Awake.State()
	}
	return map[string]any{
		"addr":                cfg.Addr,
		"mediaDirs":           mediaDirs,
		"writeSidecar":        cfg.WriteSidecar,
		"enableITunes":        cfg.EnableITunes,
		"enableArchive":       cfg.EnableArchive,
		"enableLRCLIB":        cfg.EnableLRCLIB,
		"enableKugou":         cfg.EnableKugou,
		"enableKuwo":          cfg.EnableKuwo,
		"enableNeteaseSearch": cfg.EnableNeteaseSong,
		"enableKugouSearch":   cfg.EnableKugouSearch,
		"enableGequbao":       cfg.EnableGequbao,
		"downloadDir":         downloadDirPublic(cfg, local),
		"enableNeteaseSource": cfg.EnableNeteaseSource,
		"enableNeteaseLyric":  cfg.EnableNeteaseLyric,
		"allowLan":            cfg.AllowLAN,
		"keepAwake":           cfg.KeepAwake,
		"vizVideoDir":         vizDirPublic(cfg.VizVideoDir, local),
		"keepAwakeSupported":  keepawake.Supported(),
		"keepAwakeActive":     awakeActive,
		"keepAwakeError":      awakeErr,
		"lrclibBase":          cfg.LRCLIBBase,
		"jamendoConfigured":   cfg.JamendoClientID != "",
		"subtitlesConfigured": cfg.OSAPIKey != "",
		"language":            cfg.Language,
		"autoCacheLyrics":     cfg.AutoCacheLyrics,
		"aiIdentify":          cfg.AIIdentify,
		"aiBaseUrl":           cfg.AIBaseURL,
		"aiModel":             cfg.AIModel,
		"aiUploadAudio":       cfg.AIUploadAudio,
		"aiConfigured":        strings.TrimSpace(cfg.AIAPIKey) != "",
		"acoustidConfigured":  strings.TrimSpace(cfg.AcoustIDKey) != "",
		"sources":             sources,
		"authRequired":        cfg.AuthToken != "",
		"nodeName":            s.nodeName(),
		"nodeId":              s.nodeID(),
		"share":               cfg.Share,
		"shareFavorites":      cfg.ShareFavorites,
		"local":               local,
		"swarm":               s.swarmInfo(),
		"watch":               watch,
		"peerCount":           len(cfg.Peers),
		"peers":               s.peerInfos(local),
		"desktop":             s.o.Desktop,
		"canPickFolder":       local && desktop.CanPickFolder(),
		"platform":            config.Platform(),
		"configPath":          cfgPath,
		"localAccess":         local,
		"version":             s.o.Version,
	}
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.publicConfig(isLocal(r)))
}

type configPatch struct {
	MediaDirs           *[]string        `json:"mediaDirs"`
	WriteSidecar        *bool            `json:"writeSidecar"`
	EnableITunes        *bool            `json:"enableITunes"`
	EnableArchive       *bool            `json:"enableArchive"`
	EnableLRCLIB        *bool            `json:"enableLRCLIB"`
	EnableKugou         *bool            `json:"enableKugou"`
	EnableKugouSearch   *bool            `json:"enableKugouSearch"`
	EnableGequbao       *bool            `json:"enableGequbao"`
	EnableNeteaseSong   *bool            `json:"enableNeteaseSearch"`
	EnableKuwo          *bool            `json:"enableKuwo"`
	DownloadDir         *string          `json:"downloadDir"`
	EnableNeteaseSource *bool            `json:"enableNeteaseSource"`
	EnableNeteaseLyric  *bool            `json:"enableNeteaseLyricSearch"`
	JamendoClientID     *string          `json:"jamendoClientId"`
	OpenSubtitlesAPIKey *string          `json:"opensubtitlesApiKey"`
	OpenSubtitlesUser   *string          `json:"opensubtitlesUsername"`
	OpenSubtitlesPass   *string          `json:"opensubtitlesPassword"`
	Language            *string          `json:"language"`
	AutoCacheLyrics     *bool            `json:"autoCacheLyrics"`
	AIIdentify          *bool            `json:"aiIdentify"`
	AIBaseURL           *string          `json:"aiBaseUrl"`
	AIAPIKey            *string          `json:"aiApiKey"`
	AIModel             *string          `json:"aiModel"`
	AIUploadAudio       *bool            `json:"aiUploadAudio"`
	AcoustIDKey         *string          `json:"acoustidKey"`
	Sources             *[]config.Source `json:"sources"`
	AuthToken           *string          `json:"authToken"`
	NodeName            *string          `json:"nodeName"`
	Peers               *[]config.Peer   `json:"peers"`
	Share               *bool            `json:"share"`
	ShareFavorites      *bool            `json:"shareFavorites"`
	KeepAwake           *bool            `json:"keepAwake"`
	VizVideoDir         *string          `json:"vizVideoDir"`
}

func (s *Server) handlePostConfig(w http.ResponseWriter, r *http.Request) {
	// 配置是内存里的共享对象：并发 POST（前端连点两次「移除」）会互相覆盖并
	// 同时写同一个临时文件，导致 os.Rename 失败报「配置文件写入失败」。
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()

	var p configPatch
	if err := decodeBody(r, &p); err != nil {
		errJSON(w, http.StatusBadRequest, err, "请求体必须是 JSON")
		return
	}
	// 先校验「由配置决定的外网目标」：指向内网/环回的自定义音源或 AI 端点
	// 会让服务器替人访问本机服务（SSRF），这里直接 400 拦掉，别等下次搜索才报错。
	if p.Sources != nil {
		for _, src := range *p.Sources {
			if err := checkOutboundURL(r.Context(), src.Search); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{
					"error": "自定义音源的 searchUrl 不合法: " + err.Error(),
				})
				return
			}
		}
	}
	if p.AIBaseURL != nil {
		if err := checkOutboundURL(r.Context(), *p.AIBaseURL); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": "AI 端点不合法: " + err.Error(),
			})
			return
		}
	}

	cfg := s.o.Cfg
	dirsChanged := false
	if p.MediaDirs != nil {
		before := strings.Join(cfg.MediaDirs, "\n")
		cfg.MediaDirs = *p.MediaDirs
		cfg.Normalize()
		dirsChanged = before != strings.Join(cfg.MediaDirs, "\n")
	}
	if p.WriteSidecar != nil {
		cfg.WriteSidecar = *p.WriteSidecar
	}
	if p.EnableITunes != nil {
		cfg.EnableITunes = *p.EnableITunes
	}
	if p.EnableArchive != nil {
		cfg.EnableArchive = *p.EnableArchive
	}
	if p.EnableLRCLIB != nil {
		cfg.EnableLRCLIB = *p.EnableLRCLIB
		s.o.Lyr.Enabled = *p.EnableLRCLIB
	}
	if p.EnableKugou != nil {
		cfg.EnableKugou = *p.EnableKugou
		s.o.Lyr.Kugou = *p.EnableKugou
	}
	if p.EnableKuwo != nil && *p.EnableKuwo != cfg.EnableKuwo {
		cfg.EnableKuwo = *p.EnableKuwo
		// 音源开关变了，旧搜索缓存不再可信（里面可能只有一半音源的结果）。
		s.o.Search.ResetCache(music.CacheStamp(cfg))
	}
	if p.EnableNeteaseSong != nil && *p.EnableNeteaseSong != cfg.EnableNeteaseSong {
		cfg.EnableNeteaseSong = *p.EnableNeteaseSong
		s.o.Search.ResetCache(music.CacheStamp(cfg))
	}
	if p.EnableKugouSearch != nil && *p.EnableKugouSearch != cfg.EnableKugouSearch {
		cfg.EnableKugouSearch = *p.EnableKugouSearch
		s.o.Search.ResetCache(music.CacheStamp(cfg))
	}
	if p.EnableGequbao != nil && *p.EnableGequbao != cfg.EnableGequbao {
		cfg.EnableGequbao = *p.EnableGequbao
		if s.o.Lyr != nil {
			s.o.Lyr.Gequbao = *p.EnableGequbao
		}
		s.o.Search.ResetCache(music.CacheStamp(cfg))
	}
	if p.DownloadDir != nil {
		cfg.DownloadDir = strings.TrimSpace(*p.DownloadDir)
	}
	if p.EnableNeteaseSource != nil {
		cfg.EnableNeteaseSource = *p.EnableNeteaseSource
		s.o.Lyr.Netease = *p.EnableNeteaseSource
	}
	if p.EnableNeteaseLyric != nil {
		cfg.EnableNeteaseLyric = *p.EnableNeteaseLyric
	}
	if p.JamendoClientID != nil {
		cfg.JamendoClientID = strings.TrimSpace(*p.JamendoClientID)
	}
	if p.OpenSubtitlesAPIKey != nil {
		cfg.OSAPIKey = strings.TrimSpace(*p.OpenSubtitlesAPIKey)
		if s.o.Subs != nil {
			s.o.Subs.APIKey = cfg.OSAPIKey
		}
	}
	if p.OpenSubtitlesUser != nil {
		cfg.OSUsername = strings.TrimSpace(*p.OpenSubtitlesUser)
		if s.o.Subs != nil {
			s.o.Subs.Username = cfg.OSUsername
		}
	}
	if p.OpenSubtitlesPass != nil {
		cfg.OSPassword = strings.TrimSpace(*p.OpenSubtitlesPass)
		if s.o.Subs != nil {
			s.o.Subs.Password = cfg.OSPassword
		}
	}
	if p.Language != nil {
		cfg.Language = *p.Language
	}
	if p.Sources != nil {
		cfg.Sources = *p.Sources
		// 自定义音源的查询模板变了，缓存也失效。
		s.o.Search.ResetCache(music.CacheStamp(cfg))
	}
	if p.AutoCacheLyrics != nil {
		cfg.AutoCacheLyrics = *p.AutoCacheLyrics
		if *p.AutoCacheLyrics {
			s.KickPrecache()
		}
	}
	if p.AuthToken != nil {
		cfg.AuthToken = strings.TrimSpace(*p.AuthToken)
	}
	if p.AIIdentify != nil {
		cfg.AIIdentify = *p.AIIdentify
	}
	if p.AIBaseURL != nil {
		cfg.AIBaseURL = strings.TrimSpace(*p.AIBaseURL)
	}
	if p.AIModel != nil {
		cfg.AIModel = strings.TrimSpace(*p.AIModel)
	}
	if p.AIUploadAudio != nil {
		cfg.AIUploadAudio = *p.AIUploadAudio
	}
	if p.AcoustIDKey != nil {
		cfg.AcoustIDKey = strings.TrimSpace(*p.AcoustIDKey)
		if s.scrape != nil {
			s.scrape.SetAcoustIDKey(cfg.AcoustIDKey)
		}
	}
	if p.NodeName != nil {
		cfg.NodeName = strings.TrimSpace(*p.NodeName)
	}
	if p.Peers != nil {
		cfg.Peers = *p.Peers
	}
	if p.KeepAwake != nil {
		cfg.KeepAwake = *p.KeepAwake
		if s.o.Awake != nil {
			if err := s.o.Awake.Set(cfg.KeepAwake); err != nil {
				log.Printf("[mplay] 设置防锁屏/休眠失败: %v", err)
			}
		}
	}
	if p.VizVideoDir != nil {
		// 空串表示清除；只接受绝对路径，避免把相对路径解析到进程工作目录。
		dir := strings.TrimSpace(*p.VizVideoDir)
		if dir != "" && !filepath.IsAbs(dir) {
			errJSON(w, http.StatusBadRequest, nil, "频谱视频目录必须是绝对路径")
			return
		}
		cfg.VizVideoDir = dir
	}
	if p.ShareFavorites != nil {
		cfg.ShareFavorites = *p.ShareFavorites
	}
	// v2.2.8 起共享固定开启：旧客户端传来的 share:false 直接忽略。
	cfg.Share = true
	if p.AIAPIKey != nil {
		// 前端留空表示「保持原样」，避免每次改开关就把 key 清掉
		if v := strings.TrimSpace(*p.AIAPIKey); v != "" {
			cfg.AIAPIKey = v
		}
	}
	cfg.Normalize()
	if err := cfg.Save(); err != nil {
		errJSON(w, http.StatusInternalServerError, err, "配置文件写入失败")
		return
	}
	// 令牌/对端/本机名的改动要让远端池立刻生效，不然要等下一轮刷新。
	if s.o.Peers != nil {
		s.o.Peers.SetPeers(cfg.Peers)
		s.o.Peers.SetToken(cfg.AuthToken)
		s.o.Peers.SetIdentity(cfg.NodeID, cfg.Share)
		if strings.TrimSpace(cfg.NodeName) != "" {
			s.o.Peers.SetSelf(cfg.NodeName)
		}
		s.o.Peers.Refresh(r.Context())
	}
	if dirsChanged {
		// 必须走 RequestScan：连续移除多个目录时，前一次扫描可能还没结束，
		// 直接 Scan 会返回「扫描正在进行中」并把这次改动丢掉（曲库残留旧条目）。
		s.o.Lib.RequestScan()
	}
	writeJSON(w, http.StatusOK, s.publicConfig(isLocal(r)))
}

// ---------- 曲库 ----------

func (s *Server) handleLibrary(w http.ResponseWriter, r *http.Request) {
	local := isLocal(r)
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if len([]rune(q)) > 120 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "搜索词过长"})
		return
	}
	kind := r.URL.Query().Get("kind")
	filter := r.URL.Query().Get("filter")
	sortBy := r.URL.Query().Get("sort")
	limit := 0
	if v := r.URL.Query().Get("limit"); v != "" {
		limit, _ = strconv.Atoi(v)
	}
	// 单次最多 500 条：既够库管批量操作，也避免一条请求把整库/带宽拖死。
	if limit > 500 {
		limit = 500
	}
	// 远程不给 limit 时不能返回整库（旧行为会让爬虫一次拉走全部元数据）；
	// 本机保持原语义，桌面外壳的批量操作仍然可以拿全量。
	if limit <= 0 && !local {
		limit = 100
	}
	// offset 用于分页：曲库上万条时不至于只能看到前面一小截。
	offset := 0
	if v := r.URL.Query().Get("offset"); v != "" {
		offset, _ = strconv.Atoi(v)
		if offset < 0 {
			offset = 0
		}
	}

	// 本地曲库 + 同令牌对端的曲库（同一首歌只留本地那条，见 mergePeerEntries）。
	items := s.mergePeerEntries(s.o.Lib.List())
	// 多用户模式下按「共享目录 + 我的私有目录」过滤（v3.4.0）。
	if s.multiUser() {
		items = s.filterVisible(r, items)
	}
	// 打不开的条目（文件被删/移走/无权限）默认不出现在列表与统计里，
	// 但索引和文件都保留；?missing=1 时才带出来给「查看/清除」用。
	unplayable := 0
	if showMissing := r.URL.Query().Get("missing") == "1"; !showMissing {
		kept := make([]media.Entry, 0, len(items))
		for _, e := range items {
			if e.Missing {
				unplayable++
				continue
			}
			kept = append(kept, e)
		}
		items = kept
	} else {
		for _, e := range items {
			if e.Missing {
				unplayable++
			}
		}
	}
	stats := s.o.Lib.Stats()
	// 统计必须按「合并、去重后的列表」算：自动发现的对端不写进 Cfg.Peers，
	// 旧条件 len(Cfg.Peers)>0 会让顶部统计只显示本机数量（例如曲库 623 首
	// 却写着「共 1 个音视频」），这正是「默认看不见别人的共享音乐」的来源。
	stats = mergedStats(stats, items)
	// 查询命中的相关度：q 非空时按分数排，空查询每项都是 1，排序退回到 sortBy。
	type hit struct {
		e media.Entry
		s int
	}
	hits := make([]hit, 0, len(items))
	for _, e := range items {
		if kind != "" && kind != "all" && e.Kind != kind {
			continue
		}
		switch filter {
		case "lyric":
			if e.LyricSource == "" {
				continue
			}
		case "nolyric":
			if e.LyricSource != "" {
				continue
			}
		case "pending":
			// 「待配歌词」：音频、没歌词、也还没有「无歌词」结论（纯音乐不算待配）。
			if e.Kind != "audio" || e.LyricSource != "" || e.NoLyric != "" {
				continue
			}
		case "instrumental":
			if e.NoLyric == "" {
				continue
			}
		}
		// 模糊匹配：空格切词、顺序随意、允许「周稻」这种跳跃命中（见 media.FuzzyScore）。
		score := media.FuzzyScore(q, e.Title, e.Artist, e.Album, e.Name, e.Path)
		if score == 0 {
			continue
		}
		hits = append(hits, hit{e: redactEntry(e, local), s: score})
	}

	less := func(i, j int) bool { return false }
	switch sortBy {
	case "artist":
		less = func(i, j int) bool { return strings.ToLower(hits[i].e.Artist) < strings.ToLower(hits[j].e.Artist) }
	case "newest":
		less = func(i, j int) bool { return hits[i].e.ModTime > hits[j].e.ModTime }
	case "size":
		less = func(i, j int) bool { return hits[i].e.Size > hits[j].e.Size }
	case "duration":
		less = func(i, j int) bool { return hits[i].e.Duration > hits[j].e.Duration }
	}
	q = strings.TrimSpace(q)
	hasQuery := q != ""
	sort.SliceStable(hits, func(i, j int) bool {
		// 有查询时先按相关度：前缀命中 > 连续包含 > 跳跃命中，同分再用用户选的排序。
		if hasQuery && hits[i].s != hits[j].s {
			return hits[i].s > hits[j].s
		}
		return less(i, j)
	})
	out := make([]media.Entry, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.e)
	}
	total := len(out)
	if offset > 0 {
		if offset >= len(out) {
			out = nil
		} else {
			out = out[offset:]
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	roots := s.o.Cfg.MediaDirs
	if !local {
		roots = baseNames(roots)
	}
	if stats == nil {
		stats = map[string]any{}
	}
	stats["unplayable"] = unplayable
	writeJSON(w, http.StatusOK, map[string]any{
		"items":      out,
		"total":      total,
		"stats":      stats,
		"unplayable": unplayable,
		"roots":      roots,
		"chats":      s.chatCounts(),
		"watch":      s.watchInfo(),
		"peers":      s.peerInfos(local),
		"swarm":      s.swarmInfo(),
	})
}

func (s *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	// 同样用 RequestScan：正在扫描时这次点击会被排队补扫，而不是直接忽略。
	s.o.Lib.RequestScan()
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "scanning": s.o.Lib.Scanning()})
}

// handleLibraryProbe 逐个确认曲库文件还能不能打开。
// 只改索引里的 missing 标记：不删文件、不删条目，文件回来后标记会自动清掉。
// POST /api/library/probe
func (s *Server) handleLibraryProbe(w http.ResponseWriter, r *http.Request) {
	missing, total := s.o.Lib.ProbeMissing()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "missing": missing, "total": total,
		"items": missingTitles(s.o.Lib.MissingEntries()),
	})
}

// handleLibraryClearMissing 把已确认打不开的条目从曲库索引里摘掉（文件原地不动）。
// POST /api/library/missing/clear
func (s *Server) handleLibraryClearMissing(w http.ResponseWriter, r *http.Request) {
	removed := s.o.Lib.ClearMissing()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
}

func missingTitles(list []media.Entry) []map[string]string {
	out := make([]map[string]string, 0, len(list))
	for _, e := range list {
		out = append(out, map[string]string{"id": e.ID, "title": e.Title, "name": e.Name, "path": e.Path})
	}
	return out
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	st := s.o.Lib.Stats()
	st["favorites"] = s.favCount(r)
	st["searchCache"] = s.o.Search.CacheSize()
	writeJSON(w, http.StatusOK, st)
}

// downloadDirPublic 本机直连时给完整路径，远程只给目录名。
func downloadDirPublic(cfg *config.Config, local bool) string {
	d := strings.TrimSpace(cfg.DownloadDir)
	if d == "" {
		return ""
	}
	return redactPath(d, local)
}

func (s *Server) handleTrack(w http.ResponseWriter, r *http.Request) {
	if node, id, remote := s.peerOf(w, r); remote {
		if node == nil {
			return
		}
		s.handlePeerTrack(w, r, node, id)
		return
	}
	e, ok := s.o.Lib.Get(r.PathValue("id"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "曲目不存在"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"item": redactEntry(e, isLocal(r))})
}

func (s *Server) handleDuration(w http.ResponseWriter, r *http.Request) {
	if node, id, remote := s.peerOf(w, r); remote {
		if node == nil {
			return
		}
		s.proxyPeer(w, r, node, "/api/track/"+id+"/duration")
		return
	}
	var body struct {
		Duration float64 `json:"duration"`
	}
	if err := decodeBody(r, &body); err != nil {
		errJSON(w, http.StatusBadRequest, err, "")
		return
	}
	s.o.Lib.UpdateDuration(r.PathValue("id"), body.Duration)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---------- 媒体流 ----------

func contentTypes() map[string]string {
	return map[string]string{
		".mp3": "audio/mpeg", ".flac": "audio/flac", ".m4a": "audio/mp4", ".m4b": "audio/mp4",
		".aac": "audio/aac", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".opus": "audio/ogg",
		".wav": "audio/wav", ".ape": "audio/x-ape", ".wma": "audio/x-ms-wma",
		".aiff": "audio/aiff", ".aif": "audio/aiff", ".alac": "audio/mp4",
		".mp4": "video/mp4", ".m4v": "video/mp4", ".mkv": "video/x-matroska",
		".webm": "video/webm", ".mov": "video/quicktime", ".avi": "video/x-msvideo",
		".ts": "video/mp2t", ".flv": "video/x-flv", ".wmv": "video/x-ms-wmv",
	}
}

func (s *Server) handleMedia(w http.ResponseWriter, r *http.Request) {
	// 允许跨源读取媒体：v1.9.0 起音效走 WebAudio，链上一旦有跨域资源且没有
	// CORS 头，浏览器会直接静音。这里放开读权限（鉴权仍是令牌），换来的是
	// 「同一枚令牌的几个实例之间」音效/频谱都能用。
	setSameOriginCORS(w, r)
	if node, id, remote := s.peerOf(w, r); remote {
		if node == nil {
			return
		}
		s.handlePeerMedia(w, r, node, id)
		return
	}
	e, ok := s.o.Lib.Get(r.PathValue("id"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "曲目不存在"})
		return
	}
	// 多用户模式下，别人私有目录里的歌不能靠猜 ID 直接拉流（v3.4.0）。
	if !s.visibleFor(s.userID(r), e) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "曲目不在你的曲库里"})
		return
	}
	f, err := os.Open(e.Path)
	if err != nil {
		// 文件删了/挪走了：先在索引里记一笔，列表下次刷新就会把它隐藏起来，
		// 免得同一首坏歌每次都点、每次都失败。文件本身不动。
		s.o.Lib.MarkMissing(e.ID)
		errJSON(w, http.StatusNotFound, err, "文件已被移动、删除或没有访问权限，已标记为无法播放并从列表隐藏；修好后重新扫描即可恢复")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		errJSON(w, http.StatusInternalServerError, err, "")
		return
	}
	if ct := contentTypes()[e.Ext]; ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	// 中文文件名用 RFC 5987 编码，Safari/Chrome 都能正确保存。
	// ?download=1 时改成 attachment，浏览器才会走「另存为/下载」而不是内联播放。
	dispType := "inline"
	if r.URL.Query().Get("download") == "1" {
		dispType = "attachment"
	}
	disposition := mime.FormatMediaType(dispType, map[string]string{"filename": e.Name})
	if disposition == "" {
		disposition = dispType
	}
	w.Header().Set("Content-Disposition", disposition)
	w.Header().Set("Cache-Control", "private, max-age=600")
	// ServeContent 自带 Range / If-Modified-Since 支持，视频拖动进度条依赖这一点
	http.ServeContent(w, r, e.Name, st.ModTime(), f)
}

func (s *Server) handleCover(w http.ResponseWriter, r *http.Request) {
	setSameOriginCORS(w, r)
	if node, id, remote := s.peerOf(w, r); remote {
		if node == nil {
			return
		}
		s.handlePeerCover(w, r, node, id)
		return
	}
	e, ok := s.o.Lib.Get(r.PathValue("id"))
	if !ok || !s.visibleFor(s.userID(r), e) {
		http.NotFound(w, r)
		return
	}
	data, mimeType, err := s.o.Lib.Cover(e)
	if err != nil || len(data) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Write(data)
}

// ---------- 在线搜索（实现见 search.go）----------

func (s *Server) handleSearchLyrics(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少 q 参数"})
		return
	}
	if len([]rune(q)) > 120 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "搜索词过长"})
		return
	}
	s.ensureSnippetIndex(r.Context())

	ctx, cancel := context.WithTimeout(r.Context(), 9*time.Second)
	defer cancel()

	local := s.snippets.Search(q, 30)
	var remote []music.LyricSnippet
	var library []lyricRecord
	var errs []string

	if s.o.Cfg.EnableNeteaseLyric {
		if res, err := s.o.Search.SearchLyricSnippets(ctx, q, 10); err != nil {
			errs = append(errs, "歌词搜索: "+err.Error())
		} else {
			remote = res
		}
	}

	// LRCLIB 只能按歌名/歌手匹配，作为第三层兜底：用户输入的片段偶尔正好是歌名
	if s.o.Lyr.Enabled {
		if recs, err := s.o.Lyr.SearchQuery(ctx, q); err != nil {
			errs = append(errs, "LRCLIB: "+err.Error())
		} else {
			for _, rec := range recs {
				if len(library) >= 12 {
					break
				}
				matched, snippet := matchLyricLines(rec, q)
				library = append(library, lyricRecord{
					ID: rec.ID, Track: rec.TrackName, Artist: rec.ArtistName, Album: rec.AlbumName,
					Duration: rec.Duration, HasSynced: rec.HasSynced(), Matched: matched, Snippet: snippet,
				})
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"query":      q,
		"local":      local,
		"remote":     remote,
		"library":    library,
		"errors":     errs,
		"indexLines": s.snippets.Count(),
	})
}

// lyricRecord 是 LRCLIB 名称匹配的结果。
type lyricRecord struct {
	ID        int64    `json:"id"`
	Track     string   `json:"trackName"`
	Artist    string   `json:"artistName"`
	Album     string   `json:"albumName"`
	Duration  float64  `json:"duration"`
	HasSynced bool     `json:"hasSynced"`
	Matched   []string `json:"matched"`
	Snippet   string   `json:"snippet"`
}

func matchLyricLines(rec lyrics.Record, q string) ([]string, string) {
	raw := rec.PlainLyrics
	if raw == "" {
		raw = rec.SyncedLyrics
	}
	nq := normalizeQuery(q)
	var matched []string
	var snippet string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(stripLRCTime(line))
		if line == "" {
			continue
		}
		if nq == "" || strings.Contains(normalizeQuery(line), nq) {
			if len(matched) < 3 {
				matched = append(matched, line)
			}
			if snippet == "" {
				snippet = line
			}
		}
	}
	if snippet == "" && len(raw) > 0 {
		lines := strings.Split(strings.TrimSpace(raw), "\n")
		snippet = strings.TrimSpace(stripLRCTime(lines[0]))
	}
	return matched, snippet
}

func normalizeQuery(s string) string {
	// 只留字母数字与汉字，忽略大小写/标点，避免「，」和「,」的差异
	var sb strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || (r >= 0x4E00 && r <= 0x9FFF) ||
			(r >= 0x3040 && r <= 0x30FF) || (r >= 0xAC00 && r <= 0xD7AF) ||
			r >= 0x3400 && r <= 0x4DBF {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

func stripLRCTime(line string) string {
	// 去掉行首所有 [mm:ss.xx]
	for {
		if !strings.HasPrefix(line, "[") {
			return line
		}
		if i := strings.Index(line, "]"); i > 0 {
			inside := line[1:i]
			if strings.Contains(inside, ":") {
				line = line[i+1:]
				continue
			}
		}
		return line
	}
}

func (s *Server) handleRemoteLyric(w http.ResponseWriter, r *http.Request) {
	track := strings.TrimSpace(r.URL.Query().Get("track"))
	artist := strings.TrimSpace(r.URL.Query().Get("artist"))
	album := strings.TrimSpace(r.URL.Query().Get("album"))
	duration, _ := strconv.ParseFloat(r.URL.Query().Get("duration"), 64)
	pick, _ := strconv.ParseInt(r.URL.Query().Get("pick"), 10, 64)
	if track == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少 track 参数"})
		return
	}
	key := "remote-" + shortHash(strings.ToLower(track+"|"+artist+"|"+strconv.Itoa(int(duration))))
	doc, err := s.o.Lyr.Resolve(r.Context(), key, track, artist, album, duration, false, pick)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error(), "doc": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "doc": doc})
}

func shortHash(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:])[:10]
}

func (s *Server) handleSources(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"sources": s.o.Search.Sources()})
}

// handlePickFolder 弹出系统「选择文件夹」对话框，返回绝对路径。
// 只对本机（回环）访问开放：这个动作会在服务器所在的那台机器上弹窗。
func (s *Server) handlePickFolder(w http.ResponseWriter, r *http.Request) {
	// 判据必须是「请求来源」而不是监听地址：监听 127.0.0.1 + 反代对外时，
	// 监听地址永远看着像回环，但弹窗动作绝不能被公网访客触发。
	if !isLocal(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "只有本机直连才能打开本地文件夹"})
		return
	}
	if !desktop.CanPickFolder() {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"error": "这台机器没有图形界面/目录选择工具（zenity / kdialog / osascript）",
		})
		return
	}
	path, err := desktop.PickFolder(r.Context(), "选择要加入曲库的文件夹")
	if err != nil {
		if errors.Is(err, desktop.ErrPickCanceled) {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "cancelled": true})
			return
		}
		errJSON(w, http.StatusInternalServerError, err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": path})
}

func (s *Server) handleOpen(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID     string `json:"id"`
		Action string `json:"action"`
	}
	if err := decodeBody(r, &body); err != nil {
		errJSON(w, http.StatusBadRequest, err, "")
		return
	}
	if !s.o.Desktop {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "只有桌面版可以调用系统播放器/文件管理器"})
		return
	}
	if !isLocal(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "只有本机直连才能调用系统播放器/文件管理器"})
		return
	}
	e, ok := s.o.Lib.Get(body.ID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "曲目不存在"})
		return
	}
	var err error
	switch body.Action {
	case "player":
		err = desktop.OpenWithSystemPlayer(e.Path)
	case "reveal", "":
		err = desktop.Reveal(e.Path)
	default:
		err = errors.New("未知操作: " + body.Action)
	}
	if err != nil {
		errJSON(w, http.StatusInternalServerError, err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// checkOutboundURL 校验服务器主动出站的地址；空串视为「不启用」，直接放行。
// {q} / {limit} 这类占位符先替换成无害值，只校验协议与主机。
func checkOutboundURL(ctx context.Context, raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	probe := strings.NewReplacer("{q}", "x", "{limit}", "1").Replace(raw)
	return netguard.CheckURL(ctx, probe)
}
