## v3.4.26 · 修老 Safari 全屏时钟「跑一会就消失」

- 现象：Safari 16.6.1 上翻页时钟进真全屏后正常，**放一段时间**（几十秒到几分钟）秒位、年月日、星期、农历等图层一起没了。
- 病因判断：v3.4.24 把这几层文字改成画在 canvas 上（因为 top layer 里 DOM 文字不重绘）。但 Safari 16 的 top layer 里，**canvas 的合成层跑久了会被系统回收或停止更新**；同时 `.mpfc` 里的数字卡也是 DOM，同样会被冻住。所以不是布局问题，是这一整层不再被系统合成。
- 修法一：加 8 秒一次的「重画布心跳」`hardRefresh()`——重新分配 canvas 尺寸、重设 transform，并给 `.mpfc` 容器也交替换一次 `translateZ(0)` / `translateZ(0) scale(1.0001)`，强制 Safari 重建合成层，然后立刻 `tick(true)` + 重画文字。
- 修法二：加 1 秒看门狗——若「上一次绘制超过 1.6 秒」（rAF 被全屏节流或停掉），自己 `tick(true) + redraw()`，时钟不会因为动画帧停摆而冻在某一秒。
- 修法三：全屏时隐藏 DOM 文字的写法从 `visibility:hidden` 换成 `color:transparent !important`（含子元素）。老 Safari 对隐藏层偶尔给出 0 高的 `getBoundingClientRect`，那样 `paintText` 会直接 return，canvas 文字就永远不画了。
- 修法四：`paintText` 加备用布局——量不到 DOM 高度时按 `--u` 估算字号与纵向位置照样画；`paintBg` 不再复用缓存过的 gradient（canvas 尺寸重置后老 Safari 会画不出），并 try/catch 兜住；`setVisible(true)` 时补一次 `hardRefresh()`。
- 实测（WebKit 1280×800 真全屏，45 秒、跨 5 次心跳）：秒位持续翻页，`2026年12月14日 星期一` 与 `农历 冬月初六 · 距离 平安夜 还有 10 天` 全程可见，`pageerror` 0；非全屏形态不变。
- 版本 3.4.26，前端 `?v=20261214g`，SW `mplay-shell-v82`。

## v3.4.25 · 修全屏频谱：自动切歌后画面停住 / 变黑

- 病因（确定的那一条）：频谱的绘制循环 `step()` 开头是 `if (!playing || mode !== 'real') return;`。一旦走「装饰模式」——跨域音源、`AudioContext` 建不起来、或者隐藏音轨连续 5 秒取不到数据被 `toFake()`——rAF 链就断在那里，之后再没有任何人调用插件的 `draw()`；而 `start()` 的装饰分支**自己也不启动 loop**。自动切歌正好会走这条路径：`ended → next → load → reset`（取消 rAF）→ 新歌 `playstate(true) → start()`，一旦新歌进装饰分支，画面就冻在 `reset` 清空后的那一帧，看起来就是「频谱坏了 / 没显示」。
- 修法一：`loop` 拆成「真实频谱」与「装饰频谱」两路，装饰模式也每帧驱动插件（用时间驱动的一组低频假数据 + 合成波形），不再 return 断链；`start()` 的三个分支（音效链分析器 / 隐藏音轨 / 装饰）都保证接上 loop。
- 修法二：隐藏音轨取频谱改成「换源 → 等可播 → play() → 失败退避重试 3 次（350/700/1050ms）→ 仍失败转装饰动画」，并对 `play()` 返回非 Promise 的老实现用 `paused` 轮询兜底。自动切歌没有用户手势、Safari 拒掉 `resume()` 时不会再静默失败。
- 修法三：加 `AudioContext` 唤醒——全局一次性监听 `pointerdown/touchstart/keydown`，上下文被挂起时 resume，还在装饰模式就重启一次真实频谱（800ms 节流，避免连点重复建链）；运行中每 ~90 帧检查隐藏音轨是否被系统暂停，暂停就重新拉起。
- 修法四：切歌后补 `resize()`（0/60/260/700ms 四次），全屏里 `#viz` 刚重排完时 canvas 不再沿用上一首的尺寸；`reset()` 清掉上一首的静默计数与重试状态，避免新歌一开播就被判「没信号」。
- 兜底打点：走装饰分支或隐藏音轨彻底失败时写一条 `viz-fallback:*` 里程碑到 `client-errors.log`，真机再出问题时可以直接看出是「跨域 / 无分析器」还是「分析器被拒」。
- 实测（WebKit 1280×800，真全屏 `fullscreenElement=stage`）：点「下一首」连切两首、以及 `#video` 派发 `ended` 触发自动切歌，三种走法下频谱像素签名持续变化、隐藏音轨 `paused:false` 且在推进、`pageerror` 为 0；另外把隐藏音轨的 `play()` 强制改成 reject（模拟老 Safari 拒绝）后，画面改由装饰动画接管但仍然持续动，不再黑屏。正式实例 8737 复验同样通过。
- 版本 3.4.25，前端 `?v=20261214f`，SW `mplay-shell-v81`。

## v3.4.24 · 老 Safari 全屏时钟：年月日 / 星期 / 农历不再消失

- 病因：Safari 16.x 进入真全屏（top layer）后，`.mpfc` 里这几层**静态 DOM 文字经常不再重绘**——位置、字号、颜色、可见性全对，`getBoundingClientRect` 也在屏内，就是不画出来；只剩间隔一秒更新一次的翻页数字卡还在动。于是全屏看着就是「只剩时分秒，年月日 / 星期 / 农历 / 节假日全没了」。
- 试过但无效的：换父层、给文字单独合成层（`translateZ(0)` / `will-change`）、一次性 CSS 动画抖动、原地重写 innerHTML——都能让内容闪现一帧，随后又变回空白。
- 最终修法：全屏时这几层的文字改由**每帧重绘的 canvas** 直接绘制（`paintText`），DOM 层 `visibility:hidden` 让位。文字内容仍取自 DOM 的 `textContent`，位置按 DOM 的实际布局算（`getBoundingClientRect` 差值），所以纵向排布、字号和原来一致；超宽时用 `fillText` 的 `maxWidth` 自动压缩，不会顶出屏幕。
- 同时加固尺寸计算：`resize()` 先取 `innerWidth/innerHeight` 作为上限，`clientWidth/Height` 缺失或大于视口（全屏过渡期会读到中间值甚至比视口还大）就按视口算，算出的字号再按视口封一次顶；`fullscreenchange` 后 0 / 60 / 140 / 320 / 700ms 各重测一次，等过渡结束再定稿。
- 全屏容器兜底：`#stage:fullscreen .mpfc` 四边显式 `top/left/right/bottom:0` + `width/height:100%`（老引擎对 top layer 里的 `inset` 解析不稳），`.mpfc-inner` 补 `max-height:100%`，`justify-content` 追加 `safe center`（内容超高时靠上，不裁顶）。
- 深色底改由 `.mpfc` 的 CSS 渐变承担，避免全屏后出现「背景丢失、白字压在浅灰上」的观感问题。
- 实测（Playwright WebKit，真全屏 `fullscreenElement=stage`）：1440×900、1366×768、1280×800、1024×768 四档全屏下，6 位数字、年月日 + 星期、农历 + 节假日倒计时全部落在视口内且可见，`pageerror` 为 0；退出全屏后 DOM 文字恢复显示、无残留状态。
- 版本 3.4.24，前端 `?v=20261214e`，SW `mplay-shell-v80`。

## v3.4.23 · 本地照片 / 本地视频只给局域网

- 新增网络边界：照片相册（`/api/photos/config|list|file`）与本地视频（`/api/viz/videos|video`）只接受「本机或同一局域网直连」，其余一律 403 并返回 `localNetworkOnly: true`。
- 判据不是监听地址：经 m.51pwn.com / Cloudflare 隧道 / nginx 转发进来的请求，`RemoteAddr` 都是 127.0.0.1，只看它等于没判。改用代理头 + 对端 IP 双重确认——只要出现 `CF-Connecting-IP`、`X-Forwarded-For`、`X-Real-IP`、`Forwarded` 等任一代理头就判定为「从外面转进来的」，直接拒绝；对端必须是回环或私网（含 192.168/10/172.16、Tailscale 100.64）。
- 公网访客既看不到照片目录名（原本会原样返回绝对路径），也拿不到任何一张图、任何一段本地视频。
- 局域网设备（平板、电视、另一台电脑）照常可用；写操作（选目录）在局域网直连时不需要访问令牌。
- 前端同步：公网域名下打开照片幻灯时显示「本地相册只在本机或同一局域网里可见，照片不会外发」，而不是干巴巴的 HTTP 403；本地视频插件同理。
- 测试：`netguard` 新增 12 条来源判定用例（回环 / 各私网段 / 公网 / 各类代理头）；`server` 新增照片与视频接口在公网与反代下必须 403、局域网写操作必须放行的用例。
- 版本 3.4.23，前端 `?v=20261214d`，SW `mplay-shell-v79`。

## v3.4.22 · 修「照片幻灯」选目录卡片点不动

- 病因：通用舞台样式 `.art .viz.art-viz` 是 `pointer-events:none`（频谱只是画布，不需要点），照片插件没把它恢复，卡片上的按钮/输入框全部落在透明层里，看着有、点不到；同时舞台双击监听在捕获阶段，连点两下按钮会直接跳全屏。
- 修法三条：`.stage.viz-photos-on .art .viz.art-viz` 补 `pointer-events:auto`；`#photos-ui` 容器保持 `pointer-events:none`、只让 `.pv-card` 收事件（空画面双击仍能进全屏）；舞台双击处理遇到 `[data-vf-ui]` 直接放行，插件内的按钮不再触发全屏手势。
- 顺带把 `#photos-ui` 与 canvas 的 `inset:0` 拆成 `top/left/right/bottom`，老 Safari（iOS 12）不认识 `inset`。
- 验证：桌面 Chrome 1600×1000 点「选择文件夹…」（接口走 mock）→ 保存目录、卡片消失、照片开始播放；双击卡片不进全屏。模拟 iOS 12 触屏同样点得动、零 pageerror。
- 版本 3.4.22，前端 `?v=20261214c`，SW `mplay-shell-v78`。

## v3.4.21 · 新频谱：照片幻灯（本地相册）

- 频谱下拉框新增「相册」分组：**照片幻灯 · 本地相册**。读取本机照片目录，全屏播放相册，当数码相框用。
- 服务端新增四个接口（`internal/server/photos.go`）：`GET/POST /api/photos/config` 读写目录（存缓存目录 `photos.json`）、`GET /api/photos/list` 列图（递归 3 层、最多 1500 张、按修改时间倒序）、`GET /api/photos/file?p=` 回读图片。白名单 jpg/jpeg/png/webp/gif/bmp/avif，单张 ≤64MB；回读时 `filepath.Rel` 校验，`../` 穿越与符号链接一律 404（实测 `p=../../etc/passwd` → 404）。
- 选目录：桌面版点「选择文件夹」直接调系统对话框（复用 `/api/pick/folder`）；没有图形界面或远程访问时，粘贴绝对路径保存即可。
- 画法：单 canvas 2D，照片按 cover 布局铺满，逐张 Ken Burns 慢推（4%–9% 缩放 + 轻微平移，方向随机），每张停 8 秒。
- 六种转场随机轮换：淡入、横推、缩放推进、14 条百叶窗、圆形遮罩扩散、故障切片位移（含色彩分离残影）。
- 叠加层：中央径向暗角 + 底部渐变保证读字，底部 48 段频谱随音乐律动（取不到真实频谱时换成缓慢装饰波），底鼓时顶部一道冷光呼吸；右下角淡显示文件名。
- 暂停时停 rAF，改 180ms 定时器继续翻片——当相框挂着不会卡住，也不至于持续满帧耗电。
- 全屏：沿用双击进全屏；照片模式全屏时加 `vf-photos`，歌词层让位，只留画面与退出/音量提示。
- 实测：Chrome 1600×1000 与 WebKit 1280×800 正常翻片（8 秒后文件名变化）、真全屏 `fullscreenElement=stage`；模拟 iOS 12（删 PointerEvent/ResizeObserver/structuredClone + iPad UA 1024×768）触摸双击进全屏、768px 铺满，均零 pageerror。
- 版本 3.4.21，前端 `?v=20261214b`，SW `mplay-shell-v77`。

## v3.4.20 · 全屏频谱：上下键 / 滚轮调音量

- 频谱全屏（真全屏或 CSS 兜底全屏）时，`↑ / ↓` 与滚轮、触控板上下滑动都能调音量，步进 10%（触控板小 delta 走 5%）。监听挂在 `document` 捕获阶段，插件自己 `stopPropagation` 也拦不住；只有全屏态才 `preventDefault`，非全屏滚轮照常滚页面。
- 真全屏下页面上的 toast 不可见，音量读数改成挂在舞台内的轻量 HUD（右下角「音量 120%」，0.9 秒淡出）。
- 全屏底部提示补上「上下键 / 滚轮调音量」。
- 实测：Chrome 1440×900 真全屏（`fullscreenElement=stage`）滚轮 6 格 100%→160%，回落 10 格到 60%，`↑↑`→120%、`↓↓`→100%；WebKit 1280×800 真全屏滚轮 4 格 140%、`↓` 130%，Esc 正常退出；零 pageerror。
- 版本 3.4.20，前端 `?v=20261214a`，SW `mplay-shell-v76`。

## v3.4.19 · iPad 触摸屏：双击进 / 退时钟全屏

- **为什么 iPad 双击没反应**：手势层全挂在 Pointer Events（`pointerdown/move/up`）上，而 iOS 12 的 Safari 根本没有 Pointer Events（13 才有），所以双击全屏、单击暂停、左右滑动调音量在 iPad 上一个都收不到。现在没有 `window.PointerEvent` 时改挂 `touchstart/touchmove/touchend/touchcancel`，把 `Touch` 包成同样的对象喂给同一套手势逻辑，命中按钮 / 进度条 / 播放条时不拦截默认行为。
- **全屏铺不满**：`body.viz-focus #stage` 原来用 `inset: 0`（Safari 12 不认）加 `height: 62vh` 的老兜底，改成逐边 `top/left/right/bottom: 0` + `height: 100vh` + `max-height: none`，老机器上也真正铺到四边。
- **全屏里歌词压表盘**：时钟插件全屏时给 `body` 加 `vf-clock`，把歌词层与底部提示藏掉，表盘独占整屏。
- **全屏里双击退不出来**：舞台命中区被上层图层吃掉（`elementFromPoint` 落到 `<html>`），舞台 `pointer-events` 变成 `none`。显式给 `body.viz-focus #stage` 和全屏壳层 `pointer-events: auto`，壳层里的文字不接事件。
- 实测（模拟 iOS 12：删掉 PointerEvent/ResizeObserver/structuredClone + iPad UA 1024×768）：双击进入全屏（`vf-clock viz-focus`、舞台 768px 满屏）、时钟继续走秒、再次双击退出（回到 398px、`body` 只剩 `view-player`），零 pageerror；Chrome 桌面端 `requestFullscreen` 真全屏进出同样正常。
- 版本 3.4.19，前端 `?v=20261213p`，SW `mplay-shell-v75`。

## v3.4.14 · 修翻页时钟真全屏后不走秒（Safari 16）

- **现象**：桌面 / Web 版双击进真·全屏（`requestFullscreen`）后，翻页时钟的时分秒冻在进全屏那一刻；退出全屏立刻跳回正确时间。
- **原因**：全屏后浏览器重建合成层，Safari 会把这个阶段的后台计时器降频甚至停摆；时钟只靠 `setInterval` 一个定时源，一旦被节流就整块停住。
- **修法一（双定时源）**：`draw()` 由播放器每帧调用，里面检查「距上次校时超过 850ms」就补一次 tick。setInterval 活着走 setInterval，rAF 活着走 rAF，两个都停才真的不动。实测把页面里 10 个 `setInterval` 全部 `clearInterval` 后，全屏表盘照样从 20:24:11 走到 20:24:14。
- **修法二（合成层）**：进出全屏时监听 `fullscreenchange` / `webkitfullscreenchange`，重新量尺寸并强制刷一帧；全屏下把 `border-radius`、卡片 `backface-visibility`、画布 `mix-blend-mode` 这些「容易锁层」的属性拆掉，视觉只差屏幕边缘。
- 版本 3.4.14，前端 `?v=20261213i`，SW `mplay-shell-v70`。

## v3.4.13 · 修老 iPad（iOS 12 / Safari 12）打不开、放不了

- **根因**：打包目标一直是 `es2020`，产物里带着可选链 `?.` 和空值合并 `??`。Safari 12 的 JavaScriptCore 一遇到这两个语法就整体 SyntaxError，`app.bundle.js` 一行都不执行 —— 页面只剩骨架、点什么都放不出声。
- 打包脚本改为 `--target=es2020` 加 `--supported:optional-chain=false --supported:nullish-coalescing=false --supported:logical-assignment=false`：只把这三样降级成 `== null` / 三元写法，其余语法不动，不为了老机器把整包压到 ES5。产物用 ES2018 解析器复验通过。
- 内联补丁（bundle 之前跑，纯 ES5）给缺 API 的环境补上 `ResizeObserver`（定时器轮询尺寸）、`requestIdleCallback`、`structuredClone`、`Promise.prototype.finally`，同时给 `html` 打 `mp-legacy` 标记。
- `mp-legacy` 下补了一批「缺了就塌成一条线」的尺寸：舞台最小高度、音频舞台按视口比例兜高度、封面/缩略图最小高度；毛玻璃没有 `-webkit-` 前缀就失效，直接换实底，避免整块透明。
- 老环境没有 Fullscreen API：双击频谱走 CSS 铺满（`viz-focus`），返回键 / Esc / 关闭按钮都能退出；并把「两个 API 都不存在」提前短路，不再每次点击都抛一次异常。
- 实测（模拟 iOS 12：删掉上述 API + iPad UA）：曲库 11 行正常渲染、点击行播放到 5 秒、翻页时钟 `20:06:02` 与农历节假日正常、零 pageerror。真机仍需验证。
- 版本 3.4.13，前端 `?v=20261213g`，SW `mplay-shell-v68`。

## v3.4.12 · 新频谱：翻页时钟（农历 / 节假日）

- 新增频谱插件「翻页时钟 · 农历 / 节假日」，频谱下拉框「时钟」分组第一个：24 小时制 `HH:MM:SS`，每个数字位一块翻页卡，秒跳时上下半页翻过去。
- 日期行：`2026年12月13日 星期日`；农历行：`农历 冬月初五 · 距离 平安夜 还有 11 天`，当天有节日时额外标「今日 XX」，法定假日再标「（法定假日）」。
- 农历走 `Intl.DateTimeFormat('zh-CN-u-ca-chinese')`，含闰月与大小月，不额外塞几十 KB 的历表；取不到时显示「农历 不可用」而不是空白。
- 节日来源两套并查：公历固定节日（元旦 / 劳动节 / 国庆 / 圣诞…）+ 农历节日（春节 / 元宵 / 端午 / 七夕 / 中秋 / 重阳 / 腊八 / 小年 / 除夕），清明按太阳年近似公式算到 4 月 4–6 日。除夕靠「明天是正月初一」判定，不依赖月份天数表。
- 倒计时向后搜 120 天内最近的节日，给平板当钟时有点盼头。
- 背景是一层极淡的频谱辉光 + 底部对称短条，随响度与底鼓轻轻呼吸；不遮挡读数。
- 钟点由插件自己用 `setInterval` 走（频谱暂停时不冻结时间），背景频谱仍由播放器 `draw()` 驱动，暂停即静止。
- 平板友好：字号按容器宽高实时取小值，划转横竖屏、进出全屏都会重算；第一次触摸时尝试申请 Wake Lock 让屏幕别睡。
- 版本 3.4.12，前端 `?v=20261213e`，SW `mplay-shell-v66`；Chrome 与 WebKit 16.4（≈Safari 16.6）实测零 pageerror，农历/节日/倒计时与时间同步正确。

## v3.4.11 · 老 Safari 播放：错误自动上报 + 静音兜底

- 新增浏览器错误上报：`POST /api/client-error`（匿名、单 IP 10 次/分、全局 120 次/分、body 限 16KB），落盘到缓存目录 `client-errors.log`（超 4MB 轮转），同时写一行到 `prod.log`。老设备上再出问题，不用开控制台也能知道原因。
- 上报脚本写在 `index.html` 的 `<head>` 里、纯 ES5、不依赖 bundle：bundle 语法不兼容或加载失败时它仍然能跑，并把红条显示在页面顶部（带关闭按钮）。
- 三个里程碑 `html → bundle → ready` 会各报一次，用来判断卡在哪一步：只有 `html` 说明 app.bundle.js 没执行（语法/加载问题），有 `bundle` 没 `ready` 说明初始化中途抛错。
- 播放失败与音效链失败都会带上下文上报（曲名、音源、`MediaError.code`、`networkState/readyState`），服务端日志能直接复盘。
- **修老 Safari 静音**：`AudioContext` 在旧系统上常停在 `suspended` / `interrupted`。元素一旦被 `createMediaElementSource` 接管，就会变成「进度条在走、一点声音没有、还不报错」。现在只把元素接进 `running` 的链路；`statechange` 变非 running 立刻摘出直通，恢复后再挂回；另加 1.5s 看门狗兜底。宁可少 EQ，也不能没声音。
- 直通时 >100% 音量按 100% 处理并给一次提示，不再「设了 150% 却更小声」。
- `init` 外层补 `try/catch`：初始化同步抛错会留里程碑和堆栈，不再是「页面空着、点了没反应」。
- 版本 3.4.11，前端 `?v=20261213b`，SW `mplay-shell-v63`。

## v3.4.10 · 老 Safari（16.x）无法播放 / 脚本错误

- 根因：`syncVizHit()` 定义在 `connectEvents()` 内部，`setVizStyle()` 却在另一个作用域调用它 → 每次切频谱样式都抛 `ReferenceError`。Chromium 只把它记成一条未处理的 Promise rejection，Safari 16.x 会直接当脚本错误报出来，并连带打断这次初始化链（表现为点歌没反应、播放不动）。
- `syncVizHit()` 提到顶层，`setVizStyle()` 的收尾链补 `catch`，单个界面动作出错不再拖垮整条初始化。
- 新增全局错误兜底：未处理的 rejection / 脚本异常会记到 `window.MP_LAST_ERROR`，并在页面上最多提示一次「脚本出错：…」，不用再开控制台才知道原因。
- CSP `img-src` 放行 `http:`：酷狗等音源只给 http 封面，本机 http 访问时不再一路 CSP 红字（https 页面仍按混合内容规则拦）。
- 版本 3.4.10，前端 `?v=20261213a`，SW `mplay-shell-v62`；用 WebKit 16.4（≈Safari 16.6）实测：库/列表/收藏/搜索/发现/设置、切 6 种频谱、播放与切歌，零 pageerror。

## v3.4.9 · 收藏里的在线歌刷新/换设备后照样能播

- 以前只有曲库歌和酷我歌在收藏响应里带播放地址，网易云 / 酷狗 / 歌曲宝 / 自定义音源的收藏只回 id，刷新一次或换台机器登录就变成「有歌、没地址」，点了没声音
- 新增统一的「引用 → 播放地址」换算：`kuwo:` / `netease:` / `kugou:` / `gequbao:` 一律换成服务端解析路径（签名现取现用，不把会过期的直链存下来）；其余音源沿用收藏时存下的直链
- 播放列表详情同样改用这套换算，之前只有酷我一种在线歌能播
- 版本 3.4.9，前端 `?v=20261208gw`，SW `mplay-shell-v61`

## v3.4.7 列表默认列表视图 · 曲库每页 11 首

## v3.4.8 · 全屏频谱改回真·浏览器全屏（web / 桌面）

- 双击频谱重新走 `#stage.requestFullscreen()`，进的是真正的浏览器全屏（地址栏、标签栏全没），不是「铺满当前窗口」的假全屏
- 全屏请求放在手势最前面，和 18:48 那个正确版本一致；被拒绝才退回 CSS 铺满
- iframe 型频谱（solar / 水族箱 / 银河等）把歌词层整层搬进同源子框架，真全屏下歌词仍然压在画面之上（Chrome 会把这个 iframe 提成合成层，父文档 z-index 压不住）
- Esc / ✕ 按钮 / 双击画面 / 系统返回键 / 浏览器退出全屏事件，五条路都能退出；iframe 内部也绑了 Esc 与双击
- 版本 3.4.8，前端 `?v=20261208gv`，SW `mplay-shell-v60`


- **所有歌曲列表默认「列表视图」**：曲库、搜索结果、榜单、收藏、播放列表都吃同一个 `data-song-view` 开关，默认值从区块改成列表；之前存过「区块」的老浏览器会一次性迁移到列表（之后仍可手动切回区块，选择照旧记住）。
- **曲库分页 20 → 11**：首屏只拉 11 首，后续滚动到底继续每次 11 首，少拉文件元数据（路径、大小、mtime、封面哈希这些字段最占带宽），首屏也更快。

## v3.4.6 手机手势（对齐 QQ 音乐听歌页）

- **右侧按住上滑 / 下滑 = 音量**：右半边屏幕竖向拖动，整屏高度约 ±50% 音量，实时浮出 HUD 显示百分比；松手音量留在原地。
- **左侧竖向拖动 = 亮度（仅视频）**：手机改不了系统亮度，这里压一层黑幕模拟，结果记在 `localStorage`；纯音频时左边也是音量（音频调亮度只会让人以为屏幕坏了）。
- **横向拖动 = 拖进度**：整屏宽度约 ±180 秒，HUD 显示目标时间，松手才真正 seek（拖动过程不打断解码）。
- **单击 = 播放/暂停**，**双击 = 全屏频谱**（保留原逻辑，280ms 内第二下算双击，不会先暂停再全屏）。
- **退出全屏终于有入口**：右上角常驻「✕ 退出」按钮；手机系统返回键也能退（进全屏时压了一格 history，`popstate` 接住）；键盘 Esc、双击画面照旧。
- 细节：`#stage` 与 `.viz-hit` 改 `touch-action:none`，竖滑不会连带滚页面，也不会触发双击缩放；手势只认 `pointerType !== 'mouse'`，桌面鼠标行为完全不变；按键控件（播放条、输入框）上的触摸不参与手势。首次进播放页弹一次手势说明。

## v3.4.6 手机端全屏频谱有出口了

- **问题**：手机上双击画面进全屏频谱后没有退出方式——提示里写的 `Ctrl+Shift+I`、`Esc` 都是键盘操作，手机一个都用不了；`#viz-focus` 那层是 `pointer-events:none`（故意让手势穿透给频谱插件），所以「再双击退出」在手机上经常收不到。
- **改法**：
  - 全屏层右上角加常驻「✕ 退出」按钮（44px 触控尺寸、避开刘海 `safe-area-inset`），点一下就还原；
  - 自己判触摸双击：同一位置 320ms 内点两下就进/退全屏，不再依赖浏览器是否合成 `dblclick`；同时给 `.viz-hit` / 全屏舞台加 `touch-action: manipulation`，双击不再被浏览器缩放吃掉；两条路径互相抑制，不会「进完立刻又退」；
  - 接住系统返回键：进全屏时压一格 history，按手机返回键 = 退全屏（点「退出」按钮则自动把那格弹掉，不会多按一次）；
  - 底部提示文案改成能用的说法：「点右上角『退出』或双击画面离开全屏 · 手机返回键同样有效」。

