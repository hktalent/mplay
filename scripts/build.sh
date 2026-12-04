#!/usr/bin/env bash
# 编译 mplay 单二进制（前端已 go:embed，产物自带页面，无需额外资源）
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

VERSION="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo 1.0.0)}"
VERSION="${VERSION#v}" # git describe 会带 v 前缀，日志里再拼 v 就成了 vv1.0.2
OUT="${OUT:-bin}"
GOOS="${GOOS:-$(go env GOOS)}"
GOARCH="${GOARCH:-$(go env GOARCH)}"
EXE=""
[ "$GOOS" = "windows" ] && EXE=".exe"

mkdir -p "$OUT"
# 前端合成单包：index.html 只加载 app.bundle.js + style.min.css，
# 公网/隧道访问时少发 19 个请求。源文件仍按模块保留。
"$ROOT/scripts/bundle-web.sh"
echo "[build] $GOOS/$GOARCH  version=$VERSION  -> $OUT/mplay$EXE"
CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" go build \
  -trimpath \
  -ldflags "-s -w -X main.version=$VERSION" \
  -o "$OUT/mplay$EXE" .

echo "[build] 完成：$(ls -lh "$OUT/mplay$EXE" | awk '{print $5}')"
