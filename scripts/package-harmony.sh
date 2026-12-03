#!/usr/bin/env bash
# HarmonyOS NEXT / OpenHarmony HAP 打包。
#
#   ./scripts/package-harmony.sh              # 编译 + 自签（OpenHarmony 证书，装 OpenHarmony 设备/模拟器）
#   ./scripts/package-harmony.sh --unsigned   # 只编译出未签名 HAP（交给 DevEco 自动签名）
#
# 用华为正式签名（HarmonyOS NEXT 真机）时，提供：
#   HARMONY_KEYSTORE    发布 p12
#   HARMONY_KEY_ALIAS   密钥别名
#   HARMONY_KEY_PWD     密钥口令
#   HARMONY_STORE_PWD   p12 口令
#   HARMONY_APP_CERT    app 证书（.cer/.pem，必须是完整证书链）
#   HARMONY_PROFILE_P7B 已签好的发布 profile
#
# SDK：设置 OHOS_BASE_SDK_HOME 指向 SDK 根目录（其下要有 <api>/{ets,js,native,previewer,toolchains}）。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

PROJ="$ROOT/packaging/harmony"
DIST="$ROOT/dist"
SIGN_DIR="$PROJ/signing"
UNSIGNED=0
[ "${1:-}" = "--unsigned" ] && UNSIGNED=1

VERSION="${VERSION:-$(sed -n 's/^var version = "\(.*\)"/\1/p' main.go | head -1)}"
[ -n "$VERSION" ] || VERSION="$(git describe --tags --always --dirty 2>/dev/null || echo 1.0.0)"
# HarmonyOS 的 versionName 只接受数字点分；git describe 出来的 3.0.4-1-gabc-dirty 会被打回
VERSION="$(echo "$VERSION" | sed 's/^v//' | grep -oE '^[0-9]+(\.[0-9]+){0,2}' || true)"
[ -n "$VERSION" ] || VERSION="1.0.0"
# 3.3.0 -> 30300（与 Android versionCode 同规则）
VERSION_CODE=$(python3 - "$VERSION" <<'PY'
import sys
v = sys.argv[1].lstrip("v").split("-")[0].split(".")
nums = (v + ["0", "0"])[:3]
try:
    major, minor, patch = (int(x) for x in nums)
except ValueError:
    major, minor, patch = 0, 0, 0
print(major * 10000 + minor * 100 + patch)
PY
)

echo "[harmony] 版本 $VERSION (versionCode $VERSION_CODE)"

# ── 1) SDK ────────────────────────────────────────────────────────
SDK="${OHOS_BASE_SDK_HOME:-}"
if [ -z "$SDK" ]; then
  for c in /tmp/ohsdk/sdk-root "$HOME/Library/OpenHarmony/Sdk" "$HOME/OpenHarmony/Sdk"; do
    [ -d "$c" ] && SDK="$c" && break
  done
fi
if [ -z "$SDK" ] || [ ! -d "$SDK" ]; then
  cat >&2 <<'EOF'
[harmony] 找不到 OpenHarmony SDK。
  下载：https://repo.huaweicloud.com/openharmony/os/5.0.0-Release/ohos-sdk-mac-public.tar.gz （约 1.4G，勿断点续传）
  解压出 ets/js/native/previewer/toolchains 五个组件后，按 API 版本建目录：
    <sdkroot>/12/{ets,js,native,previewer,toolchains}
  再 export OHOS_BASE_SDK_HOME=<sdkroot>
EOF
  exit 1
fi
export OHOS_BASE_SDK_HOME="$SDK"
echo "[harmony] SDK $SDK"