## v3.4.5 修两个报上来的 bug

- **在线搜歌「有进度没声音」**：根因是音效链在页面空闲时预热，`createMediaElementSource()` 直接把主播放元素绑进了 WebAudio。元素一旦被绑定就永久生效，之后放酷我 CDN 那种**跨域直链**会被浏览器静音——进度条照走、一点声音没有，而且不可撤销（这正是「部分歌没声」的来源：先放本地歌、再放搜索结果最明显）。
  - 改法：`ensureFX()` 只搭链、不碰元素，链入口变成一个内部 `GainNode`；元素在 `attachFX()` 时才接进来，并且**只接同源地址**（`canAnalyze` 守卫）。
  - 元素已经绑定过、又要放跨域音源时，自动改用同源中转地址（`item.fallbackUrl`，即 `/api/<源>/stream/...`），宁可绕一道也不静音。
  - 无缝播放交接（`gapless.js`）跟着改：不再 `fx.src.disconnect()/替换`（那会切断整条链），而是对新元素重新 `attachFX`。
- **刷新后点「搜索」拿到的不是上次那批结果**：结果是「一次请求的快照」，回搜索页时重新打接口会换一批（音源排序、缓存命中都在变）。现在把快照（查询词 / 模式 / 页码 / 结果 / 曲库命中）存进 `sessionStorage`：
  - 刷新后落在 `#/search?q=…` 直接用快照渲染，不发请求；
  - 从播放页点路径里的「搜索」、或输入框空着点搜索，都回到上次那批结果；
  - 只有用户主动重新搜索（改词、回车、切歌曲/歌词片段）才会重新请求。

## 交互鱼缸 · Boids 鱼群（频谱插件 aquarium）

- **它是什么**：一个新的 iframe 型频谱插件，整块画面就是一口玻璃缸——水体、水面波纹、沙床焦散、体积光柱、水草、岩石、气泡，70 条 Boids 鱼群在里面游。不画频谱柱、波形或任何图形，只用光、水、鱼表达音乐。
- **缸体和频谱区域一样大**：`layout()` 用相机视锥反算缸体尺寸（迭代 3 次解前表面距离，`hy = tanHalf·distFront·1.12`、`hz = hy·1.12`、`hx` 按宽高比），所以无论播放页的小窗还是全屏，缸体都铺满这个 div，不留黑边；改窗口/切全屏即时重算。
- **鱼群算法**：O(n²) 邻居循环，分离 ×2.0 / 对齐 ×0.85 / 聚合 ×0.5，感知半径 `unit·0.34`；缸壁用 margin 线性回推避免撞壁；转向用速度叉积平滑成侧倾 roll；尾鳍按 `sin(t·(5.4+size)+phase)` 摆动。身体/尾鳍各一套 `InstancedMesh`，共用矩阵。
- **交互**：鼠标靠近＝惊吓，鱼群散开；点击＝投食，鱼追着食物走，吃到触发涟漪；拖动＝绕缸体转视角（yaw ±0.5、pitch −0.10~0.30）。
- **音乐驱动**：父页面经 `postMessage` 送 48 段频谱 + energy + kick；能量决定游速（`0.30+energy·0.34`）、光柱亮度、水面波纹、焦散强度；底鼓上升沿触发整缸惊吓 + 气泡从缸底重发。
- **暂停也活着**：不播放时鱼群以 0.22 的慢速漂游，画面不静止。
- **工程**：`web/viz-embed/aquarium/{index.html,aquarium.js,three.min.js}`（Three.js 复用 ocean 的拷贝），`web/viz/plugins/aquarium.js` 薄包装走 `MPVizEmbed`，`viz-manifest.json` 新增条目（分组「整合引擎」order 60），图标 `web/viz/icons/aquarium.webp`；`scripts/bundle-web.sh` 扩到 7 个 embed 插件，`viz-meta.js` 注入版本串 `/viz-embed/<hash>/aquarium/index.html`，服务端 `vizVersionedName()` 通用映射无需改动。
- **实测**：1440×733 与 786×350 两种容器下缸体均铺满；空转 59–61fps；投放频谱后鱼群明显加速、kick 触发惊吓；点击投食、拖动转视角、下拉可选中「交互鱼缸 · Boids 鱼群」。

## 猜你喜欢（收藏 ≥5 首自动推荐同类歌）

- **触发**：登录用户自己的收藏达到 5 首起，发现页顶部出现「猜你喜欢」。低于 5 首不显示，也不会白算。
- **口味总结**：后端把收藏的歌名/歌手交给 AI（OpenAI 兼容 `/chat/completions`），要求只返回 `{"tastes":[...],"queries":[...]}`——tastes 是人能读懂的口味标签（「荡气回肠」「大气磅礴」「江湖侠义」），queries 是拿去各音源搜索的检索词。前端把这些标签做成 chip 排在第一行。
- **没有 AI 也不空转**：没配 AI 端点/模型/Key、或调用失败、超时（45s）时自动兜底——按收藏里出现最多的歌手拆词当检索词，标签写「按歌手拓展」。功能可用，只是没有「荡气回肠」这种语义归纳。想让它真的靠 AI 认口味，去设置里填 `aiIdentify` + `aiBaseUrl` + `aiModel` + `aiApiKey`。
- **后台算、不卡页面**：`GET /api/recommend` 永远先返回已有快照；收藏变了（按收藏 id 排序后 SHA1 指纹判断）或超过 6 小时才在后台重建，接口标 `building:true`，前端 15 秒后再来取。重建有单飞互斥和 100 秒预算，多标签页同时打开也只算一次。
- **结果清洗**（这才是好不好听的关键）：过滤时长 <45s 的试听片段、同一首歌的重复 key、已在曲库/已收藏的歌、歌名歌手写反的条目（音源里「叶丽仪 - 问我」这类）、以及同一首歌的翻唱/纯音乐版本——同名基础歌名最多留 2 版。否则「英雄本色（纯音乐主题曲）」「（纯享氛围版）」会把整页占满。
- **落盘**：快照存 `缓存目录/recommend-<owner sha1>.json`，重启还在；每个登录者一份，互不可见。
- **多选后台下载（仅本机）**：面板右上「全选可下载」「清空」「后台下载 (N)」「换一批」。勾选后 `POST /api/recommend/download`，服务端 `isLocal` 校验——不是 127.0.0.1 直连直接 403「只有本机直连（127.0.0.1）才能后台下载」，因为下载是把文件写进这台机器的磁盘。提交后走既有下载队列（优先级高于自动保存），面板底部实时显示「后台下载 3/6 · 失败 1」，完成后自动刷新曲库。
- **收藏不共享**：新增配置项 `shareFavorites`（默认 `false`）。DLNA 没有账号概念，所以 DLNA 的收藏列表默认直接返回空；Subsonic/HTTP 各接口本来按 owner 取，不跨用户泄漏。

## 频谱缩略图自动补全

- **问题**：出厂只有带了预览图的插件在设置里有样子，新插件（vizvideo）是一个灰框，看不出它到底干什么。
- **运行时截图**：插件跑起来时，前端每 4 秒检查一次——当前插件缩略图 404（HEAD 探测）或者 `<img>` 加载失败，就从正在渲染的画面里取一帧：canvas 直接 `drawImage`，`<video>` 画到临时画布，输出 480 宽的 JPEG。
- **落盘**：`POST /api/viz/preview?id=<插件id>`，服务端校验 `data:image/jpeg;base64`、真 JPEG、边长 32–4096、体积 < 900KB，写进缓存目录 `viz-previews/<id>.jpg`（临时文件 + rename）。
- **优先于出厂图**：静态路由 `/viz/previews/<id>.jpg` 先看缓存目录，没有才回落到二进制里的出厂图；命中运行时图的响应是 `no-cache`，重新截过立刻能看到新帧。
- **界面立即刷新**：上传成功后把页面上同路径的 `img` 换成带时间戳的新地址，选择器缩略图、大预览、音效面板一起更新。
- **手动补救**：频谱参数面板底部常驻「重新截缩略图」——插件正在画的时候点一下即可；截不到（没在播放、iframe 型插件）会明确说「先到播放页让这个频谱跑起来」。
- **截不了的插件**：iframe 内嵌的（solar 等）浏览器不给画，直接跳过，不会硬塞一张黑图。

## 双击频谱全屏 + 中央 KTV 歌词

- **三种进入方式**：双击画面、`Ctrl/⌘ + Shift + I`、`window.MPVF.toggle()`。双击绑在 `#stage` 的**捕获阶段**，插件自己吃掉 pointer 事件（iframe / video / 自带监听的 canvas）也能收到；原来「双击换频谱」改成 `Alt + 双击`，不冲突。
- **画面里写明入口**：频谱右上角常驻一行小字「全屏频谱 Ctrl + Shift + I 或双击画面」，进全屏后自己消失，因为有的插件完全不吃双击，光靠手势用户找不到入口。
- **真正的全屏**：`body.viz-focus` 下 `#stage` 变 `position:fixed; inset:0`，铺满整屏；顶栏、页脚、播放条、右侧歌词栏、迷你条、搜索历史、左上徽标、右侧悬浮圆按钮（⚡ / 🔧 / 头像）、封面图与封面光晕全部隐藏，画面只剩频谱本身。同时尝试 `requestFullscreen()`，浏览器拒绝也不影响（CSS 已经铺满了）。
- **中央 KTV 歌词**：歌词层居中放在画面正中央，当前句按逐字时间 `--f` 做从左到右染色（`background-clip:text` 渐变），后面未唱的部分保持灰白；下一句缩在下面暗色预览，再下一句不显示。颜色跟随频谱主色（amber / green / blue / white 四档），字号 `clamp(26px, 4.2vw, 60px)` 随屏自适应，640px 以下隐藏「下一句」。
- **视频字幕同样居中**：视频频谱配的字幕在焦点模式下走同一套渲染，随播放逐字推进。
- **iframe 型插件（solar / embed）**：这类插件把整块舞台交给一个 iframe。两个坑都补了：① iframe 会吞双击，父文档收不到，所以在 `#viz` 上盖了一层透明命中区（`.viz-hit`，只在检测到 iframe 时出现），双击重新回到全屏逻辑；② 原生 `requestFullscreen` 里 Chrome 会把 iframe 提成独立合成层、压住歌词层（画面在、歌词没），所以 iframe 型插件只走 CSS 铺满，不请求原生全屏；歌词层同时加了 `translateZ(0)` 强制独立合成层，双重保险。
- **歌词没拿到时**：全屏里中央不再是干巴巴一句「没找到歌词」，而是显示倒计时 `没找到歌词 · 3s 后重试 (1/6)`，按 3→5→8→12→20→30 秒退避自动重跑「识别 → 拉取」：前两次走轻量路径（同名 .lrc / 内嵌标签 / 本地缓存，几十毫秒出结果），还空才 `force=1` 重新走整条链路（在线歌词库会慢，画面里带秒数进度）。拿到歌词立刻接手显示、重试自动停；纯音乐和视频不重试；退出全屏或换歌即停。
- **退出**：`Esc`（捕获阶段优先拦截，避免被浏览器先吃掉）、双击画面、切到别的页面（`show()` 时强制退出）都会还原；如果是浏览器真全屏，退全屏时也会同步还原。底部有一行「双击画面或按 Esc 退出全屏频谱」，几秒后自己淡出，不挡画面。
- **焦点态下的歌词仍算全屏的一部分**：`#subtitle-overlay`、`.art-caption`、侧栏 KTV 都关掉，避免同一句话出现两次。

## 频谱插件：本地视频轮播（vizvideo）

- **纯视频，不画频谱**：这个插件把整块封面区交给本地视频，静音循环播放，"画面本身就是频谱"。没有频谱带、没有柱状图，也不吃音频数据。
- **静音与自动轮播**：两块 `<video>` 在设 `src` 之前就置位 `muted / defaultMuted / volume=0 / playsInline`，声音永远来自播放器；一块播一块预载，`ended` 自动下一支，交叉淡入可调；解码不了（mkv / HEVC）自动跳过，整轮都失败才停在提示上。
- **不依赖播放器状态**：选中插件就开始无声轮播，播放器暂停只影响频谱数据，风景底图照常走。
- **两条取片路径**：① 在插件自己的参数里配「视频目录」，服务端 `GET /api/viz/videos` 递归三层列视频，`GET /api/viz/video?n=<rel>` 走 `http.ServeContent` 的 Range 流（206 + `Content-Range`，路径穿越 404）；② 直接点画面里的「选择本地视频文件夹」，浏览器读目录给 blob，完全不需要服务端配置。
- **配置项 `vizVideoDir`**：只接受绝对路径，空串清除，`/api/config` 对外脱敏。
- **目录扫描不阻塞请求**：`/api/viz/videos` 改成「立刻返回快照 + 后台扫描」，按目录分开缓存。macOS 的「下载 / 桌面 / 文稿」受隐私保护，launchd 起的后台进程 `open(2)` 会一直挂着，原来的同步 walk 会让接口卡几十秒、前端永远黑屏；现在最多等 2.5 秒就先返回 `loading`，前端自动重试，25 秒还没扫完就换成「把这个目录放到影片目录，或直接在画面里选文件夹」的提示。

## 频谱插件自有参数（MPViz params）

- **插件可声明参数**：`MPViz.register({ params: [{key, label, type, default, ...}] })`，类型支持 `range / number / select / switch / text`，可带 `min / max / step / unit / help / options`。
- **就挂在选择器下面**：设置 →「频谱样式」选中哪个插件，紧贴着就显示「<插件名> 的参数」，换插件立刻换成它自己的参数；没有声明参数的插件明确显示「这个插件没有可调参数」。
- **设置页自动生成控件**：按当前插件的 schema 渲染，改完立即生效（不需要重开播放），值存 `localStorage['mpviz.params.v1']`，随插件走。
- **下发链路**：创建插件时通过 `ctx.params` 传入；改了以后 `MPViz.setParams(id, patch)` → `player.setVizParams(id, values)` → 渲染器的 `setParam(key, value)`。插件不实现 `setParam` 就只存值，不影响运行。
- **`dir` 类型参数**：插件可以声明 `{key:'dir', type:'dir', config:'vizVideoDir'}`，设置页直接给「输入框 + 选择目录 + 清空」，值存服务端配置（多端可读），改完派发 `mpviz:reload` 让插件自己重载。原来独立的「视频频谱素材」卡片已删掉，视频目录现在就在这个插件的参数里。
- **vizvideo 的参数**：视频目录、画面裁切（铺满 / 完整显示）、切换淡入（0–2000ms）、播放顺序（文件名 / 随机）。

## 曲库扫描限时 + 断点续扫

- **每日 20 分钟额度**：扫描（走路 + 标签解析）每天最多占用 20 分钟，超时立刻停手并把进度落盘，不再一次把 CPU/IO 吃满。
- **断点文件 `scan-state.json`**：记录当天日期与已用秒数、本轮待解析文件列表、已走到第几个文件、已解析出的条目，以及目录内歌词集合。进程重启或次日续扫时直接接着解析，不重复读标签。
- **跨天重置额度、保留进度**：额度按自然日清零；断点只在媒体目录（roots）变化时丢弃，从零重新扫描。
- **自动续扫**：扫描因额度暂停后，后台等待到下一个 03:30 自动继续；跑完删除断点文件。
- 解析阶段到点停止发新任务，已派发的文件仍会跑完，保证条目状态一致。

## 热词采集限时 + 断点续跑

- **每晚总预算 4 小时**：03:30 启动，到点无论采到哪、预热到哪都收尾，不再无限跑。
- **采集单独封顶**：夜间采集最多 90 分钟、白天空闲批次最多 15 分钟；到点立刻停采，把剩余时间用来预热队列里已有的词。
- **跨轮采集游标**：13 个来源（歌曲宝四榜、QQ 榜单/歌手/分类、酷我榜单/歌手/歌单、酷我热词/联想、歌曲宝热词、三平台榜单）按固定顺序执行，`collectNext` 记录下一轮从第几个来源开始，重启/次日从该位置继续；本轮超时的来源顺移，保证每个来源都能轮到。
- **边采边入队**：以前是全部采完才落盘，采集超时等于白跑；现在每收到一个词立即追加到 `harvest-queue.journal`，采集中途被切断也不丢已采到的词。
- **处理标记**：每个词跑完立刻 `markDone`（含是否命中缓存、是否有结果），重启后从第一个未完成的词继续。
- `/api/harvest/status` 新增 `collect`：`next`、`budgetNight=1h30m`、`budgetIdle=15m`、`totalBudget=4h`。

## 热词采集全量分页 · 队列改快照 + journal

- **不再只取头部**：酷我榜单从 16/36 个榜改为 **36 个榜全部翻页到空页**；酷我歌手从 20 个改为 **8495 位歌手全量**，每位取前 15 首；酷我歌单从 10 个改为 **9092 个歌单全量**，每个取前 30 首。QQ 歌手库从 80 位改为 **全部歌手**（80/页翻到末页），每位取前 10 首；QQ 分类目录不再只取 3 个，全部分类逐个翻页、分类下全部歌单各取前 30 首。
- **保险丝**：单次采集词量上限 `harvestMaxKeywords=200000`，单列表翻页上限 5000 页；每个请求之间加 120–150ms 间隔，任务超时 6 小时；采集循环每轮检查 `ctx`，到点立即收尾而不是跑完整个歌手库。
- **队列落盘重构**：从「每个词重写整份 JSON」改为 **快照 `harvest-queue.json` + 追加式 `harvest-queue.journal`**（add / done / requeue 一行一条），入队和收尾时压缩快照；重启时快照 + journal 重放恢复。这样十万级队列也不会每词全量重写。
- **占位与收尾**：`claim()` 原子占位避免 3 路 worker 抢同一个词；每轮开始和结束 `resetClaims()`，超时未收尾的词下一轮仍可领取。
- **预期量级**：仅「歌手名 + 歌手前 N 首 + 歌单前 N 首」粗算已在 20 万词上限附近，实际会被上限截断；全量一轮的采集请求数在数万级、耗时以小时计，夜间跑不完会在下一轮从头补齐（词按去重入队）。

## 热词队列化 · 去掉 420/80 上限，断点续跑

- **全量入队**：采集到的词全部写入持久化队列 `~/Library/Caches/mplay/harvest-queue.json`，不再按「一轮 420 / 80 个」截断，按入队顺序逐个预热。
- **断点续跑**：每处理完一个词立即落盘（临时文件 + rename），`kill -9` 或重启后从第一个未完成的词继续，已完成的不重跑。每个词记录 `doneAt`、`withResult`、`note`。
- **去重与刷新**：完成记录保留 30 天用于去重；超过 72 小时缓存新鲜期的词再次被采集到时重新排队，轮换刷新。
- **节奏不变**：夜间 03:30 全速 3 路并发、超时 2 小时；白天 08:00–23:00 仍只在连续空闲 20 分钟、整机 CPU <25%、稳定 10 分钟后单线程推进，有人用立即收尾。
- **重启续跑**：夜间启动时队列若还有待跑的词，2 分钟后自动 `resume`；白天则等空闲条件满足再继续。
- `/api/harvest/status` 新增 `queue`（pending / done / total / lastSave），`last` 增加 `queued`、`requeued`、`left`。
- **实测**：一次采集入队 1271 个词（歌曲宝四榜 + QQ 三页 + 酷我三页 + 热词），跑到 352 个后 `kill -9`，重启后 `pending=919 / done=352` 原样恢复。

## 全站歌曲列表呈现切换 · 手机固定条目模式

- **切换入口覆盖所有歌曲列表**：发现页榜单、曲库、单张播放列表、收藏、搜索结果都加了同一组「区块 / 列表」按钮；点任意一处，所有列表同步切换并写入 `mplay.songView`，刷新后保持。
- **发现页榜单也能切列表**：`#chart-list` 接入列表模式，榜单条目变成紧凑行，保留排名、时长和收藏/下载/列表操作；榜单列表固定行高，不会被容器压扁，仍可独立滚动。
- **共用同一套控件**：各页按钮由曲库的 `#song-view-switch` 模板克隆，按钮状态、`aria-pressed` 与 `body[data-song-view]` 全局同步，不再各写一套。
- **手机端固定条目模式**：760px 以下隐藏所有切换按钮，强制 `data-song-view="list"`；即使桌面端保存的是区块视图，手机上打开仍是条目列表。回到桌面宽度后恢复用户原来的区块/列表选择。
- 前端缓存串更新到 `20261205z75`，Service Worker 缓存名升到 `mplay-shell-v5`。

## 移动端顶栏与进度条优化

- **搜索收进顶栏第一行**：760px 以下品牌与搜索框同排，搜索框 `flex:1` 自适应宽度，不再独占第二行换行；导航标签单独一行横向滑动。
- **聚焦浮起放大**：搜索框获得焦点后固定在顶部安全区内，左右留 8px、高度从 37px 放大到 51px，并临时隐藏品牌与导航，避免标签文字从浮层下透出；输入框去掉浏览器原生焦点描边。
- **主播放器进度条拉长**：520px 以下 `seek-row` 改为三行网格，进度条独占整行（390px 屏实测 332px），时间合并为「当前 / 总时长」放在左下，音量独占第三行；滑块热区 20px。
- **迷你播放条进度条拉长**：520px 以下改为两行，第一行封面、歌名、时间与上一首/播放/下一首，第二行进度条横跨整条（390px 屏实测 350px）；迷你条高度同步为 74px。
- **移动端隐藏页脚**：760px 以下 `.site-footer` 整块隐藏，不再显示 mplay / GitHub 链接。
- 前端缓存串更新到 `20261205z74`，Service Worker 缓存名升到 `mplay-shell-v4`。

## QQ音乐榜单/歌手/分类页采集

- **新增三路采集源**：`qq-toplist`、`qq-singers`、`qq-category`，分别对应 `toplist/4`（流行指数榜）、`singer_list`、`category`，全部走 `u.y.qq.com/cgi-bin/musicu.fcg` 的公开只读接口，不登录、不绕付费。
- **分页处理**：榜单按 `offset/num` 翻 4 页取全榜 100 首；歌手库按 `sin/cur_page` 翻页（本版取首页 80 位），再取前 8 位歌手各 10 首热门歌；分类页按 `GetAllTag` 取分类目录，前 3 个可用分类各翻 2 页歌单，再取前 5 个歌单各 30 首曲目。
- **歌名 + 歌手名双候选**：每首歌同时把歌名和歌手名加入预热队列；`周深/薛之谦`、`A feat. B` 这类并列歌手会拆成独立搜索词。
- **接口与模块**：`musicToplist.ToplistInfoServer/GetDetail`、`music.musichallSinger.SingerList/GetSingerListIndex`、`musichall.song_list_server/GetSingerSongList`、`music.playlist.PlaylistSquare/GetAllTag`、`music.playlist.PlayListCategory/get_category_content`、`music.srfDissInfo.aiDissInfo/uniform_get_Dissinfo`。
- **限速保护**：每次请求间隔 120ms，单请求 20 秒超时，5xx/风控码自动退避重试一次；采集失败只写来源错误，不影响白天搜索。
- **实测**：三路单独采集 4.65 秒，192 + 159 + 211 个候选；并入全量夜间任务后总候选 1741 个、约 68 秒，`qq-toplist` 150、`qq-singers` 43、`qq-category` 191（与歌曲宝/酷我去重后）。
- 候选继续按原有 72 小时缓存窗口、每晚 420 个分批预热，有结果的词合并进「大家在搜」。

## 酷我榜单/歌手/歌单采集 · 歌曲列表区块/列表切换

- **酷我三个页面接入夜间采集**：`kuwo-rank`（rankList）、`kuwo-singers`（singers）、`kuwo-playlists`（playlists）。页面本身只有目录，歌曲通过酷我 Web API 取：`bang/bang/bangMenu` + `bang/bang/musicList`、`artist/artistInfo` + `artist/artistMusic`、`classify/playlist/getRcmPlayList` + `playlist/playListInfo`，全部带分页。
- **Secret 请求头按前端逐字复刻**：`Hm_Iuvt_*` Cookie 经 `f(t,e)` 生成 `Secret`，包括 JS `parseInt` 在超过 2^53 后丢精度、转科学计数法再参与下一轮的细节；遇到 `illegal` 自动换 Cookie 重试。榜单歌曲优先走稳定的 `kbangserver.kuwo.cn/ksong.s`，避免 `api/www` 偶发 504。
- **数量保护**：榜单取前 16 个榜、每榜前 30 首；歌手取列表前 2 页、前 20 位歌手、每位前 15 首；歌单取前 2 页、前 10 个歌单、每个前 30 首。全部由总候选上限 2000 兜底，下一轮继续抓最新头部。
- **实测**：全量采集 53 秒，合并去重 1377 个候选；其中 `kuwo-rank` 203、`kuwo-singers` 165、`kuwo-playlists` 215。候选继续按原 72 小时缓存窗口、每晚 420 个分批预热，有结果的词照旧合并进「大家在搜」。
- **歌曲列表视图切换**：曲库工具栏新增「区块 / 列表」两个图标按钮，列表模式为文件管理器式紧凑行（小封面、单行标题、时长与操作右对齐），选择写入 `localStorage`，刷新后保持；曲库、收藏、播放列表、搜索结果共用同一开关，移动端自动收窄封面与间距。
- 前端缓存串更新到 `20261205z73`。

## 歌曲宝四榜全量采集 · 夜间热词分批覆盖

- **新增四个采集源**：`gequbao-hot-music`、`gequbao-week-download`、`gequbao-week-search`、`gequbao-hot-words`，分别对应歌曲宝的热门音乐、周下载榜、周搜索榜和热词页，且都支持分页。
- **分页翻全**：热门音乐 5 页、周下载榜 50 页、周搜索榜 50 页、热词页 1 页；周榜每页 10 条，实测周搜索榜 50 页共解析 500 个词，四榜合并去重后本轮采到 797 个候选。
- **解析规则**：歌曲榜取 `/music/<id>` 行的 `title="歌名 - 歌手"`，只把歌名送进搜索；搜索榜取 `/s/<关键词>` 或 `/search/<关键词>` 并 URL 解码；同一 id / 关键词去重，跳过「下载/播放」和「搜索」按钮。
- **分批预热**：候选上限提到 2000；每晚跳过 72 小时内已有缓存的词，只补 420 个新词，3 个并发，任务超时 45 分钟。四榜一千多条几晚覆盖全量，之后按 72 小时窗口轮换刷新，避免一晚把音源打爆。
- **搜索缓存容量**从 600 提到 2000，保证全量预热结果不会被第二天真人搜索很快挤掉。
- **合并「大家在搜」**：四榜有可播放结果的词照旧写入 `insights.json`，来源标记沿用对应 `gequbao-*`，每词每天只加一次热度。

