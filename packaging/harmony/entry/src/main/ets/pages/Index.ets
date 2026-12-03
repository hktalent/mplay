import web_webview from '@ohos.web.webview';
import preferences from '@ohos.data.preferences';
import promptAction from '@ohos.promptAction';

/**
 * mplay 的 HarmonyOS NEXT 客户端。
 *
 * HarmonyOS NEXT 不允许执行自带的可执行文件（Android 版那套「把 Go 二进制塞进 APK 再 exec」
 * 在这里行不通），所以 NEXT 上这个壳只做「远程客户端」：连电脑 / NAS / 服务器上跑着的
 * mplay 服务，界面还是同一份网页。
 *
 * HarmonyOS 4.x 及更早的系统能装 Android 包，想本地播手机里的歌请用 dist 里的 APK。
 */
const PREF_NAME = 'mplay';
const PREF_KEY = 'server';

@Entry
@Component
struct Index {
  @State url: string = '';
  @State draft: string = '';
  @State connected: boolean = false;
  @State loading: boolean = true;
  private controller: web_webview.WebviewController = new web_webview.WebviewController();

  aboutToAppear(): void {
    this.restore();
  }

  async restore(): Promise<void> {
    try {
      const pref = await preferences.getPreferences(getContext(this), PREF_NAME);
      const saved = await pref.get(PREF_KEY, '') as string;
      if (saved.length > 0) {
        this.url = saved;
        this.draft = saved;
        this.connected = true;
      }
    } catch (e) {
      console.error('读取配置失败: ' + JSON.stringify(e));
    }
    this.loading = false;
  }

  async save(addr: string): Promise<void> {
    try {
      const pref = await preferences.getPreferences(getContext(this), PREF_NAME);
      await pref.put(PREF_KEY, addr);
      await pref.flush();
    } catch (e) {
      console.error('保存配置失败: ' + JSON.stringify(e));
    }
  }

  normalize(): string {
    let v = this.draft.trim();
    if (v.length === 0) return '';
    if (!v.startsWith('http://') && !v.startsWith('https://')) v = 'http://' + v;
    if (v.endsWith('/')) v = v.substring(0, v.length - 1);
    return v;
  }

  async connect(): Promise<void> {
    const v = this.normalize();
    if (v.length === 0) {
      promptAction.showToast({ message: '先填服务器地址，例如 192.168.1.10:8737' });
      return;
    }
    this.url = v;
    this.draft = v;
    this.connected = true;
    await this.save(v);
  }

  build() {
    Stack({ alignContent: Alignment.BottomEnd }) {
      if (this.connected) {
        Web({ src: this.url, controller: this.controller })
          .javaScriptAccess(true)
          .domStorageAccess(true)
          .fileAccess(false)
          .width('100%')
          .height('100%')
          .onPageEnd(() => { this.loading = false; })
          .onErrorReceive(() => {
            console.error('mplay: 页面加载失败');
            this.loading = false;
          })

        if (this.loading) {
          LoadingProgress().width(48).height(48).margin({ bottom: 120 })
        }

        // 右下角小齿轮：换服务器地址（长按返回键也可以）
        Button('⚙')
          .width(44)
          .height(44)
          .fontSize(20)
          .backgroundColor('#1b2a3dcc')
          .fontColor('#cfe3ff')
          .borderRadius(22)
          .margin({ right: 16, bottom: 28 })
          .onClick(() => { this.connected = false; })
      } else {
        Column({ space: 16 }) {
          Text('mplay').fontSize(30).fontWeight(FontWeight.Bold).fontColor('#e8f1ff')
          Text('填入电脑或服务器上 mplay 的地址，手机上直接听那台机器的曲库。')
            .fontSize(14).fontColor('#93a7bd').textAlign(TextAlign.Center)

          TextInput({ placeholder: '192.168.1.10:8737', text: this.draft })
            .type(InputType.Normal)
            .height(46)
            .backgroundColor('#16233a')
            .fontColor('#e8f1ff')
            .placeholderColor('#5d7a99')
            .onChange((v: string) => { this.draft = v; })
            .onSubmit(() => { this.connect(); })

          Button('连接')
            .width('100%')
            .height(46)
            .backgroundColor('#2f81f7')
            .fontColor('#ffffff')
            .onClick(() => { this.connect(); })

          Text('电脑端启动：mplay -lan -addr :8737\\n手机与电脑在同一 Wi-Fi；设了访问令牌就在「设置」里填同一个令牌。')
            .fontSize(12).fontColor('#6f8299').textAlign(TextAlign.Center)
        }
        .width('100%')
        .height('100%')
        .padding({ left: 28, right: 28 })
        .justifyContent(FlexAlign.Center)
        .backgroundColor('#0B1220')
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor('#0B1220')
  }

  onBackPress(): boolean {
    if (this.connected && this.controller.accessBackward()) {
      this.controller.backward();
      return true;
    }
    return false;
  }
}
