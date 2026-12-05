# mplay 频谱插件

一个频谱 = 一个插件。播放器只做音频分析和节拍检测，然后把数据交给当前插件；
插件自己决定用 Canvas 2D、WebGL、DOM 或 CSS 动画来画。

## 最快上手

1. 复制 `web/viz/example-plugin.js` 到 `web/viz/plugins/my-viz.js`。
2. 改成自己的 `id`、`label` 和绘制逻辑。
3. 重新构建并重启：

```bash
./scripts/bundle-web.sh
go build -o bin/mplay .
```

一个插件一个文件：清单 `web/viz-manifest.json` 只提供下拉框元数据，
真正的绘制代码在 `web/viz/plugins/<id>.js`（或由 `web/viz/factory-spec.json`
生成的轻量工厂文件）里，构建时单独压缩到 `web/viz-dist/plugins/<id>.js`。
只有用户在设置页选中该插件时，浏览器才会请求这个文件；未选中的插件代码
不会进入 `app.bundle.js`，也不会被下载。

也可以不重新打包，在 `app.bundle.js` 之后额外加载一个脚本：

```html
<script defer src="/viz/plugins/my-viz.js"></script>
```

注册表会派发 `mpviz:change`，下拉框自动刷新。

## 插件定义

```js
window.MPViz.register({
  id: 'my-viz',                 // 必填，小写字母/数字/._-，全局唯一
  label: '我的频谱',             // 下拉框显示名
  labelEn: 'My Visualizer',     // 可选，英文界面
  group: '自定义插件',           // 可选，默认就是「自定义插件」
  groupEn: 'Custom Plugins',
  groupOrder: 90,               // 分组排序，内置：宇宙 10 / WebGL 20 / Canvas 30 / 基础 40
  order: 100,                   // 组内排序
  stageClass: 'viz-my-on',      // 可选，挂到 #stage 的 CSS 类
  description: '一句话说明',
  create: function (el, n, ctx) {
    // el：频谱容器；n：频段数，当前 48
    // ctx：{ spectrum, player, color, plugin }
    return renderer;
  }
});
```

## 渲染器接口

`create` 必须返回一个对象，至少实现：

| 方法 | 什么时候调用 | 说明 |
| --- | --- | --- |
| `draw(levels, timeData, beat, features)` | 每帧 | `levels` 是 48 个 0..1 的频段；`timeData` 是 0..255 波形；`features` 见下 |
| `setVisible(bool)` | 切歌 / 视频 | 音频时显示，视频时隐藏 |
| `setPlaying(bool)` | 播放 / 暂停 | 必须在这里启动或冻结自己的动画 |
| `setFake(bool)` | 取不到真实频谱 | 切到装饰动画 |
| `clear()` | 暂停 / 重置 | 清空画面 |

可选：

| 方法 / 字段 | 说明 |
| --- | --- |
| `setColor(name)` | `amber / green / blue / white` |
| `resetScene()` | 切歌时重新随机场景 |
| `destroy()` | 切换插件时释放 rAF、ResizeObserver、WebGL、事件监听 |
| `failed` | `create` 返回的对象带 `failed: true` 时，播放器自动回退到默认插件 |

`features` 字段：

```js
{
  beat, kick, snare, hat,   // 0..1 节拍包络
  punch,                    // 更慢的整体泵感
  flux,                     // 当前谱通量
  bpm                       // 估算 BPM，可能为 0
}
```

## 两种动画方式

- **跟随播放器帧循环**：在 `draw()` 里画一帧。播放器只在播放且页面可见时调用。
- **插件自管动画**：在 `setPlaying(true)` 里启动 `requestAnimationFrame`，在
  `setPlaying(false)` 和 `destroy()` 里取消。宇宙星海就是这样做的。

无论哪种方式，暂停时必须完全停住，不能继续跑 rAF。

## 注意

- 不要给主 `<video>` 建 `MediaElementSource`，会无法撤销并可能静音；频谱数据已经由播放器准备好。
- 插件文件经过 `esbuild --minify`，可以使用 ES2020 语法。
- 自定义插件也需要在清单里增加一条元数据，并让构建脚本产出独立文件；它同样只在被选中时下载。