## SEO · 公开产品页可索引，私人曲库继续 noindex

- **首页 SEO**：补充更完整的 title/description、canonical、Open Graph、Twitter Card、作者与关键词；新增 `WebSite` + `WebApplication` JSON-LD 结构化数据。
- **分享封面**：新增 1200×630 的 `web/static/og-cover.png`，用于微信、X、Telegram 等链接预览。
- **robots.txt**：从原来的全站 `Disallow: /` 改为允许首页，只屏蔽 `/api/`、`/media/`、`/cover/`、`/rest/`、`/dlna/` 和歌词小窗。
- **sitemap.xml**：新增 `GET /sitemap.xml`，只提交可独立访问的公开入口。
- **索引头**：不再给首页发 `X-Robots-Tag: noindex`，但接口、媒体和私人页面继续 noindex；曲库数据本身仍在登录/门禁后通过 API 返回，不会被爬虫抓取。
- **无 JS 兜底**：`<noscript>` 提供应用简介与 GitHub 入口，方便不执行脚本的抓取器和用户理解站点。

## 夜间热词任务 · 采集官网热词 → 全音源预热 → 合并「大家在搜」

这一版让热门搜索在凌晨自动备好，白天用户输入同样的词直接命中缓存，不再现打音源。

- **夜间异步任务**（`internal/server/harvest.go`）：每天本地时间 03:30 后台执行；服务重启错过窗口会在 2 分钟后补跑。状态落 `<缓存>/harvest.json`，`GET /api/harvest/status` 查看进度，`POST /api/harvest/run` 可手动排队触发。
- **热词采集**（`internal/music/harvest.go`）：酷我官网搜索框热词与前 5 个热词的联想词、歌曲宝首页搜索排行链接、网易云/酷狗/酷我的热歌/新歌/飙升榜曲名，统一清洗去重，候选上限 2000；歌曲宝四榜的采集见上一节。站点风控或单源失败只记录状态，不影响其它来源。
- **全音源预热**：每个词走一次完整聚合搜索（全部已启用音源 + 自定义源），等满后台预算，过滤掉试听/受限/短片段后写回搜索缓存；搜索缓存容量从 100 提到 600，避免第二天就被真人搜索挤掉。
- **合并「大家在搜」**：有可播放结果的预热词写入 `insights.json`，来源标记为 `kuwo-hot` / `kuwo-suggest` / `gequbao-hot` / `chart-*`；同一个词每天只加一次热度，用户真实搜索照常累加。窗口由 7 天改为 **最近 5 天**，启动时也会清理超期词。
- **接口**：`/api/trends` 返回 `window: "5d"`，只输出 `query/count/lastAt`，不暴露内部来源标记。

## v3.4.4 · 发现页：多源融合榜单 + 大家在搜 + 听歌榜 + 下载榜 + 搜索即后台缓存

这一版把「只能搜已知歌名」变成「打开就有得听」，并且让搜到的歌不再受签名直链过期影响。界面上只呈现结果，不出现任何音源名称、更新频率或「缓存」概念。

- **发现页改为固定头尾的分页榜单**：三个 tab（热歌榜 / 下载榜 / 听歌榜）放在同一个面板里，每页最多 20 条，分页控件为「首页 / 上页 / 1 2 3 … / 下页 / 尾页」，超过 7 页自动省略中间页。tab 条固定在列表上方、分页条固定在列表下方，只有歌曲列表自身滚动；「大家在搜」压缩成一行横向滚动，不再占一块面板。
- **曲库去掉占位信息**：删除「显示 N / M · 媒体目录 · 显示 N 首无法播放」整行、无法播放提示条与弹层，以及「视频 / 纯音乐 / 全部缺词」三个筛选按钮；搜索上下文只在真正搜索时出现。无法播放的文件仍在后台标记并隐藏，只是不再打扰。
- **曲库标题与操作收进浮层**：曲库页不再有「曲库」大标题和常驻按钮行，打开本地文件夹 / 重新扫描 / 识别未匹配只在点击顶部「曲库」时以浮层出现，再点「曲库」、关闭按钮、点空白或按 Esc 收起；桌面浮在右上，窄屏从底部弹出，不占列表空间。
- **迷你播放条更紧凑**：宽度上限加到 980px，进度条移到歌曲信息之后并加粗加长，时间、频谱、音量依次排开，频谱前不再留大段空白；窄屏先收起频谱、音量与循环，把空间留给进度条。
- **所有页面不再重复显示大标题**：发现、曲库、列表、收藏、搜索、设置都不再在导航下方再放一行 h1；标题只在顶部导航出现一次，页面直接从内容开始。播放列表详情把列表名收进小字说明。
- **搜索改成后端大结果集再分页**：酷我 / 网易云 / 酷狗 / 歌曲宝 / Archive 等音源单次 `pagesize` 放宽到 1000，并发拉回后统一合并、按「歌名 + 歌手」去重，再由 `music.PlayableResults` 剔除无地址、试听、会员/付费/无法直连、少于 45 秒的条目；`GET /api/search?q=&page=&pageSize=20` 返回当前页与 `total / totalPages`，前端加「首页 / 上页 / 页码 / 下页 / 尾页」。搜索缓存指纹升级到 `mplay-search-6`，旧的小结果集自动作废。
- **榜单只发可播放条目**：`/api/charts` 在返回前剔除没有播放地址和超短片段，并重排名次；发现页前端再兜一层，避免点开才放不了。榜单里的播放按钮文案从「试听」改为「播放」。
- **曲库操作层桌面横排**：桌面/Web 的「曲库操作」面板里，打开文件夹、重新扫描、识别未匹配与监测状态横排一行；窄屏仍逐行铺满，保持原来的底部浮层。
- **榜单融合去重**（`internal/music/charts.go`）：网易云、酷狗、酷我三家的热歌/新歌/飙升榜并发抓取，按「歌名 + 首位歌手」归一化去重（忽略括号里的 Live/伴奏/版本说明、标点与空格），再按位次轮流合并，最终只给三个榜：**热歌榜 / 下载榜 / 听歌榜**。三个平台的口味都能进榜，同一首歌只出现一次，排名连续。
- **接口**：`GET /api/charts?limit=60` 一次返回三个融合榜；单源 7 秒超时，某个平台失败只少一部分候选，三个都失败才在该榜带 `error`。结果进程内缓存 10 分钟。
- **「大家在搜」与「听歌榜」**（`internal/server/insights.go`）：搜索词、播放记录落 `<缓存>/insights.json`，1.5 秒防抖写盘；趋势取 7 天窗口、按次数与最近时间排序，没有记录时给 12 个种子热词。「大家在搜」和「听歌榜」都不展示来源，点击直接跳到搜索。
- **新增「下载榜」**：每次成功入库（含自动缓存）按歌名+歌手计数，`GET /api/stats/downloads?limit=12` 返回本机入库次数排行；同样不展示来源。
- **发现页重做**（`web/discover.js` + `index.html` + `style.css`）：去掉「每 15 分钟自动更新」「刷新榜单」「缓存本榜」和所有音源徽标；三个 tab 只写「热歌榜 / 下载榜 / 听歌榜」。行内只留播放与下载两个操作（桌面悬停显现），右侧三块：大家在搜、听歌榜、下载榜。发现页隐藏曲库/账号/智能列表的悬浮按钮，避免压住列表操作。
- **搜索即后台缓存**（`internal/server/search.go` + `download_queue.go`）：每次搜索响应前把前 16 首有效结果（覆盖全部站内音源，跳过试听片段）排进异步下载队列，响应 `autoCache` 计数；4 小时内同词不重复入队。签名直链过期不影响本地收听。
- **榜单静默入库**：首次打开发现页时，每榜前 10 首自动进后台队列，12 小时只做一次；用户不需要点任何「缓存」按钮。
- **酷我限权曲改从歌曲宝兜底**（`internal/music/fallback.go`）：同档候选优先歌曲宝、最多试 8 个；实测《青花瓷》换源后落盘 3,830,789 字节，「王菲」一次搜索 10/10 全部入库成功。
- **已知边界**：林俊杰这类在酷我限权、网易云/酷狗只有翻唱、歌曲宝又无版权的曲目仍会失败，任务里明确写「只提供客户端提示音」，不伪造成功。

## v3.4.3 · 自动隐藏打不开的歌（文件没了 / 没权限）

这一版解决「曲库里有一堆点了放不响的条目」：文件被删、被移走、U 盘/网络盘掉线、权限被改坏，条目仍然躺在列表里，点一下只得到一个 404。

- **索引里加「打不开」标记**（`internal/media/library.go`）：`Entry.Missing`，配合 `ProbeMissing / MarkMissing / ClearMissing / MissingEntries`。标记只影响显示，**不动文件、不删条目**；文件回来（重新挂载、权限修好）下一次探测会自动清标记，不需要手工恢复。
- **探测不只看 `os.Stat`**：`playableFile` 依次查 存在 / 不是目录 / 大小非 0 / 真的能 `os.Open`。只 stat 会漏掉 `chmod 000`、只读挂载这类「文件在但读不了」的情况——实测 chmod 000 时 stat 成功、播放必失败。
- **默认不出现在列表与统计里**：`GET /api/library` 过滤掉 missing 条目，响应多一个顶层 `unplayable` 计数；`?missing=1` 才把它们带出来（带 `missing:true`），给「显示 N 首无法播放」用。
- **两个新接口**：`POST /api/library/probe` → `{ok,missing,total,items[]}`；`POST /api/library/missing/clear` → `{ok,removed}`，只从曲库索引摘掉条目（同时解除 pinned），文件原地不动。
- **播放时也会自动标记**：`/media/{id}` 打开失败先 `MarkMissing`，错误文案改成「文件已被移动、删除或没有访问权限，已标记为无法播放并从列表隐藏；修好后重新扫描即可恢复」。
- **界面**：曲库筛选行出现 `显示 N 首无法播放` 芯片（`title` 说明只隐藏不删除），展开后这些行半透明、带 `文件不可达` 徽标，点播放直接提示并拦住；刷新/重扫后自动探测并弹一条带按钮的提示「有 N 首文件已无法访问，已从列表隐藏 · 清除这些条目」（延迟 1.6 秒弹，避开启动时「已恢复上次播放」那条）；点按钮或展开后的「清除这些条目」都会清索引并回一条「已清除 N 条…文件未被删除」。
- **手机端曲库改成「列表自己滚」**：`#lib-tiles`、`#lib-pin`（含标题、工具栏、路径行、对端芯片）在 ≤760px 全部收起，统计卡和筛选不再占掉半屏；歌曲列表移进新的 `#lib-scroll` 容器，容器在顶栏与底栏/迷你播放条之间占满剩余高度自己滚动，页面本身不再滚动——不会再出现「头部锁住几块、列表只剩一条缝」。无法播放的提示在手机上改成列表顶部一条窄提示（有 N 首打不开 / 显示 / 清除），功能不因收起芯片而丢失。桌面端结构不变，仍是整页滚动 + 吸顶筛选。
- **刮削顺手补封面，列表用封面当图标**：命中发行版后，如果文件本身没内嵌图，后台去 Cover Art Archive 取 `front-500`（先按 release，再退 release-group；12MB 上限、校验 Content-Type），存进 `<缓存>/covers/<id>.<ext>`，`Entry.HasCover/CoverMIME` 随之置位并广播一次 `library` 事件让列表自己刷新——**不改媒体文件本身**（给 MP3/FLAC/M4A 分别写图片标签差异太大，另说）。取封面要过 `archive.org`，国内网络常常很慢或不通，所以放在响应之后异步做，不再把「用这条」拖到二三十秒。
- **新音源「歌曲宝」**（`internal/music/gequbao.go`）：参与后台并发搜索（搜索页 `/s/<词>` → 详情页 `appData.play_id` → `/member/common-play-url` 现解析签名直链），每次请求随机 User-Agent、最小 350ms 间隔、直链只放进程内 20 分钟；`/api/gequbao/stream/<id>` 同源代理播放，下载与三层兜底直接可用。搜索设置里可单独关闭。
- **歌词改为多源并发抢**（`internal/lyrics/race.go`）：LRCLIB 没有结果时，酷狗 / 网易云 / 歌曲宝同时发车，谁先给出通过「歌名+艺人+时长」校验的同步歌词就用谁，其余请求立即取消——实测《晴天》由歌曲宝 0.67s 抢到，串行时代通常要 3s 以上。歌曲宝歌词取自详情页 `#content-lrc`，只收带时间轴的 LRC。
- **下载变成三层兜底**：直连取不到（付费/只给试听/源站抽风）不再直接报错——先到在线对端的共享曲库里找同一首，直接取对端的完整文件；还是没有，就交给服务器后台队列重试（`retry` 模式，2s/10s 退避共 3 次），接口回 `202 {queued:true}`，界面提示「已交给服务器后台任务」。同一首已在队列里不会重复入队。
- **能播的音乐现在也能下载**（`internal/server/download.go` + `web/favdl.js`）：搜索结果里酷我/酷狗/网易云的 `stream` 是本机代理地址（`/api/kuwo/stream/<rid>`），播放由服务端现解析，下载却要求前端交出一个公网直链，于是必然失败。现在服务端 `resolveProxyStream` 认得这三种代理地址并用同一套解析器换直链；前端单曲下载和批量下载共用 `downloadReqOf`，不再出现「单曲能下、勾选下载没反应」。另外酷我对受限曲目只回 11 秒客户端提示音，播放会换源、下载原来直接报错，现在下载也走同一个 `FallbackStream` 兜底，并把「已改用网易云/酷狗版本」如实提示出来。
- **列表 `div.thumb` 四处统一**：曲库、搜索（在线结果卡 + 曲库命中行）、收藏、播放列表共用 `web/thumb.js` 一套图标——有封面就 `<img src="/cover/{id}">`（58px 圆角，移动端 48px），没有封面就用歌名首字/首字母，底色按标题散列出色相；首字图标永远垫在封面图底下，图还在加载、或加载失败（文件删了、缓存没了、对端离线）时直接露出首字，不会出现空格或破图；`flex: 0 0 auto` 防止窄屏被压扁。**迷你播放条**也换成同一个图标组件（原来只给按钮刷 `background-image`，没封面时是一行字，还漏了带令牌的封面地址），现在有封面显示封面、没封面显示首字，圆角跟着按钮走。
- 缓存串 `?v=20261204j`（含上一轮面包屑随自动切歌更新的修复）。

## v3.4.2 · 刮削写回文件标签 + Subsonic 写操作/令牌认证 + 转码落盘缓存 + DLNA 投送

这一版是「把上一版只做了一半的四件事做完整」：刮削只写索引、Subsonic 只能读、转码每次重转、手机里的歌投不到电视。

- **刮削写回文件标签**（`internal/server/scrape.go`）：点「用这条」不再只改曲库索引——先 `media.ApplyTagPatch` 写进 MP3/FLAC 的 title/artist/album/year，再从文件重读一遍元数据回填索引，所以文件 mtime 变了、重新扫描也不会退回文件名。M4A/MP4 这类不支持写标签的格式自动退回「仅写曲库」，并在提示里说明原因（`· 已写进文件标签` / `· 仅写曲库（…）`）。空值绝不写，避免 MusicBrainz 没专辑就把已有专辑清掉。
- **OpenSubsonic 写操作**（`internal/server/subsonic_write.go`）：`star` / `unstar`（与网页端 ❤️ 同一份数据）、`setRating`（1–5，0 取消，新 `ratings.json`）、`createPlaylist` / `updatePlaylist`（改名、按索引删、追加）/ `deletePlaylist`、`savePlayQueue` / `getPlayQueue`（每账号一份，整份覆盖）。写操作一律落在当前账号的 owner 上，列表不是自己的直接 code 50；`id`/`albumId`/`artistId` 统一折算成可见曲目，专辑和歌手会展开成整张。仍返回 code 50 的只剩分享链接、建账号/改密码、点唱机。
- **Subsonic 令牌认证（t+s）落地**：主密码还是 pbkdf2 单向哈希、算不出 `md5(password+salt)`，所以给每个账号配一把「Subsonic 专用密码」，AES-256-GCM 加密后存进 `users.json`，密钥是缓存目录下独立的 `subsonic.key`（0600）。`POST /api/auth/subsonic` 设定/清除（空串 = 清除），账号面板里有输入框。带 `t`+`s` 的请求现在能过；帐号没设过这把密码时仍给 code 40 并说明去哪里设。
- **Subsonic JSON 形态修正**：`song`/`album`/`playlist`/`index`/`entry` 这些元素即使只有一条也输出数组（客户端普遍直接遍历），并且只对「子元素」套数组，不会把 song 自己的 `album` 属性弄成 `["…"]`。
- **转码落盘缓存**（`internal/server/transcode.go`）：缓存键 `id + 源文件 size/mtime + format + br`，分片落在 `<缓存>/transcode/`，命中走 `http.ServeContent` —— **支持 Range/206**，电视和浏览器都能直接拖进度条。首次请求仍然边转边播（`io.MultiWriter` 同时写客户端与临时文件，转完原子改名），所以第一次的延迟没有变差。总量默认 2GB，超出按最久未访问淘汰；带 `ss` 的分片请求不进缓存。`/api/transcode/status` 多报 `cacheFiles/cacheBytes/cacheLimit/range`。
- **DLNA / UPnP 投送**（`internal/dlna`）：SSDP 应答 M-SEARCH、上线/离线 NOTIFY，设备描述 `/dlna/desc.xml`，三个服务 `ConnectionManager` / `ContentDirectory` / `AVTransport`，SCPD 齐全。`Browse` 根目录下给「全部歌曲 / 收藏 / 播放列表」，`<res protocolInfo>` 直接指 `/media/{id}`（读接口本来就不校验令牌，电视没有 Cookie 也能拉）。`AVTransport` 记 URI 与播放状态、给控制点回 `PLAYING/PAUSED_PLAYBACK/STOPPED`、时长从 DIDL 或曲库回查，`/dlna/state` 能看当前被谁在投。配置项 `dlna`（默认开）与 `dlnaName`，状态接口 `/api/dlna/status`。**只监听回环地址时故意不启动**，并在状态里说明「改成 0.0.0.0:<端口> 才连得上」——能发现却播不了比发现不了更糟。
- **Chromecast 仍不做**：它要 Google Cast SDK 的外部脚本（和 `script-src 'self'` 冲突）、发送端还必须 HTTPS，不是这一版能顺手塞进来的；DLNA 覆盖面更广（电视、音箱、车机、BubbleUPnP/VLC 都吃），先用它。
- 设置页「服务器信息」多一行 DLNA 状态（地址或不能用的原因）；`web/` 缓存串统一提到 `20261204g`；版本号 `v3.4.2`。

## v3.4.1 · 系统级播放控制 + OpenSubsonic 兼容 + 转码 / 智能列表 / 刮削 / 无缝 / 桌面歌词

这一版补的是上一轮横向对比里点名的七项「不足」：锁屏和耳机键按不动、第三方客户端接不进来、老格式浏览器不认、歌多了没法自动成单、换歌有「咔」、曲名歌手全是文件名、歌词只能摆在播放页里。

- **锁屏 / 媒体键（`web/media-session.js`）**：接 `navigator.mediaSession`，`MediaMetadata` 带标题、歌手、专辑和 512×512 封面，`playbackState` 跟着播放状态走，`setPositionState` 5 秒一次节流更新进度条。play / pause / stop / 上一首 / 下一首 / 快退 10s / 快进 10s / 拖到某处 全部有 handler，耳机线与键盘媒体键、系统媒体面板、锁屏都能用。
- **OpenSubsonic 只读兼容层**（`internal/server/subsonic.go`）：`GET|POST /rest/{method}[.view|.api]`，默认 JSON（`{"subsonic-response":{…}}`），带 `f=xml` 输出带 `xmlns="http://subsonic.org/restapi"` 的 XML，`openSubsonic:true`、`serverVersion` 即本版号。已实现 `ping`、`getLicense`、`getMusicFolders`、`getIndexes`、`getArtists`、`getArtist`、`getAlbum`、`getAlbumList2`/`getAlbumList`（newest / recent / frequent / random / byYear / starred / alphabeticalByName）、`getSong`、`search3`/`search2`/`search`、`getPlaylists`、`getPlaylist`、`getStarred2`、`stream`、`download`、`getCoverArt`、`scrobble`（落进播放进度）、`getPlayQueue`。写类方法（`star`/`setRating`/`createPlaylist`/`savePlayQueue` 等）统一返回 code 50「只读」，未知方法 code 70。ID 规则稳定可逆：专辑 `al-`、歌手 `ar-` 加 fnv64 前缀。
- **Subsonic 认证的实话**：网页 Cookie（`mplay_session`）、明文 `p=`（含 `enc:` hex）、单人模式下任意账号都能过；`t`+`s` 令牌认证做不了——库里的密码是 pbkdf2 单向哈希，算不出 `md5(password+salt)`，这一路明确返回 code 40 并提示改用明文密码。想要令牌登录得引入可逆存储或给每个账号配一把 Subsonic 专用密码，暂不做。
- **服务端转码**（`internal/server/transcode.go`）：`GET /api/transcode/{id}?format=mp3|aac|opus&br=96..320&ss=秒`，走本机 ffmpeg 流式输出（`-ss` 放在 `-i` 前做快速定位），并发上限 4、排队超 3 秒返回 429，断开即取消进程。`GET /api/transcode/status` 报 `available/path/formats/maxLive`。ffmpeg 靠 `LookPath` + Homebrew / MacPorts / snap 常见路径兜底。前端在解码失败（`MediaError`）900ms 后，在舞台提示里补一个「转码播放（MP3 192k）」按钮，点一下把 `src` 换成转码流；设置页新增「转码」卡片（格式 mp3/aac/opus、码率 96–320），选择存 `localStorage`。
- **智能播放列表**（`internal/smart` + `internal/server/smart.go` + `web/smart.js`）：列表存的是「条件」不是快照，曲库变了它自己变。字段 14 个（标题/歌手/专辑/年份/时长/大小/加入时间/最近播放/播放次数/格式/有歌词/收藏/来源/路径），操作 10 个（是/不是/包含/不包含/>/≥/</≤/区间/属于），`match:all|any`、排序 9 种（含随机）、条数上限 5000、可反向。⚡ 按钮开面板：新建 / 编辑 / 预演（先看命中几首再保存）/ 播放 / 删除，列表行上直接显示「命中/总数 · N 条规则」。规则落 `smartlists.json`，按账号作用域隔离。
- **无缝播放 + 交叉淡入淡出**（`web/gapless.js`）：下一首提前装进隐藏元素预缓冲，`ended` 一到直接把预载元素提升为主元素并续上队列，省掉「清 src → 重新握手 → 等首包」那段空白；开着交叉淡入时，在还剩 N 秒处两首叠着对拉音量（本首 1→0、下一首 0→1），交接后旧元素摘掉避免堆积。默认开的 EQ / 空间音效不再让它让路——预载元素被接进同一条 WebAudio 链（`Player.attachFX`），交接时把链路入口指到新元素的源节点，音色不跳。淡入用 50ms 定时器推进而不是 `rAF`：标签页不可见时 `rAF` 会完全停摆，那样「下一首会以 0 音量偷偷播完」。设置页新增「无缝播放」卡片，0 秒为真无缝，1–12 秒为叠化。
- **在线刮削**（`internal/scrape` + `internal/server/scrape.go`）：MusicBrainz 按 `recording + artist` 查，优先取 `primary-type=Album` 的发行组当专辑名，年份取 `date` 前四位；可选 AcoustID 指纹（`fpcalc` + 免费 key，设置页填 `acoustidKey`，热更新不用重启）。UA 带仓库地址、全局 1.05 秒节流，遵守它们的限速；限速/超时会原样告诉用户。**默认只查不写**：库里 🛠 → 在线补全标签 → 先看候选（标题/专辑/歌手/年份/匹配度），点「用这条」才落盘；「批量补 5 首」只挑缺歌手或元数据来自文件名的那些，上限 10 首。写库会带上年份，来源标记为 `scrape`。
- **桌面歌词小窗**（`web/desktop-lyric.js` + `web/lyric-window.html`）：歌词页「大字模式」旁边多一个「桌面歌词」，开一个独立小窗（`/lyric-window.html`），大号当前行 + 译文 + 播放/上一首/下一首 + 可点的进度条 + 字号 A-/A+ + 透明背景切换。主页面和小窗用 `BroadcastChannel('mplay-lyric')` 同步（250ms 节流推状态，小窗发 `sync/play/pause/prev/next/fwd/back/seek` 回来），双向可控；关了再开、换个窗口打开都不会失联。小窗脚本走独立文件，符合 `script-src 'self'`。
- **两处踩坑修掉**：`getAlbumList2` 等接口的 `created` 曾输出成 `56923060992-01-18…`（曲库里的 ModTime 是纳秒），改成 `time.Unix(0, ns)` 后正常；无缝播放换掉 `<video>` 元素后，账号模块的进度上报会找不到 `#video`，现在换元素时搬 `id`、发 `mplay:element` 事件让账号模块重绑。
- 版本号提到 `v3.4.1`。



这一版补的是上一轮横向对比里被点名的短板：没有账号、多人共用一份数据、库管理只能一首一首手改。

