// Package config 负责 mplay 的配置读写：命令行 > 环境变量 > 配置文件 > 默认值。
//
// 配置只有一个 JSON 文件，好处是桌面版可以直接让用户编辑，web 版也能通过
// /api/config 读出来展示；不需要数据库，也不会因为升级而失效。
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// Source 是一个「自定义音源」的描述。它只约定一件事：给一个搜索地址的模板，
// 返回 JSON，然后告诉 mplay 从哪个数组、哪个字段取数据。
// 这样既能把任何自有接口接进来，又不会在代码里内置任何第三方抓取逻辑。
type Source struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Search  string            `json:"searchUrl"`           // 支持 {q} {limit}
	Items   string            `json:"itemsPath,omitempty"` // 点号路径，留空表示根就是数组
	Fields  map[string]string `json:"fields"`              // title/artist/album/duration/stream/cover/page
	Headers map[string]string `json:"headers,omitempty"`
	Note    string            `json:"note,omitempty"`
}

// Peer 是另一台跑着 mplay 的机器（同一枚访问令牌就是一伙的）。
// 只在配置里显式写出来的地址才会被请求，不接受任何自动发现。
type Peer struct {
	Name string `json:"name"` // 界面上的来源标签，例如「家中」
	URL  string `json:"url"`  // 基地址，例如 https://home.example.com:8737
}

