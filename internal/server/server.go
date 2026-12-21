package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hktalent/mplay/internal/config"
	"github.com/hktalent/mplay/internal/crawl"
	"github.com/hktalent/mplay/internal/dlna"
	"github.com/hktalent/mplay/internal/favorites"
	"github.com/hktalent/mplay/internal/keepawake"
	"github.com/hktalent/mplay/internal/lyrics"
	"github.com/hktalent/mplay/internal/media"
	"github.com/hktalent/mplay/internal/music"
	"github.com/hktalent/mplay/internal/netguard"
	"github.com/hktalent/mplay/internal/peer"
	"github.com/hktalent/mplay/internal/playlists"
	"github.com/hktalent/mplay/internal/playqueue"
	"github.com/hktalent/mplay/internal/progress"
	"github.com/hktalent/mplay/internal/ratings"
	"github.com/hktalent/mplay/internal/scrape"
	"github.com/hktalent/mplay/internal/smart"
	"github.com/hktalent/mplay/internal/update"
	"github.com/hktalent/mplay/internal/users"
)

// Options 是服务端依赖，由 main 装配。
type Options struct {
	Cfg     *config.Config
	Lib     *media.Library
	Lyr     *lyrics.Client
	Subs    *lyrics.SubtitleClient
	Search  *music.Searcher
	Web     fs.FS
	Version string
	Desktop bool
	// Peers 是同令牌的其他实例（v1.7.0）；nil 表示不启用跨实例。
	Peers *peer.Pool
	// Upd 是桌面版自更新管理器；nil 或 Enabled=false 表示不支持自更新。
	Upd *update.Manager
	// Users 是账号库（v3.4.0）；nil 表示不支持注册（测试/嵌入式场景）。
	Users *users.Store
	// Scrape 是在线刮削客户端（v3.4.1）；nil 表示不支持刮削。
	Scrape *scrape.Client
	// Awake 是 macOS 防锁屏/休眠的控制器；nil 或平台不支持时设置项无效。
	Awake *keepawake.Keeper
}

// Server 是 HTTP 层：一个 mux 同时服务静态资源、API 与媒体流。
type Server struct {
	o     Options
	mux   *http.ServeMux
	start time.Time

	// crawl 是后台酷我爬虫（v2.1.1）；nil 表示未启用。
	crawl *crawl.Crawler
	// dl 是 v2.4.0 的批量/自动下载队列；有曲库时才启动。
	dl *downloadQueue
	// onlineCache 是在线音频的本地落盘缓存（v3.2.0）；nil 表示不缓存。
	onlineCache *onlineCache

	// cfgMu 串行化配置写入：配置对象在内存里共享，并发 POST 会互相覆盖。
	cfgMu sync.Mutex

	// 歌词全文索引（内存）与构建状态
	snippets   *lyrics.SnippetIndex
	idxMu      sync.Mutex
	idxBuiltAt int64

	// 后台自动缓存歌词：进度快照 + 唤醒/退出通道
	preMu   sync.Mutex
	pre     PrecacheStats
	preKick chan struct{}
	preStop chan struct{}

	// 曲库实时事件（v2.2.2）：扫描增删文件后通过 WebSocket 推给前端
	events *eventHub
	// 每首歌的聊天状态（v2.2.3）：同曲听众通过 WebSocket 互相看见
	chat *ChatPresence

	// 播放列表（v1.9.0）：缓存在曲库缓存目录下的 playlists.json
	play *playlists.Store
	// 在听人数（v1.9.0）：客户端心跳，TTL 45 秒
	listeners *Listeners
	// 收藏（v2.0.0）：缓存在曲库缓存目录下的 favorites.json
	fav *favorites.Store
	// 本机行为统计（v3.5.0）：大家在搜 / 听歌榜，落盘 insights.json
	insights *insightStore
	// 夜间热词任务（v4.1.0）：采集官网热词并预热搜索缓存
	harvest *harvestJob
	// 账号（v3.4.0）：users.json / sessions.json
	users *users.Store
	// 播放进度（v3.4.0）：progress.json，支持续播与最近播放
	prog *progress.Store
	// 智能列表（v3.4.1）：smartlists.json，规则现算
	smart *smart.Store
	// 在线刮削（v3.4.1）：MusicBrainz + 可选 AcoustID
	scrape *scrape.Client
	// 星级（v3.4.2）：ratings.json，给 Subsonic 的 setRating 与网页端打分共用
	rat *ratings.Store
	// 续播队列（v3.4.2）：playqueue.json，给 Subsonic 的 get/savePlayQueue 用
	pq *playqueue.Store
	// DLNA 媒体服务器（v3.4.2）：nil 表示配置里关掉了
	dlna *dlna.Server
	// dlnaSkip 非空表示「配置开了但不能用」，内容是原因（例如只监听回环）
	dlnaSkip string

	// peerHTTP 是访问对端用的客户端：没有整体超时（媒体流可能很长），
	// 但限制了建连与响应头时间，避免「对端假死」把播放页拖住。
	peerHTTP *http.Client

	// guard 是公网侧反爬/限流层；staticCache 缓存 embed 静态资源，避免每次读盘。
	guard       *antiCrawler
	staticCache sync.Map

	// 请求活动（v4.2.0）：白天「空闲热词」任务靠它判断网络是否真的闲着。
	// reqActive 是正在处理的请求数（媒体流会在整个播放期间占着），
	// reqLast 是最后一次收到请求的时间（Unix 纳秒）。
	reqActive atomic.Int64
	reqLast   atomic.Int64
}