- **简单注册，零账号仍然是单人模式**：没人注册时行为和 v3.3.0 一模一样——打开就能听，本机直连就能写。第一个注册的人自动是管理员；注册第二个人才真正进入多用户模式。用户名 2–32 字符（支持中文），密码 ≥6 位，用 `pbkdf2-sha256`（12 万次迭代、随机盐、定长比较）存 `users.json`，文件 0600。
- **会话走 HttpOnly Cookie**：登录后种 `mplay_session`（SameSite=Lax，45 天），前端完全不碰 token；中间件 `identify` 把用户解析进请求上下文。多用户模式下写接口允许「登录会话 / 本机直连 / 访问令牌」三选一；曲库读接口仍然开放，不登录也能听同一个屋檐下的歌。
- **每人一份收藏、列表与播放进度**：`favorites.json` / `playlists.json` 的条目多了 `owner`，`/api/favorites`、`/api/playlists` 按账号作用域；`progress.json` 记录每人每首的 `pos/dur/plays/done`（每人上限 600 首，最旧的淘汰）。匿名访问这些接口返回空列表 + `loginRequired:true`，不会串号。
- **续播与最近播放**：播放页 `loadedmetadata` 时拉 `/api/me/progress/{id}`，位置在 5 秒之后、距结尾 3 秒之外就自动跳回去并提示；`timeupdate` 每 10 秒上报、暂停/播完/关页面（`sendBeacon`）补报。账号面板里「最近播放」按未播完筛选，点一下 `#/player?play=<id>&t=<秒>` 接着听。
- **「自己的曲库」= 共享目录 ∪ 私人目录**：每个账号可以加自己的目录（`/api/me/roots`），这些目录只有本人可见，匿名和其他账号在列表、搜索、`/media/{id}`、`/cover/{id}` 里都看不到——按 ID 猜也拉不到。
- **老数据不丢**：第一个账号注册时，历史上没有 owner 的收藏/列表自动认领给它，v3.3.0 攒下的收藏不会变成孤儿。
- **批量改标签**（`POST /api/library/tags`）：一次最多 500 首，字段 `title/artist/album/albumArtist/year/genre/comment`，值可以是模板（`{title}{artist}{album}{albumArtist}{year}{ext}{dir}`），支持 `dryRun` 预演和 `onlyEmpty` 只补空。写 MP3 走「只换点名的那几帧」的合并写入，USLT 歌词、SYLT、APIC 封面和其它帧原样保留；FLAC 重建 Vorbis comment 后流式重写音频区。M4A/MP4 明确返回「不支持写标签」，不会悄悄写坏文件。
- **批量重命名**（`POST /api/library/rename`）：模板默认 `{artist} - {title}`，相对当前目录；模板里的 `/` 会建子目录，非法字符替换为空格，同名冲突先报出来不覆盖，`.lrc` 侧车跟着一起改名。`dryRun` 缺省就是 `true`，必须显式传 `false` 才落盘。
- **重复检测 + 回收站**（`GET /api/library/duplicates`、`POST /api/library/trash`）：按文件大小分桶、再按标题/时长聚类，给出「建议保留」那一条（带歌词/封面、路径更规整的优先），并算出清理后能省多少空间。删除一律是移到 `<缓存>/trash/<时间戳>/`（带同名 `.lrc`），不做物理删除，随时能捞回来。
- **界面**：新增右下角账号按钮（未登录时是登录入口，登录后是「我的」面板：收藏数、最近播放、我的目录、管理员可见的账号管理）和 🛠 库管理面板（筛选 → 勾选 → 批量标签/重命名预演与写入、重复组一键清理）。两者都是独立脚本、由 JS 注入样式，符合 `script-src 'self'` 的 CSP。
- 版本号 `v3.4.0`；Android/HarmonyOS 壳不需要跟着改，重新打包即带新网页。

## v3.3.0 · 手机端发布：Android APK + HarmonyOS 客户端

- **Android 装完就能用，不连电脑也能播**：APK 里直接带着 Go 服务（静态编译的 `linux/<abi>` 二进制以 `lib/<abi>/libmplay.so` 的名字放进 APK，运行时从 `nativeLibraryDir` exec），Java 壳只负责起进程 + 一个全屏 WebView。启动后自动扫 `/sdcard/Music`、`Download`、`Movies`、`Podcasts`、`Recordings`，无需配置。
- **不需要 NDK / gradle / gomobile**：`scripts/package-android.sh` 用 `aapt2 + javac + d8 + apksigner` 手工成包，只需要 `ANDROID_HOME` 里已有的 build-tools 和 platform。正式包 `arm64-v8a + armeabi-v7a` 约 7.8MB。
- **权限与后台**：首次启动引导「所有文件访问」（否则读不到旁挂 `.lrc` / 封面），再申请媒体权限；前台服务 + 通知保住进程，锁屏/切后台不中断播放。
- **手机端适配兜底**：WebView 强制 `mediaPlaybackRequiresUserGesture(false)`（列表连播不用每首都点）、`textZoom=100`（系统字体放大不撑破布局）、视频全屏交给 `onShowCustomView`；模拟器（ranchu/swiftshader）自动退回软件渲染层。
- **修掉旧内核的假报错**：旧版 Android WebView 在切播放页/重设 `src` 时会抛一次空 error，界面显示「播放失败」但音频还在走。现在错误延后 600ms 复核，元素确实停住才报。
- **HarmonyOS NEXT 真出包了**：4.x 及更早系统直接装这个 APK；NEXT 不再兼容 APK、也不允许执行自带二进制，所以给的是 ArkTS + WebView 客户端（`packaging/harmony`），填电脑地址即用同一份网页。
- **`scripts/package-harmony.sh` 一条命令出 HAP**：自动装 hvigor（华为 npm 源）→ 编译 → 签名 → 验签。不用 DevEco Studio，只要 OpenHarmony 5.0.0(API 12) SDK + Node + JDK。产物 `dist/mplay-<版本>-harmony.hap`（约 590K）。
- **签名打通**：用 SDK 自带根证书现签 app 证书，证书链只能放 `leaf + root`（把中间 CA 拼进去会 `verify certificate chain failed`）；profile 的 `bundleName`/版本/有效期/`distribution-certificate` 全部按构建改写。华为正式签名用 `HARMONY_KEYSTORE`/`HARMONY_APP_CERT`/`HARMONY_PROFILE_P7B` 切换。
- **发布流程接上手机端**：`make mobile` 出 APK + HAP；`release.yml` 新增 `android`、`harmony` 两个 job，打 tag 时一起进 Release。
- 版本号提到 `v3.3.0`；桌面/服务端二进制行为不变。

## v3.2.2 · 去掉曲库统计行 + 手机端界面适配

- **移除曲库页标题下那一行统计**（「共 N 个音视频 · 音频 · 视频 · 有歌词 · 待配 · 纯音乐 · 体积」），曲库页更干净；四个统计卡本身保留，仍然可以点击筛选/整组播放。
- **手机端重排**：顶栏压成两行（品牌+搜索同一行、导航标签横滑），曲库操作按钮两列铺满，统计卡两列且「有歌词/待配歌词」不再折行，筛选与排序改竖排、搜索框占满一行，页脚收成一行横滑。
- **修掉横向溢出**：音源失败提示里的长 URL 原本会把页面撑到 1030px（手机上右侧被裁、搜索按钮看不见），现在 `overflow-wrap:anywhere` 折断长串，390px 下 `scrollWidth` 与视口一致。
- 播放页控制键在窄屏允许换行并收紧间距；搜索框字号 16px，避免 iOS 聚焦时自动放大。
- 实测 390×844：曲库、搜索、设置、播放四个页面均无横向滚动，底部迷你条与页脚不遮挡内容。

## v3.2.1 · 酷我「显示完整却只能听提示音」：识别 + 自动换源 + 本地缓存

- **真相不是请求头，是版权门**：酷我对收费/受限曲目照样返回一个能播的 mp3，内容是固定 11.31 秒的「请使用酷我客户端播放」提示音（文件指纹 `181521` 字节、ETag `43fe5f6460e49afdf0bc2340012fe7b5`）。实测换 `kwplayer`、iPhone、Android、桌面 Firefox 四种 UA，解析出的还是同一个文件，加客户端请求头拿不到整首。
- **播前先验身**：`ResolveKuwo` 解析后只取 1 个字节读 `Content-Range` 总长和 ETag，命中提示音指纹就返回 `ErrKuwoClientOnly`，并记住该 rid 10 分钟，不再让用户听一句「请使用客户端」还以为是卡了。
- **同曲自动换源**：搜索结果缓存里按 key 回查歌名/歌手，去网易云、酷狗并行找同名曲（同歌手优先），解析后再探一次长度过滤试听片段；成功就把响应头写成 `X-MPlay-Fallback: 网易云音乐`，前端无需改动即可继续播。实测「晴天」酷我只给提示音，0.4 秒内换成网易云 112 秒完整版。
- **在线音频本地缓存（不设上限）**：完整播放过一次的音频落到 `<缓存目录>/online-audio/<音源>-<id>.mp3`，再次播放由 `http.ServeContent` 直接本地服务（Range/HEAD 都支持），响应带 `X-MPlay-Cache: hit`。不设容量上限、不按时间清理，缓存只增不减；要清理手动删 `online-audio` 目录即可。
- **只缓存能合法在线播放的内容**：不做解密、不伪造会员凭证；换源只取各平台本来就对外开放的免费版本。
- 新增单测覆盖提示音指纹判定、歌名归一化、整段/局部 Range 判定与缓存 key 白名单。

## v3.1.0 · 在线搜歌接通网易云 / 酷狗 + 后台并发搜索与缓存刷新

- **音源从 1 个能用的变成 3 个**：新增网易云音乐、酷狗音乐的歌曲搜索。之前顶栏搜中文歌基本只剩酷我一个源（iTunes 对中文查询几乎无结果、Internet Archive 在本机网络下 8 秒超时、Jamendo 需要 client_id），所以「搜不到」的根因是源太少，不是没有并发。
- **只走官方入口，不破解付费**：网易云用站内搜索 + 官方外链播放（免费曲目 302 到 CDN，会员曲目如实报错）；酷狗用搜索接口 + 直链现解析（付费曲目返回 `status=0`，页面提示换源）。搜索层已去掉「不内置第三方抓取地址」的旧自我约束注释，改成「只走各平台自己的搜索接口和外链播放，不破解加密、不绕过付费」。
- **后台并发 + 单源超时**：每个音源一个 goroutine，单源 6 秒、整体 7 秒封顶，先回来的先上屏；慢源不再拖住整次搜索。
- **三层缓存**：单源结果缓存 5 分钟（失败只缓存 45 秒）+ 并发单飞（同词同源并发只打一次外网）+ 落盘搜索缓存。落盘缓存超过 20 分钟时，先把旧结果返回给前端，再后台重搜写回（stale-while-revalidate），下次搜索直接命中新结果。
- **同源代理播放**：`/api/kuwo/stream`、`/api/netease/stream`、`/api/kugou/stream` 由 302 改为代理音频字节并透传 `Range`。原因：跨域媒体接 WebAudio 会被浏览器按静音处理，频谱/波形全是 0；同源代理后在线歌曲也能出可视化，拖动进度条只取需要的片段。
- **搜索排序**：按「歌名精确 > 前缀 > 包含 > 歌手命中」排，完整曲目优先于试听；去重时酷我（直链最稳）优先保留。
- **设置页**：在线音源新增「网易云音乐」「酷狗音乐」开关，切换会重置搜索缓存指纹（`mplay-search-5`），旧缓存自动失效。
- 结果卡片上，会员/付费曲目会多一个「可能需会员」徽标，避免点了才发现播不了。

## v3.0.3 · 自动更新下载走 GitHub API asset，国内网络可用

- **修复「检查得到新版本、下载却失败」**：`browser_download_url` 指向 `github.com`，部分网络（含本机）连接超时或返回一小段 JSON/错误页。现在优先用 `https://api.github.com/repos/<repo>/releases/assets/<id>`，带 `Accept: application/octet-stream` 下载，API 会 302 到实际存储；失败再回退标准地址。
- **下载超时从 45 秒放宽到 10 分钟**：10MB 桌面包在慢网络上不会被总超时掐断；API 元数据查询仍是 45 秒。
- **后台下载失败不再静默**：`/api/update` 的 `error` 会显示失败原因，日志同时打印 `[update] 后台下载 vX 失败: ...`；页面轮询能看到，不用等用户点按钮才发现。
- **实测真实链路**：v3.0.1（新代码）→ GitHub latest v3.0.2：自动检查 → API asset 下载 9.8MB → SHA256SUMS 校验 → 解包 → `mplay -version` 二次校验 → `Ready` → POST 覆盖 → 重启为 v3.0.2。全程 1 分钟左右。
- 上一版 `v3.0.2` 的更新器仍走 `browser_download_url` 且 45 秒超时；在 GitHub 直连受限的网络里，从 v3.0.2 自动升到 v3.0.3 可能失败，需要手动安装一次 v3.0.3（或等网络恢复）。装到 v3.0.3 后，后续版本自动更新走 API asset，不再依赖 `github.com` 直连。

## v3.0.2 · 自动更新：后台预下载 + 退出静默安装

- **自动发现**：桌面版启动 20 秒后后台检查一次最新 Release，之后每 6 小时一次；有新版本立即在后台下载、校验、解包，不打断当前播放。
- **更新提示**：顶栏新增「新版本 vX · 重启安装」徽标，设置页同步显示「已下载 / 后台下载中 / 上次检查」。下载完成后按钮变成「重启并更新」，无需再等下载。
- **两种安装时机**：点「重启并更新」立即覆盖并拉起新进程；什么都不点，正常关闭窗口/退出时也会静默覆盖，下次打开就是新版本。曲库、配置、缓存不动。
- **拒绝错误 Release**：不再只看 `tag_name`，优先读 Release notes 第一行 `## vX`。上游 `v3.0.0` 的 tag 实际指向 2.3.6 的代码、notes 也写着 `## v2.3.6`，现在会按 2.3.6 判断并明确提示「tag 与发布说明不一致」，不会把 3.0.x 用户降级。BOM 开头的 notes 也能识别。
- **下载后再验一次**：覆盖前执行下载包里 `mplay -version`，实际版本必须高于当前版本、且不低于 notes 版本，否则拒绝覆盖。
- **只允许本机触发**：`POST /api/update` 除桌面版外还要求请求来自回环地址；带 token 的远程请求也一律 403，避免远程覆盖主机上的 App。
- **macOS 签名**：覆盖 `MPlay.app/Contents/MacOS/mplay` 后同步更新 `Info.plist` 的 `CFBundleShortVersionString/CFBundleVersion`，再执行 `codesign --force --deep --sign -`；实测更新到 3.0.3 后 `codesign --verify --deep --strict` 通过。
- **Windows**：运行中的 exe 不能覆盖，仍走 `.cmd` 等 PID 消失后 `copy /Y`；退出安装不强行拉起新窗口，重启安装才 `start`。
- `MPLAY_UPDATE_REPO` 可指定 fork 的发布仓库，`MPLAY_UPDATE_API` 可指向自建镜像/测试服。

## v3.0.1 · 桌面版自动更新

- 桌面版新增「设置 → 版本更新」：自动向 GitHub 查询最新 Release，显示当前 / 最新版本与更新说明。
- 一键更新流程：按本机平台挑选正确的桌面包（macOS 取带 `MPlay.app` 的 `macos-universal.zip`，跳过 `-cli` 包）→ 下载 → 用 Release 里的 `SHA256SUMS` 校验 → 解包出 mplay → 覆盖自身。
- 覆盖后自动重启：Unix 走 `launch-mplay` / `start-mplay.sh`，先收掉旧的 urlbox 子进程再拉起，不会留下两个窗口；Windows 因为不能覆盖运行中的 exe，改为等 PID 消失后 `copy /Y` + `start`。
- macOS 覆盖 `.app` 内二进制后自动 `codesign --force --deep --sign -` 重签，避免签名失效打不开。
- 前端启动时静默检查一次（10 分钟缓存，`?refresh=1` 强刷），有新版本在设置卡片里亮出「下载并更新」；更新后轮询 `/api/version`，版本变了自动刷新页面。
- 只对桌面版启用：服务端 / 容器版调用 `/api/update` 返回 `enabled:false`，`POST` 直接 403，避免远程覆盖正在跑的进程。
- 已知边界：只替换 mplay 本体，不更新 `urlbox` 外壳；Windows 分支未在真机验证。

## v2.4.3 · 7 种 WebGL 3D 频谱

- 新增独立 `web/viz3d.js`：一个全屏三角形 + fragment shader，不引入 three.js，不依赖 CDN。把 48 段频谱压成 16 段 uniform，直接驱动画面的大小、亮度、流速与光晕。
- 7 个新样式，设置页「频谱样式」与音效面板里都能选，双击频谱也会进入循环：
  - **节奏跳舞 1 · 霓虹舞台**：合成波太阳、透视网格、环形频带；
  - **节奏跳舞 2 · 水光舞台**：水面波纹、太阳倒影、频带灯柱；
  - **酷波球 · 流体球**：domain-warp 噪声球体、轨道粒子；
  - **节奏云雾 · 体积雾**：4 层伪体积雾、顶部光柱；
  - **选择性辉光**：只给主环与月牙加 halation，背景保持干净；
  - **电影泛光**：8 个漂浮光团 + 柔和 halation + 横向 flare；
  - **粒子链 · 连动星链**：12 个节点、连线、沿边传输的音频火花。
- 增加低频 onset（起音）节拍检测：取 48 段频谱最低 7% 频带做自适应阈值，鼓点到来时把 `uBeat` 冲到 1 再指数衰减；太阳/球体/雾心/星链节点会随鼓点脉冲。不锁定固定 BPM，换歌也能跟低频节奏。
- 3D 模式会把封面让位给频谱，曲名/歌手保留在左下角；其他 Canvas 样式保持原样。
- WebGL2 不可用、shader 编译失败或设备性能不足时自动回退到 Neon。
- 画布按容器尺寸渲染，像素上限约 110 万；`ResizeObserver` 跟随窗口/布局变化。
- 增加 `viz-3d-on` 舞台态、`viz-webgl` 样式与对应 CSS；旧样式与新样式可来回切换，不残留 canvas。

## v2.4.2 · 响度优先默认（-10 LUFS）

- **先说结论：B 站没有额外的“音质算法”。** 对 `BV1ZS4y1c7SE`（《Drown》）取 30280 音轨实测：44.1kHz 立体声 AAC，整体响度 **-7.4 LUFS**、真峰值 **+2.1 dBFS**，有 **25,385 个采样点削顶**；本机 `ZABO/Drown.mp3`（320kbps）是 **-14.0 LUFS**、真峰值 **-2.0 dBFS**、0 削顶。
- **频谱几乎一致，没有人耳可闻的低音激励/EQ 改写。** 20–60Hz、60–120Hz、120–250Hz 等分频能量相对总能量的占比，两边差距都在 0.5dB 内；B 站主要就是把同一首母带**整体推响 +6.6dB**，再靠削波/限制器压峰值。
- **所以“更好听”主要是响度错觉**：更响的版本在 AB 对比里几乎必然显得更清晰、更有冲击力；但 +2.1dBTP 和 2.5 万采样削顶不是高品质，而是失真。
- **移植方式**：不照搬 -7.4 LUFS 的削波母带，改为把响度归一化目标从 `-14 LUFS` 提到 **`-10 LUFS`**，保留 `-2dB / 20:1` 限制器兜峰值；比原版明显更响，但尽量不产生硬削波。
- **没有默认加低音激励**：分频测量显示 B 站音轨并没有低频增益，盲目加 Bass Boost 会让所有人声/底鼓变浑，属于错误归因。
- 设置页文案同步为「目标 -10 LUFS」；旧的 `localStorage` 音质设置继续保留，用户手动改过的值不覆盖。
- 验证：`go build ./...`、`go test ./...`、`go vet ./...`、全部 `node --check` 通过。

## v2.4.1 · 列表单击 mini 播放 + 默认音质更响亮清晰

- **列表单击不再跳播放页**：曲库、搜索页「曲库命中」、搜索结果卡片、收藏、播放列表里的单击播放都留在当前页，用底部 mini 条播放；双击整行/播放按钮才进播放页。首击已经起播，双击只做视图切换，不会重新加载音频。
- **保留滚动位置**：mini 播放不再触发 `scrollTo(0,0)`，点在列表第 20 首不会把页面弹回顶部。
- **播放页来源记录**：从 mini 条或双击列表进播放页时记录来源，返回键能正确回到搜索/收藏/播放列表，而不是一律回曲库。
- **音质增强默认值集中管理**：`MPPlay.FX_DEFAULTS` 统一 `upsample/loudness/comp/gate/exciter/widen` 等默认值，播放引擎、设置页、音效面板「恢复默认」不再各写一套。
- **更响亮**：响度归一化目标从 `-16 LUFS` 调到 `-14 LUFS`，最多仍只修 ±12dB；末端限制器 `-2dB / 20:1` 兜峰值。
- **更脆更清晰**：激励器默认 45% → 52%，高频段压缩补偿 1.10 → 1.28（约 +2dB），齿音、泛音和人声细节更突出；立体声拓宽 25% → 20%，避免为了“宽”把声场拉散。
- **旧设置迁移**：`localStorage` 里仍是 v2.4.0 原厂默认（全开、45/25）的，升级后自动切到新默认；用户手动改过的值保留。
- 验证：`go build ./...`、`go test ./...`、`go vet ./...`、全部 `node --check` 通过；Playwright 实测曲库/搜索页/搜索卡片单击停留当前页并出现 mini，双击进播放页，设置页默认值为全开、52/20。

## v2.4.0 · 酷我搜索直链 + 批量音频入库

- **酷我搜索换成站内新版接口**：`www.kuwo.cn/search/searchMusicBykeyWord` 为主，旧 `search.kuwo.cn/r.s` 自动回退；结果保留稳定的 `/api/kuwo/stream/<rid>`，不把带签名的临时地址写进缓存。
- **真实直链**：新增 `GET /api/kuwo/link/{rid}`；`/api/search?q=...&direct=1` 会为前 8 条酷我结果补 `direct` 字段（4 并发、单条 6 秒超时）。直链带 token 和十六进制时间戳，约 30 分钟过期，只现取现用。
- **搜索缓存持久化 + 对端共享**：搜索结果继续落 `search-cache.json`，重启后仍可命中；同一令牌的 mplay 节点会自动收到 `pushShared` 广播，对端没有本地缓存时直接复用共享结果，不重复打酷我。
- **后台异步保存**：默认开启「搜索后自动保存音频」；2 个 worker、最多 80 条/批、每条间隔 300ms，把酷我搜索结果里的音频全部下载到本地曲库。每个搜索词 4 小时内只自动入队一次，避免重复下载。
- **试听片段拦截**：酷我对 VIP / 付费曲目常只返回 11~30 秒的试听片段。用搜索结果时长做校验：源时长 > 120 秒而文件 < 60 秒，判定为试听片段并删除，任务标记失败原因，绝不把残片永久入库。
- **文件名固定为「歌曲名字(歌手名).mp3」**：例如 `生活如霜(烟嗓船长).mp3`；同名文件自动加 `(2)`，不覆盖。酷我漏转义的 `u0026` 会还原成 `&`，避免歌手变成 `烟嗓船长u0026DJ佳丽`。
- **Web 批量下载**：搜索结果卡片左下角可勾选，顶部出现「全选可下载 / 清空 / 下载选中(n)」；提交后轮询 `/api/download/batch/{id}` 显示进度，完成后刷新曲库。移动端保持单列布局。
- **API**：`POST /api/download/batch` 提交批量任务（202 返回 `jobId`），`GET /api/download/batch/{id}` 查进度，`GET /api/downloads` 看最近任务；单曲 `/api/download` 与队列共用同一套解析、校验、标签、入库逻辑。
- 验证：`go build ./...`、`go test ./...` 通过；真实酷我搜索 → 直链 → 后台落盘 → 重启 → 对端共享 → Web 多选批量下载全链路已跑通。

## v2.3.7 · 克拉尼沙盘频谱

- 新增频谱样式「沙盘 · 克拉尼沙纹」：在设置页、播放器音效面板样式下拉、频谱双击循环里都可选。
- **按真实沙盘建模**：方形板取单一驻波模态 `Z = cos(mπx)cos(nπy) − cos(nπx)cos(mπy)`；沙粒先被波腹的振动抛起，再沿 `|Z|` 下降方向滑到节线停住，形成沙纹。空中阶段只受重力、保留水平惯性，不再被节线“拖着走”。
- **音频驱动形态**：频谱质心 + 高低频亮度映射到 18 组 `(m,n)` 模态，不同歌曲 / 段落会得到十字、蝶形、网格、花瓣等不同节线；模态需稳定 4 拍且至少保持 2.2 秒才切换，避免跟着频谱抖动来回跳图。
- **沙粒跳动**：能量决定起跳概率与高度，波腹跳得高、节线只微颤；腾空沙粒带板面影子并按高度放大，能直接看出“沙被震起来”。
- **布局**：沙盘模式下封面让位，托盘偏右、曲名 / 歌手在左侧浅色显示；移动端在标题下加渐变遮罩，长标题也不会糊在沙纹上。
- 沙盘配色沿用「频谱配色」的强调色边框与起振光晕，沙粒本身保持暖沙色。

## v2.3.6 · 刷新后保留歌曲来源路径

- 修复刷新播放页后，顶部路径退回「曲库 › 正在播放」的问题。
- 原因：启动时先渲染 `player` 视图，断点续播会话随后才恢复 `S.origin` 与当前歌曲，路径没有二次重绘。
- 恢复会话完成后，如果当前仍在播放页，立即重绘 `player-path`；列表、收藏、搜索进来的歌在刷新后都能保留原来的多级路径和「返回上一级」。

## v2.3.5 · 播放页高度自适应，短窗口不再出现滚动条

- **播放舞台随视口收缩**：桌面窗口高度不足时，`#view-player` 不再按 16:9.4 的固定比例把页面撑高，改为把剩余高度分给舞台；播放条、歌词面板保持在窗口内，页面不产生纵向滚动条。
- **`art-inner` 改为自适应高度**：容器不再依赖绝对定位的固定高度，配合舞台 flex 收缩。
- **封面等比缩放**：用容器查询单位按舞台实际高度约束封面，`16:9.4` 在短窗口被压缩时封面不再被上下裁切，仍保持 1:1 圆角方形。
- 验证 1440×900、1280×720、1024×640、1440×700、1280×600 均无页面滚动；大窗口（1920×1080）保持原来的舞台比例。

## v2.3.4 · “51pwn” 应用图标

- **新图标**：以 `51` 为主字标、`pwn` 为终端式下标的定制图标，奶油白 / 烧橙 / 湖泊夜色三色；5 的横画里有两道错位扫描线，1 的底部接入声波折线，把“播放器 + 51pwn”放在同一个轮廓里。
- **正式资源**：生成 `assets/AppIcon-1024.png`、`AppIcon.iconset` 与 `AppIcon.icns`；桌面打包自动写入 `Contents/Resources/AppIcon.icns` 和 `CFBundleIconFile`，Dock、Finder、关于面板统一换新。
- **网页图标同步**：`/static/icon.png` 与 `apple-touch-icon.png` 换成同一套视觉，不再保留旧的橙色波形 favicon。

## v2.3.3 · 湖泊夜色色盘：所有颜色从背景色计算

### 改了什么
- **外观改成背景色色盘**：设置页不再固定三套主题，改为 8 个预设（湖泊夜色 / 深海夜 / 松林夜 / 暮紫夜 / 陶土夜 / 晨雾白 / 沙丘白 / 雾绿白）+ 原生取色器；默认「湖泊夜色」。
- **所有 token 动态计算**：`web/palette.js` 只接收一个背景色，按 WCAG 相对亮度推导正文、次级文字、卡片、浮层、边框、强调色、按钮文字、滑块、阴影、收藏/危险/成功/信息色等；背景过亮或过暗时按该背景能提供的最大对比度截断，不会强行混到看不清。
- **对比度兜底**：正文目标 7.5:1（最多取背景能给的）、次级 4.5:1、辅助 4.2:1；强调色、危险、信息、成功、收藏等当文字用时也按 4.5:1 推；卡片/面板朝“远离文字”的方向混黑或混白，中亮度背景不会出现“浅字配亮卡”导致掉到 3:1。
- **全量色值审计**：对 21,600 个背景色（360 色相 × 10 明度 × 6 饱和度）逐组检查正文、次级、强调、卡片、次级卡片、按钮文字，全部达到可读阈值；语言切换会重算提示文案，不再残留英文。
- **重点修鼠标进度提示**：`.seek-hint` 不再写死深色底 + 未定义 `--fg`，改为 `float` 背景 + `--text` 文字 + 主题边框；晨雾白、湖泊夜色、任意自定义背景都能看清。
- **颜色遗漏审查**：迷你条、页脚、弹层遮罩、多选条、拖拽船坞、列表序号、收藏/危险/聊天/监听光晕、按钮悬停边框、播放按钮光晕、指针高光、禁用态文字等全部改为主题 token；只保留“视频画面上的白色字幕/封面角标”这一组固定 `--on-media`，因为底图不是页面背景。