// Config 是全部可配置项。
type Config struct {
	Addr         string   `json:"addr"`
	MediaDirs    []string `json:"mediaDirs"`
	WriteSidecar bool     `json:"writeSidecar"`
	AllowLAN     bool     `json:"allowLan"`

	EnableITunes  bool `json:"enableITunes"`
	EnableArchive bool `json:"enableArchive"`
	EnableLRCLIB  bool `json:"enableLRCLIB"`
	EnableKugou   bool `json:"enableKugou"` // LRCLIB 没结果时用酷狗兜底（华语曲库最全）
	EnableKuwo    bool `json:"enableKuwo"`  // 在线搜索接入酷我音乐（v2.0.0，默认开）
	// AutoSaveKuwo：搜到酷我结果后，后台把音频逐首下载到本地（v2.4.0）。
	// 酷我直链是临时签名，落盘后重启/离线都能从曲库播放，并随对端曲库共享。
	AutoSaveKuwo        bool `json:"autoSaveKuwoSearch"`
	EnableNeteaseSource bool `json:"enableNeteaseSource"` // 备用的网易云兜底（频控严，默认关）
	// EnableNeteaseSong：在线搜索接入网易云歌曲（v3.1.0，默认开）。
	// 只走官方站内搜索 + 官方外链播放，会员曲目会如实报错。
	EnableNeteaseSong bool `json:"enableNeteaseSearch"`
	// EnableKugouSearch：在线搜索接入酷狗歌曲（v3.1.0，默认开）。
	EnableKugouSearch bool `json:"enableKugouSearch"`
	// EnableGequbao：在线搜索与歌词接入「歌曲宝」（v3.4.6，默认开）。
	// 站点有 Cloudflare 限流，请求一律随机 UA + 节流；失败只影响该源。
	EnableGequbao      bool `json:"enableGequbao"`
	EnableNeteaseLyric bool `json:"enableNeteaseLyricSearch"`

	LRCLIBBase string `json:"lrclibBase"`
	// AcoustIDKey 是刮削「按音频指纹识别」用的免费 client key（v3.4.1）。
	// 留空时只用 MusicBrainz 按标签搜，不影响其他功能。
	AcoustIDKey     string `json:"acoustidKey,omitempty"`
	JamendoClientID string `json:"jamendoClientId"`

	OSAPIKey   string `json:"opensubtitlesApiKey"`
	OSUsername string `json:"opensubtitlesUsername,omitempty"`
	OSPassword string `json:"opensubtitlesPassword,omitempty"`

	Language string   `json:"language"`
	Sources  []Source `json:"sources"`

	// AutoCacheLyrics：曲库里的歌在后台自动缓存歌词（扫描完成后异步跑，
	// 不占播放请求；没配歌词库或关掉时什么都不做）。
	AutoCacheLyrics bool `json:"autoCacheLyrics"`

	// AI 元数据识别（可选）：任何 OpenAI 兼容的 /chat/completions 端点都能接。
	// 不填 key/端点时整条链路不参与，识别会退回本地规则 + 歌词库校验。
	AIIdentify    bool   `json:"aiIdentify,omitempty"`
	AIBaseURL     string `json:"aiBaseUrl,omitempty"`
	AIAPIKey      string `json:"aiApiKey,omitempty"`
	AIModel       string `json:"aiModel,omitempty"`
	AIUploadAudio bool   `json:"aiUploadAudio,omitempty"` // 是否允许把音频片段上传给 AI

	// AuthToken 非空时，/api 与 /media 都要求带 token（公开部署时防止曲库裸奔）。
	AuthToken string `json:"authToken,omitempty"`

	// NodeName 是本机在别的实例里的显示名（默认取主机名）。
	NodeName string `json:"nodeName,omitempty"`

	// Peers 是同令牌的其他 mplay 实例：本地没有的歌可以直接从它们那边播。
	Peers []Peer `json:"peers,omitempty"`

	// NodeID 是本实例的稳定标识：对方靠它区分「这是谁」、避免把自己当成对端，
	// 也用来拼远端条目的 ID 前缀（p<id8>-）。首次启动自动生成。
	NodeID string `json:"nodeId,omitempty"`

	// DownloadDir 是在线歌曲下载落盘目录（v2.0.0）。留空时用第一个媒体目录下的
	// mplay-downloads，保证下载完的歌下一次扫描就在曲库里。
	DownloadDir string `json:"downloadDir,omitempty"`

	// DLNA 打开后 mplay 在局域网里作为 UPnP/DLNA 媒体服务器被电视/音箱发现（v3.4.2）。
	// 只是「被浏览与被拉流」，不涉及写文件，关掉就完全不监听 1900 组播。
	DLNA     bool   `json:"dlna"`
	DLNAName string `json:"dlnaName,omitempty"`

	// KeepAwake 在 macOS 上用 caffeinate 持有电源断言：屏幕不休眠、系统空闲
	// 不休眠、屏保不启动（屏保一启动就锁屏），保证后台服务在锁屏/长时间空闲
	// 时也照常响应。代价是屏幕会一直亮着、合盖也不会睡，默认关，按需打开。
	// 其他平台没有对应语义，打开也只会得到「不支持」。
	KeepAwake bool `json:"keepAwake,omitempty"`

	// VizVideoDir 是「视频频谱」插件的素材目录（v4.3.0）：插件按文件名顺序
	// 逐个无声播放里面的视频。留空表示不启用，插件会提示去设置里选目录。
	// 只读、只列视频扩展名；文件通过 /api/viz/video 流式读取，不进入曲库。
	VizVideoDir string `json:"vizVideoDir,omitempty"`

	// Share 是 v1.8.0 留下的兼容字段。v2.2.8 起「在线共享」固定开启：
	// 同一令牌下的实例总能看到/点播本机曲库与导入列表，不再提供关闭开关。
	// 字段保留只为读写旧配置不报错，运行时恒为 true。
	Share bool `json:"share"`

	// ShareFavorites 决定「DLNA 里看不看得到收藏」（v4.4.0）。默认关：
	// 收藏是私人口味，只属于登录者；DLNA 没有账号概念，一开就等于把
	// 收藏播给同一局域网的所有设备看。需要时再手动打开。
	ShareFavorites bool `json:"shareFavorites,omitempty"`

	path string

	// mu 保护字段读写：/api/config 允许并发请求，配置对象是共享的。
	mu sync.Mutex
}

// Path 返回配置文件路径。
func (c *Config) Path() string { return c.path }

