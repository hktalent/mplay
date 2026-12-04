# mplay · 随身影音

[English](README.md) | **简体中文**

[![ci](https://github.com/hktalent/mplay/actions/workflows/ci.yml/badge.svg)](https://github.com/hktalent/mplay/actions/workflows/ci.yml)
[![release](https://github.com/hktalent/mplay/actions/workflows/release.yml/badge.svg)](https://github.com/hktalent/mplay/actions/workflows/release.yml)
[![license](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
<img width="800" src="https://github.com/user-attachments/assets/df8b8341-875b-4e41-a3e8-9f85d0b1d979" />

本地优先的音视频播放器 + 媒体服务器：扫你的目录 → 按文件名和标签匹配歌词/字幕 → 播放时逐行同步。**一个 Go 单文件（零 CGO，前端 `go:embed` 进二进制）同时供网页（m.51pwn.com）与 macOS / Linux / Windows 桌面壳（urlbox）使用。** 安装包见 [Releases](https://github.com/hktalent/mplay/releases)。

```
┌──────────────┐   HTTP(回环)  ┌─────────────────────────────┐
│ urlbox 窗口  │ ────────────▶ │  mplay 单文件（Go）           │
│ 或浏览器     │◀── 同一套 UI ─│  go:embed web/ · 零 CGO      │
└──────────────┘               │  曲库索引 / ID3·FLAC·MP4      │
                               │  LRC·SRT·VTT·ASS 解析         │
                               │  LRCLIB·酷狗·网易云(可选)     │
                               └─────────────────────────────┘
```

## 功能

**播放**
- 本地音频（MP3/FLAC/M4A/AAC/OGG/OPUS/WAV/APE…）与视频（MP4/MKV/WEBM/MOV/AVI…）；HTTP Range 流式拖动，封面从标签读取并缓存。
- 队列、上一首/下一首、±10 秒、倍速、音量 0–500%（超 100% 走 WebAudio + 限幅器）、全屏、底部迷你播放条。
- 无缝交接（下一首预载，`ended` 直接换元素）与 1–12 秒交叉淡入；换元素时 EQ/音效链会重接到新元素上，音色不跳。
- 锁屏、耳机线与键盘媒体键（`navigator.mediaSession`，带标题/歌手/专辑/512×512 封面与进度）。
- 浏览器解不了的格式走服务端转码：`GET /api/transcode/{id}?format=mp3|aac|opus&br=&ss=`，本机 ffmpeg（并发 4，忙时 429），结果按 `id+size+mtime+format+br` 落盘缓存，重复播放与 `Range`/`206` 拖动即时响应。
- 把本地文件拖进页面即可播放，不写进曲库。

**曲库与元数据**
- 增量扫描 + `fsnotify` 监视：增删改约 1 秒内出现在列表；列表分页（每次 300 首），几千首也能翻到底。
- 四个抬头数字（全部 / 音频 / 有歌词 / 缺歌词）兼作筛选；另有两个补充筛选：纯音乐、全部缺歌词。
- 批量改标签（≤500 首、模板、只补空）：MP3 只合并点名的 ID3 帧（USLT 歌词与 APIC 封面原样保留），FLAC 重建 Vorbis comment。
- 批量重命名（模板、连带 `.lrc`、默认只预览）、重复检测（按大小+标题+时长分组并给「建议保留」）、清理一律移到 `<缓存>/trash/<时间戳>/`。
- 在线补全标签：MusicBrainz 按标签查，可选 AcoustID 指纹。**默认只查不写**，点「用这条」才落盘，而且**写进文件自身的标签**（MP3/FLAC），重扫不会退回文件名；不支持的容器退回「仅写曲库」并在提示里说明。
- 在线搜歌（Apple 试听、Internet Archive、Jamendo、自定义 JSON 音源）、歌词片段反查、收藏、带 ID3 的下载入库、「这首歌在哪些列表里」。
- 智能列表存规则不存快照（14 字段、10 种操作、all/any、9 种排序），⚡ 面板可预演后再保存。

**歌词与字幕**
- 匹配顺序：同名 `.lrc/.srt/.vtt/.ass` → 内嵌标签（ID3 USLT/SYLT、FLAC、MP4）→ 缓存 → LRCLIB → 酷狗 → 网易云（默认关）→ 同名借词 → 视频另走 OpenSubtitles。
- 支持 LRC（`[offset:]`、多时间戳、逐字）、SRT、VTT、ASS/SSA；编码探测（UTF-8/UTF-16/GB18030）；双语合并；逐字高亮、点击跳转、±0.1 秒校准、大字模式、导入导出。
- 纯音乐**标记**为「无歌词，纯音乐」而不是硬配，不计入有歌词、也不会每轮重试。
- 后台自动缓存歌词（进度圆环）；KTV 逐字点亮；可弹出独立桌面歌词小窗，边看边控制播放。
- 脏文件名用本地规则 + 可选 OpenAI 兼容 AI 识别，AI 结果必须再过歌词库校验才回写。

**账号与多人**
- 零账号 = 单人模式（开门听歌）；第一个注册的人成为管理员，之后每人一份收藏、列表、评分与续播位置。
- 登录是 HttpOnly `mplay_session` Cookie（45 天）；每人可加私有媒体目录，别人和匿名请求连 `/media/{id}`、`/cover/{id}` 都拿不到。

**第三方客户端（OpenSubsonic）**
- `GET|POST /rest/{method}[.view|.api]`，默认 JSON，`f=xml` 出 XML，`openSubsonic:true`。
- 读：`ping`、`getArtists`、`getArtist`、`getAlbum`、`getAlbumList2`、`getSong`、`search3`、`getPlaylists`、`getPlaylist`、`getStarred2`、`stream`、`download`、`getCoverArt`、`scrobble`、`getPlayQueue`。
- 写：`star`/`unstar`、`setRating`（0–5）、`createPlaylist`/`updatePlaylist`/`deletePlaylist`、`savePlayQueue`，全部按调用账号隔离。
- `t`+`s` 令牌认证：账号面板里设一把 **Subsonic 专用密码**（`POST /api/auth/subsonic`，AES-256-GCM 加密存盘、密钥独立文件），主密码仍是 pbkdf2 单向哈希。

**投送（DLNA/UPnP）**
- SSDP 发现与 `NOTIFY` 上线/离线、设备描述、`ConnectionManager` / `ContentDirectory` / `AVTransport` 三服务。
- 可浏览「全部歌曲 / 收藏 / 播放列表」，`<res>` 直指 `/media/{id}`——电视、音箱、车机、BubbleUPnP、VLC 免装 App 直接拉流。
- 默认开（`dlna`、`dlnaName`）；只监听回环地址时**故意不广播**并说明原因，避免「能发现、播不了」。
- Chromecast 有意不做：需要 Google Cast SDK 外部脚本（撞 `script-src 'self'`）且要求 HTTPS 发送端。

**跨实例 / P2P**
- 同一枚访问令牌的实例组成联合曲库：只有对端才有的条目带来源标签，播放时**从有文件那台机器拉流**（https 对端直接 302，局域网 http 对端带 Range 代理）。
- 在线人数与共享常开；对端列表传播一跳；快照按标题+歌手+大小+类型去重。
- 搜索结果永久存 `search-cache.json` 并同步给对端，离线那台也能看到别人搜到过的东西。

**界面与声音**
- 固定头尾、三套皮肤（琥珀夜 / 深海 / 晨雾白）、曲库表头吸顶、播放页面包屑。
- WebAudio DSP 链：三段 EQ、4× 过采样激励、多段压缩、噪声门、立体声扩展、空间混响、LUFS 归一、限幅；霓虹频谱 13 种样式，迷你条也有 12 柱小频谱。
- 默认英文、可切简体中文（设置 → 语言，`?lang=zh` 可临时覆盖），390px 有移动端布局。

## 安装

**预编译包**：从 [Releases](https://github.com/hktalent/mplay/releases) 下对应平台压缩包，解压即用。macOS 包是 ad-hoc 签名，首次启动需右键 → 打开。

**源码构建**（Go 1.26+）：

```bash
git clone https://github.com/hktalent/mplay.git && cd mplay
./scripts/build.sh                  # 产出 bin/mplay（web/ 已 embed）
./bin/mplay -media ~/Music -open    # http://127.0.0.1:8737
```

**桌面壳**（需要先有 `urlbox`）：

```bash
./scripts/desktop.sh                # 构建 + 回环服务 + urlbox 窗口
./scripts/package.sh                # 5 个服务端目标 → dist/
./scripts/package-desktop.sh        # 桌面三平台包（macOS 另有 MPlay.app）
```

**Docker**：

```bash
docker build -f packaging/Dockerfile -t mplay .
docker run -p 8737:8737 -v ~/Music:/media mplay
```

**systemd / nginx** 模板在 `packaging/`（`mplay.service`、`nginx-m.51pwn.com.conf`）；nginx 对 `/media` 必须关 `proxy_buffering` 并放宽超时，否则拖动会卡。

## 配置

配置 `~/.config/mplay/config.json`（或 `-config`），缓存 `~/.cache/mplay`（`library.json`、`lyrics/`、`subtitles/`、`covers/`、`transcode/`、`playlists.json`、`favorites.json`、`ratings.json`、`playqueue.json`）。全是纯 JSON，备份/迁移只需搬目录。

命令行参数：

| 参数 | 说明 |
| --- | --- |
| `-addr` | 监听地址，默认 `127.0.0.1:8737`，对外用 `:8737` |
| `-media` | 媒体目录，可重复 |
| `-lan` | 允许局域网访问 |
| `-desktop` | 桌面模式（只绑回环 + 打开 urlbox） |
| `-open` | 启动后用系统浏览器打开 |
| `-config` / `-cache` | 配置文件 / 缓存目录 |
| `-no-scan` | 跳过首次扫描 |
| `-version` | 打印版本 |

环境变量：`MPLAY_ADDR`、`MPLAY_MEDIA`（`:` 分隔）、`MPLAY_LAN`、`MPLAY_TOKEN`、`MPLAY_PEERS`、`MPLAY_NODE_NAME`、`MPLAY_JAMENDO_CLIENT_ID`、`MPLAY_OS_API_KEY`、`MPLAY_URLBOX`、`MPLAY_TRACE=1`。

常改的配置项（设置页或 `POST /api/config` 都能写）：

| 字段 | 默认 | 含义 |
| --- | --- | --- |
| `mediaDirs` | `~/Music` 等 | 共享曲库目录 |
| `authToken` | 空 | 服务端访问令牌；**公网部署必设** |
| `allowLan` | false | 允许局域网访问 |
| `language` | `en` | `en` 或 `zh-CN` |
| `enableLRCLIB` / `enableKugou` / `enableNeteaseSource` | true / true / false | 歌词源开关 |
| `autoCacheLyrics` | true | 扫描后后台自动缓存歌词 |
| `writeSidecar` | true | 命中后写同名 `.lrc`（只在文件不存在时写） |
| `aiIdentify`、`aiBaseUrl`、`aiModel`、`aiApiKey` | — | 可选的 OpenAI 兼容识别 |
| `acoustidKey` | 空 | 开启 AcoustID 指纹刮削 |
| `peers` | [] | 同令牌的对端 `{name,url}` |
| `dlna`、`dlnaName` | true / 空 | DLNA 媒体服务器 |

## 运行

- **本机**：`./bin/mplay -media ~/Music -open` → `http://127.0.0.1:8737`。设置页里加目录、选歌词源、设访问令牌。
- **局域网**：`./bin/mplay -addr :8737 -lan -media /srv/media`，手机开 `http://<局域网IP>:8737`。
- **公网**：前面挂 nginx，务必设 `MPLAY_TOKEN`。没令牌时只有**本机直连**能访问，经代理或来自公网一律 `403`。
- **DLNA**：监听地址改成 `0.0.0.0:<端口>`（或本机局域网 IP），电视/音箱的媒体源里选 `mplay`；`/api/dlna/status` 会给出描述地址或不能用的原因。
- **Subsonic 客户端**：地址 `http://<主机>:8737`，用户名随意，认证用账号密码（`p=`）或先在账号面板设 Subsonic 专用密码后用令牌认证。
- **桌面**：`./scripts/desktop.sh`；桌面版支持从 GitHub Release 自更新（校验 SHA256），并能「在 Finder/资源管理器里显示」「用系统播放器打开」。

## HTTP API

网页前端就是它的第一个客户；完整清单与示例见 `docs/RELEASE_NOTES.md`。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/health`、`/api/version` | 健康检查、版本 |
| GET/POST | `/api/config` | 读/写配置（密钥只回布尔） |
| GET | `/api/library?q=&kind=&filter=&sort=&limit=` | 曲库；`filter=lyric\|nolyric\|pending\|instrumental` |
| POST | `/api/library/scan` | 重新扫描 |
| GET | `/api/track/{id}`、`/api/stats` | 曲目详情、统计 |
| GET | `/media/{id}`、`/cover/{id}` | 媒体流（Range）、封面 |
| GET | `/api/lyric/{id}?force=&pick=` | 取歌词（已解析）；纯音乐返回结论而非假歌词 |
| GET | `/api/lyric/{id}/candidates`、`/api/remote/lyric` | 候选匹配 |
| GET | `/api/search`、`/api/search/lyrics` | 在线搜歌、歌词片段反查 |
| GET/POST/DELETE | `/api/playlists`、`/api/playlists/{id}` | 列表增删改、导入、排序 |
| GET/POST/DELETE | `/api/favorites[/{id}]` | 收藏 |
| GET/POST | `/api/smartlists[/{id}]` | 智能列表（`rules[]`、预演） |
| GET/POST | `/api/scrape/status`、`/api/track/{id}/scrape`、`/api/library/scrape` | MusicBrainz/AcoustID 补标签 |
| GET | `/api/transcode/status`、`/api/transcode/{id}` | 转码与落盘缓存 |
| GET/POST | `/rest/{method}?f=json` | OpenSubsonic（读写，见上） |
| GET | `/api/dlna/status`、`/dlna/desc.xml` | DLNA 状态与 UPnP 描述 |
| GET/POST | `/api/auth/*`、`/api/me/*` | 账号、个人数据、Subsonic 密码 |
| GET (WS) | `/api/events?token=` | `hello`、`library-scan`、`chat-state` |

设了 `authToken` 后，`/api`、`/media`、`/cover` 接受 `X-Mplay-Token`、`?token=` 或 `mplay_token` Cookie。

## 安全

- 没有路径穿越：`{id}` 是扫描时算出的哈希，先在曲库索引里解析再 `os.Open`，请求串从不拼进路径；静态资源走 `go:embed` + `path.Clean`。
- 无令牌时只放行「本机直连」（对端回环、无转发头、非跨站 `Sec-Fetch-Site`），反向代理不能把公网变成「本机」。
- 写接口要求同源 `Origin`（防 CSRF）；自定义音源、AI 端点、下载等出站请求每次都校验，跳转的每一跳也校验，禁止落到私有/回环/链路本地地址。
- 非本机读请求会抹掉 `path`/`dir`/`configPath`，`mediaDirs` 只给目录名。
- 仍然建议：公网部署一定设 `authToken`，并且不要把带 `token=` 的链接贴到聊天里（nginx 访问日志会记完整 URL）。

## 已知限制

- 能否播放取决于浏览器解码器：`.mkv/.avi/.wmv` 在网页上大多播不了（播放器会提供服务端转码按钮），网页优先 `.mp4/.webm`，桌面版可交给系统播放器。
- 可播放的在线源只有两类：官方试听（Apple 30 秒）与公有领域/CC 音频（Internet Archive、Jamendo、自定义源），项目不提供任何第三方平台完整音源。
- LRCLIB 只能按标题/歌手匹配，所以「歌词片段反查」依赖本地全文索引 + 网易云元数据搜索（只给标题/歌手/主页，不含音频）。
- 歌词片段索引只覆盖本地曲库；网易云源按 IP 频控严格，默认关闭。
- DLNA 只做投送不做实时转码：渲染器解不了原文件时需要用转码地址。
- AcoustID 需要 `fpcalc` 与 key，缺一就只能按标签刮削，`/api/scrape/status` 会报 `fpcalc:false`。

## 代码结构与维护

- `main.go` 启动/监听/信号；`internal/config` 配置；`internal/media` 扫描、标签、文件名解析、封面、Range；`internal/lyrics` 解析与歌词源；`internal/music` 在线音源；`internal/identify` 歌名识别；`internal/netguard` 来源与 SSRF 校验；`internal/server` 路由与 API；`internal/dlna` UPnP；`web/` 前端（`app.js`、`player.js`、`lyrics.js`…）。
- 页脚链接唯一来源是 `site-links/links.json`，改完跑 `python3 site-links/sync.py --only mplay`，不要手改 `web/footer.js`。
- 升版本只改 `main.go` 里的 `var version`，同时把 `web/index.html` 里的 `?v=` 缓存串一起改。
- 自检：`gofmt -l`、`go vet ./...`、`go test ./internal/...`、`node --check web/*.js`。