### 验证
- 湖泊夜色：正文对比度 15.3:1，次级 4.6:1；进度条 hover 提示 15.3:1。
- 晨雾白：正文 15.3:1，次级 4.6:1；hover 提示 15.37:1。
- 任意高饱和 `#7a4dff`：正文 4.8:1、hover 4.85:1，卡片文字 6.38:1；中灰 `#777777`：正文 4.7:1、hover 4.66:1，卡片 6.45:1；纯黑、纯白、纯绿等极端背景也不低于阈值。
- 设置页 390px 宽 4 列色卡无横向溢出；`go test ./...`、`go vet ./...`、`node --check` 通过。

## v2.3.2 · 晨雾白迷你播放条歌名可读

### 改了什么
- **迷你播放条跟随主题底色**：不再写死 `rgba(20,25,34,.9)` 深色玻璃；改用 `color-mix(in srgb, var(--bg) 90%, transparent)`。晨雾白下变成浅色玻璃条，深色歌名不再压在深色背景上。
- **歌名与歌手文字显式取主题色**：歌名用 `--text`，歌手用 `--muted`，深色主题仍是浅字、晨雾白为深字，三套主题都不再靠继承碰运气。

### 验证
- 晨雾白曲库页弹出迷你条：背景为浅色 `color(srgb 0.933 0.949 0.973 / .9)`，歌名 `花海` 为深色 `rgb(23,32,51)`，歌手为 `rgb(86,101,122)`，实际截图清晰可读。
- 琥珀夜色下背景仍为深色、歌名为浅色 `rgb(238,241,246)`，没有把深色主题改坏。

## v2.3.1 · 共用配置的实例也能互相看见

### 改了什么
- **不再用「节点 ID 相同」判定自己**：桌面版和本机旧实例经常共用同一份 `config.json`，`nodeId` 必然相同；原逻辑在 `probePeer` 里直接把对方当自己跳过，导致桌面端明明有 600 多首旧实例曲库却只显示自己的。现在只按实际监听地址/端口排除自己。
- **共用 nodeId 的对端使用独立远端前缀**：同一 `nodeId`、不同地址的对端，拉快照后按地址哈希派生本进程内唯一的远端 ID，避免两台的远端歌曲前缀冲突、互相覆盖。
- **UDP 自发公告只丢自己这一条**：仅当公告端口等于本进程监听端口且 `nodeId` 相同时忽略；同一配置的另一个进程（不同端口）会正常进入发现池。

### 验证
- 新实例 8738（与 8737 共用配置、同 `nodeId`）启动后自动发现 8737：`/api/library` 合并为 **610 首**，`stats.total=610`，`swarm.nodes` 显示自身 + 远端 `Time9`（622 首）。
- 远端条目可直接播放：`/media/pae9d4501-8b71152e1612` 带 `Range: bytes=0-1023` 返回 `206`、`audio/mpeg`、1024 字节。
- `go test -count=1 ./...`、`go vet ./...` 通过。

## v2.3.0 · 令牌改为可选、默认曲库互通、晨雾白波形可见

### 改了什么
- **访问令牌不再是使用前提**：读接口（曲库、封面、媒体流、对端快照）默认开放，启动时不再显示「这个实例需要访问令牌…」提示条；令牌只用于远程写操作（修改配置、扫描等），本机操作不受影响。设置页文案改成「本机访问令牌（可选）」「服务端访问令牌（可选；远程写操作才校验）」。匿名访问仍然不能修改配置：远程写要么带正确令牌，要么直接 403/401。
- **自动发现不再要求同令牌**：本机 `8737–8747` 回环扫描和 UDP 组播都无条件启动；快照与媒体读接口匿名可读，所以两台令牌不同、甚至没有令牌的实例也能互相发现。对端聊天/共享搜索这类机器对机器写接口单独放行，不会因为令牌不一致互相看不见。
- **默认就能看到去重后的并集**：`/api/library` 的统计以前只在手写 `peers` 时按合并列表算，自动发现的对端不写 `Cfg.Peers`，于是出现「曲库 623 首、顶部却写共 1 个音视频」。现在统计始终按合并、去重后的列表计算。
- **去重更彻底**：本地合并前也先按同一套键去重，解决同一首歌放在多个扫描目录、或导入列表残留旧路径导致的重复行；跨机判定从「标题 + 歌手 + 字节数」改为「标题 + 歌手 + 类型 + 2 秒取整后的时长」，同一首歌重新压过码率、字节数不同也能合并，本地副本优先。
- **晨雾白波形图可见**：进度条底下的波形不再写死 `rgba(255,138,64)` 和 `rgba(255,255,255,0.22)`；播放段取 `--accent-rgb`，未播放段取与背景相对的 `--ink-rgb`（38% 透明度），深浅主题都清楚可见。

### 验证
- A（`tok-a`，1 首）/ B（`tok-b`，空库）两台实例：B 启动后自动发现 A，`/api/library` 返回 1 首、`stats.total=1`、来源为 `NodeA`；A 的匿名 `/api/library` 和 `/media` 均返回 200，远程无令牌写 `/api/config` 返回 401。
- B 点远端「花海」：`/media/paaaa0000-…` 返回 `206`、`audio/mpeg`、1024 字节；完整播放 `readyState=4`、未暂停。
- B 本地也放入同一首「花海」后，合并列表仍为 1 首，保留本地路径、不再出现远端重复行。
- 晨雾白播放页截图：`#seek-wave` 画布 506×28，未播放段实测 1154 个深色像素，进度条前半段为强调蓝色，波形不再消失。
- 页面启动无 `#auth-banner`、无控制台错误；`go test -count=1 ./...`、`node --check web/app.js web/i18n.js` 通过。

## v2.2.9 · 桌面版目录选择与自动发现修复

### 改了什么
- **「添加目录」不再像没反应**：输入框为空时直接打开系统目录选择框；非空时按钮同时绑定点击与表单提交两条路径，桌面 WebView 里隐式提交不触发也能保存。点击「打开本地文件夹」会先提示“正在打开系统文件夹选择框…”。
- **桌面实例能自动看到本机其他实例**：启动后扫描 `127.0.0.1:8737–8747`，同令牌的 mplay 会被加进对端池并立即拉一次快照，不再要求手写对端地址。桌面版因 8737 被旧实例占用而顺延到 8738 时，仍能看到旧实例的曲库并播放。
- **同一局域网自动发现**：有令牌的实例通过 UDP 组播 `239.255.77.37:8750` 每 10 秒宣告一次“节点名 + 监听端口”，收到后用本机令牌向 `http://来源IP:端口/api/peer/snapshot` 验证，同令牌才加入。公告里不放令牌或哈希。
- **自身地址用真实监听端口**：端口顺延后 `SetSelfURL` 改用实际监听地址，设置页也显示真实端口；避免把 8737 当自己、把本机算成第三台在线。
- **设置页不再被慢目录卡死**：`WatchStatus` 以前与目录遍历共用一把锁；媒体目录很大或挂在 SMB/外置盘上时，`/api/config` 会一直等目录遍历结束，表现就是「添加目录点了没反应」。现在遍历在独立锁里做，旧 watcher 继续工作，构建完成再原子替换。
- **灰白主题歌词列表看不清已修**：歌词行、翻译行、大字模式、KTV 逐字高亮原先写死浅灰 `rgba(238,241,246,*)`，在晨雾白背景上等于白底白字。现在中性文字/悬停底色/浮层背景全部用 `color-mix` 从主题的 `--text` 与基础 `--bg` 计算；晨雾白再按浅底提高混合比例，歌词正文对比度从 2.8:1 提到 5.0:1，toast、弹层、缩略图占位、在线/共享徽标也统一改成由主题色推导，不再出现只在深色主题下能看清的颜色。
- **测试不再污染真实配置**：`TestConfigPatchAcceptsPeers` 用零值 `Config` 调 `Save`，落到了 `~/Library/Application Support/mplay/config.json`，会把媒体目录、令牌、节点 ID 清成测试值；已改为 `config.Load` 临时路径，并让 `Save` 拒绝空 path 的零值配置。

### 验证
- 本机旧实例 8737（579 首）+ 新实例 8744（1 首）：8744 启动 3 秒内自动发现 8737，曲库合并为 580 首，`swarm online=2/sharing=2`；点远端「003L 桃籽」`audio.currentSrc=/media/p698006e0-…`、`readyState=4`、持续播放。
- 远端流 `Range: bytes=0-1023` 返回 `206`、`audio/mpeg`、1024 字节。
- Chrome 设置页填入 `/tmp/mdesk/media2` 后点「添加目录」：配置写入、输入框清空、toast 提示；空输入点击会触发目录选择请求。
- 设置页 `/api/config` 在媒体目录扫描期间 20ms 内返回；添加目录可立即写入并提示。
- 晨雾白曲库/播放页/设置页截图核验：歌词行 `rgb(96,103,118)`、正文对比度约 5:1，翻译行约 4.4:1；toast 为浅底深字；音效弹层与设置页不再出现深底深字。
- `go test ./...`、`go vet ./...`、`node --check web/app.js` 通过；`TestConfigPatchAcceptsPeers` 不再写真实配置。

## v2.2.8 · 三套外观主题 / 全量在线共享

### 改了什么
- **外观主题**：设置页新增「外观主题」卡，提供「琥珀夜色 / 深海蓝 / 晨雾白」三套配色，点击即时切换。配色全部走 CSS 变量（`--bg`、`--panel`、`--accent-rgb`、`--ink-rgb`、`--shadow-rgb`、`--knob`、`--on-accent` 等），布局与动效不变；浅色主题单独修正顶栏、播放舞台标题/歌手和标签的对比度。
- **主题持久化**：选择写入 `localStorage` 的 `mplay.theme`，刷新、重开标签页都保持；非法值自动回落到「琥珀夜色」。
- **在线共享固定开启**：删掉设置里的共享开关。旧配置的 `share:false`、`MPLAY_SHARE=0` 与旧客户端 `POST /api/config {"share":false}` 都不再生效，启动即全量共享；设置页改为「自动共享中」状态和在线/共享台数。
- **导入列表也进入 P2P**：导入时把列表里存在、但不在媒体目录的本地文件补进曲库并固定，下一次全量扫描不会删除；启动时也会补一遍旧列表。所有本地曲库与可播放的导入曲目都随快照发出。
- **跨实例去重**：快照按 `歌名 + 歌手 + 文件字节数 + 类型` 去重后再发出；对端合并时仍优先本地副本，同一首歌在多台机器或扫描目录/导入路径各有一份时只显示一条。
- **本地也不重复显示**：导入的列表曲目如果曲库里已有同歌名、同歌手、同字节数的文件，不再加第二行，只把列表条目对回原曲（标题/歌手/ID 一起修正），列表照样可播。
- **自身地址过滤**：对端把本机地址当“别人”转告回来时，按监听地址识别并丢弃，顶栏不再把本机算成第三台在线。

### 验证
- 真实 Chrome 1280px：三套主题在曲库、播放页、设置页切换无控制台报错；`data-theme`、`--accent`、`--ink-rgb` 取到预期值；点「深海蓝」后刷新仍为 `ocean`，`.theme-opt.is-on` 正确。
- 双实例 A/B（均写 `share:false`）：A 快照仍返回 4 首，`share=true`；B 媒体目录只放 1 首重复「花海」，合并后共 4 首——本地「花海」保留、A 的 3 首带「节点A」并可点播。
- B 点远端「别的歌」：`audio.currentSrc=/media/paaaaaaaa-…`、`readyState=4`、持续播放；`Range: bytes=0-1023` 返回 `206`、`audio/mpeg`、1024 字节。
- 导入 A 的 4 首「本地同步测试」后，4 个可播放 ID 全部出现在 A 的 P2P 快照中。
- 额外把一首歌复制到媒体目录外、以 M3U 导入：曲库仍是 4 条（没多出重复行），列表该条 `playable=true` 并对回原曲 `f5fe7071ec6c`；P2P 快照 4 条；手动全量扫描、重启后都保持。
- `go test ./...`、`node --check web/app.js web/i18n.js` 通过；新增「扫描目录外固定文件跨扫描/重启保留」单测。

### 已知限制
- 旧版本客户端如果显式上报 `share:false`，本机仍会尊重对方的“不共享”声明；升级到 v2.2.8 后不会再出现这种状态。
- 扫描目录外的导入文件依赖原路径可读；移动/删除源文件后，下一轮扫描会把它从曲库移除。

## v2.2.7 · 各页标题与统计摘要吸顶

### 改了什么
- **列表页**：`共 N 张列表 · M 首`、新建 / 导入按钮和标题整块吸顶，滚动长列表时仍能看到总数。
- **收藏页**：`共 N 首 · 收藏跟着账号/实例走…` 与标题整块吸顶，向下翻收藏时说明始终可见。
- **搜索页**：标题、`歌曲 / 歌词片段` 切换，以及「按歌名/歌手搜索在线音源；标『试听』…标『完整』…」说明合并为一块吸顶，结果滚动时不会忘记当前搜索模式。
- **单张列表 / 设置页**：标题与 `N 首 · 进入后点任意一首…` 等摘要同样吸顶；曲库继续由 v2.2.6 的 `#lib-pin` 整块处理。
- 吸顶块只在真正吸住后显示深色底、描边和投影；760px 以下若块高于视口，块内可独立滚动。

### 验证
- 1280×560 列表页滚动 320px：页头 `top=77px`（顶栏 69px）、`共 9 张列表 · 36 首` 完整可见，`is-stuck` 生效。
- 收藏、搜索、单张列表分别滚动后页头均吸住，摘要文字完整在视口内。
- 搜索页初始说明原文与 `歌曲 / 歌词片段` 切换同时吸顶；390px 宽无横向溢出。
- `go test ./...`、`node --check web/app.js` 通过，Chrome 无控制台报错。

### 已知限制
- 各页页头包含标题和操作按钮，桌面约 90–110px、窄屏约 130–175px 高；屏幕很矮时会占用较多可视高度。
- 皮肤功能仍未开始，仅保留上一轮的工作量评估。

## v2.2.6 · 曲库页头吸顶 / 播放页返回路径

### 改了什么
- **曲库页头整块吸顶**：标题、统计卡、筛选、工具栏与「对端 xxx 在线 · n 首 · 未共享」状态行包进同一个吸顶块。滚动长列表时它始终停在顶栏下方，滚动越过后才加深底色、描边和投影，静止时不额外压一层厚面板。
- **播放页多级路径**：顶部新增面包屑，例如 `曲库 › 列表 › 本地同步测试 › 花海`，每一级都能点击回到对应界面；右侧「← 返回上一级」直接回到进入播放页前的列表 / 收藏 / 搜索。
- **返回来源持久化**：播放来源（含列表 ID、搜索词与模式）随断点会话保存，刷新或重开页面后仍能返回原来的列表，而不是只能退回曲库。
- **对端状态去重**：曲库状态行只显示手写配置的对端，本机自身和自动发现的节点不再重复显示成「对端 xxx」。

### 验证
- 真实 Chrome：导入式 4 首列表「本地同步测试」点第 4 首「花海」后，路径显示 `曲库 › 列表 › 本地同步测试 › 花海`，点「返回上一级」回到同名列表；点面包屑「曲库」回曲库。
- 曲库页 1280×600 滚动 260px 后吸顶块 `top=77px`（顶栏高 69px），状态行仍完整在视口内，且进入 `is-stuck` 深色状态。
- 390px 宽播放页面包屑无横向溢出，控制台无报错。
- `go test ./...`、`node --check web/app.js web/i18n.js` 通过。

### 已知限制
- 吸顶块包含统计卡与筛选，桌面约 280px 高；极矮窗口里会占用较多可视高度。760px 以下若吸顶块高于视口，块内可独立滚动。
- 多套皮肤未在本版实现，仅完成工作量与可行性评估。

## v2.2.5 · 同曲聊天跨机器广播 / 设置页瀑布分栏

### 改了什么
- **聊天人数跨实例合并**：`ChatPresence` 新增按来源（origin）分开保存的远端状态，`Status` / `Counts` / `chat-state` 推送统一返回「本机人数 + 所有远端人数」。同一份状态经 A→B→C 转告也只按 origin 计一次，不会重复相加。
- **P2P 广播与转发**：新增 `POST /api/peer/chat`，接收 `{origin,trackId,count,at,ttl}`，按 3 跳 TTL 继续转发；本机状态变化立即向已配置和已发现的对端广播，每 15 秒再把本地人数全量重报一次续期。远端状态 75 秒未续期自动过期，本机聊天仍按 60 秒过期。
- **按来源去重**：`ApplyRemote(count=0)` 清除该来源的该曲状态；同一来源重复同一人数不重复广播；绕回本机的 origin 直接忽略。
- **设置页改为瀑布分栏**：原来 `auto-fit` 网格按整行最高卡片对齐，短卡片下方留下大片空白；CSS 多列又因卡片不可拆而左右高度差很大。现在按「最短栏目」把 11 张卡片紧密堆叠，桌面 3 列、≤1100px 2 列、≤760px 1 列，切换宽度自动重排，390px 无横向溢出。
- **对端输入框只显示手写配置**：保存过的对端列表不再把本机自身与自动发现的节点写成 `名字=undefined`，避免误存自动发现结果。
- 版本号与文档更新到 2.2.5。

### 验证
- `go test ./...` 全绿；新增 `TestChatRemoteMergeDedupAndExpiry`、`TestChatRemoteSweepReportsExpiry`、`TestChatPresenceBroadcastsAcrossPeers`（两个真实 `httptest` 实例 + 双向 peer 池）。
- 真实双实例（127.0.0.1:8860 / :8861，共用媒体目录与同一令牌）Chrome 联调：A 开聊天后 B 曲库行即时出现 `💬 1 人在聊`；B 加入后两边都显示 `💬 聊天已开启 · 2 人在聊`；B 退出后 A 回到单人状态；无控制台报错。
- 设置页 1440 / 1000 / 390px 实测：卡片按最短列堆叠、无横向溢出；三列底边 1877 / 1956 / 1945px，基本齐平。
- `node --check web/app.js` 通过。

### 已知限制
- 跨实例合并要求两边算出同一个曲目 ID；同一文件放在不同本机路径时会得到不同 ID，不会自动按歌名归一。
- 远端状态依赖周期续期，实例挂掉后对端最多约 75 秒才会把人数清掉。
- 瀑布分栏在前端完成，关闭 JavaScript 时回退为 CSS 多列。

## v2.2.4 · 频谱配色修复 / 立体光影 / 指针跟随高光

### 改了什么
- **修复「频谱配色无法选择」**：音效与频谱面板里的动态配色下拉 `#fx-viz-color` 之前只渲染选项、没有绑定 `change`，选了颜色不生效。现在补上与设置页共用的 `setVizColor()` 监听；琥珀 / 荧光绿 / 电光蓝 / 冷白四种颜色选中即作用于当前频谱，并写入 `localStorage` 的 `mplay.vizColor`，重开面板与设置页都保持同步。
- **板块立体感**：顶栏 / 底栏、卡片、歌词侧栏、播放条与弹窗增加顶部内高光、底部暗边和更深的落影；鼠标悬停时卡片整体上浮并加强投影，统计卡变成有厚度的渐变卡片。
- **按钮与可操作区域**：按钮、筛选 chip、图标按钮、播放键、聊天 / 监测徽标、列表删除键统一加入渐变位移、上浮、描边与暖色光晕；列表行悬停浮起 2px，当前播放行额外带橙色轮廓光。
- **指针跟随高光**：所有按钮、卡片、曲库行、播放列表行与目录项增加一层跟随鼠标位置的柔光（`--mx/--my`），由 `bindPointerGlow()` 事件委托统一驱动，`rAF` 节流、不改 DOM 结构，列表重渲染后自动生效；`prefers-reduced-motion` 下关闭位移与光斑。
- **表单细节**：搜索框改为内凹并在聚焦时外发光，下拉框与滑杆拇指悬停有暖色描边光；键盘焦点环继续保留。
- 版本号与文档更新到 2.2.4。

### 验证
- `go test ./...` 全绿；`node --check web/app.js web/audiofx.js web/player.js web/i18n.js` 通过。
- 真实 Chrome：音效面板配色下拉选「荧光绿」后 `mplay.vizColor` 变为 `green`，设置页与重开面板均同步；LED 频谱像素统计绿色分量由 2,996 升至 100,925，确认颜色真实落到画布。
- 悬停检查：按钮 `transform` 为 `translateY(-2px)` 且带 `rgba` 阴影，指针变量 `--mx/--my` 正常写入；曲库行悬停上浮、光斑跟随；面板内下拉、开关、滑杆仍可正常点击。

### 已知限制
- 指针柔光依赖 `pointermove`；触屏设备只在点按瞬间更新位置，不主动做跟随动画。
- 极低性能设备上大量卡片同时悬停时，柔光与位移仍可能带来轻微掉帧。

## v2.2.3 · 同曲聊天状态 / 自动监测可见 / 音效即时保存

### 改了什么
- **每首歌的聊天状态**：播放页新增气泡按钮，曲库行新增 `💬 N 人在聊` 徽标。点开后打开 `https://chat.51pwn.com/?cnId=<曲目 ID 或歌名>&atRd=true&stChat=1`，同时把「这首歌有人开了聊天」通过 WebSocket `chat-state` 推给同一实例里正在听这首的其他人；对方无需刷新即可看到人数与提示。
- **状态只跟当前这首**：客户端 15 秒心跳，服务端 60 秒无心跳自动过期；切歌会清掉旧歌状态，关闭页面用 `keepalive fetch` 清空本客户端全部聊天状态。同一客户端同一时间只属于一首歌。
- **聊天接口**：新增 `GET /api/chat?track=&cid=` 查询人数与 self，`POST /api/chat {trackId,cid,active}` 开关状态；`/api/library` 和 WebSocket `hello` 都带 `chats` 快照，供列表徽标初始化。
- **自动监测可见**：曲库页头新增「自动监测 · N 个目录」状态，`/api/config` 与 `/api/library` 返回 `watch {enabled,roots,directories,debounceMs}`。监听仍在启动时建立，目录增删改约 1 秒内自动反映到列表，不需要先点「重新扫描」。
- **音效面板去掉“完成”**：滑杆/开关改动即时写 `localStorage` 并立刻作用于当前播放，关闭面板（× / Esc）不会丢设置；底部改为明确提示“所有修改即时生效，并永久保存在当前浏览器”，仅保留「恢复默认」。
- 版本号与文档更新到 2.2.3。

### 验证
- `go test ./...` 全绿；新增 `TestChatPresenceCountsAndSwitch`、`TestChatPresenceTTLAndHeartbeat`、`TestChatPresenceStopAll`、`TestWatchStatusReady`。
- 真实 Chrome 双实例（独立 localStorage）：A 点聊天后 B 约 1 秒看到 `💬 1 人在聊` 与列表徽标；B 加入后 A 气泡角标变 2；A 结束后 B 回到「聊天已开启」单人在线；B 关闭页面后 `/api/library` 的 `chats` 归零。
- 自动监测：新增文件 4→5 行、删除 5→4 行均在 8 秒内自动完成，未点扫描。
- 音效：面板无 `#fx-done`，激励器改 61 后 `mplay.fx.exciter=61`，刷新重开仍为 61。

### 已知限制
- 聊天状态目前在同一 mplay 实例的客户端之间共享，不跨 P2P peer；跨机器同曲聊天需要后续把 `chat-state` 并入 peer 广播。
- 聊天页本身由 `chat.51pwn.com` 提供；mplay 只负责拼参数、开窗与状态同步。

## v2.2.2 · 曲库实时刷新 / 增量扫描 / 三种新频谱

### 改了什么
- **重新扫描变快**：扫描不再对每个文件重建 `Entry` 和查同名歌词。文件仍在列表里、`size`/`mtime` 未变、目录内歌词/字幕集合也未变时，直接复用旧条目、跳过标签解析；只有新增/修改文件才进 worker 池。实测 4 首未变化曲库重扫 **3ms**（此前要几百毫秒到数秒）。
- **增删改实时进列表**：`fsnotify` 递归监听媒体目录，900ms 去抖后自动触发增量扫描；新增/删除/改名目录也会即时挂上监听。本地启动即监听，不需要先点一次扫描。
- **WebSocket 推送**：新增 `GET /api/events?token=…`，扫描开始/结束推 `scan-start` / `scan-done`（新增、移除、修改、找到、复用、耗时）。前端收到后只拉一次当前页，不再靠点完等整轮轮询。实测新增文件 **1.16s** 出现在列表，删除 **1.06s** 消失，均未点任何按钮。
- **扫描完成等待器**：点「重新扫描」先注册 waiter 再 POST，只接受发起时间之后的 `scan-done`，避免被点击前已在跑的旧扫描提前唤醒。WebSocket 不可用时仍保留 400ms 轮询兜底。
- **三种新频谱**：从 Phosphor 迁移 `VU 指针表`（左右两只、dB 刻度、阻尼指针）、`李萨如`（左右双示波屏、自动增益、X/Y 相位轨迹）、`涟漪`（左右双波源、低频脉冲外扩）。都避开中间专辑封面，桌面 1280 宽完整可见。
- **波形悬停时间预览**：鼠标在进度条上移动时显示目标时间，移动端隐藏。
- **歌词默认全开**：`writeSidecar` 默认改为 true（仍只写不存在的同名 `.lrc`，绝不覆盖），LRCLIB / 酷狗兜底 / 网易云片段搜索 / 自动缓存 / 共享均保持默认开；只有限流较严的网易云歌词源默认关。
- 版本号与文档更新到 2.2.2。

### 验证
- `go test ./...` 全绿，新增 `TestIncrementalScanReusesAndReportsChanges`（复用、新增、删除三类计数）与 `TestDefaultLyricSwitches`（默认开关）。
- 真实 Chrome：WebSocket `hello` + `scan-start` + `scan-done` 全部收到；新增/删除文件列表自动刷新；重扫 toast 显示「用时 3 ms（4 个未变化直接复用）」；三种新频谱均出图；波形 hover 显示 `2:16`。
- `node --check web/app.js web/player.js web/audiofx.js web/i18n.js` 全部通过。

### 已知限制
- 新频谱绘制在封面背景层，左右布局避开了封面，但极窄屏仍会被封面挤占。
- fsnotify 在部分网络文件系统（NFS/SMB）上可能收不到事件，此时仍可手动点「重新扫描」。

## v2.2.1 · 断点续播 / 音乐列表导入修复 / 双音箱频谱

