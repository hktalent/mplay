// mplay —— 跨平台（macOS / Linux / Windows）的音视频播放器：
// 本地曲库自动配歌词/字幕、播放时逐行同步，同一套代码既能跑成网页，
// 也能被 urlbox 包成桌面应用。
//
// 设计取舍（为什么是「本地服务 + WebView」而不是原生播放器）：
//  1. 播放能力交给系统 WebView 的 <audio>/<video>，三种平台共用一份渲染逻辑；
//  2. 歌词同步、字幕叠层、搜索界面全部是前端代码，改一次三端同时生效；
//  3. Go 负责文件系统、编码识别、远端歌词抓取这些浏览器做不到的事；
//  4. 部署时它就是普通 HTTP 服务（同一份二进制），桌面时监听回环地址后拉 urlbox。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/hktalent/mplay/internal/config"
	"github.com/hktalent/mplay/internal/desktop"
	"github.com/hktalent/mplay/internal/keepawake"
	"github.com/hktalent/mplay/internal/lyrics"
	"github.com/hktalent/mplay/internal/media"
	"github.com/hktalent/mplay/internal/music"
	"github.com/hktalent/mplay/internal/peer"
	"github.com/hktalent/mplay/internal/scrape"
	"github.com/hktalent/mplay/internal/server"
	"github.com/hktalent/mplay/internal/update"
	"github.com/hktalent/mplay/internal/users"
)

