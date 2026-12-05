# 太阳系 3D 频谱素材

来源：<https://solar-system-delta-three.vercel.app/>（Sound of Space — Interactive 3D Solar System Engine）。
原始实现为 Vanilla JS + Canvas 2D，本地只做嵌入播放器所需的改造：

- `index.html` 增加 `js/embed.js`，`?embed=1` 时给 `<html>` 添加 `embed` 类；避免内联脚本被 mplay CSP 拦截。
- `css/embed.css` 隐藏原站标题、层级导航、提示、控制台和信息面板，只保留全屏 Canvas。
- `js/app.js` 支持 `?speed=0.28` 慢速启动、`play=0` 初始暂停，以及 `postMessage` 桥：
  - `playing`：播放/暂停，暂停时停止 rAF；
  - `energy/kick`：音频能量驱动太阳脉动与轻微加速；
  - `reset`：切歌时重置相机与时间。
- 移除 Google Fonts `@import`，避免离线/CSP 下额外请求。

播放器侧入口：`web/viz/builtin-solar.js`，频谱 id 为 `solar`。
