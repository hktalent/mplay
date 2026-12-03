# mplay · HarmonyOS（华为）客户端

两条路，按手机系统版本选：

| 手机系统 | 用什么 | 能不能本地播手机里的歌 |
| --- | --- | --- |
| HarmonyOS 4.x 及更早（含 EMUI） | `dist/mplay-<版本>-android.apk` | 能，APK 里自带 Go 服务 |
| HarmonyOS NEXT（5.0 起，纯血鸿蒙） | 本目录编译出的 `mplay-<版本>-harmony.hap` | 不能，作为远程客户端连电脑/服务器 |

HarmonyOS NEXT 不再兼容 Android 应用，也不允许应用执行自带的本地可执行文件，所以 Android 那套
「把 Go 二进制塞进 APK 再 exec」在 NEXT 上用不了。这个工程是一个 WebView 壳：填上跑着 mplay 的
电脑地址，界面还是同一份网页，功能和浏览器里完全一致。

## 编译（命令行，已在本机验证通过）

不需要 DevEco Studio，只要 Node + JDK + OpenHarmony SDK：

```bash
# 1) SDK（约 1.4G，一次下完，别断点续传）
curl -fL -o ohos-sdk-mac.tar.gz \
  https://repo.huaweicloud.com/openharmony/os/5.0.0-Release/ohos-sdk-mac-public.tar.gz

# 2) 解压五个组件，按 API 版本摆成目录
mkdir -p sdk-root/12 && for c in ets js native previewer toolchains; do
  ln -sfn "$PWD/ohos-sdk/$c" "sdk-root/12/$c"
done

# 3) 打包（装依赖 + 编译 + 签名）
OHOS_BASE_SDK_HOME="$PWD/sdk-root" ./scripts/package-harmony.sh
```

产物：`dist/mplay-<版本>-harmony.hap`（自签，约 590K），脚本结尾会用 `verify-app` 验签。

常用参数：

```bash
./scripts/package-harmony.sh --unsigned   # 只出未签名 HAP，留给 DevEco 自动签名
make hap                                  # 同上，等价封装
```

`hvigor` 走华为 npm 源（`https://repo.harmonyos.com/npm/`），首次运行自动装到本目录 `node_modules/`。
脚本每次会把版本号写进 `AppScope/app.json5`（`3.3.0` → versionCode `30300`，与 Android 同规则）。

## 签名

| 目标设备 | 签名材料 | 脚本行为 |
| --- | --- | --- |
| OpenHarmony 设备 / 模拟器 | SDK 自带 `OpenHarmony.p12` 派生 | 默认，`packaging/harmony/signing/` 首次自动生成，之后复用 |
| HarmonyOS NEXT 真机 | 华为 AppGallery Connect 签发的 p12 + cer + p7b | 设 `HARMONY_*` 环境变量后自动改用 |

自签流程（脚本内部）：用 SDK 的 Root CA 现签一张 app 证书 → 证书链只放 `leaf + root`
（中间 CA 不能塞进来，否则 `verify certificate chain failed`）→ 用 release 模板签 profile，
`bundle-name` / 版本 / 有效期 / `distribution-certificate` 全部按当前构建改写 → `sign-app` → `verify-app`。

华为正式签名：

```bash
export HARMONY_KEYSTORE=release.p12  HARMONY_KEY_ALIAS=mplay
export HARMONY_KEY_PWD=***  HARMONY_STORE_PWD=***
export HARMONY_APP_CERT=release.cer  HARMONY_PROFILE_P7B=release.p7b
./scripts/package-harmony.sh
```

> OpenHarmony 自签包在 HarmonyOS NEXT 真机上不受信任（装不上，或装上打不开），必须在
> AppGallery Connect 里用同一个 `bundleName`（`com.hktalent.mplay`）申请证书与 profile。
> 发布流程 `.github/workflows/release.yml` 的 `harmony` job 已支持从 secrets 注入这套材料。

## 用华为 SDK 编 HarmonyOS NEXT 包

`scripts/package-harmony.sh` 会自己认 SDK：

- 目录里有 `HarmonyOS*/openharmony` → `runtimeOS: HarmonyOS`、`compileSdkVersion: 5.0.0(12)`、
  `deviceTypes: ["phone","tablet"]`；
- 否则（本仓库默认路径）→ `runtimeOS: OpenHarmony`、API 12、`deviceTypes: ["default"]`。

把 DevEco 下载的 HarmonyOS SDK 根目录设成 `OHOS_BASE_SDK_HOME` 再跑同一条命令即可。

## 安装

```bash
hdc install -r dist/mplay-<版本>-harmony.hap   # 需开发者模式 + USB 调试
```

本机没有 `hdc`；OpenHarmony 侧可用 SDK `toolchains/` 里的 `hdc`。

## 用法

1. 电脑上把 mplay 跑成局域网服务（手机要能访问到）：
   ```bash
   mplay -lan -addr :8737 -media ~/Music
   ```
   想更安全就在网页「设置 → 访问令牌」里设一个令牌，手机端连上后再填同一个。
2. 打开 mplay，填 `192.168.1.10:8737`（协议可省略），点「连接」。
3. 右下角 ⚙ 换地址；系统返回键在网页里回退。

## 目录

```
AppScope/app.json5                       包名 com.hktalent.mplay、版本、图标
entry/src/main/module.json5              INTERNET 等权限、EntryAbility
entry/src/main/ets/entryability/         启动能力
entry/src/main/ets/pages/Index.ets       地址设置页 + Web 容器
entry/src/main/resources/                图标、颜色、文案、页面清单
build-profile.json5 / hvigorfile.ts      hvigor 构建配置（API 12）
hvigor/hvigor-config.json5               hvigor 版本（modelVersion 5.0.0）
```

## 已知限制

- ArkTS 的 `WebAttribute`（API 12）没有 `mediaPlaybackRequiresUserGesture`，所以自动连播、自动下一首
  需要一次用户手势；桌面上无此限制。
- 客户端不扫描本机媒体，也不做后台播放；音频由电脑上的 mplay 提供。