// version 可在构建时用 -ldflags "-X main.version=..." 覆盖。
var version = "3.4.24"

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, string(os.PathListSeparator)) }
func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func main() {
	var (
		mediaDirs   stringList
		addrFlag    = flag.String("addr", "", "监听地址，例如 127.0.0.1:8737 或 :8737（服务端部署用后者）")
		desktopMode = flag.Bool("desktop", false, "以桌面模式启动：只监听回环地址，并用 urlbox 打开窗口")
		openFlag    = flag.Bool("open", false, "启动后自动用系统浏览器打开")
		lanFlag     = flag.Bool("lan", false, "允许局域网访问（默认只监听回环）")
		cfgPath     = flag.String("config", "", "配置文件路径（默认 ~/.config/mplay/config.json）")
		cachePath   = flag.String("cache", "", "缓存目录（默认 ~/.cache/mplay）")
		noScan      = flag.Bool("no-scan", false, "启动时先不扫描曲库")
		showVersion = flag.Bool("version", false, "打印版本后退出")
	)
	flag.Var(&mediaDirs, "media", "媒体目录，可重复指定；与配置里的目录合并")
	flag.Parse()

	if *showVersion {
		fmt.Println("mplay " + version)
		return
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("[mplay] %v", err)
	}
	cfg.ApplyEnv()
	if *addrFlag != "" {
		cfg.Addr = *addrFlag
	}
	if len(mediaDirs) > 0 {
		cfg.MediaDirs = append(cfg.MediaDirs, mediaDirs...)
		cfg.Normalize()
	}
	if *lanFlag {
		cfg.AllowLAN = true
	}
	// 桌面模式只监听回环；服务端模式尊重配置文件里的地址（不擅自改成 8737）。
	if *desktopMode && *addrFlag == "" && !cfg.AllowLAN {
		cfg.Addr = "127.0.0.1:8737"
	}

	cacheDir := *cachePath
	if cacheDir == "" {
		cacheDir = config.CacheDir()
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		log.Fatalf("[mplay] 创建缓存目录失败: %v", err)
	}

	webFS, err := fs.Sub(embeddedWeb, "web")
	if err != nil {
		log.Fatalf("[mplay] 内嵌前端资源损坏: %v", err)
	}

	// 账号库要在曲库之前建：多用户模式下「每个账号的私有目录」也要参与扫描，
	// 扫描目录是动态取的，注册/新增目录后调 RequestScan 就能把新目录并进来。
	ustore, err := users.New(cacheDir)
	if err != nil {
		log.Printf("[mplay] 账号库加载失败（本次不支持注册/多用户）: %v", err)
	}
	mediaDirsFn := func() []string {
		dirs := append([]string{}, cfg.MediaDirs...)
		if ustore != nil && ustore.Enabled() {
			dirs = append(dirs, ustore.AllRoots()...)
		}
		return dirs
	}
	lib := media.NewLibrary(cacheDir, mediaDirsFn)
	lyr := lyrics.NewClient(cfg.LRCLIBBase, cacheDir, cfg.EnableLRCLIB)
	lyr.Kugou = cfg.EnableKugou
	lyr.Gequbao = cfg.EnableGequbao
	lyr.Netease = cfg.EnableNeteaseSource
	subs := lyrics.NewSubtitleClient(cfg.OSAPIKey, cfg.OSUsername, cfg.OSPassword, cacheDir)
	searcher := music.New(cfg)
	// 搜索结果永久落盘（v2.0.0）：key 相同的查询下次直接命中，且能被同令牌实例取走。
	// 每条只缓存前 60 条结果、最多 500 个查询：夜间热词会把上千条 400+ 结果写进来，
	// 旧缓存曾涨到 109MB，启动 Unmarshal 要 70 多秒，表现就像进程崩了。
	searchCache := music.NewSearchCache(cacheDir, music.CacheStamp(cfg), 500)
	searcher.SetCache(searchCache)

	// 跨实例：同令牌的其他 mplay 实例（v1.7.0）。本机名没配就用主机名。
	nodeName := strings.TrimSpace(cfg.NodeName)
	if nodeName == "" {
		if h, err := os.Hostname(); err == nil {
			nodeName = h
		} else {
			nodeName = "mplay"
		}
	}
	peers := peer.New(nodeName, strings.TrimSpace(cfg.AuthToken))
	peers.SetPeers(cfg.Peers)
	peers.SetIdentity(cfg.NodeID, cfg.Share)

	// 在线刮削（v3.4.1）：MusicBrainz 免 key，AcoustID 用配置里的免费 key。
	scraper := scrape.New(version, cfg.AcoustIDKey)
	server.SetSubsonicVersion(version)

	opts := server.Options{
		Cfg:     cfg,
		Lib:     lib,
		Lyr:     lyr,
		Subs:    subs,
		Search:  searcher,
		Web:     webFS,
		Version: version,
		Desktop: *desktopMode || config.IsDesktop(),
		Peers:   peers,
		Users:   ustore,
		Scrape:  scraper,
	}
	// 桌面版才开自更新：服务端/容器版没有「覆盖自身再重启」这个语义。
	updRepo := update.DefaultRepo
	if v := strings.TrimSpace(os.Getenv("MPLAY_UPDATE_REPO")); v != "" {
		updRepo = v
	}
	if v := strings.TrimSpace(os.Getenv("MPLAY_UPDATE_API")); v != "" {
		update.APIBase = v
	}
	desktopModeOn := *desktopMode || config.IsDesktop()
	opts.Upd = update.New(updRepo, version, cacheDir, desktopModeOn)

	// 防锁屏/休眠（macOS）：配置开着就立刻持有 caffeinate 断言，进程退出时释放。
	// 锁屏不会杀进程，但系统睡眠会把服务挂起、公网入口随之 502；这里让机器别睡。
	awake := keepawake.New()
	if cfg.KeepAwake {
		if err := awake.Set(true); err != nil {
			log.Printf("[mplay] 防锁屏/休眠未生效: %v", err)
		}
	}
	defer awake.Close()
	opts.Awake = awake
	// 老版本把酷狗返回的「纯音乐，请欣赏」当成歌词存了下来，启动时先清一遍，
	// 免得界面里挂着假歌词、统计也虚高。
	if n := lyr.MigrateNoLyricCache(); n > 0 {
		log.Printf("[mplay] 修正了 %d 条纯音乐占位歌词缓存", n)
	}

	srv := server.New(opts)

	// 先 Listen 再起服务：桌面模式端口被占用时要顺延，同时才能拿到真实端口。
	ln, actualAddr, err := listen(cfg.Addr)
	if err != nil {
		log.Fatalf("[mplay] 监听 %s 失败: %v", cfg.Addr, err)
	}
	// 端口被占用时会顺延到下一个端口。自身地址必须用真实监听地址，否则
	// 对端把 8737 转告回来时我们认不出自己；设置页也会显示一个没在监听的端口。
	if actualAddr != cfg.Addr {
		log.Printf("[mplay] 配置地址 %s 已占用，实际监听 %s（本次仅内存生效）", cfg.Addr, actualAddr)
		cfg.Addr = actualAddr
	}
	peers.SetSelfURL(actualAddr)

	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          log.New(os.Stderr, "[http] ", log.LstdFlags),
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// 单独记一笔退出信号：进程被外部 kill 时，日志里能看出是 TERM 还是 INT，
	// 而不是只留一句「已退出」难以判断是崩溃还是被结束。
	sigLog := make(chan os.Signal, 1)
	signal.Notify(sigLog, os.Interrupt, syscall.SIGTERM)
	go func() {
		select {
		case s := <-sigLog:
			log.Printf("[mplay] 收到退出信号: %v，开始关闭", s)
		case <-ctx.Done():
		}
	}()
	defer signal.Stop(sigLog)
	if opts.Upd != nil {
		opts.Upd.Start(ctx)
	}
	// 对端曲库后台刷新：启动先拉一遍，之后每 45 秒一次；ctx 结束自动停。
	peers.Start(ctx, 45*time.Second)
	if _, portStr, e := net.SplitHostPort(actualAddr); e == nil {
		if port, e2 := strconv.Atoi(portStr); e2 == nil {
			peers.StartDiscovery(ctx, port, version)
		}
	}
	defer stop()

	// DLNA：拿到真实端口后启动 SSDP 通告/应答（端口顺延也对得上）。
	srv.StartDLNA(ctx, actualAddr)

	if !*noScan {
		go func() {
			if err := lib.Scan(ctx); err != nil {
				log.Printf("[mplay] 扫描曲库失败: %v", err)
			} else {
				st := lib.Stats()
				log.Printf("[mplay] 曲库就绪：音频 %v / 视频 %v / 有歌词 %v", st["audio"], st["video"], st["withLyric"])
			}
		}()
	}

	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[mplay] HTTP 服务退出: %v", err)
			stop()
		}
	}()

	url := desktop.LoopbackURL(actualAddr)
	log.Printf("[mplay] v%s 已启动：%s", version, url)
	if n := len(cfg.Peers); n > 0 {
		log.Printf("[mplay] 跨实例：%d 台同令牌对端（本机名 %s）", n, nodeName)
	}
	log.Printf("[mplay] 配置: %s", cfg.Path())
	log.Printf("[mplay] 缓存: %s", cacheDir)
	// 安全提醒：非回环监听 + 没令牌 = 局域网上任何人都能改配置、下载曲库。
	if !desktop.IsLoopback(actualAddr) && strings.TrimSpace(cfg.AuthToken) == "" {
		log.Printf("[mplay] 警告：正在监听 %s 且未设置访问令牌，同网络内的人可以读取曲库并修改配置。"+
			"请在网页「设置 → 访问令牌」里设一个令牌。", actualAddr)
	}
	if n := len(cfg.MediaDirs); n > 0 {
		log.Printf("[mplay] 媒体目录 %d 个", n)
	} else {
		log.Printf("[mplay] 尚未配置媒体目录：用 -media <目录> 启动，或在网页「设置」里添加")
	}

	done := make(chan struct{})
	if *desktopMode || config.IsDesktop() {
		if cmd, err := desktop.Launch(url); err == nil {
			log.Printf("[mplay] 已用 urlbox 打开窗口（pid=%d）", cmd.Process.Pid)
			go func() {
				_ = cmd.Wait()
				close(done)
			}()
		} else {
			log.Printf("[mplay] 未找到 urlbox（%v），改用系统浏览器", err)
			_ = desktop.OpenBrowser(url)
		}
	} else if *openFlag {
		_ = desktop.OpenBrowser(url)
	}

	select {
	case <-ctx.Done():
	case <-done:
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	srv.Close()
	searchCache.Close() // 退出前把搜索结果刷盘
	// 后台已经下载并校验好的更新，在正常退出时静默覆盖，下次启动即生效。
	if opts.Upd != nil {
		if err := opts.Upd.InstallOnExit(); err != nil {
			log.Printf("[mplay] 退出时安装更新失败: %v", err)
		}
	}
	log.Printf("[mplay] 已退出")
}

// listen 绑定地址：端口被占用时顺延最多 10 个端口（桌面模式常见）。
func listen(addr string) (net.Listener, string, error) {
	ln, err := net.Listen("tcp", addr)
	if err == nil {
		return ln, ln.Addr().String(), nil
	}
	host, portStr, splitErr := net.SplitHostPort(addr)
	if splitErr != nil {
		return nil, "", err
	}
	port := 0
	fmt.Sscanf(portStr, "%d", &port)
	if port == 0 {
		return nil, "", err
	}
	for i := 1; i <= 10; i++ {
		tryAddr := net.JoinHostPort(host, fmt.Sprint(port+i))
		if l2, e2 := net.Listen("tcp", tryAddr); e2 == nil {
			log.Printf("[mplay] %s 已被占用，改用 %s", addr, tryAddr)
			return l2, l2.Addr().String(), nil
		}
	}
	return nil, "", err
}