// Default 生成一份默认配置：媒体目录只取真实存在的几个常见目录。
func Default() *Config {
	cfg := &Config{
		Addr:                "127.0.0.1:8737",
		MediaDirs:           defaultMediaDirs(),
		EnableITunes:        true,
		EnableArchive:       true,
		EnableLRCLIB:        true,
		EnableKugou:         true,
		EnableNeteaseSong:   true,
		EnableKugouSearch:   true,
		EnableGequbao:       true,
		EnableKuwo:          true,
		AutoSaveKuwo:        true,
		EnableNeteaseSource: false,
		EnableNeteaseLyric:  true,
		LRCLIBBase:          "https://lrclib.net",
		Language:            "en",
		Sources:             []Source{},
		AutoCacheLyrics:     true,
		// 远端歌词拉到后写一份同名 .lrc（只在不存在的歌词文件上写，绝不覆盖）。
		// 文件不会被写坏；想保持目录干净可以关掉。
		WriteSidecar: true,
		// DLNA 默认开：这是「手机/电脑里的歌能直接在电视/音箱上放」的入口，
		// 关掉也不会少什么，开着只是多监听一个组播端口。
		DLNA: true,
		// 默认就共享：装两台以上的人不用再想「要不要开」，歌词/歌名本来就
		// 是朋友之间互相看的东西；不乐意在设置里关掉即可。
		Share: true,
	}
	cfg.path = filepath.Join(ConfigDir(), "config.json")
	cfg.NodeID = newID()
	return cfg
}

// newID 生成 16 位十六进制实例 ID（配置文件里看得懂、也够短）。
func newID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%016x", os.Getpid())
	}
	return hex.EncodeToString(b[:])
}

// ConfigDir 是配置目录（~/.config/mplay 或平台等价目录）。
func ConfigDir() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = os.Getenv("HOME")
	}
	return filepath.Join(base, "mplay")
}

// CacheDir 是缓存目录（曲库索引、歌词、封面）。
func CacheDir() string {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "mplay")
}

func defaultMediaDirs() []string {
	home, _ := os.UserHomeDir()
	cands := []string{
		filepath.Join(home, "Music"),
		filepath.Join(home, "音乐"),
		filepath.Join(home, "Movies"),
		filepath.Join(home, "Downloads"),
	}
	out := make([]string, 0, len(cands))
	for _, p := range cands {
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			out = append(out, p)
		}
	}
	return out
}

// Load 读取配置；文件不存在时创建一份默认配置。
func Load(path string) (*Config, error) {
	if path == "" {
		path = filepath.Join(ConfigDir(), "config.json")
	}
	cfg := Default()
	cfg.path = path

	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, cfg); err != nil {
			return nil, fmt.Errorf("解析配置 %s 失败: %w", path, err)
		}
		cfg.path = path
		// v2.2.8：旧的 share:false 不再生效，启动即恢复全量共享。
		cfg.Share = true
		if cfg.NodeID == "" {
			cfg.NodeID = newID()
			_ = cfg.Save()
		}
	case errors.Is(err, os.ErrNotExist):
		if err := cfg.Save(); err != nil {
			// 配置目录不可写不算致命，继续用内存里的默认值。
			fmt.Fprintf(os.Stderr, "[warn] 无法写入默认配置 %s: %v\n", path, err)
		}
	default:
		return nil, fmt.Errorf("读取配置 %s 失败: %w", path, err)
	}
	return cfg, nil
}

