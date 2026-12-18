#!/usr/bin/env bash
# 把 index.html 里按顺序加载的前端脚本合并、压缩成单文件。
# 目的：公网/隧道访问时少发 19 个请求，首屏不再被几十个 RTT 拖住。
# 源文件仍保持独立，便于开发；只有构建时才生成 app.bundle.js / style.min.css。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WEB="$ROOT/web"
cd "$ROOT"

JS_ORDER=(
  sink.js viz/registry.js footer.js thumb.js trackrow.js i18n.js viz3d.js lyrics.js player.js
  cosmos.js viz/embed-base.js
)

JS_ORDER+=(
  playlists.js favdl.js audiofx.js palette.js app.js discover.js account.js
  libops.js media-session.js gapless.js smart.js transcode.js desktop-lyric.js
)

TMPDIR="$(mktemp -d -t mplay-bundle)"
TMP="$TMPDIR/bundle.js"
trap 'rm -rf "$TMPDIR"' EXIT

# 频谱插件版本号：按插件目录内容取哈希，只有该插件代码变化时 URL 才变化。
# 版本化 URL 由服务端映射到 web/viz-dist 下的压缩产物，客户端可永久缓存。
if command -v esbuild >/dev/null 2>&1; then
  ESBUILD=esbuild
else
  ESBUILD="npx --yes esbuild"
fi

hash_tree() {
  if command -v shasum >/dev/null 2>&1; then
    find "$1" -type f ! -name '.DS_Store' -print0 | LC_ALL=C sort -z | xargs -0 shasum -a 256 | shasum -a 256 | cut -c1-10
  else
    find "$1" -type f ! -name '.DS_Store' -print0 | LC_ALL=C sort -z | xargs -0 sha256sum | sha256sum | cut -c1-10
  fi
}

# 嵌入页面的 js/css 统一压缩到 web/viz-dist，运行时用 /viz-embed/<ver>/... 访问；
# 源目录保留可读代码，发布二进制只带压缩后的 dist。
DIST="$WEB/viz-dist"
rm -rf "$DIST"
mkdir -p "$DIST"
cp -R "$WEB/viz-embed" "$DIST/viz-embed"
cp -R "$WEB/solar-system" "$DIST/solar-system"
find "$DIST" -type f \( -name '*.js' -o -name '*.css' \) ! -name '*.min.js' -print0 |
while IFS= read -r -d '' f; do
  case "$f" in
    *.css)
      $ESBUILD "$f" --minify --target=es2020 --supported:optional-chain=false --supported:nullish-coalescing=false --supported:logical-assignment=false --legal-comments=none --outfile="$f.min" >/dev/null ;;
    */fountain/src/*.js|*/solar-system/js/app.js)
      # 真正的 ES module：作用域相互隔离，可以安全压缩标识符。
      $ESBUILD "$f" --minify --format=esm --target=es2020 --supported:optional-chain=false --supported:nullish-coalescing=false --supported:logical-assignment=false --legal-comments=none --outfile="$f.min" >/dev/null ;;
    *)
      # 传统 <script> 共享全局作用域：只压语法/空白，不能改顶层变量名，
      # 否则多个文件里的短名会互相覆盖（galaxy 曾因此整页黑屏）。
      $ESBUILD "$f" --minify-syntax --minify-whitespace --target=es2020 --supported:optional-chain=false --supported:nullish-coalescing=false --supported:logical-assignment=false --legal-comments=none --outfile="$f.min" >/dev/null ;;
  esac
  mv "$f.min" "$f"
done
echo "[web] viz-dist $(du -sh "$DIST" | awk '{print $1}')"

# 频谱插件按“一个插件一个文件”拆分：下拉框只读元数据清单，
# 选中哪个才下载哪个，同族插件之间不再共用代码块。
mkdir -p "$DIST/plugins"
python3 - "$WEB/viz/factory-spec.json" "$TMPDIR" <<'PYGEN'
import json, sys
spec = json.load(open(sys.argv[1]))
out = sys.argv[2]
for pid, item in spec.items():
    kind = item.get('kind')
    if kind == 'bars':
        style = item.get('style') or pid
        body = ("var R=g.MPPlay&&g.MPPlay.VizRenderers;if(!R)return null;"
                "return new R.Bars(el,n,%s);" % json.dumps(style))
    elif kind == 'phosphor':
        body = ("var R=g.MPPlay&&g.MPPlay.VizRenderers;if(!R)return null;"
                "return new R.Phosphor(el,n,%s);" % json.dumps(pid))
    elif kind == 'webgl':
        body = ("var C=g.MPWebGLViz;if(!C)return null;var r=new C(el,n,%s);"
                "return r&&!r.failed?r:null;" % json.dumps(pid))
    else:
        raise SystemExit('unknown factory kind for ' + pid)
    js = ("(function(g){'use strict';if(!g.MPViz)return;"
          "g.MPViz.registerFactory(%s,function(el,n){%s});})(window);\n"
          % (json.dumps(pid), body))
    with open(out + '/factory-' + pid + '.js', 'w') as f:
        f.write(js)
