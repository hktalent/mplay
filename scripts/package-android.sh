#!/usr/bin/env bash
# Android APK 打包：不依赖 gradle / NDK / gomobile。
#
# 原理：Go 静态编译 linux/<arch> 的单文件二进制，按 lib/<abi>/libmplay.so 的名字塞进 APK，
# 运行时从 nativeLibraryDir 直接 exec（Android 只允许在这个目录执行文件），Java 壳只负责
# 起进程 + 一个全屏 WebView。
#
# 依赖：$ANDROID_HOME（默认 ~/Library/Android/sdk）里的 build-tools 30+ 与 platforms/android-31，
#      以及 JDK（javac）。首次运行会用 keytool 生成一个自用签名证书。
#
# 用法：
#   ./scripts/package-android.sh                 # 正式包：arm64-v8a + armeabi-v7a
#   ABIS="arm64-v8a" ./scripts/package-android.sh
#   ABIS="x86_64" ./scripts/package-android.sh   # 模拟器调试包
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

VERSION="${VERSION:-$(sed -n 's/^var version = "\(.*\)"/\1/p' main.go)}"
VERSION="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo 1.0.0)}"
VERSION="${VERSION#v}"
ABIS="${ABIS:-arm64-v8a armeabi-v7a}"
SDK="${ANDROID_HOME:-$HOME/Library/Android/sdk}"
BT="$(ls -d "$SDK"/build-tools/* 2>/dev/null | sort -V | tail -1)"
PLATFORM="$(ls -d "$SDK"/platforms/android-* 2>/dev/null | sort -V | tail -1)"
[ -n "$BT" ] || { echo "找不到 build-tools，请设 ANDROID_HOME"; exit 1; }
[ -n "$PLATFORM" ] || { echo "找不到 platforms/android-*，请设 ANDROID_HOME"; exit 1; }
ANDROID_JAR="$PLATFORM/android.jar"

# build-tools 30/31 自带的 d8 在 JDK 17+ 上会 NPE，优先用 11。
if [ -z "${JAVA_HOME:-}" ]; then
  for cand in "$HOME/Library/Java/JavaVirtualMachines"/*11*/Contents/Home \
              /Library/Java/JavaVirtualMachines/*11*/Contents/Home; do
    [ -x "$cand/bin/javac" ] && JAVA_HOME="$cand" && break
  done
fi
if [ -n "${JAVA_HOME:-}" ]; then
  export JAVA_HOME
  export PATH="$JAVA_HOME/bin:$PATH"
  echo "[android] java=$JAVA_HOME"
fi

SRC="$ROOT/packaging/android"
WORK="$ROOT/build/android"
DIST="$ROOT/dist"
mkdir -p "$DIST"

VC="$(echo "$VERSION" | awk -F. '{printf "%d", $1*10000 + $2*100 + $3}')"
[ -n "$VC" ] || VC=1
echo "[android] version=$VERSION (code $VC) abis=$ABIS"
echo "[android] build-tools=$BT platform=$(basename "$PLATFORM")"

rm -rf "$WORK"
mkdir -p "$WORK/res" "$WORK/gen" "$WORK/classes" "$WORK/dex" "$WORK/apk/lib"

# 1) Go 二进制：GOOS=linux 的纯 Go 静态程序在 Android 上可直接跑（内核就是 Linux）。
for abi in $ABIS; do
  case "$abi" in
    arm64-v8a)   goarch=arm64 ;;
    armeabi-v7a) goarch=arm ;;
    x86_64)      goarch=amd64 ;;
    x86)         goarch=386 ;;
    *) echo "未知 ABI: $abi"; exit 1 ;;
  esac
  echo "[android] go build linux/$goarch -> lib/$abi/libmplay.so"
  mkdir -p "$WORK/apk/lib/$abi"
  CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" go build \
    -trimpath -ldflags "-s -w -X main.version=$VERSION" \
    -o "$WORK/apk/lib/$abi/libmplay.so" .
  chmod 755 "$WORK/apk/lib/$abi/libmplay.so"
done

# 2) 资源 + R.java + 未签名 APK
echo "[android] aapt2 link"
# versionCode/versionName 直接写进清单副本：aapt2 的 --version-code 在部分版本上不生效。
sed -e "s/android:versionCode=\"[0-9]*\"/android:versionCode=\"$VC\"/" \
    -e "s/android:versionName=\"[^\"]*\"/android:versionName=\"$VERSION\"/" \
    "$SRC/AndroidManifest.xml" > "$WORK/AndroidManifest.xml"

"$BT/aapt2" compile --dir "$SRC/res" -o "$WORK/res.zip"
"$BT/aapt2" link \
  -o "$WORK/base.apk" \
  -I "$ANDROID_JAR" \
  --manifest "$WORK/AndroidManifest.xml" \
  --java "$WORK/gen" \
  --min-sdk-version 24 \
  --target-sdk-version 33 \
  --version-code "$VC" \
  --version-name "$VERSION" \
  "$WORK/res.zip"

# 3) javac + d8
echo "[android] javac"
find "$SRC/src" "$WORK/gen" -name '*.java' > "$WORK/sources.txt"
"${JAVA_HOME:+$JAVA_HOME/bin/}javac" -encoding UTF-8 -source 8 -target 8 -nowarn \
  -bootclasspath "$ANDROID_JAR" -classpath "$ANDROID_JAR" \
  -d "$WORK/classes" @"$WORK/sources.txt"

echo "[android] d8"
find "$WORK/classes" -name '*.class' > "$WORK/classes.txt"
"$BT/d8" --lib "$ANDROID_JAR" --min-api 24 --release \
  --output "$WORK/dex" @"$WORK/classes.txt"

# 4) 拼包：classes.dex + lib/<abi>/libmplay.so
cp "$WORK/dex/classes.dex" "$WORK/apk/classes.dex"
cp "$WORK/base.apk" "$WORK/unaligned.apk"
( cd "$WORK/apk" && zip -qr "$WORK/unaligned.apk" classes.dex lib )

# 5) 对齐 + 签名
KS="$SRC/keystore/mplay-release.jks"
if [ ! -f "$KS" ]; then
  mkdir -p "$(dirname "$KS")"
  echo "[android] 生成签名证书（自用，非商店发布）"
  keytool -genkeypair -v -keystore "$KS" -storepass mplay123 -keypass mplay123 \
    -alias mplay -keyalg RSA -keysize 2048 -validity 10000 \
    -dname "CN=mplay, OU=hktalent, O=hktalent, L=Chengdu, C=CN" >/dev/null 2>&1
fi

OUT="$DIST/mplay-$VERSION-android.apk"
"$BT/zipalign" -f -p 4 "$WORK/unaligned.apk" "$WORK/aligned.apk"
"$BT/apksigner" sign --ks "$KS" --ks-pass pass:mplay123 --key-pass pass:mplay123 \
  --min-sdk-version 24 --out "$OUT" "$WORK/aligned.apk"
"$BT/apksigner" verify "$OUT" >/dev/null

echo
echo "[android] 完成：$OUT ($(ls -lh "$OUT" | awk '{print $5}'))"
echo "[android] 安装：adb install -r \"$OUT\""