// newPeerHTTPClient 专门给对端请求用：连接/响应头有上限，body 不限时
// （Range 流可能持续几分钟，硬超时会把正常播放掐断）。
func newPeerHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 20 * time.Second
	tr.IdleConnTimeout = 90 * time.Second
	return &http.Client{Transport: tr}
}

// New 注册所有路由。
func New(o Options) *Server {
	s := &Server{
		o:         o,
		mux:       http.NewServeMux(),
		start:     time.Now(),
		snippets:  lyrics.NewSnippetIndex(),
		preKick:   make(chan struct{}, 1),
		preStop:   make(chan struct{}),
		listeners: NewListeners(),
		events:    newEventHub(),
		chat:      NewChatPresence(),
		peerHTTP:  newPeerHTTPClient(),
		guard:     newAntiCrawlerFor(o.Cfg),
	}
	s.users = o.Users
	s.scrape = o.Scrape
	// 播放列表挂在缓存目录里：跟曲库索引同一个地方，备份/迁移只要搬一个目录。
	if o.Lib != nil {
		s.insights = newInsightStore(o.Lib.CacheDir())
		if o.Search != nil {
			s.harvest = newHarvestJob(s, o.Lib.CacheDir())
			go s.harvest.start()
		}
		if p, err := progress.New(o.Lib.CacheDir()); err != nil {
			log.Printf("[mplay] 播放进度加载失败（本次不记录续播）: %v", err)
		} else {
			s.prog = p
		}
		if f, err := favorites.New(o.Lib.CacheDir()); err != nil {
			log.Printf("[mplay] 收藏加载失败（本次不保存收藏）: %v", err)
		} else {
			s.fav = f
		}
		if cw, err := crawl.New(filepath.Join(o.Lib.CacheDir(), "kuwo-db"), o.Search); err != nil {
			log.Printf("[mplay] 爬虫分片库加载失败（后台抓取不可用）: %v", err)
		} else {
			s.crawl = cw
		}
		if r, err := ratings.New(o.Lib.CacheDir()); err != nil {
			log.Printf("[mplay] 星级加载失败（本次不记评分）: %v", err)
		} else {
			s.rat = r
		}
		if pq, err := playqueue.New(o.Lib.CacheDir()); err != nil {
			log.Printf("[mplay] 续播队列加载失败（本次不保存队列）: %v", err)
		} else {
			s.pq = pq
		}
		if st, err := smart.New(o.Lib.CacheDir()); err != nil {
			log.Printf("[mplay] 智能列表加载失败（本次不会保存）: %v", err)
		} else {
			s.smart = st
		}
		s.dl = newDownloadQueue(s)
		s.onlineCache = newOnlineCache(filepath.Join(o.Lib.CacheDir(), "online-audio"))
		if st, err := playlists.New(o.Lib.CacheDir()); err != nil {
			log.Printf("[mplay] 播放列表加载失败（本次不会保存列表）: %v", err)
		} else {
			s.play = st
			// v2.2.8：导入列表里不在媒体目录的本地歌，补进曲库后才会进 P2P 快照。
			s.ensureImportedFiles()
		}
	}

	// DLNA 投送（v3.4.2）：配置开启时挂 /dlna/ 路由
	s.initDLNA()

	// 账号与会话（v3.4.0）
	s.mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	s.mux.HandleFunc("POST /api/auth/register", s.handleRegister)
	s.mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	s.mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	s.mux.HandleFunc("POST /api/auth/password", s.handlePassword)
	s.mux.HandleFunc("POST /api/auth/subsonic", s.handleSonicPassword)
	s.mux.HandleFunc("GET /api/auth/users", s.handleUsers)
	s.mux.HandleFunc("POST /api/auth/users/{id}", s.handleUserUpdate)
	s.mux.HandleFunc("DELETE /api/auth/users/{id}", s.handleUserDelete)
	// 个人数据（v3.4.0）：我的汇总 / 私有目录 / 最近播放 / 续播
	s.mux.HandleFunc("GET /api/me", s.handleMe)
	s.mux.HandleFunc("GET /api/me/roots", s.handleMeRoots)
	s.mux.HandleFunc("POST /api/me/roots", s.handleRootsAdd)
	s.mux.HandleFunc("DELETE /api/me/roots", s.handleRootsRemove)
	s.mux.HandleFunc("GET /api/me/recent", s.handleRecent)
	s.mux.HandleFunc("POST /api/me/progress", s.handleProgressSave)
	s.mux.HandleFunc("GET /api/me/progress/{id}", s.handleProgressGet)
	s.mux.HandleFunc("DELETE /api/me/progress/{id}", s.handleProgressClear)
	// OpenSubsonic / Subsonic 只读兼容层（v3.4.1）：/rest/{method}[.view]
	s.mux.HandleFunc("GET /rest/{method}", s.handleSubsonic)
	s.mux.HandleFunc("POST /rest/{method}", s.handleSubsonic)
	// 转码（v3.4.1）：浏览器播不了的格式按需转一路
	s.mux.HandleFunc("GET /api/dlna/status", s.handleDLNAStatus)
	s.mux.HandleFunc("GET /api/transcode/status", s.handleTranscodeStatus)
	s.mux.HandleFunc("GET /api/transcode/{id}", s.handleTranscode)
	// 智能列表（v3.4.1）
	s.mux.HandleFunc("GET /api/smartlists", s.handleSmartList)
	s.mux.HandleFunc("POST /api/smartlists", s.handleSmartCreate)
	s.mux.HandleFunc("GET /api/smartlists/{id}", s.handleSmartGet)
	s.mux.HandleFunc("POST /api/smartlists/{id}", s.handleSmartUpdate)
	s.mux.HandleFunc("DELETE /api/smartlists/{id}", s.handleSmartDelete)
	// 在线刮削（v3.4.1）
	s.mux.HandleFunc("GET /api/scrape/status", s.handleScrapeStatus)
	s.mux.HandleFunc("POST /api/track/{id}/scrape", s.handleScrapeTrack)
	s.mux.HandleFunc("POST /api/library/scrape", s.handleScrapeLibrary)
	// 库管理（v3.4.0）：批量标签 / 批量重命名 / 重复检测
	s.mux.HandleFunc("POST /api/library/tags", s.handleBatchTags)
	s.mux.HandleFunc("POST /api/library/rename", s.handleBatchRename)
	s.mux.HandleFunc("GET /api/library/duplicates", s.handleDuplicates)
	s.mux.HandleFunc("POST /api/library/trash", s.handleTrash)

	s.mux.HandleFunc("GET /api/update", s.handleUpdateStatus)
	s.mux.HandleFunc("POST /api/update", s.handleUpdateApply)
	s.mux.HandleFunc("GET /api/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/version", s.handleVersion)
	s.mux.HandleFunc("GET /api/config", s.handleGetConfig)
	s.mux.HandleFunc("POST /api/config", s.handlePostConfig)
	s.mux.HandleFunc("GET /api/library", s.handleLibrary)
	s.mux.HandleFunc("POST /api/library/scan", s.handleScan)
	s.mux.HandleFunc("POST /api/library/probe", s.handleLibraryProbe)
	s.mux.HandleFunc("POST /api/library/missing/clear", s.handleLibraryClearMissing)
	s.mux.HandleFunc("GET /api/events", s.handleEvents)
	s.mux.HandleFunc("GET /api/chat", s.handleChatStatus)
	s.mux.HandleFunc("POST /api/chat", s.handleChatSet)
	s.mux.HandleFunc("GET /api/track/{id}", s.handleTrack)
	s.mux.HandleFunc("POST /api/track/{id}/identify", s.handleIdentifyTrack)
	s.mux.HandleFunc("POST /api/library/identify", s.handleIdentifyLibrary)
	s.mux.HandleFunc("POST /api/ai/check", s.handleAICheck)
	s.mux.HandleFunc("POST /api/track/{id}/duration", s.handleDuration)
	s.mux.HandleFunc("GET /api/lyric/{id}", s.handleLyric)
	s.mux.HandleFunc("POST /api/lyric/{id}", s.handleLyricUpload)
	s.mux.HandleFunc("GET /api/lyric/{id}/candidates", s.handleLyricCandidates)
	s.mux.HandleFunc("GET /media/{id}", s.handleMedia)
	s.mux.HandleFunc("GET /cover/{id}", s.handleCover)
	s.mux.HandleFunc("GET /api/search", s.handleSearch)
	s.mux.HandleFunc("GET /api/search/shared", s.handleSearchShared)
	s.mux.HandleFunc("POST /api/search/shared", s.handleSearchShared)
	s.mux.HandleFunc("GET /api/search/lyrics", s.handleSearchLyrics)
	// 在线音频：酷我直链现解析（签名会过期，只能现取）
	s.mux.HandleFunc("GET /api/kuwo/stream/{rid}", s.handleKuwoStream)
	s.mux.HandleFunc("GET /api/kuwo/link/{rid}", s.handleKuwoLink)
	// 网易云 / 酷狗同样现解析再 302（v3.1.0）
	s.mux.HandleFunc("GET /api/netease/stream/{id}", s.handleNeteaseStream)
	s.mux.HandleFunc("GET /api/kugou/stream/{hash}", s.handleKugouStream)
	s.mux.HandleFunc("GET /api/gequbao/stream/{id}", s.handleGequbaoStream)
	// 下载入库（v2.0.0）；批量任务后台异步跑（v2.4.0）
	s.mux.HandleFunc("POST /api/download", s.handleDownload)
	s.mux.HandleFunc("POST /api/download/prepare", s.handleDownloadPrepare)
	s.mux.HandleFunc("POST /api/download/batch", s.handleDownloadBatch)
	s.mux.HandleFunc("GET /api/download/batch/{id}", s.handleDownloadBatchStatus)
	s.mux.HandleFunc("GET /api/downloads", s.handleDownloadJobs)
	// 收藏（v2.0.0）
	s.mux.HandleFunc("GET /api/recommend", s.handleRecommend)
	s.mux.HandleFunc("POST /api/recommend/download", s.handleRecommendDownload)
	// 浏览器端错误/里程碑上报（v3.4.11）：匿名、限流，只落本地日志。
	s.mux.HandleFunc("POST /api/client-error", s.handleClientError)
	s.mux.HandleFunc("GET /api/favorites", s.handleFavorites)
	s.mux.HandleFunc("POST /api/favorites", s.handleFavoriteAdd)
	s.mux.HandleFunc("DELETE /api/favorites/{id}", s.handleFavoriteRemove)
	s.mux.HandleFunc("GET /api/remote/lyric", s.handleRemoteLyric)
	s.mux.HandleFunc("GET /api/sources", s.handleSources)
	s.mux.HandleFunc("GET /api/viz/videos", s.handleVizVideos)
	s.mux.HandleFunc("GET /api/viz/video", s.handleVizVideo)
	s.mux.HandleFunc("POST /api/viz/preview", s.handleVizPreviewSave)
	s.mux.HandleFunc("POST /api/pick/folder", s.handlePickFolder)
	// 照片幻灯片频谱（v3.4.21）：本机目录配置 + 图片列表 + 图片回读
	s.mux.HandleFunc("GET /api/photos/config", s.handlePhotosConfig)
	s.mux.HandleFunc("POST /api/photos/config", s.handlePhotosConfig)
	s.mux.HandleFunc("GET /api/photos/list", s.handlePhotosList)
	s.mux.HandleFunc("GET /api/photos/file", s.handlePhotosFile)
	s.mux.HandleFunc("POST /api/open", s.handleOpen)
	s.mux.HandleFunc("GET /api/peer/snapshot", s.handlePeerSnapshot)
	s.mux.HandleFunc("POST /api/peer/chat", s.handlePeerChat)
	s.mux.HandleFunc("GET /api/peer/probe", s.handlePeerProbe)
	s.mux.HandleFunc("GET /api/stats", s.handleStats)
	// 发现页（v3.5.0）：热门榜单 / 大家在搜 / 听歌榜
	s.mux.HandleFunc("GET /api/charts", s.handleCharts)
	s.mux.HandleFunc("GET /api/trends", s.handleTrends)
	// 夜间热词任务：状态与手动触发（手动触发只是排队，仍走后台执行）
	s.mux.HandleFunc("GET /api/harvest/status", s.handleHarvestStatus)
	s.mux.HandleFunc("POST /api/harvest/run", s.handleHarvestRun)
	s.mux.HandleFunc("GET /api/stats/top", s.handleTopPlayed)
	s.mux.HandleFunc("GET /api/stats/downloads", s.handleTopDownloaded)
	s.mux.HandleFunc("POST /api/stats/play", s.handlePlayStat)
	s.mux.HandleFunc("POST /api/stats/plays", s.handlePlaysBulk)
	// 播放列表 + 导入
	s.mux.HandleFunc("GET /api/crawl/status", s.handleCrawlStatus)
	s.mux.HandleFunc("POST /api/crawl/start", s.handleCrawlStart)
	s.mux.HandleFunc("POST /api/crawl/stop", s.handleCrawlStop)

	s.mux.HandleFunc("GET /api/playlists", s.handlePlaylists)
	s.mux.HandleFunc("POST /api/playlists", s.handlePlaylistCreate)
	s.mux.HandleFunc("POST /api/playlists/import", s.handlePlaylistImport)
	s.mux.HandleFunc("GET /api/playlists/by-track/{id}", s.handleTrackPlaylists)
	s.mux.HandleFunc("GET /api/playlists/{id}", s.handlePlaylistGet)
	s.mux.HandleFunc("POST /api/playlists/{id}", s.handlePlaylistUpdate)
	s.mux.HandleFunc("DELETE /api/playlists/{id}", s.handlePlaylistDelete)
	s.mux.HandleFunc("POST /api/playlists/{id}/tracks", s.handlePlaylistAddTracks)
	s.mux.HandleFunc("DELETE /api/playlists/{id}/tracks/{track}", s.handlePlaylistRemoveTrack)
	s.mux.HandleFunc("POST /api/playlists/{id}/move", s.handlePlaylistMove)
	// 在听人数
	s.mux.HandleFunc("POST /api/listen", s.handleListen)
	s.mux.HandleFunc("GET /api/listeners", s.handleListeners)
	s.mux.HandleFunc("GET /api/cache/status", s.handleCacheStatus)
	s.mux.HandleFunc("POST /api/cache/run", s.handleCacheRun)
	s.mux.HandleFunc("GET /robots.txt", s.handleRobots)
	s.mux.HandleFunc("GET /sitemap.xml", s.handleSitemap)
	s.mux.HandleFunc("/", s.handleStatic)

	go s.precacheWorker()
	if o.Lib != nil {
		o.Lib.OnScanned = s.KickPrecache // 每次扫描完成后自动补歌词
		o.Lib.OnScanEvent = func(ev media.ScanEvent) {
			s.events.broadcast("library-scan", ev)
		}
	}
	go s.chatSweeper()
	s.KickPrecache() // 启动后先排一轮：已经扫描完毕的曲库可以立刻开始补歌词

	return s
}