### 改了什么
- **跨刷新记忆**：`localStorage` 保存上次队列（最多 400 条）、当前曲目与播放进度，每 3 秒节流写盘，
  `pagehide / beforeunload` 再强制保存一次；刷新或重开页面后自动重建队列、回到原曲目并从断点继续，
  超过 30 天的旧会话自动忽略。加载时会等 `loadedmetadata` 再 seek，不会出现「进度设了又被清零」。
- **修复「导入『音乐』」失败**：不再用 AppleScript 逐首遍历曲目（1124 首要 1 分 51 秒，必然撞上 20 秒超时），
  改为让「音乐」直接把资料库导出成 XML（实测秒级，远快于逐首遍历），再用现成的 XML 解析器入库；
  仅保留用户自己的命名列表，跳过系统聚合的 `Library / Downloaded`。
- **双音箱（一拖二）频谱**：新增第 10 种样式 `speaker`。左右两只箱体各带高音单元与低音纸盆，
  低频能量 + 时域 RMS 驱动纸盆上下位移与轻微缩放，并叠折环、防尘帽、扩散声波和 L/R 铭牌；
  底部一台小功放、两根喇叭线，模拟「一拖二」真实音箱随节奏工作。

### 验证
- 真实 Chrome 播放到 7.8s 后刷新：`paused=false`、进度从 10.8s 继续、曲名不变、仍停在播放页。
- 清空测试实例播放列表后点导入：返回 200，得到 `Music / 温情 / 纯音乐 / 经典-喜欢 / 超精`。
- 双音箱 1280×860 与 390×844 均无横向溢出；连续帧对比纸盆区域存在位移差异。
- `node --check` 全部通过，`go test ./...` 全绿。

## v2.2.0 · 新频谱引擎 / 波形进度条 / 语言热切换

### 改了什么
- 借鉴 Phosphor 的 CRT 视觉，新增 4 种真实频谱渲染器：`示波器`（时域波形，粗光晕 + 细亮线）、
  `LED`（16×16 段、峰值保持）、`频谱瀑布`（32 带 × 90 行滚屏）、`雷达扫描`（48 根径向条 + 扫描扇形）。
  统一叠 CRT 扫描线与四角刻度，配色可选 `琥珀 / 荧光绿 / 电光蓝 / 冷白`。
- 所有绘制共用同一份 48 段对数频带；频带映射改为 1.5 次幂，低频窄、高频宽，不再几十格挤在 bin1。
- 音频波形图：进度条下方新增 `#seek-wave` canvas，同源曲目用 WebAudio 解码取 200 个峰值，
  已播部分橙色、未播灰色；跨域 / 超大文件自动跳过，不阻塞播放。
- 音频维度：音效面板新增 5 组 EQ 预设（平坦 / 人声 / 低音 / 空气感 / 夜间），与频谱样式、
  配色、空间音效放在同一处；频谱上双击仍可循环 9 种样式。
- 语言切换不再 `location.reload()`：只重译 DOM、按当前视图重渲染并弹 toast，播放与进度完全保留。

### 验证
- 真实 Chrome：`scope/led/waterfall/radar` 四种样式均出图且随音乐变化；切换配色即时生效。
- 播放中把语言从中文切到 English：`window.__mark` 保留、`#video.paused === false`、
  `currentTime` 从 10.2s 连续走到 12.4s，页面未刷新。
- 波形进度条 200 峰值正常显示；`node --check` 全部通过，`go test ./...` 全绿。

### 已知限制
- 雷达/瀑布/示波器都绘制在封面背景层，封面会遮住中心区域；想看清中部可切回竖条或霓虹。
- 波形解码最多处理 60MiB 以内的同源音频；酷我这类跨域直链只显示普通进度条。

## v2.1.3 · 迷你播放条补上总时长

### 改了什么
- 迷你条时间从「当前时间」改成「当前 / 总时长」（`0:02 / 3:30`），时长未就绪时显示 `--:--`；
  拖动预览时同步显示目标位置与总时长。
- 窄屏不再隐藏时间：≤860px 时进度条回到行内，频谱给时间让位；≤520px 再收掉音量与循环按钮，
  保证「当前 / 总时长」始终完整可见，标题、上一首/播放/下一首仍在。

### 验证
- 390 / 700 / 1440 三档宽度真实 Chrome：时间均为 `0:01 / 3:30`；390 宽下迷你条
  `scrollWidth = clientWidth = 368`，无横向溢出。
- `node --check web/app.js`、`go build ./...`、`go test ./...` 全过。

### 已知限制
- 极窄（<360px）时标题会优先截断，时间不截断；音量入口在窄屏收到播放页/设置里。

## v2.1.2 · 瓦片配色修复 + 频谱移入封面背景 + 面板底部按钮常驻

### 改了什么
- 统计瓦片：`.tile` 显式写死深色底（`#13161e`）与高对比文字（`#e8edf6 / #b3bccb / #f2f5fa`），
  `.tile-main`/`.tile-play` 都加了 `appearance:none`、`background-color`、`font:inherit`，
  盖掉不同 webview 里 button 的 UA 白底；▶ 底色 `#1b1f29`、图标橙色 `#ffb37a`。
- 瓦片点击改成事件委托（`#lib-tiles` 上一个 click）：点 ▶、点 ▶ 里的 SVG 或按钮边缘都能命中；
  点 ▶ 不再触发筛选。慢网时 450ms 后给「正在载入集合…」提示，失败走 toastErr，不再静默。
- 频谱改成 `#art` 的背景层：`#viz` 从播放条下方移进 `.art` 内（`.art-viz`，绝对铺满、
  `mix-blend-mode:screen`、opacity 0.66），Neon 画布改为透明拖尾（`destination-out`），
  封面、标题、光晕都还在上层；视频播放时整层隐藏。
- 频带映射由 `i^1.7` 改成对数频带（20Hz–约 12kHz），48 根柱子铺满整个宽度，
  不再挤在左侧低频区。
- 「音效与频谱」面板底部「恢复默认 / 完成」加了 `.fx-actions`：`position:sticky; bottom:0`，
  长面板滚到任何位置都贴底可见（带毛玻璃与安全区内边距）。

### 验证
- 真实 Chrome：瓦片计算样式 `backgroundColor` 为 `rgba(0,0,0,0)`（main）与 `rgb(27,31,41)`（play），
  文字 `rgb(232,237,246)`；点 ▶ 内 SVG 起播成功（toast `Playing collection: Audio · 4 tracks`）。
- 频谱：`#art` 包含 `#viz`，canvas 784×460，播放中 `hidden:false`；桌面与 390×844 下背景柱子铺满宽度。
- 面板滚到 200/到底时 `#fx-done` 的 y 恒在视口底部（桌面 754/900，移动 704/844）。
- `go build ./...`、`go test ./...`、`node --check` 全过。

### 已知限制
- 频谱是真实音频数据的视觉化，极安静的频段仍会留空；不想看可切回其他样式或关闭动效。
- 桌面壳若缓存了旧前端，需要重启一次 mplay 才会看到新样式（静态资源是 `no-cache` 重验证）。

## v2.1.1 · 统计瓦片一键连播 + 酷我后台爬虫分片库

### 改了什么

首页统计瓦片加播放按钮
- `#lib-tiles` 由「整块可点」改成「容器 + 两个按钮」：`button.tile-main` 仍是点击筛选，
  右侧新增 `button.tile-play`（▶）把该集合直接当播放队列。四个集合都能连播：
  全部 / 音频 / 有歌词 / 待配歌词。
- 播放走 `GET /api/library?filter=<集合>&limit=300&sort=<当前排序>`，取回后
  用 `playItem` 起播第一首、其余进队列，toast 显示「播放集合：X · N 首」；
  空集合提示「这个集合里还没有歌」。
- 外层仍是 `div.tile`，`syncFilters` 的 `is-on` 高亮与键盘焦点不受影响。

酷我爬虫（后台异步，`internal/crawl`）
- 数据源仍是 `search.kuwo.cn/r.s`（www.kuwo.cn 站内搜索用的同一套；`api/www` 需要
  `kw_token`，不可用）。分页由 `music.SearchKuwoPage(ctx,q,page,rn)` 提供。
- 48 个内置种子关键词（歌手 + 曲风 + 语种），也可在设置页自己填，一行一个。
- 每条记录只落稳定字段：`rid/title/artist/album/duration/cover/query/at`。
- 分片库：`<cache>/kuwo-db/kuwo-0001.jsonl` …，单片硬上限 30MiB（31457280 字节）；
  写入前先算 `size+len(line)`，超了就滚动下一片，单片永不超过上限。
  `_index.json` 记录 `{version,next,count,shards}`，每 200 条落一次，`Close()` 必落。
- 去重：启动时把已有分片的 `rid` 全部读进内存，跨重启去重；上次抓过的歌不会重复落盘。
- 重启接续：若最后一片没写满，直接追加它，不再每启动一次就开新片。
- 起停：`POST /api/crawl/start`（`queries/pages/max/delayMs`，冲突回 409）、
  `POST /api/crawl/stop`、`GET /api/crawl/status`；未启用时 status 回 `{supported:false}`。
- 设置页新增「酷我爬虫」卡片：状态、当前关键词与页码、已存/抓取/去重/错误、
  分片列表（每片字节与条数）、库目录、关键词/页数/上限输入与刷新·停止·开始按钮。
  2 秒轮询，离开设置页自动停表。

### 验证
- `go test ./...` 全绿（新增 `internal/crawl` 的轮转/去重/重开追加/关键词清洗/Stop 用例）。
- 真实 Chrome：四个瓦片 ▶ 均可起播（toast 4 / 4 / 1 / 3 首），文字切换英文正常，
  390×844 窄屏瓦片 2×2 与爬虫卡片无横向溢出。
- 真实酷我：`周杰伦,花海`、`林俊杰,陈奕迅,邓紫棋`、`薛之谦` 三轮抓取，落盘
  `kuwo-0001.jsonl`(57) 与 `kuwo-0002.jsonl`(267)，`_index.json` 计数一致；
  重启后再抓仍是两片并追加到第二片；`stop` 2 秒内 `running:false`。

### 已知限制
- 30MiB 按 MiB 计（31457280 字节），不是十进制 30,000,000。
- 爬虫不会随服务启动自动跑，需要点「开始后台抓取」；页数 1–20、延时 ≥200ms 由后端夹紧。
- 分片只存元信息（不含音频/歌词），没有在 UI 里做分片检索；需要时直接读 JSONL。

## v2.1.0 · 音量 0–500%、霓虹频谱、音效面板与 DSP 增强链

### 改了什么

音量 100% → 500%（`web/player.js` / `app.js` / `index.html`）
- 音量语义从「0–1 直接写 `el.volume`」改成 0–5：≤100% 仍走原生音量，>100% 时把
  `el.volume` 钉在 1，超出部分交给 WebAudio 的 `boost` 增益节点，末端过限制器，
  不会出现浏览器层面的硬削波。
- 两处滑块（播放页 `#volume`、迷你条 `#mini-volume`）上限都是 500，填充按百分比
  映射；键盘 ±10%，双击复位 80%。
- 跨域 / 对端曲目建不了 WebAudio 链，>100% 会静默停在原生 100%，并在首次尝试时
  提示「该音源不支持超过 100% 的增益」。

音质增强链（升采样优先，用户要求默认开）
- 链路顺序：`升采样 → EQ(low 220 / mid 1.1k / high 4.2k) → 三段并联压缩(250 / 2500 分频，
  各 threshold -30dB, ratio 2.6) → 激励器(5.2kHz 以上 highpass + tanh WaveShaper，4× 过采样)
  → 噪声门 → mid/side 立体声拓宽 → 混响(空间音效) → 响度归一化 → 用户增益 → 限制器(-2dB, 20:1)
  → destination`。
- 升采样：`AudioContext({latencyHint:'playback', sampleRate:48000})`，激励器 WaveShaper
  `oversample='4x'`，默认开启；关掉则回落到设备原生采样率、`oversample='none'`。
- 响度：`kAn`（38Hz highpass + 4kHz +4dB shelf 做 K 加权）120ms 算一次均方并指数平滑，
  按 `-0.691 + 10log10(ms)` 估算 LUFS，目标 -16 LUFS，最多修 ±12dB。
- 噪声门：低于 -50dB 时轻微下压 12dB（不硬切，避免吃字）。
- 所有增益变更走 `setTargetAtTime`（时间常数 40–120ms），拖动滑块不会爆点。
- `wantFX()` 默认包含链路开关，所以同源曲库音频默认就建链；`canFX` 仍排除对端与跨域，
  避免 CORS 静音。

霓虹频谱（新 `Neon` 渲染器）
- canvas + DPR 缩放 + ResizeObserver；半透明拖尾而不是整屏清空。
- 发光竖条（底橙 → 中暖白 → 顶电光青）、`shadowBlur` 随幅值变化、顶部峰值点缓慢回落、
  地平线以下渐隐倒影、缓慢上升的装饰光点、随响度呼吸的径向光晕、地平线光带与横向扫描光。
- 自动增益：按当前整体响度做参照，安静的曲子也看得见起伏；暂停时以 30fps 跑低幅度呼吸波形，
  不会变成一块死掉的空框。
- 频谱数据优先复用音效链的分析器（`fx.an`），不再额外开一路隐藏播放；建不了链才退回装饰动画。

音效与频谱面板（新 `web/audiofx.js`）
- 播放页新增 `#btn-eq`，弹出「音效与频谱」：实时 LUFS、主音量（0–500%）、三段 EQ、
  超采样/响度归一化/多段压缩/噪声门开关、激励器与拓宽强度、空间音效、频谱样式、恢复默认。
- 面板与设置页的「音质增强」卡片共用同一份 `S.fx` 与同一组 `saveFx/saveEQ/saveSpace`，
  改哪边都立即生效并写 `localStorage`。
- 频谱双击（`#viz` / `#mini-viz`）循环切换：霓虹光晕 → 竖条 → 镜像 → 圆点 → 三段。
- 频谱默认样式改为 `neon`。

设置页
- 新增「音质增强」卡片（超采样默认开、响度、多段压缩、噪声门、激励器/拓宽滑杆、打开面板按钮）。

### 验证

- `node --check` 全部前端脚本通过；`VERSION=2.1.0 ./scripts/build.sh` 出 9.0M `bin/mplay`；
  `go test ./...` 全绿。
- 真实 Chrome（Playwright，8860 实例）实测：
  - 播放页霓虹频谱 canvas 有内容（`getImageData` 亮像素 8 万+），暂停时仍在呼吸；
  - 音量拖到 500 → `localStorage.mplay.volume = 5`、`<audio>.volume = 1`；
  - 钩 `AudioContext` 构造与节点工厂：1 个 `sampleRate 48000 / latencyHint playback` 的上下文、
    4 个 `DynamicsCompressor`（三段压缩 + 限制器）、1 个 `WaveShaper`；
  - `#btn-eq` 面板打开、LUFS 实时刷新（播放中 -14.1）；四个开关与两个滑杆写入
    `localStorage.mplay.fx`；恢复默认复位；
  - 双击频谱五次回到 neon，四种旧样式都能正常重建；
  - 设置页 `#card-fx` 与超采样默认勾选；中英双语切换无报错；390×844 窄屏布局正常；
  - 全流程 `pageerror` / console error 为空。

### 已知限制

- 500% 只对同源曲库流有效；跨域 / 对端曲目受 CORS 限制无法接入 WebAudio，最高 100%。
- LUFS 是近似值（单路 K 加权均方 + 指数平滑，非严格 BS.1770 门限积分），用来做切歌音量一致够用，
  不适合当测量仪器。
- 升采样不增加信息，只是让后续滤波/激励/限幅少混叠；对已经很好的 320k 源听感提升有限。
- 激励器开太大（>70%）会加重齿音与刺耳感，面板里可随时关掉或调低。

## v2.0.0 · 酷我音源、搜索永久共享缓存、❤️ 收藏与下载入库

### 改了什么

酷我（kuwo.cn）音源（新 `internal/music/kuwo.go`）
- `search.kuwo.cn/r.s` + 自写伪 JSON 解析器（单引号、未转义撇号、裸数字都能解）。
- 直链走 `antiserver.kuwo.cn/anti.s`，进程内只缓存 30 分钟；结果里统一放
  `/api/kuwo/stream/<rid>`，播放时现解析再 302（`Cache-Control: no-store`），
  不会把过期签名写进任何持久化数据。
- `KuwoRID` 只接受数字，兼作 SSRF 第一道门；没有 MP3 的条目直接过滤掉。

搜索永久缓存 + 对端共享（新 `internal/music/store.go`、`internal/server/search.go`）
- `search-cache.json` 按规范化 query 存，不按 limit；400 条上限按时间淘汰，
  原子写、权限 0644。
- 指纹 `music.CacheStamp`（`mplay-search-3` + 音源开关 + Jamendo ID + 自定义音源），
  只有搜索链路变化才作废——重启、换浏览器、隔几天都还在。
- 三层命中：本地缓存 → 对端 `/api/search/shared`（只读、6 秒超时、结果最多者胜）
  → 现搜；现搜成功后异步 `POST /api/search/shared` 推给所有在线对端。

下载入库（新 `internal/server/download.go`、`internal/media/id3write.go`）
- `POST /api/download`，kuwo 现解析 / url 走 `netguard`；每一跳 302 都校验，
  400MB / 5 分钟上限，临时文件 + 音频嗅探 + 8KB 下限。
- 落盘补 ID3v2.3（TIT2/TPE1/TALB/TYER/COMM/APIC/TXXX:KUWO_RID/KUWO_URL），
  封面 ≤4MB 且嗅探 jpeg/png/webp；随后 `Lib.AddFile` 立即进索引。
- 同名同歌手已在曲库且文件还在 → 直接复用，不重复下载；
  最终落盘用 `link` 而不是 `rename`，并发下载不会覆盖已有文件。

收藏 / 所在列表（新 `internal/favorites`、`internal/server/favorites.go`）
- `favorites.json` 原子写、坏文件改名 `.bad`；`Item` 带 Path/Stream/Page。
- `GET/POST/DELETE /api/favorites[/{id}]`，响应补 `mode/stream/cover/inLibrary/online`；
  在线歌给 `/api/kuwo/stream/<rid>`，曲库歌 ID 失效时按 Path 找回。
- `GET /api/playlists/by-track/{id}` 返回全部列表 + `in` 标记；
  `playlistDetail` / `tracksFromIDs` 支持 `kuwo:` 前缀，列表里能存、能播在线歌。

前端（新 `web/favdl.js` + `app.js` / `playlists.js` / `index.html` / `style.css` / `i18n.js`）
- 曲库行、搜索结果卡、播放页三处都有 ❤️、下载（仅在线）、所在列表按钮；
  新增「收藏」视图与导航项。
- 所在列表弹层列出每张列表并标 ✓/＋，点一下即加入或移出，也可当场新建。
- 设置新增酷我开关与下载目录输入；新文案全部进 `i18n.js`（中英一致）。

审查修复（本轮一并落地）
- `parseAPIC` 漏跳「图片类型」字节，导致内嵌封面嗅探永远失败 —— 已修，写入侧补 `mime\0`。
- 下载 SSRF：重定向每一跳都过 `netguard.CheckURL`（原先只查第一跳）。
- 并发同名下载用 `rename` 会静默覆盖别人 —— 改为 `link` + 存在即换 `(2)` 命名。
- 对端请求统一走 `peerHTTP`（ResponseHeaderTimeout 20s），不再用无超时的
  `http.DefaultClient`（媒体流不设总超时，避免长片被掐断）。
- 导入「音乐」App 的 `Library.xml` 被 2MB 上限拒掉 —— 导入/新建列表放宽到 64MB。
- 收藏入参加上限（id 256 / 标题歌手 200 / URL 512 字符），避免把超长垃圾写进 JSON。
- i18n 的 `T()` 遇到坏条目跳过，一条脏数据不再让整页挂掉。

### 验证

- `go test ./...` 全绿（新增 `store_test`、`kuwo_parse_test`、`kuwo_live_test`、
  `favorites/store_test`、`id3write_test`、`download_test`）。
- `MPLAY_LIVE=1 go test ./internal/music -run TestKuwoLive -v` 真实联网通过。
- curl：搜索「花海」首次 `cached:false`、二次 `cached:true`；
  `/api/kuwo/stream/474678847` → 302 到 `kw-er.kuwo.cn/...mp3`；
  `POST /api/download` 落盘 `周杰伦 - 花海.mp3`（3.2MB，ID3 + 内嵌封面，`library:true`）；
  再下一次返回 `existing:true` 不再产生副本；
  `by-track` 返回 3 张列表且 `in:false`。
- 真实 Chrome（Playwright）：搜索卡三按钮、❤️ 收藏 → 收藏页出现、列表弹层
  加入后变「✓ 移除」、播放页下载按钮下载并入库、窄屏与中英文界面均正常。

### 已知限制

- 酷我直链带签名，约 1 小时过期；离线时已下载的文件仍可播，未下载的在线歌需要联网解析。
- 无效 rid 无法提前判别（酷我会返回兜底音频），所以只允许下载搜索结果里的 rid。
- 收藏是「每台实例一份」，不做实时同步；靠各自操作或后续手动导入。

## v1.9.0 · 播放列表、三段 EQ / 空间音效、KTV 歌词：八项一起上

这一版把「像播放器」和「听得出差别」这两件事补齐：列表可以自己建、也能把 macOS
「音乐」里的列表搬过来；每首歌显示有多少人在听；设置里能单独加减低/中/高音，
挑一种空间音效（KTV、商场、大厅、广场…）；频谱换成可选的几种样式，其中「三段」
就是低/中/高三段；歌词多一个 KTV 逐字点亮模式。

### 改了什么

播放列表（新包 `internal/playlists`）
- 存储：`<cacheDir>/playlists.json`，临时文件 + rename 原子写；文件坏了自动备份成
  `.broken` 再当空库，不会因为一行坏 JSON 丢掉所有列表。
- 结构：`Playlist{ID,Name,Source,Tracks,CreatedAt,UpdatedAt}` /
  `Track{ID,Title,Artist,Album,Duration,Path}`；同 id 或同「歌名+歌手」不重复加入。
- 回连曲库：先 id → 再绝对路径 → 再「歌名+歌手」打分（≥3 才算命中），重新扫描换了
  id 也能播；命中不上时该行标记为「不在曲库」，划掉并跳过。
- 导入三条路：`kind=music`（AppleScript 只读遍历「音乐」App，20 秒超时）、
  `kind=xml`（`Library.xml`，含 `Location` 的 file:// 解码、`Total Time` 毫秒换秒）、
  `kind=m3u`（`#EXTINF` 时长 + 「歌手 - 歌名」，无标签用文件名兜底）。同名覆盖；
  从文件导入时可用文件名当列表名（`周杰伦.m3u` → 周杰伦）。
- 没给自动化权限时不静默失败：502 + `hint` 直接写明「系统设置 → 隐私与安全性 →
  自动化」以及「导出 XML 再导入」的退路。
- 在听人数：`Listeners` 以 `trackID → clientID → 时间戳` 记心跳，TTL 45 秒，
  前端每 15 秒报一次；`POST /api/listen` 返回 `{count,total}`，切歌先停旧曲。

音效与频谱（`web/player.js`）
- 三段 EQ 链：低架 220 Hz / 峰值 1.1 kHz Q0.9 / 高架 4.2 kHz，`gain` 限幅 −12~+12 dB；
  设置页每段一个滑条 + 一个数字框（可手输，夹取并对齐到 0.5），播放中改即时生效。
- 空间音效：`off / room / ktv / hall / mall / square / stadium`，脉冲响应用固定种子
  噪声 × 指数衰减 + 三处早期反射现场合成（不下载采样），干湿比平滑过渡；KTV 另叠
  一条带反馈的短延迟当「拖尾」。
- 频谱样式：`bars / mirror / dots / bands3`。`bands3` 只有三段（低/中/高，频段在
  18% 与 62% 处切分），带文字标签；分析器接在 EQ 之后，看到的是调过之后的声音。
- 只在同源曲库流上建链：对端 302 到别处的流、跨域 URL 一律不塞进 WebAudio（否则
  CORS 不过会直接静音），这类歌照常直连播放。

KTV 歌词（`web/lyrics.js`）
- `setKTV(on)` 把每行拆成 `.k` 单字 span；有逐字时间（增强型 LRC）用真时间，没有就
  在 `cue.s..cue.e` 里按字数均分。`tick` 里维护「已唱字数」，逐字点亮，正在唱的那个
  字给橙色光晕。

前端
- 导航新增「列表」；列表页卡片（封面/数量/名称/`N 首 · M 首不在曲库 · 来自「音乐」`）
  本身是拖放目标；详情页序号/封面/标题/歌手/专辑，不在曲库的行灰色划掉。
- 多选：⌘/Ctrl 点、Shift 连选，底部浮出「已选 N 首」操作条（加了 `body.pick-on`
  的底部留白，不会盖住最后几行）；拖拽时底部滑出所有列表的托盘；右键菜单加
  「添加到播放列表…」。
- 播放页封面说明处加「N 人在听」；设置页新增「音效与频谱」卡片；歌词脚部加
  `KTV` 按钮与「音效」跳转。
- i18n 中英各补约 90 条词条（列表、导入、人数、EQ、六种空间音效、四种频谱、KTV）。

### 验证

真实 Chrome（系统 Chrome + Playwright，单实例 `127.0.0.1:8860`，3 首测试媒体 + 同名 LRC）：

1. 列表页：1 张卡 → 详情 2 行；点第二行从该首起播（`location.hash` 变 `#/player`）。
2. 多选：⌘ 点两行 → 提示「已选 2 首」，最后一行仍可点（加底部留白之前会被盖住），
   「添加到播放列表」弹层列出 2 张列表，加入后提示「这些歌已经在这张列表里了」（去重生效）。
3. 拖拽：`dragstart` 后托盘出现（`通勤 2` / `＋ 新建列表`），`drop` 到 chip 后托盘收起。
4. 导入：`#pl-file-input` 选 `周杰伦.m3u` → 新卡「周杰伦 / 2 首 · 来自 M3U」；
   同名再导一次不新增卡片（覆盖）。
5. 在听人数：两个独立浏览器上下文同播一首 → 都显示 `2 listening`；关掉一个，
   15 秒后续报回到 `1 listening`。
6. EQ：播放中把低音数字框改成 9 → `AudioContext` 里出现 3 个 `BiquadFilter`
   （`lowshelf 220Hz gain 9` / `peaking 1100Hz` / `highshelf 4200Hz`），EQ 后的分析器
   有能量（不是静音）。
7. 空间音效：选 `音乐厅` → 建出 1 个 `ConvolverNode`，wet 0.32 / dry 1.0；选 `KTV`
   再叠 1 条 `DelayNode`。
8. 频谱：选「三段」→ `#viz` 带 `viz-bands3`，3 个 `<i>` 标签为 低/中/高，高度随音乐变化。
9. KTV：开 KTV 后 `.lyrics.is-ktv`，行内 8 个 `.k`；播到第二句中段时
   `is-sung` 3/8，正在唱的字带 `is-now`。
