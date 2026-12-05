# 第三方频谱插件目录

把 `*.js` 放在这里，`scripts/bundle-web.sh` 会按文件名顺序自动打进 `app.bundle.js`。
每个文件调用一次或多次 `window.MPViz.register(...)`，一个 register 就是一个频谱。

开发时可以先复制 `../example-plugin.js` 过来改。

注意：文件会参与 `esbuild --minify`，语法目标为 ES2020；构建后需要重新 `go build` 并重启服务。
