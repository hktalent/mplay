# mplay · 随身影音

[English](README.md) | **简体中文**

[![ci](https://github.com/hktalent/mplay/actions/workflows/ci.yml/badge.svg)](https://github.com/hktalent/mplay/actions/workflows/ci.yml)
[![release](https://github.com/hktalent/mplay/actions/workflows/release.yml/badge.svg)](https://github.com/hktalent/mplay/actions/workflows/release.yml)
[![license](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
<img width="800" src="demo.jpg" alt="mplay 演示">

认识 mplay —— 你的自托管媒体库，人在哪儿都能听。

mplay 是用 Go 写的本地优先音视频播放器 + 媒体服务器：扫描自己的曲库，自动匹配歌词与字幕，再从网页、桌面/手机壳、DLNA 电视或 OpenSubsonic 客户端访问它。

适合家庭服务器、NAS，以及想把媒体库攥在自己手里的人。欢迎反馈与贡献。

演示/说明：[m.51pwn.com](https://m.51pwn.com/) · 安装包：[Releases](https://github.com/hktalent/mplay/releases)

## 特性

1. **P2P 自动分享曲库，也能直接听别人的** — 同一枚访问令牌的实例自动组成联合曲库，共享默认常开、在线状态可见。只在对端才有的条目带来源徽标，点播**从有文件那台拉流**（https 对端 302 直连，局域网 http 对端带 Range 代理）。搜索结果永久落盘并同步给对端，离线那台也能看到别人搜到过什么。
2. **同曲同听：和听同一首的人在线碰面** — 播放页开「聊天」，同曲在线状态按 P2P 广播到对端实例（限跳 3 跳，防环路），谁在听、几个人实时可见，聊完即走不打扰（状态级同听，非文字消息，见限制）。
3. **歌词与字幕全自动** — 同名 `.lrc/.srt/.vtt/.ass` → 内嵌标签 → 缓存 → LRCLIB → 酷狗 → 网易云（可选）→ 同名借词；支持 LRC 逐字/多时间戳、SRT、VTT、ASS/SSA，编码探测、双语合并、逐字高亮、±0.1 秒校准、大字与桌面歌词小窗。纯音乐标记为「无歌词，纯音乐」而不是硬配；视频另走 OpenSubtitles。
4. **换歌不断、拖哪播哪** — 下一首预载无缝交接，1–12 秒交叉淡入，EQ/音效链跟着换元素；HTTP Range 流式拖动；浏览器解不了的格式一键服务端转码（mp3/aac/opus），结果按 `id+size+mtime+format+br` 落盘缓存，重复播放与 `206` 拖动即时响应。
5. **一块二进制跑全部** — Go 单文件、零 CGO、静态资源 embed；网页、三个桌面平台、Android/HarmonyOS、DLNA、Subsonic 共用同一套服务与同一份曲库索引。
6. **几千首也管得动** — 增量扫描 + `fsnotify`，增删改约 1 秒出现在列表；分页每次 300；批量改标签（只补空、模板）、批量重命名（连带 `.lrc`）、按大小+标题+时长查重并给「建议保留」、清理进 `<缓存>/trash/` 可回滚；智能列表存规则不存快照，可先预演再保存。
7. **刮削写回文件标签，封面当列表图标** — MusicBrainz 按标签查、可选 AcoustID 指纹；默认只查不写，点「用这条」才写进 MP3/FLAC 自身标签，重扫不会退回文件名。没有内嵌封面就去 Cover Art Archive 取一张存缓存；列表 `div.thumb` 有封面显示封面，没有就用歌名首字/首字母（底色按标题散列），加载失败自动露回首字。
8. **多人用时各有一份数据** — 零账号即单人模式；首个注册者成为管理员；收藏、列表、评分、续播位置按账号隔离；每人可加私有媒体目录，别人的请求连 `/media/{id}`、`/cover/{id}` 都拿不到。
9. **电视、音箱、车机直接放** — DLNA/UPnP：SSDP 发现与上线通知、`ContentDirectory` 浏览「全部/收藏/列表」、`AVTransport` 控制，`<res>` 直指 `/media/{id}`，BubbleUPnP、VLC 免装 App。监听回环地址时故意不广播，避免「能发现、播不了」。
10. **第三方客户端能用** — OpenSubsonic 读写：`getArtists/getAlbum/getAlbumList2/search3/stream/getCoverArt/scrobble` 与 `star/setRating/播放列表/播放队列`，全部按调用账号隔离；支持 `t`+`s` 令牌认证（账号面板设一把 Subsonic 专用密码，AES-256-GCM 存盘）。
11. **界面与声音** — 固定头尾、三套皮肤（琥珀夜/深海/晨雾白）、表头吸顶、播放页面包屑、390px 移动端布局（曲库列表独立滚动）；WebAudio DSP 链：三段 EQ、过采样激励、多段压缩、噪声门、立体声扩展、空间混响、LUFS 归一、限幅；13 种频谱样式，迷你条也有小频谱。

## 频谱插件

每个频谱效果都是独立插件，共 28 个。每个插件都有独立的压缩文件和内容哈希 URL（共 28 个文件），只有选中该插件时才下载，并按版本号永久缓存；五个重型引擎（5D 喷泉、太阳系、流体、水面、海洋）另外运行在版本化 iframe 中。设置页会显示由该插件舞台截图生成的图标。

五个整合引擎：

| 插件 | 效果 |
| --- | --- |
| 5D 粒子喷泉 | 频谱能量驱动的粒子水柱 |
| 太阳系 3D 漫游 | 全速、可拖拽，默认频谱 |
| 流体 | 音频触发的随机流体爆发 |
| 水面 | 音频触发的随机大涟漪 |
| 海洋 | 频谱驱动的海浪起伏与浪尖泡沫 |

<details>
<summary>全部 28 个插件图标</summary>

<img src="web/viz/icons/cosmos.webp" width="96" height="96" alt="cosmos">
<img src="web/viz/icons/solar.webp" width="96" height="96" alt="solar">
<img src="web/viz/icons/fountain.webp" width="96" height="96" alt="fountain">
<img src="web/viz/icons/galaxy.webp" width="96" height="96" alt="galaxy">
<img src="web/viz/icons/fluid.webp" width="96" height="96" alt="fluid">
<img src="web/viz/icons/water.webp" width="96" height="96" alt="water">
<img src="web/viz/icons/ocean.webp" width="96" height="96" alt="ocean">
<img src="web/viz/icons/wspark.webp" width="96" height="96" alt="wspark">
<img src="web/viz/icons/wwater.webp" width="96" height="96" alt="wwater">
<img src="web/viz/icons/worb.webp" width="96" height="96" alt="worb">
<img src="web/viz/icons/wfog.webp" width="96" height="96" alt="wfog">
<img src="web/viz/icons/wbloomsel.webp" width="96" height="96" alt="wbloomsel">
<img src="web/viz/icons/wbloom.webp" width="96" height="96" alt="wbloom">
<img src="web/viz/icons/wlinks.webp" width="96" height="96" alt="wlinks">
<img src="web/viz/icons/neon.webp" width="96" height="96" alt="neon">
<img src="web/viz/icons/scope.webp" width="96" height="96" alt="scope">
<img src="web/viz/icons/led.webp" width="96" height="96" alt="led">
<img src="web/viz/icons/waterfall.webp" width="96" height="96" alt="waterfall">
<img src="web/viz/icons/radar.webp" width="96" height="96" alt="radar">
<img src="web/viz/icons/vu.webp" width="96" height="96" alt="vu">
<img src="web/viz/icons/lissajous.webp" width="96" height="96" alt="lissajous">
<img src="web/viz/icons/ripples.webp" width="96" height="96" alt="ripples">
<img src="web/viz/icons/speaker.webp" width="96" height="96" alt="speaker">
<img src="web/viz/icons/sand.webp" width="96" height="96" alt="sand">
<img src="web/viz/icons/bars.webp" width="96" height="96" alt="bars">
<img src="web/viz/icons/mirror.webp" width="96" height="96" alt="mirror">
<img src="web/viz/icons/dots.webp" width="96" height="96" alt="dots">
<img src="web/viz/icons/bands3.webp" width="96" height="96" alt="bands3">

</details>

## 快速开始

**预编译包**：从 [Releases](https://github.com/hktalent/mplay/releases) 下对应平台压缩包，解压即用。macOS 包是 ad-hoc 签名，首次启动需右键 → 打开。

**源码构建**（Go 1.26+）：

```bash
git clone https://github.com/hktalent/mplay.git && cd mplay
./scripts/build.sh                  # 产出 bin/mplay（web/ 已 embed）
./bin/mplay -media ~/Music -open    # http://127.0.0.1:8737
```

**桌面壳 / 打包**（需要先有 `urlbox`）：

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

**常用跑法**：局域网 `-addr :8737 -lan`；公网前面挂 nginx 并**务必设访问令牌**；DLNA 把监听改成 `0.0.0.0:<端口>`；Subsonic 客户端填 `http://<主机>:8737`。systemd / nginx 模板在 `packaging/`（nginx 对 `/media` 必须关 `proxy_buffering` 并放宽超时）。

## 配置

`~/.config/mplay/config.json`（或 `-config`），缓存 `~/.cache/mplay`（`library.json`、`lyrics/`、`subtitles/`、`covers/`、`transcode/`、`playlists.json`、`favorites.json`…），全是纯 JSON，备份/迁移搬目录即可。

| 字段 | 默认 | 含义 |
| --- | --- | --- |
| `mediaDirs` | `~/Music` 等 | 共享曲库目录 |
| `authToken` | 空 | 访问令牌，**公网必设** |
| `allowLan` | false | 允许局域网访问 |
| `language` | `en` | `en` / `zh-CN` |
| `enableLRCLIB` / `enableKugou` / `enableNeteaseSource` | true / true / false | 歌词源开关 |
| `autoCacheLyrics` / `writeSidecar` | true / true | 后台缓存歌词 / 命中后写同名 `.lrc` |
| `acoustidKey` | 空 | 开启 AcoustID 指纹刮削（需 `fpcalc`） |
| `peers` | [] | 同令牌对端 `{name,url}` |
| `dlna` / `dlnaName` | true / 空 | DLNA 开关与显示名 |
| `keepAwake` | false | macOS 防锁屏/休眠（caffeinate；屏幕常亮，接电源时合盖也不睡） |
| `aiIdentify`、`aiBaseUrl`、`aiModel`、`aiApiKey` | — | 可选 OpenAI 兼容识别 |

命令行：`-addr`、`-media`（可重复）、`-lan`、`-desktop`、`-open`、`-config`、`-cache`、`-no-scan`、`-version`。环境变量：`MPLAY_ADDR`、`MPLAY_MEDIA`（`:` 分隔）、`MPLAY_LAN`、`MPLAY_TOKEN`、`MPLAY_PEERS`、`MPLAY_NODE_NAME`、`MPLAY_JAMENDO_CLIENT_ID`、`MPLAY_OS_API_KEY`、`MPLAY_URLBOX`、`MPLAY_TRACE=1`。

## HTTP API

网页前端就是第一个客户，完整清单见 `docs/RELEASE_NOTES.md`。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/health`、`/api/version`、`/api/stats` | 健康、版本、统计 |
| GET/POST | `/api/config` | 读/写配置（密钥只回布尔） |
| GET | `/api/library?q=&kind=&filter=&sort=&limit=` | 曲库（分页、筛选） |
| POST | `/api/library/scan`、`/api/library/probe`、`/api/library/missing/clear` | 重扫、探测打不开的文件、清索引 |
| GET | `/media/{id}`、`/cover/{id}` | 媒体流（Range）、封面 |
| GET | `/api/lyric/{id}`、`/api/lyric/{id}/candidates`、`/api/remote/lyric` | 歌词与候选 |
| GET | `/api/search`、`/api/search/lyrics` | 在线搜歌、歌词片段反查 |
| GET/POST/DELETE | `/api/playlists`、`/api/favorites`、`/api/smartlists` | 列表、收藏、智能列表 |
| GET/POST | `/api/scrape/status`、`/api/track/{id}/scrape`、`/api/library/scrape` | MusicBrainz/AcoustID 刮削 |
| GET | `/api/transcode/{id}`、`/api/dlna/status` | 转码、DLNA 状态 |
| GET/POST | `/rest/{method}?f=json` | OpenSubsonic（读写） |
| GET (WS) | `/api/events?token=` | `hello`、`library-scan`、`chat-state` |

设了 `authToken` 后，`/api`、`/media`、`/cover` 接受 `X-Mplay-Token`、`?token=` 或 `mplay_token` Cookie。

## 安全

- 没有路径穿越：`{id}` 是扫描时算出的哈希，先查索引再 `os.Open`，请求串从不拼进路径；静态资源走 `go:embed` + `path.Clean`。
- 无令牌时只放行「本机直连」（对端回环、无转发头、非跨站 `Sec-Fetch-Site`），反向代理不能把公网伪装成本机。
- 写接口校验同源 `Origin` 防 CSRF；自定义音源、AI 端点、下载每次出站都校验，跳转每一跳也校验，禁止落到私有/回环/链路本地地址。
- 非本机读请求抹掉 `path`/`dir`/`configPath`。公网部署务必设令牌，且别把带 `token=` 的链接贴进聊天（nginx 日志会记完整 URL）。

## 已知限制

- **同曲「聊天」目前是状态级**：即谁在听同一首、几个人，按 P2P 广播传播（限跳 3 跳）；不含文字消息，也不做私聊。
- 能不能播看浏览器解码器：`.mkv/.avi/.wmv` 网页大多播不了（播放器会给服务端转码按钮）；网页优先 `.mp4/.webm`，桌面版可交给系统播放器。
- 在线可播源只有官方试听（Apple 30 秒）与公有领域/CC 音频（Internet Archive、Jamendo、自定义源），不提供任何第三方平台完整音源。
- 歌词片段反查依赖本地全文索引 + 网易云元数据（只给标题/歌手/主页，不含音频），网易云按 IP 频控、默认关闭。
- DLNA 只投送不实时转码；渲染器解不了原文件时用转码地址。
- AcoustID 需要 `fpcalc` 与 key，缺一只按标签刮削（`/api/scrape/status` 报 `fpcalc:false`）。
- 刮削封面来自 Cover Art Archive，图片会 307 到 `archive.org`；该域名不通时后台尝试失败即跳过，列表退回首字图标。
- Chromecast 有意不做：需要 Google Cast SDK 外部脚本（撞 `script-src 'self'`）且要求 HTTPS 发送端。

## 代码结构

`main.go` 启动/监听/信号；`internal/config` 配置；`internal/media` 扫描、标签、文件名解析、封面、Range；`internal/lyrics` 解析与歌词源；`internal/music` 在线音源；`internal/identify` 歌名识别；`internal/netguard` SSRF 校验；`internal/server` 路由与 API（`peer.go`/`chat.go` 是 P2P 与同听）；`internal/dlna` UPnP；`web/` 前端。

维护要点：页脚链接唯一来源 `site-links/links.json`（改完跑 `python3 site-links/sync.py --only mplay`，别手改 `web/footer.js`）；升版本改 `main.go` 的 `var version` 并同步 `web/index.html` 的 `?v=`；自检 `gofmt -l`、`go vet ./...`、`go test ./internal/...`、`node --check web/*.js`。