10. 390/420 宽：列表卡片单列、按钮不溢出。

`go test ./...` 全绿（新增 `internal/playlists` 的 store/import 单测，含坏文件、
同名覆盖、去重、M3U、XML 里带转义与中文的路径）。

### 已知限制

- 「从「音乐」导入」依赖 macOS 自动化授权。本机已观察到未授权时 osascript 会长时间
  挂住（等 TCC 弹窗），所以接口设了 20 秒超时并在失败时给出 XML 退路；批量导入
  建议直接走 XML/M3U。
- EQ 与空间音效仅作用于本机实例的同源曲库流；对端 302 的跨域流不建 WebAudio 链。
- KTV 逐字精度取决于歌词：普通 LRC 只能按字数均分。

## v1.8.3 · 访问令牌不再弹窗：每个客户端在「设置 → 访问与运行」自己填一次

实例设了访问令牌时，页面以前会弹一个 `window.prompt` 让用户输 token。这个弹窗既会被
浏览器拦（拦掉就永远进不去），在手机上难用，输错了也只能从头再来；更麻烦的是它和
「服务端访问令牌」混在同一个概念里，分不清改的是服务器还是当前浏览器。

现在**一个弹窗都没有**：缺令牌时页面顶部出现一条常驻提示，点「去填写」直接落到
设置页那张卡片、光标已经在输入框里。

### 改了什么

- 新增「本机访问令牌」：填完点「保存」只写 `localStorage`，刷新后所有 `/api` 与
  `/media` 请求自动带上。它不需要任何权限，所以「没令牌连设置都保存不了」的死锁
  在这里断开（服务端令牌那一项本来就要令牌才能改）。旁边有「清除」。
- 原「访问令牌」明确改名为「服务端访问令牌」，说明这一项改的是服务器配置；
  设置页概览里的那行也改成「服务端令牌」。
- 缺令牌时：顶部常驻提示条 + 曲库空状态「需要访问令牌 / 去填写访问令牌」，
  不再卡在「正在加载曲库…」；认证失败不再叠加红色 toast（提示条已经说明）。
- `?token=` 一次性链接仍然可用，落地即存进本机，行为不变。

### 验证

真实 Chrome（系统 Chrome + Playwright，令牌实例 8833，`s3cret`）：

1. 干净的浏览器（无 localStorage）打开首页 → 全程 `dialog` 事件 **0 次**，
   顶部提示条出现，曲库区显示「需要访问令牌」而非一直加载。
2. 点「去填写」→ `#/settings`，焦点落在 `#in-client-token`。
3. 填 `wrong` 保存 → 重载后提示条仍在（没有假装成功）。
4. 填 `s3cret` 保存 → 自动重载，提示条消失，曲库 2 首出来；点第二首播放
   `currentTime` 1.3s / 6s。
5. 「清除」→ 重载回到需要令牌的状态。
6. 390×844 下提示条 342 宽、自动换行，提示与按钮都可见；设置页输入框 193×35 不溢出。

`go test ./...` 全绿。

## v1.8.2 · 搜「牡丹亭」找不到：搜索页只看在线音源，不看你的曲库

「后来加的歌，点了重新扫描，搜「牡丹亭」还是没有」——歌其实**已经在曲库里**
（曲库页过滤、接口 `?q=` 都能命中），问题出在顶栏搜索把页面带到了「搜索」视图，
而那里只查在线音源：没有音源命中就显示一句「没有搜到」，看着就像新文件没被收录。
曲库命中藏在另一个入口，谁也不会想到去点。

### 改了什么

- 搜索视图的「歌曲」模式现在**先给曲库命中**：标题写成「曲库 1 条 · 0 条在线结果」，
  下面直接列出本机条目，点一下就能播；右上角「在曲库中查看全部」跳到曲库页并带上关键词。
- 在线音源没结果但曲库有时，不再显示「没有搜到」，只留一行说明
  「在线音源没有结果，上面的曲库命中可以直接播放。」
- 两边都没有时才显示空状态，并且**带一个「重新扫描曲库」按钮**，顺手就能重扫。
- 重新扫描完成的提示补上「找到 N 个文件 / M 个解析失败已跳过」（`/api/stats` 新增
  `scanFound`、`scanSkipped`）。曲库明明有文件却说没找到时，这两个数字能把
  「没扫到」和「扫到了但解析失败」分开。

### 验证

真实 Chrome，一个只有 1 首「别的歌」的曲库：

- 跑起来后添加 `牡丹亭 (白九版)-浮生生.mp3` → 点「重新扫描」→ 提示「扫描完成：新增 2 条」；
- 顶栏搜「牡丹亭」→ 搜索页显示「曲库 1 条 · 0 条在线结果」，列出「牡丹亭 (白九版) / 浮生生 · 0:07」，
  点行即播（`currentTime` 1.6s / 7s）；
- 「在曲库中查看全部」→ 回到曲库页且只剩这一条；
- 搜「完全不存在的歌名」→ 空状态给出「曲库里也没有这首歌；刚加的文件请点「重新扫描曲库」」+ 重扫按钮；
- 窄屏 390px：命中行仍是 366×59 的完整一行，没有挤压重叠；控制台无报错。
- `go test ./...` 全绿。

## v1.8.1 · 点别人的歌没反应：一个被吞掉的错误，和一条免猜的体检

「在户外点家里那首歌，没声音，也没提示」——查到根子在播放引擎里：`errorText()`
直接调用 `T(...)`，而 `T`（i18n 的翻译函数）只挂在 `window.MPI` 上，播放引擎这个
作用域里根本没有。于是**任何一次播放失败，都会在发事件之前先抛 ReferenceError**：
界面不报错、不重试、什么都不做，看上去就是「点了没反应」。这个洞从有播放引擎
那天就在，只是以前很少踩到。

### 修了什么

- 播放引擎自己拿 `window.MPI.T`（拿不到就原样返回），并给 `errorText()` 加了兜底：
  取文案失败也要把 `error` 事件发出去，不能让一句文案吞掉整次失败。
- 现在取流失败会正常显示「格式不支持或文件不可访问（试试换 .mp3/.m4a/.mp4）」，
  旁边仍有「用系统播放器打开」。
- **直连失败自动改走本机中转**：别人的歌本来按「浏览器直连那台机器」播（https 302，
  不占本机带宽）；一旦 `<audio>` 报错，前端自动带 `?relay=1` 再试一次，由当前这台
  服务器取流转发，并提示「直连「家中」没成功，已改由本机中转」。证书不被信任、
  对端只在内网、WAF 拦查询串这几种常见的「直连不通」都不会再变成死局。
- 服务端 `peerRedirect` 认 `relay=1`：即使对端是 https 也走本机反代（保留 Range/206）。

### 免猜的体检：`/api/peer/probe`

设置 → 跨实例 → **检查对端能不能放歌**，对每台对端依次做两件事：

1. 拉一次快照（列表拿不拿得到、令牌对不对）；
2. 照浏览器/反代会走的路径真取第一首的 `bytes=0-1023`。

结果直接写在按钮下面，例如「家中：列表 3 首，取流正常（206 · 1024 字节 · audio/mpeg）；
公司：连不上（…connection refused）」。哪一段断了不用再猜。远程访问时不会回传对端地址。

### 验证

真实 Chrome，户外实例（空曲库，只配了家中）：

- 点「家中独有」→ `currentTime` 前进到 1.9s / 8s，地址是本机的 `/media/pbbbbbbbb-…`；
- 用 Playwright 拦掉所有不带 `relay=1` 的 `/media` 请求（模拟浏览器直连那台机器失败）：
  页面自动重发 `?relay=1&token=…`，声音继续，`currentTime` 3.2s / 8s，提示「直连「家中」
  没成功，已改由本机中转」，控制台无 JS 异常；
- 把 `src` 换成一个不存在的曲目：页面显示「格式不支持或文件不可访问…」（以前这里是空白，
  因为 `errorText` 先抛了 ReferenceError）；
- 体检按钮：`家中：列表 3 首，取流正常（206 · 1024 字节 · audio/mpeg）；公司：连不上（…）`。
- `go test ./...` 全绿（`internal/peer` 新增 Probe 的 3 条：正常、令牌不一致、关共享）。

## v1.8.0 · 在线人数，和默认打开的 P2P 共享

两台机器联通之后，紧接着的问题不是「能不能」，而是「有几个人在」。这版把同一枚令牌下的实例当成一个**在线小池子**：顶栏显示在线几台、其中几台在共享；默认每个人都把曲库共享出去，谁都能看见别人在听什么、点一下就直接放；不乐意的人在设置里一个开关关掉。

### 显示在线人数

- 顶栏多了一枚胶囊：`在线 3 台 · 3 台共享`，鼠标停上去逐台列出「名字 · 在线/离线 · 几首 · 是否别台转告 · 是否共享」。
- 只有自己一台时胶囊自动隐藏，不占地方。
- 曲库工具条上的对端小标签也补了「未共享」，不再是「在线 0 首」这种让人困惑的读法。

### 默认 P2P 共享，可关

- 新的 `share` 配置项，**默认 `true`**：`GET /api/peer/snapshot` 会带 `share` 与曲目；关掉后快照里 `items` 为空、`total: 0`，对端下一轮刷新就把你的条目清掉（不是变灰，是消失）。
- 关掉只影响「别人看你的」：你仍然能看、能放别人的歌。
- 设置 → 跨实例 → **把曲库共享给在线的人**，切换即保存生效，不需要重启；下面一行小字实时说明当前状态（「正在共享：在线 3 台里 3 台在共享。」/「已关闭共享……」）。
- 命令行等价：`MPLAY_SHARE=0`（或 `false`）。

### 一跳扩散：A 配了 B、B 配了 C，A 也能看到 C

- 每台的快照里带上**自己手写的对端名单**（`peers`），收到的人把它并进「转告来的」那一组；因此不必让每台都互相配置，就能凑成一个连通的小池子。
- 只扩散一跳：转告来的地址**不会再转发**，一条链不会无限放大。
- 转告来的地址有护栏：只收 `http`/`https`；挡掉链路本地（`169.254.x`、`fe80::`）与 `0.0.0.0`；最多 32 台；10 分钟没再听到就淘汰；含本机实例 ID 的地址直接丢弃（那是别人眼里的你）。
- 回环地址放行——本机 8833/8834/8835 多实例调试是这个功能最常用的形态，而且拉取路径固定为 `/api/peer/snapshot`，拿去扫端口的价值很低。

### 远端条目 ID 变稳定了

以前远端条目叫 `p0-<id>`、`p1-<id>`，下标取自配置顺序；在线池有人进出、或转告来一台新的，下标就变，前端队列里那条就对不上了。现在每台在配置里有一枚 `nodeId`（16 位 hex，首次启动自动生成），远端条目叫 `p<nodeId 前 8 位>-<原 ID>`，**同一台机器永远同一个前缀**。老对端没报 `nodeId` 时退回地址哈希的前 8 位，也稳定。

### 验证

三台实例（8833 公网 / 8834 家中 / 8835 公司，同令牌 `s3cret`），只配了 `公网→家中`、`家中→公司`，公司那台谁都没配：

- `公网` 的 `/api/library` 出现 5 条：本机 2 条 + 家中 2 条 + **公司 1 条（转告来的）**；`swarm.online = 3`、`sharing = 3`，公司那台标着 `discovered: true`。
- 在公网这台点「公司独有」：`currentTime` 走到 2.4s / 9s、`paused: false`，地址是 `http://127.0.0.1:8833/media/pcccccccc-…?token=…`（经公网这台反代）；`Range: bytes=0-1023` 经反代与直连 `cmp` 一致。
- 把公司的 `share` 关掉：45 秒内它的歌从公网列表里消失（total 5 → 4），在线仍算 1 台，`sharing` 3 → 2，节点标 `shared: false`。
- 真实 Chrome（1280×900 / 390×844）：顶栏胶囊「在线 3 台 · 2 台共享」，设置页开关切换后提示文案即时变化，手机宽度胶囊正常显示，控制台无报错。
- `go test ./...` 全绿（`internal/peer` 10 条、`internal/server` 8 条，新增覆盖跳扩散、回环/链路本地拦截、关共享清条目、ID 前缀稳定、并发刷新）。

## v1.7.1 · 迷你条的进度条能拖了

在曲库、搜索、设置这些页面，播放器会被收成底部那条迷你条，而迷你条上的进度只是一根**纯装饰的细线**（一个宽度百分比，没有任何点击/拖动处理）。于是「放着歌去改个设置，想往后拖一点」变成了完全做不到的事——那条线看着像进度条，其实就是个读数。

### 修了什么

- 迷你条进度换成真正的滑杆（`<input type=range>`），视觉仍是 3px 细线，但**命中区撑到 16px**；点哪跳哪，按住能连续拖动，松手才最终 seek。
- 拖动过程中 `tick` 不再把滑块位置抢回去（`S.miniSeeking` 闸门），填充条与时间跟着手指走，松手后从新位置继续播。
- 桌面/平板宽度下进度条在迷你条中间，与音量同排；≤860px 时挪到迷你条**顶边横贯整条**。原先窄屏是直接 `display:none`——手机上同样拖不了，这次一并修掉。
- 窄屏改成绝对定位后，封面/标题/音量在 DOM 里排在后面会吃掉点击（实测点 60% 处毫无反应），加了 `z-index` 并复测。
- 顺手：滑杆可键盘聚焦（`focus-visible` 有描边），`aria-label`/`title` 是「播放进度（迷你条）」「点一下或拖动定位」。

### 验证

真实 Chrome，三个宽度（1280×900 / 700×900 / 390×844），同一首 6 秒测试曲：

- 点 50% → `currentTime` 3.07~3.10s（约 50%），填充条 50%，`errs: []`；
- 从 60% 按住拖到 10% → 1.24s（约 20% 位置松手前的最后一帧）→ 松手后从该处继续播，`paused: false`；
- 窄屏下 `document.elementFromPoint(条中央)` 返回 `mini-seek`（不再被兄弟节点挡住）；
- 设置页里那条迷你条不再压住输入框的点击：进度条只占顶部 13px。

## v1.7.0 · 同令牌的两台机器共用一个曲库

出门在外用公网那台（`m.51pwn.com`），家里那台才有完整的歌。以前只能看到公网那台上那几十首；现在两台填同一枚访问令牌、互相写上地址，列表就是并集，点一首只有家里才有的歌，声音直接从家里出来。

### 怎么配

- 设置 → **跨实例（同一枚访问令牌）**：一行一个 `名称=地址`，例如 `家中=https://home.example.com:8737`；旁边的「本机名称」是对方界面里显示的来源标签。保存后立即重拉一次，不用重启。
- 命令行/服务部署等价写法：两台都 `MPLAY_TOKEN=同一个口令`，公网那台再加 `MPLAY_PEERS='家中=https://home.example.com:8737'`，本机名用 `MPLAY_NODE_NAME`。
- 对端必须也有令牌：同令牌即信任，令牌不同会被明确拒绝（界面上写「令牌不一致」，而不是显示一台空曲库）。

### 播放走哪条路

- 每 45 秒拉一次 `GET /api/peer/snapshot`（带 `X-Mplay-Token`），只同步元数据，不搬文件。
- 合并去重：两边都有的歌只出现一次，留本地那条（判重键是歌名 + 歌手 + 字节数，因此现场版、不同码率不会被合成一首）。
- 点只有对端才有的歌：对端是 `https` → `302` 到 `https://对端/media/<id>?token=…`，浏览器直连、Range 拖动照常，公网这台一个字节都不转发；对端是 `http`（典型是局域网那台）→ 本机反代并保留 Range/`206`，因为页面 CSP 只允许外部 `https` 媒体源。
- 封面同样走跳转；`/api/track`、歌词、歌词候选走反代。曲目元数据直接取自对端快照，不转发对端的 `/api/track`，避免它把自己当「本机直连」时把绝对路径送回公网浏览器。
- 四个统计数字也换成并集口径（列表 4 行、上面写「共 2 个」只会让人以为坏了），同时保留 `localTotal` 供排查。

### 对端掉线时

- 行还在，但变灰并带 `⚠ 家中`；顶部胶囊写「对端 家中 离线」。
- 点它不会静默失败：提示「「家中」当前离线，这首在本地没有副本，等它上线再放」，并且**不会**发出任何 `/media` 请求。
- 上一份快照保留，对端 45 秒内回来就自动恢复；不会把列表清空再重排。

### 验证

- Go 单测：`internal/peer` 7 条（合并与前缀、令牌不一致、掉线保留快照、改配置保留快照、并发刷新、URL 拼装），`internal/server` 5 条（快照不外泄合并条目、去重留本地、远端转发与掉线 502、https 302 带令牌、配置清洗）。`go test ./...` 全绿。
- 双实例真机（8833 当公网、8834 当家中，各自独立曲库、同一令牌）：并集 4 条（本地 2 + 家中 2，重名的 1 首只出现一次）；点家居独有 → 播放到 `currentTime 1.8s` 仍在继续，提示 `errs: []`；`Range: bytes=0-1023` 经反代拿到的字节与直接问对端 `cmp` 一致（`206`、`Content-Range: bytes 0-1023/64666`）。
- 杀掉家中实例 + 触发刷新：胶囊变「对端 家中 离线」、两行变灰带 `⚠`、点击只出提示且 `/media` 请求数为 0；重启后保存设置即恢复在线。
- 中英文界面、390px 布局均正常。

## v1.6.2 · 列表循环 / 单曲循环

一直缺一个「这首听十遍」的开关。加上了，而且是三态，因为「不循环」也是常用的一种：

- **列表循环（默认，等于以前的行为）**：播到队尾回到第一首。
- **单曲循环**：一首播完原地重来。
- **顺序播放**：播到队尾就停住，不回到开头。

### 交互

- 播放条上一枚循环按钮，点一下切一档；迷你条上也有同一枚，两边状态同步（`applyRepeatUI()` / `syncRepeatMini()`）。
- 快捷键 `R` 循环切换；每次切换弹一条提示，写明落到了哪个模式（中文「单曲循环」/ 英文 `Repeat one`）。
- 视觉：单曲循环时按钮点亮成橙色，并在右下角挂一个很小的「1」角标；顺序播放时按钮变暗，平时（列表循环）就是普通图标。`aria-label` 与 `title` 随模式更新，屏幕阅读器读到的是当前模式而不是一个笼统的「循环」。
- 选择存 `localStorage`（键 `mplay.repeat`），刷新、重开浏览器都保持。
- **手动上一首/下一首不受模式影响**——手点了就走，跟主流播放器一致；只有 `ended` 事件走模式逻辑。

### 验证

真实 Chrome（1280×900 与 390×844），6 条曲目的测试库，把进度拖到 `duration-0.4s` 等它自然结束：

- 单曲循环：结束后标题不变、`currentTime` 回到 1.45s、`paused=false` —— 原地重播。
- 顺序播放（停在最后一首）：结束后 `paused=true`、`currentTime` 停在 `190.12 / 190.12` —— 停住不回头。
- 列表循环（停在最后一首）：结束后 `currentSrc` 从 `2e3892403329` 变成 `0f1d6caf9416` 且继续播放 —— 回到第一首。
- 三态循环切换、`R` 快捷键、`localStorage` 刷新后保持（`mplay.repeat = "one"`）、中英文 title/aria、390px 下迷你条按钮同步，全部通过，`errs: []`。

## v1.6.1 · 修「新加的歌点重新扫描后不出现」

两个原因叠在一起，都会让人觉得「扫描没生效」：

1. **列表只取了前 600 条**。曲库到 1722 条后，前端仍然只请求 `limit=600`，新加的歌按标题排序往往落在 600 名之后，服务端明明有、界面里就是找不到。
2. **点完「重新扫描」只等 1.2 秒**。曲库大时扫描还没跑完，这次刷新拿到的还是旧列表，而且之后没有任何补偿刷新，只能手动刷新页面。

### 修了什么

- **列表分页**：服务端 `/api/library` 支持 `offset`；前端一页 300 条，底部「加载更多：已显示 300 / 1722」，往下滚到接近底部自动取下一页，直到 `total` 全部加载。计数行始终写「显示 X / Y」，一眼能看出是不是还没翻完。
- **重新扫描等到真正结束**：点按钮后轮询 `/api/stats` 的 `scanning`（最长 3 分钟），结束后再刷新列表；扫描期间按钮置灰防止重复点。
- **新歌直接摆到眼前**：扫描后条数变多时，自动把排序切到「最近添加」并提示「扫描完成：新增 N 条，已切到「最近添加」」，不用自己去翻目录；没有新文件则提示「扫描完成，没有发现新文件」。
- **添加媒体目录**走同一条等待链路（以前也是固定 1.2 秒）。
- 顺带修好：曲库分页后，深链 `#/player?play=<id>` 指向还没加载的那一页时，改为回服务端按 id 取这一条，不再误报「曲目不在当前曲库」。

### 验证

- 新增 `internal/server/library_paging_test.go`：7 条曲目的库，按 `limit=3` 翻页累计必须无重复、无遗漏且 `total` 恒为 7；`offset` 越界返回空页、负数按 0 处理。`go test ./...` 全绿。
- 真实浏览器（Chrome 1280×900 / 390×844），用一个 576 条的曲库：
  - 首屏 300 条 + 「Load more — showing 300 / 576」；点一次变 576 条、按钮消失；重新进页面后只滚动也会自动翻到 576 条。
  - 往目录里丢一个新 mp3 → 点「Rescan」→ 提示 `Scan finished: 1 new — switched to Newest first`，排序自动变「Recently added」，新歌出现在第一行；再点一次提示 `Scan finished: no new files`。
  - 中文界面与 390px 下按钮文案、布局正常，`errs: []`。

## v1.6.0 · 当前列表与播放清单里的模糊搜索

曲库和播放清单里都能直接搜歌了，而且是「模糊」的那种：多词乱序、允许跳字，输入即出结果。

### 新特性

- **曲库工具条搜索框**：输入即在已经加载的列表上过滤（纯前端，不打服务器，实测敲字期间 `/api/library` 请求数为 0）；计数显示 `显示 12 / 584`。回车则把同一个词交给服务端搜整个曲库（不受已加载 600 条限制），并出现 `全库搜索：… ✕` 胶囊，点它回到完整曲库。
- **播放清单（队列）面板**：更多操作 → 播放清单，列出当前队列的全部曲目，带真实序号、时长、正在播放高亮；顶部搜索框同一套模糊规则，点某行直接跳播，队列顺序与上一首/下一首不受影响（在曲库页点它也不会把你拽回播放页）。
- **模糊规则**：空格切词、每词都要命中、顺序随意、可跨字段；单个词按 前缀 > 连续包含 > 跳跃命中 打分（跳跃命中间隔上限 6 个字）。所以 `稻 周`、`周杰伦 稻香`、`周稻` 都能找到「稻香 · 周杰伦」。
- **服务端同步升级**：`/api/library?q=` 之前是整串 `strings.Contains`，现在走同一套打分（`internal/media/fuzzy.go`），并在有查询时按相关度排序、同分时保留用户选的排序。
- 两处都支持中英文界面（新增词条已并入 `web/i18n.js`）。

### 怎么做的

- Go 端 `media.FuzzyScore(q, fields...)`：`tokenScore` 给前缀/包含/松散三档（5/4/3），`looseHit` 逐个起点试匹配并限制间隔；跨字段用 `strings.Join(fields, " ")` 兜底，歌手和歌名拼一起的输入也能命中。
- JS 端 `fuzzyScore/fuzzyFilter`（`web/app.js`）完全照抄这套规则，`Array.from` 按码点处理，避免 emoji / 代理对被劈开；本地筛词 100ms 防抖。
- 曲库列表只做「展示层过滤」，不改变服务端结果；序号、队列索引都还是真实位置。

### 如何使用

1. 曲库页 → 工具条右侧搜索框 → 边打边看结果；要搜全库按回车。
2. 播放器 → 更多操作 → 播放清单 → 顶部搜索框筛队列 → 点任意一行跳播。
3. 中文界面同理（设置 → 语言 → 简体中文）。

### 验证

- Go 单测 `internal/media/fuzzy_test.go`：多词乱序/跨字段/跳字命中/间隔上限/前缀优先 5 组，`go test ./...` 全绿。
- 真实浏览器（Chrome，1280×900 与 390×844）：
  - 曲库 `稻` → 1 条、`稻 周` → 1 条、回车 `周稻` → 全库 1 条并出现清除胶囊、点胶囊回到 584 条；敲字期间 `/api/library` 请求 0 次。
  - 播放清单 584 条，`相思` → 3 条、`毛 相` → 2 条；点第 3 行跳播成功，当前行高亮跟着移动，弹层自动关闭。
  - 中英两套文案、390px 下搜索框不溢出（`scrollWidth = 390`），`errs: []`。

## v1.5.0 · 界面默认英文，中文可切

界面文案从「写死在中文里」改成走词表：**默认英文**，设置里一键切中文，同一份前端、同一个二进制，不需要两套构建。

### 新特性

- **语言开关**：设置页新增第一张卡「语言」（`English` / `简体中文`）。切换立即生效，选择存 `localStorage` 并写进服务端配置 `language`，换浏览器/换设备跟着走。
- **链接覆盖**：`?lang=en` / `?lang=zh` 优先于本地选择，方便把中文入口发给别人；`https://m.51pwn.com/?lang=zh&token=…` 两个参数可以并存。
- **默认值**：`language` 默认 `en`（老配置文件里如果是 `zh-CN` 会保留不动，只有空值才补成 `en`）。
- **不翻译内容**：歌名、歌手、专辑、歌词、字幕、文件路径一律原样——词表只收界面用语，避免把「纯音乐」这类歌词库返回值误当文案。

### 怎么做的（`web/i18n.js`）

- 以**中文原文**为 key 的短语表（338 条），而不是给每个字串起 key。原因很实在：文案散在 `index.html` 的静态标记和 JS 的模板字符串里，起 key 要改近 500 处且容易漏；用原文当 key 只要在**输出点**包一层 `T()`。
- `T(s)`：英文时按**最长短语优先**做子串替换，所以整句、片段、拼出来的 HTML 片段都能覆盖；中文时原样返回。纯文本还会合并因为拼接产生的双空格。
- 静态标记：启动时 `MPI.localizeDOM(document.body)` 走一遍文本节点与 `placeholder/title/aria-label`，原始中文记在 `WeakMap` 里，切回中文可以还原。
- 动态文案：`app.js` / `player.js` / `lyrics.js` 里含中文的字面量已批量包上 `T()`——用词法扫描完成，正确跳过注释、正则字面量、对象键、比较运算与 `case`，避免把「数据」当「文案」翻掉。
- 服务器消息：接口错误传输上仍是中文（保持兼容），前端 `api()` 里过一遍同一张词表，toast 与空状态因此也是英文。

### 如何使用