// Close 停掉后台队列；下载中的任务会收到取消，未开始的任务不再启动。
func (s *Server) Close() {
	if s.dl != nil {
		s.dl.Close()
	}
}

// Handler 返回给 http.Server 的最终 handler（带鉴权与安全头）。
func (s *Server) Handler() http.Handler {
	// identify 必须在 auth 之前：写接口要用当前会话判断「登录用户/管理员」，
	// 旧顺序会让 userFrom 永远为空，远程登录用户改不了自己的收藏与列表。
	h := s.securityHeaders(s.identify(s.antiCrawl(s.auth(s.mux))))
	// 最外层记活动：白天空闲热词任务用「有没有请求在跑」判断网络闲没闲，
	// 媒体流会一直占着 reqActive，正好等价于「正在放歌」。
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.reqActive.Add(1)
		s.reqLast.Store(time.Now().UnixNano())
		defer s.reqActive.Add(-1)
		h.ServeHTTP(w, r)
	})
}

// busyNow 表示现在有实时播放/下载/请求在跑，后台任务应让路。
func (s *Server) busyNow() bool {
	if s.reqActive.Load() > 0 {
		return true
	}
	if s.listeners != nil && s.listeners.Total() > 0 {
		return true
	}
	if s.dl != nil && s.dl.busy() {
		return true
	}
	return false
}