# ── 2) hvigor ─────────────────────────────────────────────────────
HVIGOR="$PROJ/node_modules/@ohos/hvigor/bin/hvigor.js"
if [ ! -f "$HVIGOR" ]; then
  echo "[harmony] 安装 hvigor"
  # 华为源在国内快，海外 CI 可能很慢/不通，失败就退到 npmmirror
  (cd "$PROJ" && npm install --registry=https://repo.harmonyos.com/npm/ --no-audit --no-fund) \
    || (cd "$PROJ" && echo "[harmony] 华为源失败，改用 npmmirror" && \
        npm install --registry=https://registry.npmmirror.com --no-audit --no-fund)
fi

# ── 3) 版本号写进 app.json5 ────────────────────────────────────────
python3 - "$PROJ/AppScope/app.json5" "$VERSION" "$VERSION_CODE" <<'PY'
import re, sys
path, ver, code = sys.argv[1], sys.argv[2], sys.argv[3]
s = open(path).read()
s = re.sub(r'"versionCode"\s*:\s*\d+', f'"versionCode": {code}', s)
s = re.sub(r'"versionName"\s*:\s*"[^"]*"', f'"versionName": "{ver}"', s)
open(path, "w").write(s)
PY

# ── 4) 按 SDK 类型调整 target（华为 SDK → HarmonyOS NEXT，OpenHarmony SDK → OpenHarmony）──
python3 - "$SDK" "$PROJ" <<'PY'
import glob, json, os, re, sys
sdk, proj = sys.argv[1], sys.argv[2]
harmony = bool(glob.glob(f"{sdk}/HarmonyOS*")) or bool(glob.glob(f"{sdk}/*/openharmony")) and not os.path.isdir(f"{sdk}/12/ets")
print(f"[harmony] target {'HarmonyOS NEXT' if harmony else 'OpenHarmony'}")

bp = f"{proj}/build-profile.json5"
d = json.load(open(bp))
p = d["app"]["products"][0]
if harmony:
    p["compileSdkVersion"] = p.get("compileSdkVersion") if "(" in str(p.get("compileSdkVersion")) else "5.0.0(12)"
    p["compatibleSdkVersion"] = p.get("compatibleSdkVersion") if "(" in str(p.get("compatibleSdkVersion")) else "5.0.0(12)"
    p["runtimeOS"] = "HarmonyOS"
else:
    p["compileSdkVersion"] = 12
    p["compatibleSdkVersion"] = 12
    p["runtimeOS"] = "OpenHarmony"
json.dump(d, open(bp, "w"), indent=2, ensure_ascii=False)
open(bp, "a").write("\n")

mp = f"{proj}/entry/src/main/module.json5"
s = open(mp).read()
types = '["phone", "tablet"]' if harmony else '["default"]'
s = re.sub(r'"deviceTypes"\s*:\s*\[[^\]]*\]', f'"deviceTypes": {types}', s)
open(mp, "w").write(s)
PY

# ── 5) 编译 ───────────────────────────────────────────────────────
echo "[harmony] 编译 HAP"
(cd "$PROJ" && node "$HVIGOR" --mode module -p product=default assembleHap --no-daemon)

UNSIGNED_HAP="$PROJ/entry/build/default/outputs/default/entry-default-unsigned.hap"
[ -f "$UNSIGNED_HAP" ] || { echo "[harmony] 编译产物缺失：$UNSIGNED_HAP" >&2; exit 1; }

mkdir -p "$DIST"
OUT="$DIST/mplay-$VERSION-harmony.hap"

if [ "$UNSIGNED" = "1" ] && [ -z "${HARMONY_KEYSTORE:-}" ]; then
  cp "$UNSIGNED_HAP" "$DIST/mplay-$VERSION-harmony-unsigned.hap"
  echo "[harmony] 未签名：$DIST/mplay-$VERSION-harmony-unsigned.hap"
  exit 0
fi

# ── 6) 签名 ───────────────────────────────────────────────────────
TOOLS="$SDK/12/toolchains/lib"
[ -d "$TOOLS" ] || TOOLS="$(ls -d "$SDK"/*/toolchains/lib 2>/dev/null | head -1)"
SIGN_JAR="$TOOLS/hap-sign-tool.jar"
[ -f "$SIGN_JAR" ] || { echo "[harmony] 找不到 hap-sign-tool.jar（$TOOLS）" >&2; exit 1; }

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

if [ -n "${HARMONY_KEYSTORE:-}" ]; then
  echo "[harmony] 使用华为发布签名"
  KEYSTORE="$HARMONY_KEYSTORE"; KEY_ALIAS="${HARMONY_KEY_ALIAS:-mplay}"
  KEY_PWD="${HARMONY_KEY_PWD:-}"; STORE_PWD="${HARMONY_STORE_PWD:-}"
  APP_CERT="${HARMONY_APP_CERT:-}"; PROFILE="${HARMONY_PROFILE_P7B:-}"
  [ -f "$KEYSTORE" ] && [ -f "$APP_CERT" ] && [ -f "$PROFILE" ] || {
    echo "[harmony] HARMONY_KEYSTORE / HARMONY_APP_CERT / HARMONY_PROFILE_P7B 必须都存在" >&2; exit 1; }
else
  echo "[harmony] 使用 OpenHarmony 自签（仅 OpenHarmony 设备/模拟器受信）"
  KEYSTORE="$SIGN_DIR/mplay.p12"; KEY_ALIAS="mplay"
  KEY_PWD="mplay123"; STORE_PWD="mplay123"
  mkdir -p "$SIGN_DIR"

  VALID_FROM=$(date -u +%s)
  VALID_TO=$((VALID_FROM + 315360000))   # 10 年

  if [ ! -f "$SIGN_DIR/mplay-chain.pem" ] || [ ! -f "$SIGN_DIR/mplay.p12" ]; then
    echo "[harmony] 生成本地签名材料"
    python3 - "$TOOLS/OpenHarmonyProfileRelease.pem" "$SIGN_DIR" <<'PY'
import re, sys
src, out = sys.argv[1], sys.argv[2]
blocks = re.findall(r'-----BEGIN CERTIFICATE-----.*?-----END CERTIFICATE-----\n?', open(src).read(), re.S)
assert len(blocks) == 3, "OpenHarmonyProfileRelease.pem 结构变了"
open(f"{out}/root.pem", "w").write(blocks[0])          # Root CA
open(f"{out}/appca.pem", "w").write(blocks[1])         # App CA
import subprocess
for name, blk in (("root.cer", blocks[0]), ("appca.cer", blocks[1])):
    open(f"{out}/_tmp.pem", "w").write(blk)
    subprocess.run(["openssl", "x509", "-in", f"{out}/_tmp.pem", "-outform", "DER",
                    "-out", f"{out}/{name}"], check=True)
PY
    rm -f "$SIGN_DIR/_tmp.pem"
    java -jar "$SIGN_JAR" generate-keypair -keyAlias mplay -keyPwd "$KEY_PWD" \
      -keyAlg ECC -keySize NIST-P-256 -keystoreFile "$KEYSTORE" -keystorePwd "$STORE_PWD" >/dev/null
    # 证书链必须 leaf → root（按签发关系逐级），中间 CA 不能塞进来，否则验链失败
    java -jar "$SIGN_JAR" generate-app-cert -keyAlias mplay -keyPwd "$KEY_PWD" \
      -issuer "C=CN,O=OpenHarmony,OU=OpenHarmony Team,CN=OpenHarmony Application Root CA" \
      -issuerKeyAlias "openharmony application root ca" -issuerKeyPwd 123456 \
      -issuerKeystoreFile "$TOOLS/OpenHarmony.p12" -issuerKeystorePwd 123456 \
      -subject "C=CN,O=hktalent,OU=mplay,CN=mplay" -validity 3650 \
      -signAlg SHA256withECDSA -keystoreFile "$KEYSTORE" -keystorePwd "$STORE_PWD" \
      -outForm cert -outFile "$SIGN_DIR/mplay-cert.pem" >/dev/null
    cat "$SIGN_DIR/mplay-cert.pem" "$SIGN_DIR/root.pem" > "$SIGN_DIR/mplay-chain.pem"
  fi

  APP_CERT="$SIGN_DIR/mplay-chain.pem"

  # profile：bundleName / 版本 / 有效期 / distribution-certificate 必须与签名证书一致
  python3 - "$TOOLS/UnsgnedReleasedProfileTemplate.json" "$WORK/profile.json" \
            "$SIGN_DIR/mplay-cert.pem" "$VALID_FROM" "$VALID_TO" "$VERSION" "$VERSION_CODE" <<'PY'
import json, sys, uuid
tpl, out, cert_path, nb, na, ver, code = sys.argv[1:8]
d = json.load(open(tpl))
d["version-name"] = ver
d["version-code"] = int(code)
d["validity"] = {"not-before": int(nb), "not-after": int(na)}
d["bundle-info"]["bundle-name"] = "com.hktalent.mplay"
d["bundle-info"]["developer-id"] = "hktalent"
d["bundle-info"]["distribution-certificate"] = open(cert_path).read()
d["uuid"] = str(uuid.uuid4())
json.dump(d, open(out, "w"), indent=2, ensure_ascii=False)
PY

  java -jar "$SIGN_JAR" sign-profile \
    -keyAlias "openharmony application profile release" \
    -signAlg SHA256withECDSA -mode localSign \
    -profileCertFile "$TOOLS/OpenHarmonyProfileRelease.pem" \
    -inFile "$WORK/profile.json" -keystoreFile "$TOOLS/OpenHarmony.p12" \
    -outFile "$WORK/mplay.p7b" -keyPwd 123456 -keystorePwd 123456 >/dev/null
  PROFILE="$WORK/mplay.p7b"
fi

java -jar "$SIGN_JAR" sign-app \
  -keyAlias "$KEY_ALIAS" -keyPwd "$KEY_PWD" \
  -signAlg SHA256withECDSA -mode localSign \
  -appCertFile "$APP_CERT" -profileFile "$PROFILE" \
  -inFile "$UNSIGNED_HAP" -keystoreFile "$KEYSTORE" -keystorePwd "$STORE_PWD" \
  -outFile "$OUT"

java -jar "$SIGN_JAR" verify-app -inFile "$OUT" \
  -outCertChain "$WORK/verify-chain.cer" -outProfile "$WORK/verify.p7b" | tail -3

echo "[harmony] 完成：$OUT ($(ls -lh "$OUT" | awk '{print $5}'))"
echo "[harmony] 安装：hdc install -r $OUT （OpenHarmony 自签包在 HarmonyOS NEXT 真机上不受信）"