1. 打开界面 → 设置 → 语言 → 选 `简体中文`（或 `English`）→ 自动刷新即生效。
2. 想直接进中文站：`https://m.51pwn.com/?lang=zh`；英文（默认）：直接进或用 `?lang=en`。
3. 服务端统一默认：`POST /api/config {"language":"zh-CN"}` 或改 `~/.config/mplay/config.json` 的 `language`。

### 支持的环境

macOS（Intel / Apple Silicon）、Linux amd64/arm64、Windows amd64 的服务端与桌面版；浏览器 Chrome / Edge / Firefox / Safari；390px 手机宽度下两种语言都已实测排版。

### 验证

- 真实浏览器（Chrome，1280×900 与 390×844）：四个视图（曲库 / 搜索 / 播放器 / 设置）在英文下**界面文案剩余中文 0 条**（footer 里外站链接名与歌曲数据除外，那属于内容）；切到中文后顶栏、按钮、卡片全部还原，`errs: []`。
- 语言切换链路：`select_option(#lang-select,'zh')` → `documentElement.lang=zh-CN`、`h1=设置`，再切回 `en` → `h1=Settings`；`POST /api/config` 同步写入 `language`。
- `?lang=` 覆盖：`/?lang=en` → `Library`，`/?lang=zh` → `曲库`。
- 静态检查：`node --check` 三个前端脚本 + `i18n.js` 全过；`go vet ./...`、`go test ./...` 全绿。

## v1.4.1 · 安全收口：公网访问默认拒绝、SSRF 与路径泄漏封堵

起因是一个很具体的问题：「从互联网打开 `m.51pwn.com`，会不会读到我 Mac 上的非音频文件？」为此把整个对外边界重新审了一遍，先在有 token/无 token 的实例上做了黑盒复现，再改代码、再复测。功能、界面、曲库口径完全不变，只动安全边界。

### 审计结论（有实证）

| 问题 | 状态 | 实测 |
| --- | --- | --- |
| 目录穿透（`/media/../..`、`/cover/..`、`/api/lyric/../..`） | **不成立** | `--path-as-is` 打一串 payload：`mux` 307 归一到 `/etc/passwd`，静态处理器回 404，无文件内容 |
| 读非音视频文件（`~/.ssh`、`config.json` 等） | **不成立** | 索引只收 `audioExts`/`videoExts` 的文件，`/media/{id}` 的 `{id}` 是曲目哈希，路径来自索引 |
| 未鉴权改配置 → 整盘音视频入库下载 | **成立（已修）** | `POST /api/config {"mediaDirs":["/Users/<你>"]}` 返回 200 并生效 |
| 曲库/配置泄漏绝对路径、用户名、配置路径 | **成立（已修）** | `/api/library` 直接回 `path=/Users/…` |
| SSRF：自定义音源/AI 端点可指向本机端口，错误串带响应体前 256 字节 | **成立（已修）** | `/api/search` 回 `ssrf: HTTP 404 404 page not found`（内网接口原文） |
| 反代场景下「打开文件夹」「系统播放器」对本机判定的失效 | **成立（已修）** | 判据是 `Cfg.Addr`，反代时永远是回环 |
| CSRF：第三方网页可让本机接口执行写操作 | **成立（已修）** | `Origin: https://evil.example` 的 POST 原本返回 200 |

### 改了什么

- **公网默认拒绝**（新增 `internal/netguard`）：没设 `authToken` 时，只有「本机直连」放行——对端回环、无任何转发头（`X-Forwarded-For`/`X-Real-IP`/`Forwarded`/`CF-Connecting-IP`…）、非 `Sec-Fetch-Site: cross-site`。经反代/公网一律 `403` 并给出可操作提示。伪造 `X-Forwarded-For: 127.0.0.1` 也不放行（只认「有没有代理头」，不认值）。
- **令牌比较改常量时间**；`/api/health` 保持开放但只回媒体目录**数量**，不再回绝对路径。
- **响应脱敏**：非本机直连时，条目 `path`/`dir`/sidecar `path` 清空、`configPath` 为空、`mediaDirs` 只回目录名、自定义音源的 `headers` 去掉（那里常有 Authorization/Cookie），并新增 `localAccess` 字段。
- **SSRF 双向拦截**：`POST /api/config` 写入时校验 `sources[].searchUrl` 与 `aiBaseUrl`（非法直接 400），出站前（`music.searchCustom`、`identify.Ask`/`Ping`）再校验一次。只允许 `http/https`；解析结果落在 `127/8`、`10/8`、`172.16/12`、`192.168/16`、`100.64/10`、`169.254/16`、`::1`、`fc00::/7`、`fe80::/10` 等一律拒绝。
- **GUI 动作改按请求来源判定**：`/api/pick/folder`、`/api/open` 必须本机直连；`canPickFolder` 在远程访问时恒为 `false`。
- **CSRF 防护**：写方法要求 `Origin` 与本站一致（无 `Origin` 的 curl/桌面壳照旧放行）。
- **启动告警**：非回环监听且没令牌时，日志打出醒目警告。
- **前端**：`?token=` 落地到 `localStorage`（刷新/媒体流都能带上）；遇到 401/403 时弹一次令牌输入框，填对后自动刷新；设置里令牌说明同步。
- **文档**：README 新增「安全模型」整节；API 段落更新鉴权口径。

### 如何使用（如果你的场景是「本机 127.0.0.1 + HTTPS 反代对外」）

1. 打开 `http://127.0.0.1:8737` → 设置 → 访问令牌，设一个够长的字符串（或在 `/etc/mplay/env` 写 `MPLAY_TOKEN=…` 后重启）。
2. 以后从 `https://m.51pwn.com/?token=你的令牌` 进站一次即可，页面会把令牌存进本地，后续刷新不用再带。
3. 没设令牌时直接访问 `https://m.51pwn.com` 会看到 403 与提示文案——这是预期行为，不是坏了。

### 支持的环境

macOS（Intel/Apple Silicon）、Linux（amd64/arm64）、Windows；Go 1.21+ 编译；浏览器 Chrome/Safari/Firefox 任一。

### 验证

- `go vet ./...`、`go test ./...` 全绿；新增 `internal/netguard`（IP 段/来源判定/同源）与 `internal/server/security_test.go`（反代 403、令牌、同源、脱敏）共 9 个用例。
- 黑盒复测（无令牌实例）：带 `X-Forwarded-For` 打 `/api/config`、`/api/library`、`/api/stats`、`/media/*`、`/cover/*` 全部 403；本机直连照旧 200；`/api/health` 仍 200 且不含路径。
- 带令牌 + 反代：`/api/config` 无 `configPath`、`mediaDirs` 只有目录名；`/api/library` 条目 `path`/`dir` 为空。
- SSRF：把 `searchUrl` 指向 `127.0.0.1:8831/api/nope`、`aiBaseUrl` 指向 `169.254.169.254` 均 400。
- 真实浏览器（Chrome）：本机直连 584 条曲库加载、点击播放、歌词条渲染、`errors: []`；再模拟「反代 + `?token=`」同一套流程，584 条、播放正常、`errors: []`；媒体流 Range 请求 `206 / audio/mpeg / 1024 字节`。

## v1.4.0 · 曲库四个数字 + 播放器常驻音量/歌词条 + 音频可视化

这一版全是界面：把「有多少东西、有多少有词、还差多少」摆在第一屏，把音量、当前歌词、频谱都放回播放时眼睛会看的位置。功能行为不变，曲库与命中率口径不变。

### 新特性

**曲库概览：四个可点的数字**

| 数字 | 口径 | 点它= |
| --- | --- | --- |
| 全部 | 音视频总数 | 不过滤 |
| 音频 | `kind=audio` 的条数 | `kind=audio` |
| 有歌词 | 音频里有歌词的条数（纯音乐结论不算有词） | `filter=lyric` |
| 待配歌词 | 音频里既没歌词、也还没判成纯音乐的条数 | `filter=pending` |

- 后端 `Stats` 新增 `total / audioWithLyric / noLyric / pending`（`withLyric` 保留为含视频字幕的总数）；`/api/library` 新增 `filter=pending`（音频、无歌词、无纯音乐结论）与 `filter=instrumental`。
- 工具条保留两个补充筛选：`纯音乐`、`全部缺词`。
- 四宫格在 860px 以下变 2×2，480px 以下隐藏副标题。

**缓存歌词进度：圆环 + 百分比**

- 曲库工具条角标改成「圆环 + `63%` + `缓存歌词 24/38`」，圆环按进度收放；鼠标悬停显示完整口径：命中 / 未找到 / 跳过。
- 跑完显示绿色满环与实际命中率，4 秒后收起并自动刷新曲库；设置页的提示也带上本轮百分比。

**音量常驻在进度条一行**

- 音量滑杆从按钮排移到进度条同一行，右侧新增扬声器静音按钮与百分比数字；按钮图标随静音状态切换。
- 响应式：860px 以下隐藏百分比、滑杆收窄；390px 宽度仍然可见可拖（88px）。
- 快捷键同步：`M` 静音/取消，`↑/↓` 每次 5%，双击滑杆回 80%。

**当前歌词条任何时候可见**

- 进度条上方固定一行：当前唱到的歌词 + 译文；前奏/间奏显示 `♪ 前奏 / 间奏…`，纯音乐显示「无歌词，纯音乐」，没有歌词显示「没有歌词」。
- 切到曲库页时，迷你播放条的第二行也用当前歌词代替歌手名。
- 歌词在右侧列表滚动、大字模式、拖进度条时都保持同步。

**最小化（迷你条）：整套播放控制 + 小频谱**

- 离开播放页时的小条补齐：**音量滑杆、上一首、播放/暂停、下一首**，点封面/标题回播放页。
- 迷你条上切歌不再跳回播放页（`playItem` 新增 `keepView`，上一首/下一首/自动连播都走它），在曲库或搜索页继续浏览。
- 迷你条自带 12 根竖条的小频谱，与播放页的 48 根共用同一个 `Spectrum`（一处分析、多处显示），不会多拉一路流。
- 390px 宽度下三个按钮 + 音量滑杆仍全部可见且不溢出（实测 `overflowRight:false`、mini 370×50），只把频谱隐掉、音量滑杆收窄到约 50px。

**音频可视化（跟随真实频谱）**

- 播放区与播放条之间新增一条频谱带：48 根竖条，低频占更多格子，峰值平滑衰减（上升快、下落 0.86 系数），橙金渐变 + 微光。
- 播放时封面/大字/背景光轻微呼吸（4.6s），`prefers-reduced-motion` 下自动关掉。
- **不牺牲播放兼容性**：不把主播放元素绑进 WebAudio（跨域音源绑进去会被静音），改用一只隐藏 `<audio>` 拉同一路流单独分析、输出增益 0；跨域在线音源 / 无 WebAudio / 连续 5 秒无信号时自动退回装饰动画（节奏仍跟播放/暂停）。视频播放时隐藏。

### 如何使用

- 升级即生效，没有新配置项、没有数据迁移。
- 看四个数字：曲库页顶部，点一下就按对应口径筛选；想回到全部再点「全部」。
- 看缓存进度：扫描完成或点「立即缓存缺歌词的曲目」后，曲库工具条右侧出现圆环角标，悬停读详细数字。
- 调音量：播放条进度条右侧，拖动即可；窄屏也在一行内。
- 看当前歌词：不用滚到右侧列表，进度条上方那行就是；切到曲库页看迷你条。
- 频谱：本地曲库播放在线分析真实频谱；在线搜歌的试听/完整音源走装饰动画（跨域拿不到波形）。

### 支持的环境

与 v1.3.0 一致：

| 形态 | 平台 | 要求 |
| --- | --- | --- |
| 服务端 / 网页版 | macOS（Intel / Apple Silicon）、Linux amd64 / arm64、Windows amd64 | 单文件、零 CGO，解压即跑 |
| 桌面版 | macOS 通用（`MPlay.app`）、Linux x64、Windows x64 | `urlbox` 外壳：Linux 要 `webkit2gtk`，Windows 要 WebView2，macOS ad-hoc 签名 |
| 浏览器 | Chrome / Edge / Firefox / Safari 现代版本 | 频谱依赖 WebAudio（主流浏览器都支持）；`.mkv/.avi` 建议桌面版 |
| 构建 | Go 1.26+，`CGO_ENABLED=0` | 前端零构建（`go:embed`），CI 用 Node 20 做语法校验 |

### 实测（584 首真实曲库 + Playwright 跑 Chrome）

- 四个数字：`584 / 584 / 498 / 38`；`待配歌词` 点下去列表正好 38 行（与 `/api/library?filter=pending` 一致）；`lib-stats` 一行显示「共 584 个音视频 · 音频 584 · 视频 0 · 有歌词 498 · 待配 38 · 纯音乐 48 · 3.8GB」。
- 缓存圆环：跑到 24/38 时角标 `63% 缓存歌词 24/38`，`title` 为「缓存歌词：24 / 38（63%），命中 0，未找到 24，跳过 0」，圆环随进度收放。
- 音量：默认 80%，`#volume` 在 `.seek-row` 内（`parentElement.className === 'seek-row'`）；静音后百分比变「静音」、图标换成叉形，再点回 80%；390px 视口 `.vol-inline` 仍是 `display:flex`、宽 88px。
- 当前歌词条：拖到 42% 时显示「把人間的溫暖送到邊疆」与列表当前行一致；切到曲库页迷你条第二行同步成这句。
- 频谱：48 根竖条，2.5 秒内出现 36 种不同高度（真实频谱而非装饰动画），`errors: []`；窄屏未播放时整条隐藏，播放时高 44px。
- 迷你条（Playwright 实测）：`#mini-viz` 12 根竖条 `is-fake=false`（真实频谱）、2 秒内高度变化；拖动迷你音量到 35% 后主播放条 `#volume` 与 `#vol-num` 同步为 35%；点「上一首」标题由「01.韩红 -」变为「齐栾」且页面仍停在曲库；暂停后 `mini-viz` 不再带 `is-playing`。
- `go vet ./...` 干净、`go test ./...` 全绿（`internal/media` 9.8s）、`node --check` 通过。

## v1.3.0 · 歌词源扩到酷狗 + 纯音乐不再硬配

这一版解决三件事：**华语/翻唱不再找不到词**，**脏标签不再顶掉正确写法**，**纯音乐不再被当成“有歌词”**。
用 584 首真实曲库（资源站下来的脏文件）实测：有歌词 **498/584（85.3%）**，纯音乐占位 48 条全部标成「无歌词，纯音乐」，剔除纯音乐/音效/超短片段后 **498/511（97.5%）**。

### 新特性

**三个歌词源，按顺序、可单独关闭**

| 源 | 默认 | 说明 |
| --- | --- | --- |
| LRCLIB | 开 | 欧美 / 主流华语，带时间轴 |
| 酷狗 | **开（新增）** | 华语网络歌手、翻唱、民乐覆盖最好；搜索 → 歌词候选 → 下载 base64 LRC，频控 900ms |
| 网易云 | 关（新增，可开） | 接口能用但按 IP 限流，实测密集请求后持续 405「操作频繁」，所以默认关闭、代码保留 |

兜底顺序：LRCLIB 全部候选不合格 → 酷狗 → 网易云 → 同名借词（要求 `歌名 ≥0.92` 且（`艺人 ≥0.45` 或 时长差 ≤3s））。

**纯音乐 = 无歌词，不是命中**

- 歌词库给乐器曲返回的「纯音乐，请欣赏」不再当歌词：写 `<缓存>/lyrics/<id>.nolyric.json`，曲库条目多出 `noLyric=无歌词，纯音乐`（不算 `lyricSource`、不进 `withLyric` 统计）。
- 列表角标直接显示「无歌词，纯音乐」，详情页说明原因而不是「没找到歌词」；`GET /api/lyric/{id}` 对这类条目 0.03s 返回结论，不再打网络。
- 启动时自动迁移历史数据：把已经存下来的占位歌词转成结论（实测一次修正 48 条）。
- 顺带修掉「永久 miss 每轮无限重跑」：已出结论的条目移出待缓存列表（48→38）。

**「打开本地文件」→「打开本地文件夹」**

曲库工具条原来的「打开本地文件」升级成「打开本地文件夹」，按环境给两种行为：

- **本机（桌面版 / 本机浏览器）**：弹系统原生目录选择框（macOS `choose folder`、Linux `zenity`/`kdialog`、Windows `FolderBrowserDialog`），选中目录自动加入 `mediaDirs` 并立即扫描，已存在则不重复添加；新增接口 `POST /api/pick/folder`（只对本机回环开放，返回 `{ok,path}`，取消返回 `{ok:false,cancelled:true}`）。
- **纯网页（远程部署 / 无图形会话）**：自动退回浏览器目录选择（`webkitdirectory`），把文件夹里的音视频临时加入播放队列，不写曲库——浏览器拿不到真实路径，无法替服务端扫盘，这一点在提示里写明。
- 单文件入口保留：直接把文件拖进窗口即可播放，不写曲库。
- 能力探测：`GET /api/config` 新增 `canPickFolder` 布尔（是否具备图形会话 + 原生对话框工具），前端据此决定走原生还是浏览器后退方案。

**匹配层修正（提升命中率的主因）**

- `coreTitle`：比对前剥掉 `(Live)/(DJ版)/(女版)/(古琴名曲)/(翻奏)` 等括号附件，版本后缀不再把同一首歌判成两首；再由时长把错版本挡掉（实测 `做你的爱人` 取到 285s 原版，不是 194s 慢摇版）。
- 修复「候选提前判死」：酷狗候选在第一个写法下没过门槛时曾被标记“已看过”，导致反序写法（正确那个）永远不再评估；现在通过校验后才标记（`晚风作酒`、`做你的爱人` 由此命中）。
- `normArtistToken`：抹掉 `003L（桃籽）` 这类序号/括号噪音，与酷狗的 `L（桃籽）、周林枫、三楠` 对得上；`& / , 、 ; | x vs feat ft with -` 都当分隔符取最高分。
- 反序歧义：候选里同时存在 A/B 与 B/A 时，非首选朝向且只有单条记录支持的不认；反序脏条目直接丢弃。
- 时长门槛放宽：`艺人 ≥0.85` 时只扣分不否决（DJ/加长版能命中），否则仍 −20。
- 标签不可全信：标签值先过站点词过滤（`kuwo/kugou/qqmusic/…`）+ `CleanName` 清洗，**只作第一顺位候选**，文件名候选继续参与裁决。
- 省请求：候选上限 6→4、批内 3 并发、全局并发 6、单请求超时 8s→15s、预缓存 2→4 并发、单曲超时 25s→120s。

### 如何使用

- **什么都不用做**：升级后第一次启动就会自动迁移旧缓存，酷狗源默认开启，扫描完成即后台补词。
- **改歌词源**：设置页 →「歌词与字幕」卡片的三个开关（`enableLRCLIB` / `enableKugou` / `enableNeteaseSource`），保存即生效并同步到后台缓存 worker；也可直改 `~/.config/mplay/config.json`，或用 `POST /api/config` 局部更新。
- **看效果**：`GET /api/cache/status` 里 `progress.hit/miss/skipped`（`skipped` 就是判定为纯音乐的条数），曲库工具条会显示 `缓存歌词 3/12`。
- **推翻某条纯音乐结论**：删掉 `<缓存>/lyrics/<id>.nolyric.json`，再 `GET /api/lyric/{id}?force=1` 重新匹配。
- **界面**：纯音乐条目在列表里是「无歌词，纯音乐」角标，详情页给说明；真歌词条目与以前一致（逐行高亮、点击跳转、导出 LRC、手动导入）。

### 支持的环境

| 形态 | 平台 | 要求 |
| --- | --- | --- |
| 服务端 / 网页版 | macOS（Intel / Apple Silicon）、Linux amd64 / arm64、Windows amd64 | 单文件、零 CGO，解压即跑，不需要数据库 |
| 桌面版 | macOS 通用（`MPlay.app`）、Linux x64、Windows x64 | 需要 `urlbox` 外壳：Linux 要有 `webkit2gtk`，Windows 要有 WebView2（Win10/11 一般自带）；macOS ad-hoc 签名，首次右键「打开」 |
| 浏览器 | Chrome / Edge / Firefox / Safari 现代版本 | 解码能力取决于内核，`.mkv/.avi` 建议用桌面版「用系统播放器打开」 |
| 构建 | Go 1.26+，`CGO_ENABLED=0` | 桌面版另需 Rust 工具链编 `urlbox`；前端零构建（`go:embed`），CI 用 Node 20 做语法校验 |
| 网络 | 需访问 `lrclib.net` 与酷狗相关域名（走系统代理） | 断网仍可用同名/内嵌/已缓存歌词；不上传音频、无遥测 |

### 实测

- 584 首真实曲库：有歌词 498（85.3%）；纯音乐 48 条全部标记；剔除纯音乐/音效/超短片段后 97.5%；表面命中（含占位）546（93.5%）。
- 抽检内容正确：`做你的爱人`（285s 原版）、`相思`（红豆生南国…）、`晚风作酒`、`Rolling in the Deep (Live)` 均与原曲一致，未出现乱配或串版本。
- 早期 28 条极脏文件名复测 27/28；`go vet ./...` 干净，`go test ./...` 全绿（新增酷狗/网易云/纯音乐三组测试）。

## v1.2.0 · 后台自动缓存歌词 + 文件名多候选解析

这一版解决两件事：**歌词不用等播放才拉**，**脏文件名不再猜错人**。

### 后台自动缓存歌词

- 扫描完成自动触发（`autoCacheLyrics`，默认开），启动时也先跑一轮；设置页可随时开关或点「立即缓存缺歌词的曲目」。
- 独立后台 worker（2 并发 + 600ms 节流 + 429/503 退避重试），与播放共用同一条解析链但互不阻塞；只补「没歌词、没内嵌字幕、缓存未命中」的音频。
- 每首命中立即回填曲库（歌词角标、`lyricSource`、`cueCount`），曲库工具条实时显示 `缓存歌词 3/12`；失败的留在待办，15 秒后的下一轮自动重试。
- 新增接口：`GET /api/cache/status`、`POST /api/cache/run`。

### 文件名多候选 + 歌词库裁决

- 清理规则统一到 `internal/media/guess.go`：站点前缀、括号噪音（码率 / 格式 / 清晰度 / 完整版 / 伴奏 / 站点名…）、括号外裸噪音、`01.` 序号、`- mp3` 尾巴、`feat./ft.`（带词边界，不伤 `Taylor Swift`）；`_` 视作分隔符。
- 不再只猜一种拆法，而是产出排序过的候选队列（各种分隔符、正反朝向、标签、整名兜底），逐个拿去 LRCLIB 用**歌名 ≥0.75 / 艺人 ≥0.55 双门槛**裁决。
- 评分带反序脏条目惩罚（−25）与水印条目惩罚（−30），并给时长接近、带时间轴、社区通用写法加分；`邓紫棋/鄧紫棋`、`G.E.M./GEM` 这类写法差异用字符集重合兜住。
- 回填只改曲库索引（`metaSource=lrclib`），不动用户文件与标签。

### 实测

- 28 条真实脏文件名跑真 LRCLIB：**27/28 命中规范记录**（歌名相似度全为 1.00），原先 4 条「命中错条目」（反序、错歌手版本）全部被纠正；唯一未命中为 LRCLIB 限流所致，单曲复测可命中，后台缓存会自动重试。
- UI 实测（Playwright）：开关关闭时 `tag-cache=已关闭`；打开后角标序列 `0/6 → 1/6 → … → 已缓存 6/6 首歌词`，`/api/cache/status` 收尾 `withLyric 6/6, pending 0, hit 6, miss 0`，前端零 console 报错。

## v1.1.0 · 智能识别歌名

资源站下来的文件常常叫 `abc1234.mp3`、`01. 某站 - 歌手 - 歌名 [320k].mp3`，标签也丢了。这个版本加了三级识别，越往后越贵，所以按顺序短路：

1. **本地候选**：内嵌标签 → 文件名（正序 / 反序 / 去括号）→ 已有歌词第一句，零成本；
2. **歌词库校验**：候选拿去 LRCLIB 打分（歌名 0.62 / 歌手 0.23 / 时长 0.15），≥0.62 算命中，直接把确认过的歌名 / 歌手 / 专辑写回曲库，顺手拉同步歌词；
3. **可选 AI 兜底**：只有前两步没把握才问模型（OpenAI 兼容端点，豆包方舟 / OpenAI / 自建都行）。模型答案还要再过一遍歌词库校验——批量识别只写「校验通过」的，单曲识别要求校验通过或模型置信 ≥0.75，否则只提示建议、不覆盖原文件线索。

- 界面：曲库「识别未匹配」（批量，单次 20 条）、播放器歌词条「识别」（单曲）、设置页「AI 元数据识别（可选）」+「测试连通」；
- 隐私：默认不上传音频；打开 `aiUploadAudio` 后只在手动单曲识别时发前 6 MB 片段，批量永远只发文本；不配 AI 时整套功能退化为本地规则 + 歌词库，不报错；
- 不动你的文件：只改曲库索引（`metaSource=ai`），原音频 / 标签一律不写。

## 下载与使用

### 桌面版

每个桌面包都**解压即用**，不需要装 Go / Rust / Node：

| 平台 | 文件 | 怎么启动 |
| --- | --- | --- |
| macOS（Intel + Apple Silicon 通用） | `mplay-desktop-*-macos-universal.zip` | 解压后双击 `MPlay.app`；首次打开若被 Gatekeeper 拦，右键 →「打开」 |
| Linux x64 | `mplay-desktop-*-linux-x64.tar.gz` | `./start-mplay.sh` |
| Windows x64 | `mplay-desktop-*-windows-x64.zip` | 双击 `start-mplay.cmd` |

包里是 `mplay`（Go 后端 + 内嵌网页界面）和 `urlbox`（Rust + wry 的窗口外壳）。
`mplay-desktop-*-cli.tar.gz` 是同一套东西的裸目录版（不用 .app 时用）。

`mplay-<版本>-<os>-<arch>.tar.gz / .zip` 是**服务端 / 网页版**单文件二进制：

```bash
./mplay -addr :8737 -media /srv/media     # 打开 http://127.0.0.1:8737
```

同一份页面可以部署到 m.51pwn.com（`packaging/nginx-m.51pwn.com.conf`、`packaging/mplay.service`、`packaging/Dockerfile`）。

### 第一次使用

1. 启动后窗口里点「设置」→ 添加媒体目录（音乐 / 视频文件夹），会自动扫描；
2. 同名 `.lrc/.srt/.vtt/.ass` 自动识别，没有的按歌名去 LRCLIB 匹配，视频还会叠字幕到画面上；
3. 也可以把音频 / 视频文件直接拖进窗口播放。

### 已知限制

- 浏览器内核放不了 `.mkv/.avi` 时，桌面版可用「用系统播放器打开」兜底；
- 在线可播放源只有 Apple 30 秒官方试听与公有领域 / CC 音频（Internet Archive、Jamendo、自定义音源），以及本机配置启用的酷我音源；酷我 VIP / 付费曲目常只返回 11~30 秒试听，后端会判定并丢弃，不会以残片入库。

校验：同目录的 `SHA256SUMS`。
