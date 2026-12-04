# mplay · 随身影音

**简体中文** | [English](README.md)

[![ci](https://github.com/hktalent/mplay/actions/workflows/ci.yml/badge.svg)](https://github.com/hktalent/mplay/actions/workflows/ci.yml)
[![release](https://github.com/hktalent/mplay/actions/workflows/release.yml/badge.svg)](https://github.com/hktalent/mplay/actions/workflows/release.yml)
[![license](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
<img width="800"  src="https://github.com/user-attachments/assets/df8b8341-875b-4e41-a3e8-9f85d0b1d979" />

下载安装包：[Releases](https://github.com/hktalent/mplay/releases) —— macOS 通用（Intel + Apple Silicon）、Linux x64、Windows x64，解压即用。

本地优先的音视频播放器：扫描媒体目录 → 按文件名/标签自动配歌词与字幕 → 播放时逐行同步。
**同一份前端代码既是网站（m.51pwn.com），也是 macOS / Linux / Windows 桌面包（urlbox 外壳）。**

```
┌──────────────┐   HTTP(回环)    ┌─────────────────────────────┐
│ urlbox 窗口  │ ───────────────▶│  mplay 单二进制（Go）        │
│ 或浏览器     │◀──── 同一份前端 │  go:embed web/ · 零 CGO      │
└──────────────┘                 │  曲库索引 / ID3·FLAC·MP4     │
                                 │  LRC·SRT·VTT·ASS 解析        │
                                 │  LRCLIB·酷狗·网易云(可选)     │
                                 │  OpenSubtitles               │
                                 └─────────────────────────────┘
```

## 能力

**播放**
- 本地音视频：MP3/FLAC/M4A/AAC/OGG/OPUS/WAV/APE… 与 MP4/MKV/WEBM/MOV/AVI…
- HTTP Range 流式（视频拖进度条、边下边播），封面从标签里取并缓存
- 播放队列、上一/下一首、±10s、倍速、音量、全屏、迷你播放条
- **播放列表（v1.9.0）**：曲库里多选/拖拽/右键即可建列表，也能导入 macOS「音乐」或 XML/M3U，整张列表播放或从任意一首起播——详见下面「播放列表、音效与 KTV 歌词」
- **曲库列表分页**：一页 300 条，底部「加载更多」或往下滚到底会自动取下一页，几千首的曲库也能全部翻到，不会被截在前几百条
- **「重新扫描」会等扫描真正结束**：点完轮询扫描状态，结束后刷新并说明变化——发现新文件时自动切到「最近添加」，新歌直接出现在第一屏
- **访问令牌填在设置里（v1.8.3）**：实例设了令牌也不弹窗。缺令牌时页面顶部给一条提示，「去填写」直接落到「设置 → 访问与运行」；那里的「本机访问令牌」只存这台浏览器（`localStorage`），保存后所有请求自动带上，「服务端访问令牌」才是改服务器配置。
- **搜索先给曲库（v1.8.2）**：顶栏搜索的「歌曲」模式现在先列本机命中（可直接点播、可一键「在曲库中查看全部」），再列在线音源；两边都没有时才提示「没有搜到」，并给一个「重新扫描曲库」按钮。
- **当前列表与播放清单内的模糊搜索**：曲库工具条上那个小搜索框，输入即筛已经加载的这批条目（纯前端，不打服务器），支持多词乱序、也允许跳字——`周稻` 能搜到「周杰伦 · 稻香」。回车把同一个词交给服务端搜整个曲库；播放清单（更多操作 → 播放清单）里同样能搜，点某行直接跳播
- **多台机器共用一个曲库（v1.7.0）**：同令牌的 mplay 可以互指（设置 → 跨实例），列表变成几边曲库的并集——只有家里才有的歌带「家中」标签，点播放时**从有文件的那台机器取流**。对端是 `https` 就由浏览器直连（当前这台不耗带宽），只有内网 `http` 时经这台反代。对端掉线时那些行会变灰并写明原因，而不是点了没反应。
- **在线人数 + P2P 全量共享（v2.2.8）**：顶栏显示 `在线 2 台 · 2 台共享`；同令牌的实例始终共享曲库，别人能看到你有哪些歌、点一下就能放。导入列表里不在扫描目录的本地文件会自动补进曲库并固定，扫描/重启后仍在，也随 P2P 共享。快照按「歌名 + 歌手 + 文件大小 + 类型」去重，同一首歌在多台机器或扫描目录/导入路径各有一份时只显示一条；本机导入同曲也只对回原条目，不会多出一行。对端名单会**一跳扩散**：A 配了 B、B 配了 C，A 也能看到 C。
- **循环模式（v1.6.2）**：播放条与迷你条各有一个循环按钮，点一下在「列表循环 → 单曲循环 → 顺序播放」之间切换，选择按浏览器记住；快捷键 `R` 同样循环，切换后提示当前模式。单曲循环时按钮点亮并带小「1」角标，顺序播放时按钮变暗。手动上一首/下一首始终照常切歌，只有一首歌自然播完才按模式处理（顺序播放播到队尾停住、单曲循环原地重播、列表循环回到第一首）
- 音量常驻在进度条同一行（扬声器静音按钮 + 百分比），任何宽度都能调；`M` 静音、`↑/↓` 步进 5%
- 进度条上方常驻**当前歌词条**：唱到哪句随时可见（含译文），前奏/间奏与纯音乐分别给说明；切到曲库页时迷你条也用这句代替歌手名
- **最小化（迷你条）也是完整播放器**：切到曲库/搜索页后浮在底部的迷你条带滑动音量、上一首、播放/暂停、下一首，外加一条 12 根竖条的小频谱；点封面或标题回到播放页。从迷你条切歌不会把你拽回播放页。
- **音频可视化**：播放区下方一条频谱带，用 WebAudio `AnalyserNode` 读真实频谱（48 根竖条，低频占更多格子、峰值平滑衰减）；播放时封面/字号/背景光轻微呼吸。v1.9.0 起样式可切换（竖条 / 镜像 / 圆点 / 三段），分析器接在 EQ 之后，看到的就是你调过之后的声音
- 直接把本地文件拖进页面播放（不写入曲库，同名 `.lrc/.srt` 一并识别）

**歌词 / 字幕**
- 匹配优先级：同名歌词/字幕 → 文件内嵌（ID3 USLT/SYLT、FLAC、MP4）→ 本地缓存 → LRCLIB → 酷狗 → 网易云（默认关）→ 同名借词兜底 →（视频）OpenSubtitles
- 纯音乐不硬配：歌词库确认没词的（酷狗返回「纯音乐，请欣赏」）标成「无歌词，纯音乐」，不占歌词统计、不再反复重试
- 解析 LRC（含 `[offset:]`、多时间戳、增强型逐字 `<mm:ss.xx>`）、SRT、VTT、ASS/SSA
- 双语合并：同时间戳行 / 双文件语言互补 / SRT 双行 → 主行 + 译文行
- 编码识别：UTF-8 BOM / UTF-16 / 严格 UTF-8 / GB18030 兜底（中文老歌词不乱码）
- 逐字高亮、点击歌词跳转、±0.1s 手动校时、大字模式、导出 LRC、手动导入
- **统计瓦片一键连播 + 酷我爬虫（v2.1.1）**：首页四个统计瓦片（全部 / 音频 / 有歌词 / 待配歌词）各带一个 ▶，点了就把整个集合当播放队列连播。后台爬虫抓 kuwo.cn 搜索结果，把曲名/歌手/专辑/时长追加进单片上限 30MiB 的 JSONL 分片，跨重启去重；设置页可起停并查看分片与进度。
- **音量到 500% 与真正的音效链（v2.1.0）**：滑杆上限 500%，超过 100% 的增益走 WebAudio 加限制器（跨域曲目仍停在 100%）；「音效与频谱」面板集中放 EQ、LUFS、多段压缩、激励器、噪声门、立体声拓宽和频谱样式，频谱改成霓虹 canvas（光晕、倒影、峰值点），双击即可切换样式。
- **在线搜索接入网易云 / 酷狗（v3.1.0）**：顶栏搜索现在同时打网易云、酷我、酷狗三路（外加 Apple 试听 / Internet Archive / 自定义源）。每路一个 goroutine，前台只等 2.5 秒，慢源转后台补齐并写回缓存；单源结果 5 分钟内复用、并发只打一次外网；落盘缓存超过 20 分钟会先返回旧结果再后台刷新。播放走 `/api/netease/stream/<id>`、`/api/kugou/stream/<hash>` 同源代理并透传 Range，在线歌也能出频谱。只走官方搜索与外链播放，会员/付费曲目会标「可能需会员」并提示换源。
- **酷我「完整但播不了」修复（v3.2.1）**：酷我对收费曲目返回的是 11 秒「请使用酷我客户端」提示音（固定 181521 字节），换 UA 也没用。现在播前探测指纹直接判不可播，自动去网易云/酷狗找同名可播版本（响应头 `X-MPlay-Fallback` 标注来源）；完整播放过的在线音频写入 `<缓存目录>/online-audio/`，重复播放走本地 Range，不再回源。缓存不设上限、不自动清理，清理时直接删缓存目录下的 `online-audio`。
- **手机端发布：Android + HarmonyOS NEXT（v3.3.0）**：Android 装 `mplay-<版本>-android.apk` 即用——服务打包在 APK 里，自动扫手机公共目录，锁屏切后台继续放；HarmonyOS 4.x 及更早直接装同一个 APK。纯血鸿蒙（NEXT）装 `mplay-<版本>-harmony.hap`：ArkTS + WebView 客户端连电脑上的 mplay，命令行 hvigor 编译、签名、验签全流程跑通，`make hap` 一条命令出包。
- **锁屏媒体键 / OpenSubsonic / 转码 / 智能列表 / 无缝 / 在线刮削 / 桌面歌词（v3.4.1）**：接 `navigator.mediaSession`，系统媒体面板、耳机线和键盘媒体键都能播/停/上一首/下一首/拖动，带标题、歌手、专辑和 512×512 封面。第三方 Subsonic 客户端可以直接连 `GET|POST /rest/{method}`（默认 JSON，`f=xml` 出 XML，`openSubsonic:true`）——浏览、检索、封面、`stream`、`download`、`scrobble` 都有，标星、打分、列表增删改、续播队列都是可写的（v3.4.2）。浏览器解不了的音频，播放出错后会出现「转码播放」按钮，走本机 ffmpeg 实时转 MP3/AAC/Opus（并发 4，忙时 429）。智能列表存规则不存快照（14 字段、10 种操作、all/any、9 种排序），⚡ 面板里可新建/预演/编辑/播放。无缝播放提前缓冲下一首，`ended` 时直接换元素续上；交叉淡入 1–12 秒让两首叠着对拉，EQ 与空间音效会跟着接到新元素上不跳音色。在线补全标签查 MusicBrainz（可选 AcoustID 指纹），默认只查不写，点「用这条」才落盘。歌词页还能弹出独立桌面歌词小窗，边看边控制播放。
- **简单注册 + 每人自己的收藏与曲库（v3.4.0）**：没人注册时仍是单人模式（打开即听），第一个注册的人自动是管理员，之后每人一份收藏、播放列表和播放进度，互不串号。登录用 HttpOnly Cookie（`mplay_session`，45 天），前端不碰 token；除共享扫描目录外，每个账号可以再挂自己的私人目录，那部分只有本人可见——列表、搜索、`/media/{id}`、`/cover/{id}` 都拦了一道。详见下面「账号、多人共用与库管理」。
- **批量标签 / 批量重命名 / 重复检测（v3.4.0）**：曲库页右下角 🛠 打开库管理：按关键词筛出最多 500 首、勾选后一次改 `标题/歌手/专辑/专辑歌手/年份/风格/注释`（支持 `{artist}{title}…` 模板和「只补空字段」），MP3 只替换点名的那几帧、USLT 歌词与封面原样保留，FLAC 重建 Vorbis comment；批量重命名按模板改名并建子目录、同名冲突先报错、`.lrc` 跟着走；重复检测按大小+标题+时长归组并算出可省空间，清理一律移进 `<缓存>/trash/<时间戳>/`。所有写操作都能先 `dryRun` 预演。
- **手机端适配（v3.2.2）**：宽度 ≤760px 时顶栏拆成「品牌+搜索」「标签」两行，四个统计瓦片两列且数字不折行，工具栏竖排、筛选条横滑，列表行与页脚收紧，长 URL 强制断行——390px 下曲库/搜索/设置/播放四页均无横向滚动。同时移除曲库标题下那行「共 N 个音视频…」统计文案，保留可点击的统计瓦片。
- **在线搜索接入酷我（v2.0.0）**：在 iTunes / Internet Archive / 自定义音源之外多了 `kuwo.cn` 这一路，搜到的都是能直接播的完整 mp3（不是 30 秒试听）；结果里的播放地址是本机 `/api/kuwo/stream/<rid>`，点开时现解析签名直链再 302，链接过期也不影响第二天的播放
- **搜索结果永久保存、所有人共享（v2.0.0）**：搜过一次就写进 `cache/search-cache.json`，重启、换浏览器都还在；同令牌的对端会互相同步——本机现搜出的结果 best-effort 推给所有在线实例，对端只读缓存、不再打外网。缓存按「搜索链路指纹」失效：改了音源开关、Jamendo ID 或自定义音源地址才会作废旧结果
- **❤️ 收藏 / 下载 / 所在列表（v2.0.0）**：曲库行、搜索结果卡、播放页都能点 ❤️；在线歌右侧有下载按钮，落盘时补 ID3（标题/歌手/专辑/年份/封面/KUWO_RID）并立刻进曲库，已经在库里的同名同歌手会直接复用；列表图标打开「这首歌在哪些列表里」，每一行都能加入/移出，也能当场新建列表
- **KTV 模式（v1.9.0）**：单字逐个点亮，歌词带逐字时间就按真时间走
- 视频字幕压在画面上（中文主行 + 译文行），字号随窗口自适应

**搜索**
- 在线搜歌：网易云 / 酷我 / 酷狗、Apple 试听（30s 官方预览）、Internet Archive（公有领域/CC 可完整播放）、Jamendo（可选）、**自定义音源插件**（一行 JSON 接自己的接口）
- 输入一句歌词反查歌曲：本地歌词全文索引（可直接跳到那句的时间点）+ 网易云歌词检索（只要元信息）+ 歌词库名称匹配

**曲库**
- 顶部四个数字：**全部 / 音频 / 有歌词 / 待配歌词**，点一下就是筛选（口径见下面「曲库四个数字」）
- 工具条「打开本地文件夹」：本机会弹**系统目录选择框**（macOS `choose folder` / Linux zenity·kdialog / Windows FolderBrowserDialog），选中的目录自动写进 `mediaDirs` 并立即扫描；已存在的目录不会重复添加
- 没有图形会话的纯网页部署（systemd / 容器 / 远程）会自动退到浏览器目录选择：把这个文件夹里的音视频**临时**塞进播放队列，不写曲库（浏览器拿不到真实路径，不能替你去扫盘）
- 单个文件仍然可以直接拖进窗口播放，不写曲库

**页面**
- 顶栏 / 底栏 `position: fixed` 始终可见，正文与浮层用 `--header-h / --footer-h` 实时留位
- 底栏链接来自 `site-links` 单一数据源（`python3 site-links/sync.py` 生成，不手改 `web/footer.js`）
- 默认英文、可切中文（设置 → 语言），也支持 `?lang=` 链接覆盖，见下面「语言（v1.5）」
- 移动端适配：390px 宽度下顶栏分两行、播放条自动换行

## 播放列表、音效与 KTV 歌词（v1.9.0）

- **列表存在曲库里，不在浏览器里**：`GET/POST /api/playlists`，整份存成缓存目录下的一个 JSON（`playlists.json`，临时文件 + rename 原子写；文件坏了自动备份成 `.broken` 再当空库处理）。条目回去找曲库的顺序是 id → 绝对路径 → 歌名+歌手打分，所以重新扫描换了 id 之后，导入的列表照样能播；同一个 id 或同「歌名+歌手」不会重复加入。
- **导入 macOS「音乐」App**（`从「音乐」导入`）：AppleScript 只读遍历 `every user playlist`，20 秒超时。没给 macOS 自动化权限时，提示会直接点名开关位置（系统设置 → 隐私与安全性 → 自动化），并给退路：音乐 → 文件 → 资料库 → 导出资料库…，再把导出的 XML 导入。旁边还有纯 **XML / M3U** 选择器，从文件导入时列表名直接取文件名（`周杰伦.m3u` → 周杰伦），同名再导一次是覆盖，不会多出一张。
- **普通建列表**：点「新建列表」；或者在曲库里 ⌘/Ctrl 点选（Shift 连选一段），底部浮出「已选 N 首」的操作条再点「添加到播放列表」；或者把选中的歌拖到底部滑出的托盘里松手；或者右键某首歌 →「添加到播放列表…」。也可以直接把 `.m3u/.xml` 文件拖到某张列表上导入。
- **整张列表播放 / 从任意一首起播**：卡片上的播放键把列表里能播的歌按顺序排成队列；点列表里任意一行，就从那首开始，后面仍是这张列表的顺序。不在曲库里的行会划掉并跳过，不会把播放卡死。
- **每首歌的「N 人在听」**：正在播放的客户端每 15 秒 `POST /api/listen` 报一次心跳，播放页显示 `1 人在听` / `2 人在听`（英文 `1 listening`），停了或 45 秒没声音就掉回去。统计的是「正在听这首的浏览器/设备数」，不是播放次数。
- **三段 EQ（−12…+12 dB）**：低音 220 Hz 低架 / 中音 1.1 kHz 峰值 Q0.9 / 高音 4.2 kHz 高架，每段一个滑条加一个数字框（直接输 `6.5` 也行，超出会夹到 ±12 并对齐到 0.5）。播放中拖动即时生效，一个按钮全部归零；设置按浏览器保存。
- **空间音效**：`关闭（原声）`、`录音棚`（干爽近场）、`KTV`（短混响 + 拖尾回声）、`音乐厅`、`商场`、`广场`、`体育场`。脉冲响应是本地算出来的（固定种子噪声 × 指数衰减 + 三处早期反射），不下载任何采样；干湿比做平滑过渡，KTV 额外叠一条反馈延迟。
- **频谱样式**：`竖条`（默认）、`镜像`（从中间向上下长）、`圆点`、`三段`——低/中/高各一格并带文字标签，读的是同一个分析器（频段在 18% 和 62% 处切分）。
- **KTV 歌词**：歌词脚部一个 `KTV` 开关，把每行拆成单字，一个字一个字点亮——歌词带增强型 `<mm:ss.xx>` 逐字时间就按真时间走，没有就在整句的起止之间按字数均分。没唱到的字是暗的，正在唱的那个字带橙色光晕。

两个实话：EQ 与空间音效只作用于**本机实例提供的流**（同源曲库媒体）——对端 302 到别的域名的流是直连播放、不做修饰的，因为把跨域流塞进 WebAudio 会直接静音；KTV 的精度取决于歌词文件，普通 LRC 只能均匀点亮，不会真的追着歌手走。

## 语言（v1.5）

界面**默认英文**，中文作为可选语言保留，同一份前端、不需要单独构建。

- **切换**：设置 → 语言 → `English` / `简体中文`。选择存在 `localStorage`，同时写进服务端配置（`language`），换浏览器/换设备也跟着走。
- **链接覆盖**：`?lang=en` / `?lang=zh` 优先于本地选择，方便把中文或英文的入口链接发给别人。
- **配置字段**：`language` = `en`（默认）或 `zh-CN`；`POST /api/config {"language":"zh-CN"}` 可改服务端默认。
- **实现**：`web/i18n.js` 是一张以「中文原文」为 key 的短语表（691 条），英文时 `T()` 按最长短语替换；`index.html` 的静态文案在启动时由 `MPI.localizeDOM()` 统一翻译一遍。**内容不翻译**：歌名、歌手、歌词、路径原样保留，只有界面文案走词表。
- **服务器消息**：接口错误在传输上仍是中文，前端用同一张短语表转成英文，所以 toast 和空状态也是英文。

## 跨实例：两台机器一个曲库（v1.7.0）

家里那台放完整收藏，公网那台（比如 `m.51pwn.com`）只放一部分。让它们互指之后，在户外点一首只有家里才有的歌，声音直接从家里出来，什么都不用搬。

**配置**（两边都能当「中心」，默认单向，需要双向就两边都填）：

```bash
# 两台用同一枚令牌——这枚令牌本身就是信任关系
MPLAY_TOKEN='一串长口令' ./mplay -media /srv/media
# 公网那台再加上对端，一行一个 name=url
MPLAY_PEERS='家中=https://home.example.com:8737' ./mplay -media /srv/media
```
也可以在界面里填：设置 → **跨实例（同一枚访问令牌）** → 一行一个 `名称=地址` → 保存并立即刷新。`MPLAY_NODE_NAME`（或「本机名称」输入框）就是对方界面上显示的来源标签。

**点播放时到底走了哪条路**

1. 每 45 秒各自 `GET /api/peer/snapshot` 拉一遍对端曲库，用的是同一枚令牌。令牌不一致会明确报「令牌不一致」，而不是默默显示一台空曲库。
2. `/api/library` 把本地与对端合并：两边都有的歌**只出现一次**，留本地那条（按「歌名 + 歌手 + 字节数」判重，不同版本/码率不会被误合）。
3. 点只有对端才有的歌，请求 `/media/p<对端实例 ID 前 8 位>-<对端条目 ID>`：
   - 对端是 `https` → `302` 到 `https://对端/media/<id>?token=…`，浏览器直接跟那台机器打交道（Range 拖动也照常），公网这台不花带宽；
   - 对端是 `http`（典型是局域网里那台）→ 由当前这台反代，保留 Range 与 `206`，因为页面的 CSP 只允许外部 `https` 媒体源。
4. 封面、`/api/track/<id>`、歌词与歌词候选按同样的原则分流：封面走跳转，其余走反代。曲目元数据**从对端快照里取**，绝不原样转发对端的 `/api/track`——否则对端把自己当「本机直连」时返回的绝对路径就会漏给公网浏览器。
5. 对端掉线：那些行仍然在，但变灰并带 `⚠`，点它提示「「家中」当前离线，这首在本地没有副本」，而不是一个莫名其妙的播放失败。上一份快照会保留，列表不会突然空一段。

**直连不通时自动中转**：别人的歌默认让浏览器直连那台机器（https 302，本机不耗带宽）；如果浏览器播不动（证书不被信任、对端只在自建网络、WAF 拦查询串），前端会自动带 `?relay=1` 重试一次，改由当前这台服务器取流转发，并提示「已改由本机中转」。设置里的**检查对端能不能放歌**会依次验「快照拿得到吗 / 第一首取得到 1KB 吗」，断了断在哪一步直接写出来。

**故意的边界**：对端只从「配置」与「别人转告的一跳名单」来，转告来的地址只收 http/https、挡掉链路本地与 `0.0.0.0`、最多 32 台、10 分钟没再听到就淘汰，且不再转发（不会无限放大）；只做曲库并集，不做镜像（不下载、不在本地缓存别人的文件）；公网这侧不缓存对端的封面与歌词文件；对端必须设置令牌，否则按安全模型直接拒绝。

## 模糊搜索（v1.6）

两个「在手里已有的清单里搜」的入口，不必绕到在线搜索页：

- **曲库工具条搜索框**：每敲一个字就筛当前已加载的列表——纯前端过滤，不会每敲一键打一次服务器；计数写成 `显示 12 / 584`。按回车，同一个词交给服务端搜整个曲库（这时列表上方会出现 `全库搜索：… ✕` 的胶囊，点它清除）。清空输入或点输入框自带的 ✕ 即还原。
- **播放清单**：更多操作 → 播放清单，列出当前队列的全部曲目，带真实序号、时长，并高亮正在播的那首；顶部搜索框同样支持模糊搜索，点某一行就跳到那首，队列顺序不变。

匹配规则（Go 与 JS 共用一套，所以本地筛与服务端搜的结果一致）：

1. 查询按空格切词，**每个词都必须命中**——顺序随意、可以跨字段（`稻香 周杰伦` 与 `周杰伦 稻香` 等价）。
2. 单个词的命中优先级：前缀 > 连续包含 > 松散命中（字符按序出现，中间最多隔 6 个字，所以 `周稻` → `周杰伦 - 稻香`）。
3. 命中按分数排序；同分时保持你在下拉框里选的排序。

## 快速开始

### 网页 / 服务端

```bash
cd /Users/51pwn/MyWork/mplay
./scripts/build.sh                 # 产出 bin/mplay（前端已内嵌）
./bin/mplay -media ~/Music -open    # 默认 127.0.0.1:8737
```

启动后：`http://127.0.0.1:8737`。「设置」里可以加媒体目录、开关歌词源、填 OpenSubtitles key、自定义音源、访问令牌。

服务端部署（给公网用）：

```bash
./bin/mplay -addr :8737 -media /srv/media
# 或 systemd / Docker，见 packaging/
```

### 桌面

```bash
./scripts/desktop.sh               # = build + 本地起服务 + urlbox 开窗口
```

- 桌面模式只监听回环地址，端口被占用自动顺延（最多 10 个）
- urlbox 查找顺序：`MPLAY_URLBOX` → PATH → 二进制同目录 → `~/MyWork/urlbox/target/release` → `/usr/local/bin`、`/opt/homebrew/bin`
- 找不到 urlbox 会自动退回系统浏览器打开，不会启动失败
- 桌面多出三个能力：**在文件夹中显示**、**用系统播放器打开**、系统级全屏
- 桌面版支持**自更新**：启动约 20 秒后、之后每 6 小时查一次 GitHub 最新 Release，在后台下载对应平台包、校验 `SHA256SUMS`，并用下载包里的 `mplay -version` 二次确认版本后才接受。设置页「版本更新」会显示「已下载 / 可重启安装」：可以立即重启更新，也可以下次关闭 app 时静默覆盖。只换 mplay 本体，曲库/配置/缓存不动；服务端与容器版不启用，`POST /api/update` 只允许本机回环，避免远程覆盖进程。

### 三平台打包

```bash
./scripts/package.sh               # 服务端/网页版：dist/mplay-<ver>-{os}-{arch}.*（5 个目标）
./scripts/package-desktop.sh       # 桌面版：mplay + urlbox + 双击启动脚本，macOS 额外产出 MPlay.app
./scripts/package-android.sh       # 手机端：dist/mplay-<ver>-android.apk（自带服务，装完即用）
./scripts/package-harmony.sh       # 鸿蒙：dist/mplay-<ver>-harmony.hap（ArkTS 客户端，自签可验签）
make mobile                        # 上面两个手机包一起出
```

- 服务端包是**单个可执行文件**（前端已 embed），Windows 双击 `mplay.exe`，macOS/Linux `./mplay -open`
- 桌面包需要先有 `urlbox`：`MPLAY_URLBOX=/path/to/urlbox ./scripts/package-desktop.sh`
- 桌面版包结构：`bin/mplay` + `bin/urlbox` + `start-mplay.{sh,command,cmd}` + `使用说明.txt`；macOS 另有 ad-hoc 签名的 `MPlay.app`
- Android 包不需要 gradle / NDK / gomobile：Go 静态编译成 `linux/<abi>` 单文件，以 `lib/<abi>/libmplay.so` 塞进 APK，运行时从 `nativeLibraryDir` exec，Java 壳只是一个全屏 WebView。只依赖 `ANDROID_HOME` 里的 build-tools + platform，`ABIS="arm64-v8a" ./scripts/package-android.sh` 可只出 64 位包（默认 arm64 + v7a，约 7.8MB）
- HarmonyOS 4.x 及更早装上面这个 APK（系统兼容 Android 应用）；HarmonyOS NEXT 不再兼容 APK、也不允许应用执行自带的可执行文件，所以 HAP 是「ArkTS + WebView 远程客户端」，连电脑上的 mplay，功能与浏览器里一致
- HAP 不依赖 DevEco Studio：只要 OpenHarmony 5.0.0(API 12) SDK + Node + JDK，脚本自己装 hvigor（华为 npm 源）、编译、用 SDK 自带根证书现签 app 证书（证书链必须是 `leaf + root`）、签 profile、签 HAP，最后 `verify-app` 验签；`--unsigned` 只出未签名包
- HAP 签名分两档：自签（默认，装 OpenHarmony 设备/模拟器）与华为正式签名（`HARMONY_KEYSTORE` / `HARMONY_APP_CERT` / `HARMONY_PROFILE_P7B` 等环境变量，AppGallery Connect 签发，HarmonyOS NEXT 真机必须走这套）
- 脚本会按 SDK 类型自动切 target：华为 SDK（目录含 `HarmonyOS*/openharmony`）→ `runtimeOS: HarmonyOS`、`deviceTypes: ["phone","tablet"]`；OpenHarmony SDK → `runtimeOS: OpenHarmony`、`deviceTypes: ["default"]`
- 版本号每次自动注入 `AppScope/app.json5`（`3.3.0` → versionCode `30300`，与 Android 同规则）

### 自动发布（GitHub Actions）

`.github/workflows/release.yml` —— 打 tag 即自动编译三平台桌面包 + 服务端包 + Android APK + 鸿蒙 HAP 并发布 Release
（`harmony` job 缓存 OpenHarmony SDK；配好 `HARMONY_KEYSTORE_B64` 等 secrets 就出华为正式签名的真机包）：

```bash
git tag v1.0.1 && git push origin v1.0.1
```

| 产物 | 说明 |
| --- | --- |
| `mplay-desktop-<ver>-macos-universal.zip` | 内含 `MPlay.app`（mplay + urlbox 已 lipo 成通用二进制） |
| `mplay-desktop-<ver>-linux-x64.tar.gz` | `./start-mplay.sh` |
| `mplay-desktop-<ver>-windows-x64.zip` | `start-mplay.cmd` |
| `mplay-<ver>-{darwin,linux}-{amd64,arm64}.tar.gz`、`mplay-<ver>-windows-amd64.zip` | 服务端/网页版单文件 |
| `SHA256SUMS` | 校验和 |

CI 里 `urlbox` 是现场 `cargo build` 的（Linux 会装 webkit2gtk 依赖），所以三个桌面包里的窗口外壳与上游同版本。
手动触发：Actions → release → Run workflow（可填版本号、可选草稿）。

`.github/workflows/ci.yml` —— 每次 push：`gofmt` 校验、`go vet`、`go build`、前端 `node --check`、脚本 `bash -n`，再起一次服务做 HTTP 冒烟。

## 支持的环境

### 运行环境

| 形态 | 平台 | 要求 |
| --- | --- | --- |
| 服务端 / 网页版 | macOS（Intel / Apple Silicon）、Linux amd64 / arm64、Windows amd64 | **单文件、零 CGO**，不需要 Go 运行时、不需要数据库；解压即跑 |
| 桌面版 | macOS 通用包（`MPlay.app`）、Linux x64、Windows x64 | 「打开本地文件夹」用系统原生对话框：macOS `osascript`、Linux `zenity` 或 `kdialog`、Windows PowerShell；没有图形会话时前端自动退回浏览器目录选择。另需一个 `urlbox` 窗口外壳：Linux 需要系统 `webkit2gtk`（wry 依赖，Debian/Ubuntu 装 `libwebkit2gtk-4.1-0`），Windows 需要 WebView2 运行时（Win10/11 一般自带）；macOS 为 ad-hoc 签名，首次打开需右键 →「打开」 |
| 浏览器访问 | Chrome / Edge / Firefox / Safari 的现代版本 | 播放依赖内核解码：`.mkv/.avi/.wmv` 多数内核放不了，Web 模式请优先 `.mp4/.webm`；桌面版可用「用系统播放器打开」兜底 |
| Android | Android 7.0+（API 24），arm64 / armv7 | 装 APK 即用，服务在进程内跑，自动扫 `Music/Download/Movies/Podcasts/Recordings`；首次启动要授权「所有文件访问」才读得到 `.lrc` |
| HarmonyOS | 4.x 及更早（兼容 APK）/ NEXT 5.0+（HAP，API 12） | 4.x 直接装 APK；NEXT 装 `dist/mplay-<版本>-harmony.hap`，作为远程客户端连电脑上的 mplay（自签包需换华为签名才能在真机安装） |
| 手机浏览器 | 手机浏览器访问同一地址 | 390px 宽度下顶栏分两行、播放条自动换行；`-lan` 或反向代理暴露后用 `MPLAY_TOKEN` 保护 |

### 构建环境（自己编译时）

- **Go 1.26+**（`go.mod` 已声明 `go 1.26.0`），`CGO_ENABLED=0` 交叉编译；`./scripts/build.sh` 一条命令出当前平台二进制。
- 打包脚本：`bash` + `zip`/`tar`；桌面版还要 **Rust 工具链**（`cargo build --release` 编 `urlbox`）。
- 前端零构建：`web/` 是原生 HTML/CSS/JS，靠 `go:embed` 打进二进制；CI 只跑 `node --check` 做语法校验（Node 20+）。
- 维护页脚需要 `python3`（`site-links/sync.py`）。

### 网络与隐私

- 歌词匹配需要访问 `lrclib.net`、`songsearch.kugou.com` / `krcs.kugou.com` / `lyrics.kugou.com`；都走系统代理（`HTTP(S)_PROXY` 环境变量生效）。**完全断网也能用**：同名歌词、内嵌歌词、已缓存歌词、已判定结论都在本地。
- 不上传音频：默认只有歌名/歌手/时长/文件名离开本机；`aiUploadAudio` 打开后，仅在你手动点单曲识别时上传前 6 MB 片段。
- 数据只落在本机：配置 `~/.config/mplay/config.json`，缓存 `~/.cache/mplay`（`lyrics/`、`subtitles/`、`covers/`、`library.json`），没有云端账号、没有遥测。

## 常用参数与环境变量

| 参数 | 说明 |
| --- | --- |
| `-addr` | 监听地址，`127.0.0.1:8737` 或 `:8737` |
| `-media` | 媒体目录，可重复 |
| `-desktop` | 桌面模式（只绑回环 + 拉 urlbox） |
| `-open` | 启动后用系统浏览器打开 |
| `-lan` | 允许局域网访问 |
| `-config` / `-cache` | 配置文件 / 缓存目录 |
| `-no-scan` | 启动时先不扫描 |
| `-version` | 打印版本 |

环境变量：`MPLAY_ADDR`、`MPLAY_MEDIA`（多个用 `:` 分隔）、`MPLAY_LAN`、`MPLAY_JAMENDO_CLIENT_ID`、`MPLAY_OS_API_KEY`、`MPLAY_TOKEN`、`MPLAY_URLBOX`、`MPLAY_TRACE=1`（调试日志）。

配置文件：`~/.config/mplay/config.json`；缓存：`~/.cache/mplay`（`lyrics/`、`subtitles/`、`covers/`、`library.json`）。

歌词相关配置项：

| 字段 | 默认 | 说明 |
| --- | --- | --- |
| `enableLRCLIB` | true | LRCLIB 源开关（设置页「歌词与字幕」） |
| `enableKugou` | true | 酷狗源开关（华语网络歌手/翻唱覆盖最好） |
| `enableNeteaseSource` | false | 网易云源开关（本机 IP 易被 405 限流，默认关） |
| `language` | `en` | 界面语言：`en` 或 `zh-CN` |
| `autoCacheLyrics` | true | 扫描后自动后台补歌词 |
| `writeSidecar` | true | 命中后把歌词写成同名 `.lrc`，只在文件不存在时写，绝不覆盖已有歌词 |

## HTTP API（前端就是它的第一个客户）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET/POST | `/api/auth/status`、`/api/auth/{register,login,logout,password}` | 账号：状态（`multiUser/userCount/allowRegister`）、注册（首个自动管理员）、登录（种 `mplay_session`）、登出、改密码 |
| GET/POST/DELETE | `/api/auth/users[/{id}]` | 管理员查看 / 禁用、启用（`POST {id}`）/ 删除账号（`DELETE {id}`，最后一个管理员不能删） |
| GET | `/api/me` | 当前账号信息（`loginRequired` 表示该接口需要登录） |
| GET/POST/DELETE | `/api/me/roots` | 我的私有目录：列出 / 添加 `{dir}` / 移除 `{dir}` |
| GET | `/api/me/recent?limit=&unfinished=1` | 最近播放（可按「还没播完」筛，带 `percent`） |
| GET/POST/DELETE | `/api/me/progress[/{id}]` | 读取 / 上报 `{pos,dur,played}` / 清掉某首进度 |
| POST | `/api/library/tags` | 批量改标签 `{ids,patch,dryRun,onlyEmpty}`；`patch` 值可为模板；M4A/MP4 返回不支持 |
| POST | `/api/library/rename` | 批量重命名 `{ids,pattern,dryRun}`，`dryRun` 缺省 `true` |
| GET | `/api/library/duplicates` | 重复检测：分组、建议保留项、可回收体积（`reclaim`） |
| POST | `/api/library/trash` | 把 `{ids}` 移入 `<缓存>/trash/<时间戳>/`（含同名 `.lrc`），不物理删除 |
| GET/POST | `/rest/{method}[.view\|.api]?f=json` | OpenSubsonic 兼容层（`ping`/`getArtists`/`getAlbumList2`/`search3`/`stream`/`download`/`getCoverArt`/`scrobble` 等）；去掉 `f=json` 即 XML |
| GET/POST | `/rest/star`、`/rest/unstar` | 标星/取消标星（`id`/`albumId`/`artistId` 可重复，与网页端 ❤️ 同一份数据） |
| GET/POST | `/rest/setRating?id=&rating=0..5` | 打分，0 表示取消（`ratings.json`，每账号一份） |
| GET/POST | `/rest/createPlaylist`、`/rest/updatePlaylist`、`/rest/deletePlaylist` | 建列表（`name`+`songId[]`，带 `playlistId` 即更新）/ 改名、按索引删、追加 / 删除 |
| GET/POST | `/rest/savePlayQueue`、`/rest/getPlayQueue` | 续播队列：整份覆盖存（`id[]`+`current`+`position`），拉回来接着放 |
| GET/POST | `/api/auth/subsonic` | 设定/清除当前账号的 Subsonic 专用密码（AES-GCM 存盘），用于 `t`+`s` 令牌认证 |
| GET | `/api/transcode/status` | ffmpeg 探测结果：`available/path/formats/maxLive/cacheFiles/cacheBytes/cacheLimit/range` |
| GET | `/api/transcode/{id}?format=mp3\|aac\|opus&br=&ss=` | 转码流（并发 4，忙时 429，`ss` 秒级快速定位）；结果按 `id+size+mtime+format+br` 落盘缓存，命中支持 Range |
| GET | `/api/dlna/status` | DLNA 状态：`enabled/description/base`，只监听回环时给 `reason` |
| GET | `/dlna/desc.xml`、`/dlna/state` | UPnP 设备描述；当前被哪些控制点投送、放的是什么 |
| GET/POST | `/api/smartlists` | 智能列表：列出（带 `count/total`）/ 新建 `{name,match,sort,limit,reverse,rules[]}` |
| GET/POST/DELETE | `/api/smartlists/{id}` | 详情（`?preview=0` 不跑规则）/ 改名或整体替换 / 删除 |
| GET | `/api/scrape/status` | 刮削可用性：`musicbrainz/fpcalc/acoustid` |
| POST | `/api/track/{id}/scrape` | 单曲刮削 `{mode:tags\|fingerprint\|auto,apply,pick}`；`apply` 默认 false，只查不写 |
| POST | `/api/library/scrape` | 批量 `{ids?\|limit?,onlyMissing,apply}`，单次上限 10 首 |
| GET | `/api/health`、`/api/version` | 健康检查、版本 |
| GET/POST | `/api/config` | 配置读写（密钥只回布尔） |
| GET | `/api/library?q=&kind=&filter=&sort=&limit=` | 曲库，`filter=lyric|nolyric|pending|instrumental`，`kind=audio|video`；条目里的 `noLyric` 表示「确认没有歌词（纯音乐）」 |
| POST | `/api/library/scan` | 重新扫描 |
| GET/POST | `/api/chat` | 同曲聊天状态：`GET ?track=&cid=` 返回 `{trackId,count,self}`；`POST {trackId,cid,active}` 开关并经 `/api/events` 广播 `chat-state` |
| GET (WS) | `/api/events?token=` | WebSocket：`hello`、`library-scan`、`chat-state` |
| POST | `/api/track/{id}/identify` | 单曲识别歌名（body `apply/audio/fetchLyrics`） |
| POST | `/api/library/identify` | 批量识别未匹配曲目（body `limit/onlyMissing/apply`） |
| POST | `/api/ai/check` | 探测 AI 端点是否可用 |
| GET | `/api/track/{id}`、`/api/stats` | 单曲详情、统计（`total/audio/video/audioWithLyric/withLyric/noLyric/pending/bytes`） |
| GET | `/api/lyric/{id}?force=1&pick=` | 取歌词（按优先级自动解析）；纯音乐返回 `{doc:{instrumental:true,note:"无歌词，纯音乐",cues:[]}}` |
| POST | `/api/lyric/{id}?ext=.lrc` | 原始文本导入（body 为纯文本） |
| GET | `/api/lyric/{id}/candidates` | LRCLIB 候选列表 |
| GET | `/api/remote/lyric?track=&artist=&album=&duration=&pick=` | 在线歌词（不依赖本地曲目） |
| GET | `/api/search?q=&limit=` | 在线搜歌 |
| GET | `/api/search/lyrics?q=` | 歌词片段反查（local / remote / library） |
| GET | `/api/sources` | 当前音源及启用状态 |
| GET/POST | `/api/playlists` | 列表 / 新建列表（body `{name,ids?,tracks?}`） |
| GET/POST/DELETE | `/api/playlists/{id}` | 详情（每条带 `playable`）/ 改名或整体替换 / 删除 |
| POST/DELETE | `/api/playlists/{id}/tracks[/{track}]` | 追加曲目 / 移除一首 |
| POST | `/api/playlists/{id}/move` | 排序（`{track,dir}` 传 -1 上移、+1 下移） |
| POST | `/api/playlists/import` | `{kind:"music"\|"xml"\|"m3u",content?,name?}` → `{ok,playlists,names,skipped}` |
| POST | `/api/listen` | 心跳 `{id,cid,stop?}` → `{count,total}`，就是「N 人在听」 |
| GET | `/api/listeners` | 当前每首歌的在听人数 |
| POST | `/api/pick/folder` | 弹系统目录选择框，返回 `{ok,path}`（或 `{ok:false,cancelled:true}`）；只对本机访问开放 |
| POST | `/api/open` | `{"id":..,"action":"reveal"|"player"}`（仅桌面） |
| GET | `/media/{id}`、`/cover/{id}` | 媒体流（Range）、封面 |

设置 `authToken` 后，`/api`、`/media`、`/cover` 都要求 `X-Mplay-Token` 头、`?token=` 或 `mplay_token` Cookie。

**没设令牌时（v1.4.1 起）**：只有「本机直连」放行，经反向代理或公网进来的请求一律 `403`。判据是请求来源而不是监听地址：对端必须是回环、且没有任何转发头（`X-Forwarded-For`/`X-Real-IP`/`Forwarded`…）、且浏览器没标 `Sec-Fetch-Site: cross-site`。原因很实在——监听 `127.0.0.1` 再挂 HTTPS 反代对外时，`RemoteAddr` 永远是 `127.0.0.1`，只按监听地址判断等于把公网当本机。详见下面「安全模型」。

## 账号、多人共用与库管理（v3.4.0）

**三种身份，按顺序降级**：设了 `authToken` 就只认令牌；没人注册就是单人模式（本机直连可写）；有人注册就进入多用户模式，写接口接受「登录会话 / 本机直连 / 访问令牌」任一。

| 需求 | 做法 |
| --- | --- |
| 新建第一个账号 | 页面右下角 👤 → 「注册」。第一个注册者是管理员 |
| 每人各自的收藏/列表 | 直接点 ❤️ / 建列表即可，自动挂到当前账号 |
| 挂自己的目录 | 👤 面板 → 「我的目录」填绝对路径；只有本人可见 |
| 接着上次听 | 播放页自动续播；👤 面板的「最近播放」也能点回去 |
| 批量整理 | 右下角 🛠 → 载入（最多 500 首）→ 勾选 → 预演 → 写入 |
| 清理重复 | 🛠 → 「检测重复」→ 每组标「建议保留」→ 「其余移到回收站」 |

**多用户下谁看不到什么**

- 不登录也能听共享目录里的歌（同一个屋檐下没必要人人登录），但收藏/列表/进度一律返回空 + `loginRequired:true`。
- 私有目录里的条目对匿名和其他账号完全不可见，`/media/{id}`、`/cover/{id}` 也按账号校验，猜 ID 拉不到。
- 老版本攒下的收藏/列表在第一个账号注册时自动认领给它。

**改标签的安全边界**：只写 MP3（ID3v2.3）和 FLAC（Vorbis comment）。MP3 走合并写入，只替换点名的帧，歌词帧（USLT/SYLT）和封面帧（APIC）保留；FLAC 重建元数据块后流式重写音频数据。M4A/MP4/APE/OGG 明确返回「不支持写标签」，不会写坏文件。所有写操作先 `dryRun` 看结果，`onlyEmpty` 可以只填空字段。

## 智能识别歌名（本地规则 + 可选 AI）

资源站下来的文件经常叫 `01. 某站 - 歌手 - 歌名 [320k].mp3`，甚至是 `abc1234.mp3`，标签也没有。识别流程分三段，**越往后越贵，所以按顺序短路**：

1. **本地候选**：内嵌标签 → 文件名（正序 + 反序 + 去括号/去后缀）→ 已有歌词第一句。零成本、离线可用。
2. **歌词库校验**：拿候选去 LRCLIB 搜，按「歌名 0.62 / 歌手 0.23 / 时长 0.15」加权打分，≥0.62 才算命中，直接把**歌词库确认过的歌名**写回曲库（这一步不需要 AI）。
3. **AI 兜底**：只有前两步都没把握（未命中或置信 <0.8）才问模型。模型返回的答案**仍要过一遍歌词库校验**：
   - 批量识别（`POST /api/library/identify`）只写回「校验通过」的结果，没把握的条目在响应里给候选建议，不落库；
   - 单曲识别（`POST /api/track/{id}/identify`）校验通过或模型置信 ≥0.75 才写回，否则返回 `apply:false` 并提示「结果没把握，未写回：最接近 …」，避免用噪声覆盖原来的文件名线索。

### 配置（设置页 →「AI 元数据识别（可选）」）

| 字段 | 说明 |
| --- | --- |
| `aiIdentify` | 总开关。关闭时只用本地规则 + 歌词库，功能照常可用 |
| `aiBaseUrl` | OpenAI 兼容端点，如豆包方舟 `https://ark.cn-beijing.volces.com/api/v3`、`https://api.openai.com/v1`，自建 vLLM/Ollama 同样填 `/v1` |
| `aiModel` | 模型/推理接入点 ID，如 `doubao-seed-1-6` |
| `aiApiKey` | 密钥（保存后接口只回 `aiConfigured` 布尔，不回明文） |
| `aiUploadAudio` | 允许把音频片段发给模型。默认关闭；打开后只在**单曲手动点「识别」**时上传，批量识别永远只发文本 |

- 界面入口：曲库工具条「识别未匹配」（批量，默认只处理缺歌名/歌手的音频，单次上限 20 条、总时长 90 秒）；播放器歌词工具条「识别」（单曲，可带上音频片段）；设置页「测试连通」。
- 音频上传细节：只取文件前 6 MB，`m4a/mp4` 按 `mp4` 传、其余按扩展名传，走 `input_audio`（base64），失败自动降级为纯文本识别。
- 隐私边界：不开 `aiUploadAudio` 时，只有文件名、时长和歌词前几行会离开本机；开了也只在你手动点单曲识别时上传片段。
- 不开 AI 完全能用：本地规则 + LRCLIB 校验这条路没有任何外部模型参与。

## 歌词源与多候选匹配（v1.3）

歌词匹配分三层：**文件名/标签清洗 → 多候选裁决 → 多歌词源兜底**。原则没变——宁可这首没词，也不给错词。

### 三个歌词源（按顺序、可单独关闭）

| 源 | 默认 | 说明 |
| --- | --- | --- |
| LRCLIB | 开 | 全球社区库，欧美 / 主流华语覆盖最好，带时间轴；`/api/search` 查、`/api/get` 兜精确匹配 |
| 酷狗 | 开 | 华语网络歌手、翻唱、民乐最全，取歌词走「搜索 → 歌词候选 → 下载 base64 LRC」；频控 900ms |
| 网易云 | **关** | 接口能用但按 IP 限流，实测密集请求后持续 405「操作频繁」，冷却也不恢复，所以默认关闭、代码保留（`enableNeteaseSource`） |

同名借词兜底排在最后：只用歌名搜，要求 `歌名 ≥0.92`，且（`艺人 ≥0.45` 或 时长差 ≤3s）才借，避免「无问」民乐被配成毛不易的词。

### 怎么用

- 设置页 →「歌词与字幕」卡片：`enableLRCLIB`、`enableKugou`、`enableNeteaseSource` 三个开关，保存即生效，同时同步到后台缓存 worker。
- 配置文件直改：`~/.config/mplay/config.json` 里同名三个布尔字段。
- 接口：`GET /api/config` 读当前状态，`POST /api/config` 传 `{"enableKugou":false}` 之类做局部更新；`GET /api/sources` 可看当前音源状态。

### 匹配细节（都是真实曲库上踩出来的）

1. **清理**（`internal/media/guess.go`）：去扩展名、站点前缀、括号噪音（码率 / 格式 / 清晰度 / `live` / `remix` / 完整版 / 伴奏 / 倍音质 / 母带 / 杜比 / 试音 / 发烧 / DJ版 / 抖音 / 快手 / 站点名…），括号外裸噪音 token 也剥；`01.` 序号支持 1~4 位、`037刘至佳`（序号粘汉字）与 `067LBI利比`（序号+字母+汉字）都拆得动，`9420-麦小兜` 的 9420 保留；裸 `-` 只在「有一侧是中日韩文字，或两侧都是多词」时拆（`All Night-少女时代` 拆、`Taylor-Swift` 不拆）。
2. **标签不可全信**：资源站批量转码常把标签写脏（`Love Story-Taylor` / `Swift`、`kuwo` / `kuwo`、`8.潇湘水云`、`2、相思（live）`、`artist=小高网分享xgw5.com`）。现在标签值先过站点词过滤 + `CleanName` 清洗，然后**只作第一顺位候选**，文件名候选继续排在后面一起让歌词库裁决。
3. **版本后缀不算另一首歌**：比对前用 `coreTitle` 剥掉 `(Live)`/`(DJ版)`/`(女版)`/`(古琴名曲)`/`(翻奏)` 这类括号附件，`做你的爱人` 与 `做你的爱人 (DJ 慢摇版)` 才不会被当成两首，再由时长把错版本挡掉（实测选到 285s 原版，而不是 194s 慢摇版）。
4. **艺人写法归一**：`normArtistToken` 抹掉括号和 `003` 这类序号前缀，并把 `& / , 、 ; | x vs feat ft with -` 全当分隔符取最高分——`003L（桃籽）` 能与酷狗的 `L（桃籽）、周林枫、三楠` 对上。
5. **双门槛 + 反序歧义**：命中要过 `歌名 ≥0.75`、`艺人 ≥0.55`；候选里同时存在 A/B 与 B/A 时，**非首选朝向且只有单条记录支持的不认**（社区里只有一个上传，不足以证明谁是谁）；反序脏条目直接丢弃。
6. **省请求**：候选上限 4 条、批内 3 并发、全局并发 6、LRCLIB 600ms 节流、单请求超时 15s；搜到 1 条才补一次关键词搜索，0 条不补。
7. **回填**：确认过的写法只写进曲库索引（`metaSource=lrclib`），**不动音频和标签**。

### 实测（584 首真实曲库）

| 口径 | 结果 |
| --- | --- |
| 有歌词 | 498 / 584（85.3%） |
| 纯音乐（标记为无歌词） | 48 条 |
| 剔除纯音乐/音效/超短片段后 | 498 / 511（97.5%） |
| 表面命中（把纯音乐占位也算上，v1.3 前的口径） | 546 / 584（93.5%） |

遗留的 38 条：纯音乐/民乐/音效 19 条、超短或无标签片段 6 条、两库都确实没有的翻唱 13 条。

早期用 28 条极脏文件名单独测过一轮：**27/28 命中规范记录**（歌名相似度全 1.00），原先 4 条「命中但命中错条目」全部纠正；唯一未命中是 LRCLIB 限流所致，单曲复测可命中。

## 纯音乐：标记，不是硬配

歌词库对乐器曲常常返回一段“歌词”，内容其实是 `纯音乐，请欣赏`。这类占位文本以前会被当成命中，界面上出现一行假歌词、统计也虚高。

现在的处理：

- **识别**：先剥掉 LRC 时间标签与 `[ti:]/[total:]/[qq:]` 元信息，再判断是否命中 `纯音乐+欣赏`、`纯音乐`、`暂无歌词`/`无歌词` 等固定说法；真歌词里出现“纯音乐”三个字不会误判（有测试用例锁）。
- **落盘**：`<缓存>/lyrics/<id>.nolyric.json`（`reason=instrumental`、`note=无歌词，纯音乐`），并删掉对应的假歌词缓存。
- **曲库**：条目多出 `noLyric` 字段（与 `lyricSource` 互斥，**不算有歌词**），列表角标显示「无歌词，纯音乐」，详情页直接说明而不是「没找到歌词」。
- **不再反复问**：待缓存列表跳过这类条目——顺带解决了以前「永久 miss 每轮无限重跑」的问题。
- **老数据自动迁移**：启动时扫一遍缓存，把已经存下来的占位歌词转成结论（实测一次修正 48 条）。

想推翻某条结论：删掉 `<缓存>/lyrics/<id>.nolyric.json`，再用 `GET /api/lyric/{id}?force=1` 强制重新匹配。



## 曲库四个数字与播放器界面（v1.4）

| 数字 | 口径 | 点它就是 |
| --- | --- | --- |
| 全部 | 曲库里的音视频总数 | 不过滤 |
| 音频 | `kind=audio` 的条数 | `kind=audio` |
| 有歌词 | 音频里有歌词的条数（纯音乐结论不算有词） | `filter=lyric` |
| 待配歌词 | 音频里既没歌词、也还没判成纯音乐的条数 | `filter=pending` |

`GET /api/stats` 与 `/api/library` 返回的 `stats` 里是这些字段：`total / audio / video / audioWithLyric / withLyric / noLyric / pending / bytes`。其中 `withLyric` 是「含视频字幕」的总数，`audioWithLyric` 只算音频，界面上的「有歌词」用的是后者。
工具条还有两个补充筛选：`纯音乐` = `filter=instrumental`（有 `noLyric` 结论的），`全部缺词` = `filter=nolyric`（没有 `lyricSource` 的，包含纯音乐）。

**播放器**

- **音量常驻**：滑杆和进度条在同一行，右边依次是静音按钮与百分比数字，`M` 静音、`↑/↓` 每次 5%，双击滑杆回 80%。窄到 390px 也不隐藏，只把滑杆收窄到 88px、隐藏百分比文字。
- **当前歌词条**：进度条上方固定一行，显示当前唱到的歌词与译文；前奏/间奏显示 `♪ 前奏 / 间奏…`，纯音乐显示结论，没歌词显示「没有歌词」。切到曲库页时，迷你播放条也用这句代替歌手名。
- **最小化（迷你条）**：离开播放页时浮在底部，可调音量、上一首/播放/下一首，带 12 根竖条的小频谱（与播放页共用同一份频谱数据，不额外分析）；从迷你条切歌不会跳回播放页。窄到 390px 仍保留全套按钮，只把频谱隐掉、滑杆收窄。
- **同曲聊天状态（v2.2.3）**：播放页气泡按钮 / 曲库行 `💬 N 人在聊`；点开后打开 `chat.51pwn.com/?cnId=<曲目 ID 或歌名>&atRd=true&stChat=1`，并通过 WebSocket 把「这首歌有人开了聊天」实时告知同一实例里正在听这首的其他人。状态只跟当前这首，15 秒心跳、60 秒过期，切歌或关页即清。
- **自动监测（v2.2.3）**：曲库页头显示「自动监测 · N 个目录」，后端启动即监听媒体目录，增删改约 1 秒内自动刷新列表，不需要手动点「重新扫描」。
- **音效即时保存（v2.2.3）**：音效与频谱面板取消「完成」按钮，任何滑杆/开关改动立即生效并写入浏览器 `localStorage`，关闭面板（× / Esc）不会丢设置。
- **频谱配色修复（v2.2.4）**：音效与频谱面板的配色下拉补上 `change` 监听，琥珀 / 荧光绿 / 电光蓝 / 冷白选中即作用于频谱，并与设置页、`localStorage` 同步。
- **三套外观主题（v2.2.8）**：设置 → 外观主题提供「琥珀夜色 / 深海蓝 / 晨雾白」，全部配色走 CSS token，点击即时生效，选择存进 `localStorage`（`mplay.theme`），刷新后保持。
- **各页摘要吸顶（v2.2.7）**：列表的「共 N 张列表 · M 首」、收藏的「共 N 首…」、搜索的标题 / 类型切换 / 试听说明、单张列表与设置页标题，都会在滚动内容时固定在顶栏下方。
- **曲库页头吸顶（v2.2.6）**：标题、统计卡、筛选与「对端 xxx 在线 · n 首 · 未共享」状态行合并为一个吸顶块，滚动长曲库时始终可见。
- **播放页多级路径（v2.2.6）**：播放页顶部显示可点击的 `曲库 › 列表 › 当前列表 › 歌曲` 路径，并提供「← 返回上一级」直接回到进入播放页前的列表；来源会随断点会话保存，刷新后仍可返回。
- **同曲聊天跨机器广播（v2.2.5）**：同一首歌的聊天人数在 P2P 对端之间合并显示。每台实例按来源保存远端人数，每 15 秒重报一次本地人数、75 秒未续期自动过期；`POST /api/peer/chat` 最多转发 3 跳，A→B→C 也能看到同一批听众且不会重复计数。
- **设置页瀑布分栏（v2.2.5）**：11 张设置卡片改为放进当前最短的一列（按宽度 3 / 2 / 1 列），不再按整行最高卡片对齐，短卡片下方不会留下大片空白，也不会出现 CSS 多列左右高度差过大的问题。
- **界面立体光影（v2.2.4）**：顶栏/底栏、卡片、歌词侧栏、播放条与弹窗增加顶部高光、底部暗边和更深投影；统计卡、曲库行与按钮悬停会上浮，带暖色轮廓光和跟随鼠标的柔光。
- **音频可视化（v2.2.0）**：封面背景层 13 种频谱（霓虹 / 示波器 / LED 峰值 / 瀑布 / 雷达 / VU 指针表 / 李萨如 / 涟漪 / 双音箱 / 竖条 / 镜像 / 圆点 / 三段），四色荧光可选；播放条下方叠加真实音频波形，已播段橙色高亮。真实频谱来自 WebAudio `AnalyserNode`；为了不牺牲播放兼容性，**不把主播放元素绑进 WebAudio**（跨域音源绑进去会被静音），而是用一只隐藏 `<audio>` 拉同一路流单独分析、输出增益 0（听不到第二次声音）。所以本地曲库是真实频谱，跨域在线音源 / 不支持 WebAudio / 连续 5 秒拿不到信号时自动退回装饰动画（节奏仍跟播放/暂停走）。视频播放时这条带子隐藏。刷新页面会从上次的队列、曲目与断点继续播放；新增「双音箱（一拖二）」样式，左右纸盆随低频节奏上下运动；v2.2.2 又加了 VU 指针表、李萨如与涟漪。曲库现在由 fsnotify 监听，增删文件约 1 秒内自动刷新列表，无需手动点扫描；未变化文件的增量扫描实测 3ms。

## 音量 500%、霓虹频谱与真正的 DSP 链（v2.1.0）

- **音量 0–500%**：超过 100% 时媒体元素钉在 1，超出部分走 WebAudio 增益节点，链路末端有限制器，声音更大但不会削波；跨域 / 对端曲目接不了 WebAudio，最高 100%。
- **音效与频谱面板**：播放页 EQ 按钮弹出全局面板——实时 LUFS、主音量、三段 EQ、超采样 / 响度 / 多段压缩 / 噪声门开关、激励器与拓宽强度、混响空间、频谱样式；频谱上双击循环切换十三种样式；v2.2.0 另加平坦 / 人声 / 低音 / 空气感 / 夜间五组 EQ 预设。
- **DSP 链，升采样优先且默认开**：48kHz 音频上下文 + 4× 过采样激励器 → EQ → 三段压缩（250 / 2500 Hz 分频）→ 谐波激励器 → 噪声门 → mid/side 立体声拓宽 → 混响 → 响度归一化（目标 -16 LUFS，最多 ±12dB）→ 用户增益 → 限制器；响度每 120ms 做一次近似 BS.1770 K 加权测量。
- **霓虹频谱**：canvas 渲染，DPR 缩放、拖尾衰减、发光渐变竖条、峰值点、地平线倒影、上升光点、随响度呼吸的光晕与横向扫描光带；暂停时以 30fps 保持低幅度呼吸，不会变成空框。

## 酷我音源、搜索永久缓存与收藏（v2.0.0）

这一版解决的是「搜过的结果要能留下来、要能给别的设备用、要能把想要的歌真正存下来」。

### 酷我（kuwo.cn）音源
- 搜索走 `search.kuwo.cn/r.s`（返回单引号伪 JSON，自带一个宽松解析器，`Guns N' Roses` 这类名字不会截断）。
- 直链走 `antiserver.kuwo.cn/anti.s`，返回纯文本 mp3 地址；只在进程里缓存 30 分钟（签名约 1 小时过期），**搜索结果里存的是 `/api/kuwo/stream/<rid>`**，所以删掉缓存、换台机器、第二天再播都不会拿到失效链接。
- 只接受搜索返回的纯数字 `rid`（`KuwoRID` 只放行数字，兼作 SSRF 第一道门）；不开放任意 rid 探测。
- 设置里 `sw-kuwo` 可单独开关，关掉后不再出现在结果里，并让搜索缓存整体作废。

### 搜索结果永久保存 + 共享
- `<cacheDir>/search-cache.json`：按规范化 query（小写、空白折叠）为 key，不按 limit 存；上限 400 条按时间淘汰，原子写（临时文件 + rename），0600 改成 0644 以便同机其它实例读取。
- 失效靠指纹而不是时间：`music.CacheStamp` = 前缀 `mplay-search-3` + 各音源开关 + Jamendo ID + 自定义音源地址/字段 的 sha1 前 8 位。**只有改搜索链路才作废**。
- 三层命中：本机缓存 → 对端 `/api/search/shared`（只读缓存、6 秒超时、取结果最多的那台）→ 现搜。
- 现搜成功后异步 `POST /api/search/shared` 推给所有在线对端，每台都留一份，离线了也还在；推送失败不影响本机响应。

### ❤️ / 下载 / 所在列表
- 收藏存 `<cacheDir>/favorites.json`（`Item` 带 Path/Stream/Page，重启可读回；坏文件改名 `.bad` 不阻塞启动）。`GET/POST/DELETE /api/favorites[/{id}]`，响应按当前状态补 `mode`、`stream`、`cover`、`inLibrary`、`online`。
- 下载 `POST /api/download`：`kind=kuwo` 现解析直链，`kind=url` 走 `netguard.CheckURL`（拒内网/环回）；**每一跳 302 都过 netguard**，防止公网地址跳内网。400MB / 5 分钟上限，先写临时文件、字节嗅探 + Content-Type 双判据，落盘后补 ID3v2.3（TIT2/TPE1/TALB/TYER/COMM/APIC/TXXX:KUWO_RID/KUWO_URL/MPLAY_SOURCE），封面 ≤4MB 并嗅探 jpeg/png/webp，最后 `Lib.AddFile` 立即进索引。
- 同名同歌手已经在曲库（且文件还在）时直接复用，不再下第二份；落盘用 `link` 而不是 `rename`，并发下载同名歌不会互相覆盖。
- 所在列表 `GET /api/playlists/by-track/{id}` 返回**全部**列表并标 `in`；弹层每行点一下就是加入/移出，还能当场新建列表。在线歌在列表里只存 `kuwo:<rid>`，播放时现解析。

## 后台自动缓存歌词

扫描完不再需要你一首首点开播放器才会拉歌词：

- 曲库扫描成功 → 自动开始后台缓存（`Library.OnScanned` 挂钩）；服务启动时也会先跑一轮；设置里改了开关同样立即触发。
- **异步、限并发**：独立 worker（4 并发 + LRCLIB 600ms / 酷狗 900ms 节流、429/503 退避重试），单曲超时 120s，走的是和播放同一条解析链路，不占播放请求、不影响听歌。
- **只补缺的**：仅处理音频条目里「没有歌词、没有内嵌字幕、缓存未命中、也没判定过是纯音乐」的，其余跳过。
- **边缓边显示**：每首命中立刻回填曲库（歌词角标 + 时长/歌名纠正），曲库工具条角标是**圆环 + 百分比 + `3/12`**，鼠标悬停看命中/未找到/跳过的完整口径；跑完显示绿色环与命中率，4 秒后收起。
- **失败会重试，但不是无限重试**：限流或网络失败留在待办里，下一轮（15 秒一次心跳）自动接着做；歌词库确认「纯音乐/无歌词」的直接出结论并移出待办。

| 配置 / 接口 | 说明 |
| --- | --- |
| `autoCacheLyrics` | 默认 **true**。设置页 →「歌词自动缓存」开关 |
| `enableKugou` / `enableNeteaseSource` | 酷狗默认 **true**、网易云默认 **false**；设置页 →「歌词与字幕」里两个开关 |
| `GET /api/cache/status` | `{enabled,lrclib,kugou,pending,audio,withLyric,progress:{running,total,done,hit,miss,skipped,...}}`；`skipped` = 已判定纯音乐/无歌词 |
| `POST /api/cache/run` | 立即缓存缺歌词的曲目；已在跑返回 `{already:true,pending}`，无需可缓则返回 `hint` |

## 安全模型（v1.4.1）

被人当面问过一句：「从互联网打开 m.51pwn.com，会不会读到我这台 Mac 上的非音频文件？」就按这个问题把边界重新收了一遍，结论和措施都写在下面，能复现的都留了验证方法。

**先说结论：读不到任意文件，但有几处真实可利用的越权面，已全部堵上。**

- **目录穿透：不存在。** `/media/{id}`、`/cover/{id}`、`/api/lyric/{id}` 的 `{id}` 都是扫描时算出的曲目哈希，先用 `Lib.Get(id)` 命中索引条目，再 `os.Open(entry.Path)`；请求里的字符串从不拼进文件路径。静态资源走 `go:embed` + `path.Clean` + 拒绝 `..`。实测 `--path-as-is` 打 `/media/../../../../etc/passwd` 之类：`mux` 先 307 归一到 `/etc/passwd`，落到静态处理器后 404，**没有任何文件内容返回**。歌词上传的 `ext` 参数只参与解析，落盘固定是 `<cache>/lyrics/<id>.json`。
- **扫描只认音视频扩展名。** `WalkDir` 里只有 `audioExts`/`videoExts` 会进索引（`.mp3 .flac .m4a … .mp4 .mkv …`），其余文件连条目都不产生，所以「曲库里多出一条」这条路也读不到 `.txt`/`.json`/密钥文件。同名 sidecar 只读 `.lrc/.srt/.vtt/.ass` 这类字幕歌词文件。
- **真正的风险是「改配置」而不是「穿透」。** 老版本没令牌 + 反代的情况下，任何人都能 `POST /api/config` 把 `mediaDirs` 改到 `/Users/<你>` 甚至 `/`，触发重扫后整盘音视频入库、再逐个 `/media/{id}` 下载（可能含私人录音、家庭视频）；`/api/library`、`/api/track`、`/api/config` 还会顺手交出绝对路径、配置路径、曲库清单。现在：公网/反代默认 403，非本机直连的响应里 `path`/`dir`/`configPath` 一律清空，`mediaDirs` 只回目录名。
- **SSRF 已堵。** 自定义音源的 `searchUrl` 与 AI 端点都是「服务端主动出站」，旧版可以指向 `127.0.0.1` 上任意端口，错误串还会带响应体前 256 字节（等于一个读取原语，实测 `ssrf: HTTP 404 404 page not found` 就是内网接口的原文）。现在写入配置时校验、请求前再校验一次：只允许 `http/https`，解析出的地址落在内网/环回/链路本地/`169.254.169.254` 就拒绝。
- **GUI 动作按请求来源判定。** 「打开文件夹」弹窗、「用系统播放器打开」以前只判 `Cfg.Addr` 是不是回环——反代场景下等于对全世界开放。现在必须请求本身来自本机直连。
- **CSRF。** 写方法要求 `Origin` 与本站一致；第三方网页借浏览器 POST 本机接口会被 403。
- **健康检查不再泄漏路径。** `/api/health` 对外开放（监控用），原来返回 `roots` 的绝对路径，现在只返回数量。

还有两条**仍然建议照做**的运维习惯：公网部署一定设 `authToken`（`MPLAY_TOKEN` 或设置页）；令牌是 URL 里的 `?token=` 时，注意别把带令牌的链接贴到聊天里（虽然页面已设 `Referrer-Policy: no-referrer`，上游 nginx 的 access log 仍会记下完整 URL）。

## 部署到 m.51pwn.com

```bash
./scripts/build.sh
sudo install -Dm755 bin/mplay /usr/local/bin/mplay
sudo useradd -r -s /sbin/nologin mplay
sudo mkdir -p /srv/media /srv/mplay/cache && sudo chown -R mplay:mplay /srv/mplay
sudo cp packaging/mplay.service /etc/systemd/system/ && sudo systemctl enable --now mplay
sudo cp packaging/nginx-m.51pwn.com.conf /etc/nginx/conf.d/m.51pwn.com.conf && sudo nginx -s reload
```

- Nginx 已关 `proxy_buffering` 并对 `/media` 放宽超时，拖动进度条不受影响
- 公网暴露建议同时设置 `MPLAY_TOKEN`（写进 `/etc/mplay/env`）
- 容器：`docker build -f packaging/Dockerfile -t mplay . && docker run -p 8737:8737 -v ~/Music:/media mplay`

## 维护

- **页脚**：唯一数据源是 `../site-links/links.json`，改完跑 `python3 ../site-links/sync.py --only mplay`；`web/footer.js` 是生成物，不要手改，`web/index.html` 里的 `?v=` 会被自动同步。
- **代码结构**：
  - `main.go` 启动/监听/信号；`webembed.go` 内嵌前端
  - `internal/config` 配置与环境变量；`internal/media` 扫描、标签、文件名解析、封面、Range
  - `internal/lyrics` LRC/SRT/VTT/ASS 解析、编码、LRCLIB / 酷狗 / 网易云三源、纯音乐结论、字幕库、片段索引
  - `internal/music` 在线音源聚合、网易云歌词检索、自定义音源
  - `internal/identify` 歌名识别：本地候选生成 + LRCLIB 打分校验 + OpenAI 兼容客户端
  - `internal/server` 路由与 API；`internal/desktop` urlbox/浏览器/系统播放器
  - `web/` 前端：`index.html` 结构、`style.css` 固定头尾与播放器、`lyrics.js` 解析+同步、`player.js` 播放引擎、`app.js` 路由与业务

## 已知限制（实测得出的，不是猜测）

- 浏览器内核不支持 `.mkv/.avi/.wmv` 等容器时会解码失败；界面会提示并给出「用系统播放器打开」（桌面模式），Web 模式下只能换 `.mp4/.webm`。
- 在线搜歌的**可播放**来源只有两类：30 秒官方试听（Apple）与公有领域/CC 音频（Internet Archive、Jamendo、自定义音源）。项目不内置任何第三方音乐平台的音频地址。
- LRCLIB 只能按歌名/歌手匹配（实测不搜歌词正文），所以「歌词片段反查」靠**本地全文索引 + 网易云元信息检索**，网易云命中只给歌名/歌手/主页，不给音频。
- 歌词片段索引只覆盖**本地曲库**（含已缓存的远端歌词）；纯在线试听拉到的新歌词不会进索引。
- Internet Archive 的搜索接口在国内偶发超时（8s），失败会在结果里提示「部分音源失败」。
- 歌词覆盖面受歌词库本身限制：584 首真实曲库里仍有 38 首没词，其中 19 首是纯音乐/民乐/音效、6 首是超短或无标签片段、13 首两库都没有对应版本（多为翻唱/网络歌手）。网易云源默认关闭，需要时可在设置里打开（可能被 IP 限流）。

## 已验证

- 真实曲库实测（584 首来自资源站的脏文件，标签与文件名都不干净）：有歌词 **498/584（85.3%）**，纯音乐占位 **48 条**全部标成「无歌词，纯音乐」，剔除纯音乐/音效/超短片段后 **498/511（97.5%）**；抽检 `做你的爱人`（285s 原版）、`相思`（红豆生南国…）、`晚风作酒` 内容均与原曲一致，未出现乱配
- 纯音乐判定与迁移：启动实测一次性修正 48 条历史占位缓存；`GET /api/lyric` 对纯音乐 0.03s 返回结论、不再打网络；待缓存数量从 48 降到 38，不再无限重跑
- 曲库：2 音频 + 1 视频，歌词 3 条，`cueCount` 正确
- 晴天（同名词幕）8 行同步；Blank Space（LRCLIB）82 行；视频 SRT 双语（中文主行 + 英文译文）
- Range：`206 Partial Content` + 正确 `Content-Range`
- 歌词片段 `故事的小黄花` → 本地命中「晴天 @0.5s」，网易云返回 10 条并带命中歌词行
- 播放器页面：歌词逐行高亮随进度滚动、视频字幕压在画面上、顶栏/底栏始终可见
- 歌名识别（假 AI 端点 + 真 LRCLIB 实测）：`abc1234.mp3` 经 AI 给出「夜空中最亮的星 - 逃跑计划」，再被 LRCLIB 校验为 0.99 写回并拉到 33 行同步歌词；AI 只说「测试歌曲/测试歌手」(0.55) 时单曲识别返回 `apply:false`、批量只给建议不落库；未配置 AI 时功能退化为纯本地候选，不报错
- 设置页：填 base/model/key → 保存 → 「测试连通」回显模型名，`/api/config` 只回 `aiConfigured` 布尔