// Save 原子写入配置文件（先写临时文件再 rename），避免半截文件。
func (c *Config) Save() error {
	// 锁住整个「清洗 + 序列化 + 落盘」过程：并发保存时既不会互相踩临时文件，
	// 也不会把一半新一半旧的字段写进去。
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.path == "" {
		// Load/Default 都会给 path；零值 Config 直接 Save 不能猜默认路径，
		// 否则测试里一个 &Config{} 就能把用户的真实配置覆盖掉。
		return fmt.Errorf("配置未加载，拒绝写入默认路径")
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return err
	}
	c.normalizeLocked()
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	// 唯一临时文件（不是固定 .tmp）：两次保存并发时固定名字会互相覆盖，
	// 后一次 rename 会遇到 ENOENT 而报「配置文件写入失败」。
	f, err := os.CreateTemp(filepath.Dir(c.path), ".config-*.json")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(append(data, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

// Normalize 清洗用户填的目录：展开 ~、转绝对路径、去重。
func (c *Config) Normalize() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.normalizeLocked()
}

func (c *Config) normalizeLocked() {
	// 共享是产品行为，不是可选项；任何保存路径都写回 true。
	c.Share = true
	if c.Addr == "" {
		c.Addr = "127.0.0.1:8737"
	}
	if c.Language == "" {
		c.Language = "en"
	}
	if c.LRCLIBBase == "" {
		c.LRCLIBBase = "https://lrclib.net"
	}
	c.LRCLIBBase = strings.TrimRight(c.LRCLIBBase, "/")

	seen := map[string]bool{}
	dirs := make([]string, 0, len(c.MediaDirs))
	for _, raw := range c.MediaDirs {
		for _, part := range strings.Split(raw, string(os.PathListSeparator)) {
			p := strings.TrimSpace(part)
			if p == "" {
				continue
			}
			p = ExpandHome(p)
			if !filepath.IsAbs(p) {
				if abs, err := filepath.Abs(p); err == nil {
					p = abs
				}
			}
			p = filepath.Clean(p)
			if seen[p] {
				continue
			}
			seen[p] = true
			dirs = append(dirs, p)
		}
	}
	c.MediaDirs = dirs
	if c.Sources == nil {
		c.Sources = []Source{}
	}
	c.normalizePeersLocked()
}

// normalizePeersLocked 清洗对端：只收 http/https 绝对地址，去掉末尾斜杠，
// 地址去重（同一个家被写两遍时不要显示两行、播两次）。
func (c *Config) normalizePeersLocked() {
	out := make([]Peer, 0, len(c.Peers))
	seen := map[string]bool{}
	for i, p := range c.Peers {
		u := strings.TrimSpace(p.URL)
		if u == "" {
			continue
		}
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			u = "https://" + u
		}
		u = strings.TrimRight(u, "/")
		if seen[u] {
			continue
		}
		seen[u] = true
		name := strings.TrimSpace(p.Name)
		if name == "" {
			name = fmt.Sprintf("peer%d", i+1)
			if h := hostOf(u); h != "" {
				name = h
			}
		}
		out = append(out, Peer{Name: name, URL: u})
	}
	if out == nil {
		out = []Peer{}
	}
	c.Peers = out
}

// hostOf 取 URL 里的主机名，给没写名字的对端兜个标签。
func hostOf(u string) string {
	s := strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	if i := strings.IndexByte(s, '/'); i >= 0 {
		s = s[:i]
	}
	return s
}

// ExpandHome 把 ~ 展开成用户主目录。
func ExpandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		home, err := os.UserHomeDir()
		if err == nil {
			if len(p) <= 2 {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// ApplyEnv 应用环境变量覆盖（容器/服务部署时最方便）。
func (c *Config) ApplyEnv() {
	// 共享固定开启，环境变量也不能关。
	c.Share = true
	if v := os.Getenv("MPLAY_ADDR"); v != "" {
		c.Addr = v
	}
	if v := os.Getenv("MPLAY_MEDIA"); v != "" {
		c.MediaDirs = append(c.MediaDirs, strings.Split(v, string(os.PathListSeparator))...)
	}
	if v := os.Getenv("MPLAY_LAN"); v == "1" || strings.EqualFold(v, "true") {
		c.AllowLAN = true
	}
	if v := os.Getenv("MPLAY_JAMENDO_CLIENT_ID"); v != "" {
		c.JamendoClientID = v
	}
	if v := os.Getenv("MPLAY_OS_API_KEY"); v != "" {
		c.OSAPIKey = v
	}
	if v := os.Getenv("MPLAY_TOKEN"); v != "" {
		c.AuthToken = v
	}
	if v := os.Getenv("MPLAY_NODE_NAME"); v != "" {
		c.NodeName = v
	}
	// MPLAY_PEERS：逗号分隔，每项 name=url 或只写 url
	if v := os.Getenv("MPLAY_PEERS"); v != "" {
		var add []Peer
		for _, part := range strings.Split(v, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			name, u := "", part
			if i := strings.IndexByte(part, '='); i > 0 && !strings.Contains(part[:i], "://") {
				name, u = strings.TrimSpace(part[:i]), strings.TrimSpace(part[i+1:])
			}
			add = append(add, Peer{Name: name, URL: u})
		}
		c.Peers = append(c.Peers, add...)
	}
	c.Normalize()
}

// DesktopHint 给 UI 用的说明：当前是否跑在桌面壳里。
// 判断依据不是操作系统，而是有没有被 urlbox 拉起（见 internal/desktop）。
func IsDesktop() bool {
	return os.Getenv("MPLAY_DESKTOP") == "1"
}

// Platform 返回简化平台名，用于 UI 文案。
func Platform() string {
	switch runtime.GOOS {
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	}
	return runtime.GOOS
}