// quietFor 返回距离上一次收到请求过了多久；从未收到请求时返回极大值。
func (s *Server) quietFor() time.Duration {
	last := s.reqLast.Load()
	if last == 0 {
		// 刚启动还没收到请求：从进程启动算起，别把「刚重启」当成「闲了很久」。
		if s.start.IsZero() {
			return 0
		}
		return time.Since(s.start)
	}
	return time.Since(time.Unix(0, last))
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Cloudflare 的 JavaScript Detections 会在页面里注入内联脚本；没有 nonce 时
		// 会被 script-src 'self' 拦下，控制台一路红。按 Cloudflare 文档把 nonce 写进
		// CSP，Cloudflare 会解析响应头并给注入脚本补上同一个 nonce。
		nonce := newCSPNonce()
		r = r.WithContext(context.WithValue(r.Context(), ctxKeyNonce, nonce))
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		// 频谱视觉引擎是本地同源 iframe；只对这两条子路径放开同源嵌入，
		// 主应用仍然禁止任何页面套框。
		sameOriginFrame := strings.HasPrefix(r.URL.Path, "/solar-system/") ||
			strings.HasPrefix(r.URL.Path, "/viz-embed/")
		embedScript := strings.HasPrefix(r.URL.Path, "/viz-embed/")
		if sameOriginFrame {
			h.Set("X-Frame-Options", "SAMEORIGIN")
		} else {
			h.Set("X-Frame-Options", "DENY")
		}
		h.Set("Referrer-Policy", "no-referrer")
		// 只给接口、媒体和私有页面 noindex；首页是公开产品页，交给 meta/robots 决定索引。
		if seoPrivatePath(r.URL.Path) {
			h.Set("X-Robots-Tag", "noindex, nofollow, noarchive, nosnippet")
		}
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		scriptSrc := "script-src 'self'"
		if nonce != "" {
			scriptSrc += " 'nonce-" + nonce + "'"
		}
		// Cloudflare Web Analytics 注入的 beacon 是外链脚本，按官方 CSP 说明放行。
		scriptSrc += " https://static.cloudflareinsights.com"
		if embedScript {
			// 5D 喷泉用内联 importmap 指向本地 three 模块；仅该本地嵌入目录放行内联脚本。
			scriptSrc += " 'unsafe-inline'"
		}
		h.Set("Content-Security-Policy", strings.Join([]string{
			"default-src 'self'",
			// 封面来自各音源（酷狗/网易云等），有的只给 http 地址；本机 http 访问时
			// 应当正常显示，而不是一路 CSP 红字。https 页面里浏览器仍会按混合内容拦。
			"img-src 'self' data: blob: https: http:",
			"media-src 'self' blob: https:",
			"connect-src 'self' https:",
			"style-src 'self' 'unsafe-inline'",
			scriptSrc,
			"font-src 'self' data:",
			"base-uri 'none'",
			"form-action 'self'",
			"frame-ancestors " + map[bool]string{true: "'self'", false: "'none'"}[sameOriginFrame],
			"object-src 'none'",
		}, "; "))
		if r.URL.Path == "/api/health" {
			h.Set("Access-Control-Allow-Origin", "*")
		}
		if r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		// 首页签发门禁 Cookie：浏览器后续的 /api、/media、/cover 请求自动带上。
		if s.guard != nil && (r.URL.Path == "/" || r.URL.Path == "/index.html") {
			s.guard.issueGate(w, r)
		}
		next.ServeHTTP(w, r)
	})
}