PYGEN
CHUNK_NAMES=(
  bars mirror dots bands3
  scope led waterfall radar vu lissajous ripples speaker
  wspark wwater worb wfog wbloomsel wbloom wlinks
  neon sand cosmos solar
  fountain galaxy fluid water ocean aquarium
  vizvideo flipclock photos nianli xmas
)
: > "$TMPDIR/chunks.tsv"
for name in "${CHUNK_NAMES[@]}"; do
  if [ -f "$TMPDIR/factory-$name.js" ]; then
    src="$TMPDIR/factory-$name.js"
  else
    src="$WEB/viz/plugins/$name.js"
  fi
  [ -f "$src" ] || { echo "[web] missing viz plugin source: $name" >&2; exit 1; }
  # 需要跟插件同块下发的第三方库（例如万年历用的农历库）：在 web/viz/plugins/<id>.vendor
  # 里一行写一个 web/viz/vendor/ 下的文件名。打包时把这些库包一层局部 module/define，
  # 让 UMD 走「挂到 window」的浏览器分支，再拼在插件代码前面。
  if [ -f "$WEB/viz/plugins/$name.vendor" ]; then
    deps="$TMPDIR/dep-$name.js"
    : > "$deps"
    while IFS= read -r lib; do
      [ -z "$lib" ] && continue
      [ -f "$WEB/viz/vendor/$lib" ] || { echo "[web] missing vendor lib: $lib" >&2; exit 1; }
      {
        echo ';(function(){var module,define,exports;'
        cat "$WEB/viz/vendor/$lib"
        echo ''
        echo '})();'
      } >> "$deps"
    done < "$WEB/viz/plugins/$name.vendor"
    cat "$src" >> "$deps"
    src="$deps"
  fi
  out="$DIST/plugins/$name.js"
  $ESBUILD "$src" --minify --target=es2020 --supported:optional-chain=false --supported:nullish-coalescing=false --supported:logical-assignment=false --legal-comments=none --outfile="$out" >/dev/null
  echo "$name v$(shasum -a 256 "$out" | cut -c1-10)" >> "$TMPDIR/chunks.tsv"
done

# 版本号取压缩后产物内容的哈希：只有实际发出去的字节变化才换 URL。
VIZ_FOUNTAIN="v$(hash_tree "$DIST/viz-embed/fountain")"
VIZ_GALAXY="v$(hash_tree "$DIST/viz-embed/galaxy")"
VIZ_FLUID="v$(hash_tree "$DIST/viz-embed/fluid")"
VIZ_WATER="v$(hash_tree "$DIST/viz-embed/water")"
VIZ_OCEAN="v$(hash_tree "$DIST/viz-embed/ocean")"
VIZ_AQUARIUM="v$(hash_tree "$DIST/viz-embed/aquarium")"
VIZ_SOLAR="v$(hash_tree "$DIST/solar-system")"
VIZ_BUILD="v$( { printf '%s\n' "$VIZ_FOUNTAIN" "$VIZ_GALAXY" "$VIZ_FLUID" "$VIZ_WATER" "$VIZ_OCEAN" "$VIZ_AQUARIUM" "$VIZ_SOLAR"; cut -d' ' -f2 "$TMPDIR/chunks.tsv"; } | shasum -a 256 | cut -c1-10)"

# 把压缩块的真实哈希写进清单：只有块内容变化时，对应 URL 才变化。
python3 - "$WEB/viz-manifest.json" "$TMPDIR/chunks.tsv" "$TMPDIR/viz-meta.js" "$VIZ_FOUNTAIN" "$VIZ_GALAXY" "$VIZ_FLUID" "$VIZ_WATER" "$VIZ_OCEAN" "$VIZ_AQUARIUM" "$VIZ_SOLAR" <<'PY'
import json, sys
manifest_path, chunks_path, out_path = sys.argv[1:4]
heavy = dict(zip(['fountain', 'galaxy', 'fluid', 'water', 'ocean', 'aquarium', 'solar'], sys.argv[4:11]))
chunks = {}
for line in open(chunks_path):
    name, ver = line.split()
    chunks[name] = ver
manifest = json.load(open(manifest_path))
KEEP = ('id', 'label', 'labelEn', 'group', 'groupEn', 'groupOrder', 'order',
        'stageClass', 'source', 'chunk', 'default')
manifest = [{k: p[k] for k in KEEP if k in p} for p in manifest]
for p in manifest:
    if p.get('chunk') not in chunks:
        raise SystemExit('missing chunk for plugin ' + p['id'])
urls = {name: '/viz-plugin/%s/%s.js' % (ver, name) for name, ver in chunks.items()}
versions = {p['id']: chunks[p['chunk']] for p in manifest}
versions.update(heavy)
with open(out_path, 'w') as f:
    f.write('window.MPVIZ_PLUGIN_CHUNKS=%s;\n' % json.dumps(urls, separators=(',', ':')))
    f.write('window.MPVIZ_PLUGIN_VERSIONS=%s;\n' % json.dumps(versions, separators=(',', ':')))
    f.write('window.MPVIZ_MANIFEST=%s;\n' % json.dumps(manifest, ensure_ascii=False, separators=(',', ':')))
    default_id = next((p['id'] for p in manifest if p.get('default')), 'solar')
    f.write('window.MPVIZ_DEFAULT=%s;\n' % json.dumps(default_id))
PY

{
  echo "/* mplay web bundle: generated by scripts/bundle-web.sh; do not edit. */"
  echo "window.MPVIZ_BUILD='$VIZ_BUILD';"
  cat "$TMPDIR/viz-meta.js"
  for f in "${JS_ORDER[@]}"; do
    echo ""
    echo "/* ===== $f ===== */"
    cat "$WEB/$f"
  done
} > "$TMP"

$ESBUILD "$TMP" --minify --target=es2020 --supported:optional-chain=false --supported:nullish-coalescing=false --supported:logical-assignment=false --legal-comments=none \
  --outfile="$WEB/app.bundle.js" >/dev/null
$ESBUILD "$WEB/style.css" --minify --target=safari12 --legal-comments=none \
  --outfile="$WEB/style.min.css" >/dev/null

echo "[web] app.bundle.js $(wc -c < "$WEB/app.bundle.js" | tr -d ' ') bytes"
echo "[web] style.min.css $(wc -c < "$WEB/style.min.css" | tr -d ' ') bytes"