// newCSPNonce 生成每次响应的随机 nonce；失败时退回空串（CSP 仍保持 self）。
func newCSPNonce() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return base64.RawStdEncoding.EncodeToString(b[:])
}

// ctxKeyLocal 记录这一轮请求是不是「本机直连」，供各 handler 判断能否
// 暴露绝对路径、能否调用本机 GUI 动作。
type ctxKey int

const (
	ctxKeyLocal ctxKey = iota
	ctxKeyNonce
)

// isLocal 从 context 取本机直连判定；没有上下文时退回实时判断。
func isLocal(r *http.Request) bool {
	if v, ok := r.Context().Value(ctxKeyLocal).(bool); ok {
		return v
	}
	return netguard.IsLocalRequest(r)
}

// auth 是门禁，v2.3.0 起默认「开着门听歌」：
//   - 读接口（GET/HEAD：曲库、封面、媒体流、对端快照）始终开放，不再因为
//     访问令牌缺失把人挡在门外；访问令牌是可选能力，不是使用前提。
//   - 写接口仍然只允许「本机直连」或「带正确令牌的远程请求」，且要求同源，
//     避免公网访客改配置或第三方网页借浏览器打接口（CSRF）。
//   - 对端之间的聊天/共享搜索是机器对机器请求，不需要令牌，避免两台实例
//     令牌不一致时互相看不见、聊不了。
func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		local := netguard.IsLocalRequest(r)
		p := r.URL.Path
		guarded := strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/media/") || strings.HasPrefix(p, "/cover/")
		token := strings.TrimSpace(s.o.Cfg.AuthToken)
		if guarded && p != "/api/health" && isUnsafeMethod(r.Method) {
			if !netguard.SameOrigin(r) {
				writeJSON(w, http.StatusForbidden, map[string]any{
					"error": "拒绝跨站请求（Origin 与本站不一致）", "localRequest": local,
				})
				return
			}
			// 登录/注册本身就是「建立会话」的入口，此时还没有会话，也不该要求
			// 访问令牌，否则开启 authToken 后远程永远无法登录。它们仍有同源校验、
			// 门禁限流（authSpec）和密码校验兜底。
			if authEntryPath(p) {
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKeyLocal, local)))
				return
			}
			// 本地私人数据（照片目录 / 本地视频）的写操作：本机或同一局域网直连即可，
			// 不必再要访问令牌——但必须没有代理头，公网反代过来的依旧被 handler 挡死。
			if lanPrivatePath(p) && netguard.IsLANRequest(r) {
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKeyLocal, local)))
				return
			}
			// 已登录的账号可以写自己的数据（v3.4.0）：收藏、列表、标签、目录。
			// 但配置、扫描、更新、用户管理等运维接口只有管理员能碰。
			if me := s.userFrom(r); me != nil {
				if adminOnlyPath(p) && !me.Admin {
					writeJSON(w, http.StatusForbidden, map[string]any{"error": "只有管理员能执行这个操作"})
					return
				}
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKeyLocal, local)))
				return
			}
			// 对端通信接口：只写缓存/聊天状态，不是本机配置，匿名放行。
			if p == "/api/peer/chat" || p == "/api/search/shared" {
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKeyLocal, local)))
				return
			}
			if token != "" {
				if !local {
					given := tokenFrom(r)
					if subtle.ConstantTimeCompare([]byte(given), []byte(token)) != 1 {
						writeJSON(w, http.StatusUnauthorized, map[string]any{
							"error":        "这次修改需要访问令牌（听歌和浏览曲库不需要）",
							"authRequired": true, "localRequest": local,
						})
						return
					}
				}
			} else if !local {
				writeJSON(w, http.StatusForbidden, map[string]any{
					"error": "远程修改设置需要先在本机设置一个访问令牌", "authRequired": true,
					"localRequest": false,
				})
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKeyLocal, local)))
	})
}

// lanPrivatePath 是「本机 / 局域网私有数据」接口：照片相册、本地视频目录。
// 这类接口的读写都只认局域网直连，绝不能经公网反代暴露（见 requireLAN）。
func lanPrivatePath(p string) bool {
	if strings.HasPrefix(p, "/api/photos/") {
		return true
	}
	switch p {
	case "/api/viz/videos", "/api/viz/video":
		return true
	}
	return false
}

// adminOnlyPath 是登录用户也必须再验管理员身份的运维/破坏性接口。
func adminOnlyPath(p string) bool {
	switch p {
	case "/api/config", "/api/update", "/api/update/apply", "/api/pick/folder", "/api/open",
		"/api/cache/run", "/api/library/scan", "/api/library/probe", "/api/library/trash",
		"/api/library/tags", "/api/library/rename", "/api/library/identify", "/api/library/scrape",
		"/api/library/missing/clear":
		return true
	}
	return strings.HasPrefix(p, "/api/update/") ||
		strings.HasPrefix(p, "/api/crawl/") ||
		strings.HasPrefix(p, "/api/auth/users")
}

func isUnsafeMethod(m string) bool {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

// tokenFrom 依次从请求头、查询参数、Cookie 取访问令牌。
func tokenFrom(r *http.Request) string {
	if v := r.Header.Get("X-Mplay-Token"); v != "" {
		return v
	}
	if v := r.URL.Query().Get("token"); v != "" {
		return v
	}
	if c, err := r.Cookie("mplay_token"); err == nil {
		return c.Value
	}
	return ""
}

// vizVersionedName 把 /viz-embed/<ver>/... 和 /solar-system/<ver>/...
// 映射到构建时生成的压缩目录 web/viz-dist/...。版本号是内容哈希，客户端可永久缓存。
func (s *Server) vizVersionedName(urlPath string) (string, bool) {
	for _, prefix := range []string{"/viz-embed/", "/solar-system/", "/viz-plugin/"} {
		rest := strings.TrimPrefix(urlPath, prefix)
		if rest == urlPath {
			continue
		}
		seg, tail, ok := strings.Cut(rest, "/")
		if !ok || tail == "" || len(seg) < 3 || seg[0] != 'v' {
			continue
		}
		valid := true
		for _, c := range seg[1:] {
			if !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') &&
				!(c >= '0' && c <= '9') && c != '.' && c != '_' && c != '-' {
				valid = false
				break
			}
		}
		if !valid {
			continue
		}
		if prefix == "/viz-plugin/" {
			return "viz-dist/plugins/" + tail, true
		}
		return "viz-dist/" + strings.TrimPrefix(prefix, "/") + tail, true
	}
	return "", false
}

// handleStatic 服务 go:embed 进来的 web 目录。
func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	versioned := false
	if distName, ok := s.vizVersionedName(r.URL.Path); ok {
		name, versioned = distName, true
	}
	if name == "" || name == "." {
		name = "index.html"
	}
	if strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}
	// 频谱缩略图：运行时截的图优先于 embed 里的出厂图
	if s.serveVizPreviewRuntime(w, r, name) {
		return
	}
	var data []byte
	if v, ok := s.staticCache.Load(name); ok {
		data = v.([]byte)
	} else {
		b, err := fs.ReadFile(s.o.Web, name)
		if err != nil {
			// 前端是 hash 路由，未知静态路径统一 404，避免掩盖真实缺文件。
			http.NotFound(w, r)
			return
		}
		data = b
		s.staticCache.Store(name, data)
	}
	ctype := mime.TypeByExtension(path.Ext(name))
	switch path.Ext(name) {
	case ".js":
		ctype = "text/javascript; charset=utf-8"
	case ".css":
		ctype = "text/css; charset=utf-8"
	case ".svg":
		ctype = "image/svg+xml"
	case ".html":
		ctype = "text/html; charset=utf-8"
	}
	if attr, ok := r.Context().Value(ctxKeyNonce).(string); ok && attr != "" && strings.HasSuffix(name, ".html") {
		data = bytes.ReplaceAll(data, []byte("__CSP_NONCE__"), []byte(attr))
	}
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	if versioned {
		// 版本号来自插件内容哈希；同一 URL 永不变化，强制刷新也直接命中本地缓存。
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else if name == "index.html" {
		w.Header().Set("Cache-Control", "no-store")
	} else if r.URL.Query().Get("v") != "" {
		// index.html 里所有静态资源都带 ?v=<构建号>，旧版本不会复用新文件名。
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

// setSameOriginCORS 只给同源页面开媒体读权限。
// 旧代码用 * 让任意站点都能 fetch 音频/封面并拖走数据；同源播放/WebAudio 根本不需要 CORS。
func setSameOriginCORS(w http.ResponseWriter, r *http.Request) {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" || !netguard.SameOrigin(r) {
		return
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", origin)
	h.Add("Vary", "Origin")
	h.Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges, Content-Type")
}

// seoPrivatePath 标记不能进搜索引擎的路径：接口、媒体、Subsonic/DLNA
// 和歌词小窗都属于私人数据或工具页，首页外壳则允许索引。
func seoPrivatePath(p string) bool {
	return strings.HasPrefix(p, "/api/") ||
		strings.HasPrefix(p, "/media/") ||
		strings.HasPrefix(p, "/cover/") ||
		strings.HasPrefix(p, "/rest/") ||
		strings.HasPrefix(p, "/dlna/") ||
		p == "/lyric-window.html"
}

// handleRobots 允许搜索引擎收录公开产品页，但把私人曲库和接口挡在外面。
// 曲库内容本身只在登录/门禁后通过 API 返回，爬虫拿不到具体歌曲。
func (s *Server) handleRobots(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	// robots 规则可能随收录策略调整，别让 CDN/浏览器缓存一整天。
	w.Header().Set("Cache-Control", "public, max-age=300, must-revalidate")
	_, _ = io.WriteString(w, `User-agent: *
Allow: /
Disallow: /api/
Disallow: /media/
Disallow: /cover/
Disallow: /rest/
Disallow: /dlna/
Disallow: /lyric-window.html
Sitemap: https://m.51pwn.com/sitemap.xml
`)
}

// handleSitemap 只提交可独立访问的公开入口。前端是 hash 路由，
// 曲库/收藏/播放页不是独立 URL，也不应该出现在站点地图里。
func (s *Server) handleSitemap(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	// 站点地图变化不频繁，但也不该被边缘缓存锁死一整天。
	w.Header().Set("Cache-Control", "public, max-age=300, must-revalidate")
	_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <url>
    <loc>https://m.51pwn.com/</loc>
    <changefreq>daily</changefreq>
    <priority>1.0</priority>
  </url>
</urlset>
`)
}

// writeJSON 统一 JSON 输出。
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		log.Printf("[mplay] 写响应失败: %v", err)
	}
}

func errJSON(w http.ResponseWriter, status int, err error, hint string) {
	body := map[string]any{"error": err.Error()}
	if hint != "" {
		body["hint"] = hint
	}
	writeJSON(w, status, body)
}

// decodeBody 限制体积解析 JSON，防恶意超大请求。
func decodeBody(r *http.Request, v any) error {
	return decodeBodyLimit(r, v, 2<<20)
}

// decodeBodyLimit 允许个别接口放宽到更大的上限（典型是导入「音乐」App 的
// Library.xml：上万首歌的 XML 轻松超过 2MB，用默认上限会把正常导入拒掉）。
func decodeBodyLimit(r *http.Request, v any, max int64) error {
	defer r.Body.Close()
	return json.NewDecoder(io.LimitReader(r.Body, max)).Decode(v)
}

func (s *Server) desktopEnabled() bool { return s.o.Desktop }
