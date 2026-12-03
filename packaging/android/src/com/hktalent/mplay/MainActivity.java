package com.hktalent.mplay;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.graphics.Color;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Environment;
import android.provider.Settings;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.WindowManager;
import android.webkit.WebChromeClient;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.Button;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.TextView;

import java.util.ArrayList;
import java.util.List;

/**
 * 唯一界面：一个全屏 WebView，指向本机 127.0.0.1 上的 mplay 网页版。
 * 网页版自己是响应式的（v3.2.2 起 390 宽无横向滚动），所以这里不需要任何原生 UI。
 */
public class MainActivity extends Activity {

    private static final int REQ_PERMS = 41;

    private WebView web;
    private TextView status;
    private Button retry;
    private FrameLayout root;
    private View customView;
    private WebChromeClient.CustomViewCallback customCallback;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        getWindow().setBackgroundDrawableResource(android.R.color.black);
        buildUi();
        askAllFilesOnce();
    }

    private void buildUi() {
        root = new FrameLayout(this);
        root.setBackgroundColor(Color.parseColor("#0b1220"));

        web = new WebView(this);
        web.setBackgroundColor(Color.parseColor("#0b1220"));
        WebSettings s = web.getSettings();
        s.setJavaScriptEnabled(true);
        s.setDomStorageEnabled(true);
        s.setDatabaseEnabled(true);
        s.setMediaPlaybackRequiresUserGesture(false); // 列表连播、自动下一首
        s.setAllowFileAccess(false);
        s.setAllowContentAccess(false);
        s.setSupportZoom(false);
        s.setBuiltInZoomControls(false);
        s.setDisplayZoomControls(false);
        s.setUseWideViewPort(true);
        s.setLoadWithOverviewMode(false);   // 不想让系统把响应式页面整体缩小
        s.setTextZoom(100);                 // 系统字体放大不破坏布局
        s.setMixedContentMode(WebSettings.MIXED_CONTENT_NEVER_ALLOW);
        s.setCacheMode(WebSettings.LOAD_DEFAULT);
        if (Build.VERSION.SDK_INT >= 26) s.setSafeBrowsingEnabled(false);

        // 模拟器（ranchu/goldfish + swiftshader）上 WebView 的 GL 后端画不出画面，退回软件层。
        // 真机保持硬件加速，频谱和滚动都靠它。
        if (isEmulator()) {
            web.setLayerType(View.LAYER_TYPE_SOFTWARE, null);
            WebView.setWebContentsDebuggingEnabled(true); // 只在模拟器里开，方便 adb forward 调试
        }

        web.setWebViewClient(new WebViewClient() {
            @Override
            public void onReceivedError(WebView view, int code, String description, String failingUrl) {
                android.util.Log.e("mplay", "WebView 加载失败 " + code + " " + description + " " + failingUrl);
            }
        });
        web.setWebChromeClient(new WebChromeClient() {
            @Override
            public void onShowCustomView(View view, CustomViewCallback callback) {
                if (customView != null) {
                    callback.onCustomViewHidden();
                    return;
                }
                customView = view;
                customCallback = callback;
                root.addView(view, new FrameLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
                web.setVisibility(View.GONE);
                status.setVisibility(View.GONE);
                getWindow().addFlags(WindowManager.LayoutParams.FLAG_FULLSCREEN);
            }

            @Override
            public void onHideCustomView() {
                if (customView == null) return;
                root.removeView(customView);
                customView = null;
                web.setVisibility(View.VISIBLE);
                getWindow().clearFlags(WindowManager.LayoutParams.FLAG_FULLSCREEN);
                if (customCallback != null) customCallback.onCustomViewHidden();
                customCallback = null;
            }
        });
        root.addView(web, new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));

        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        box.setGravity(Gravity.CENTER);
        int pad = (int) (24 * getResources().getDisplayMetrics().density);
        box.setPadding(pad, pad, pad, pad);

        status = new TextView(this);
        status.setTextColor(Color.parseColor("#9fb3c8"));
        status.setTextSize(15);
        status.setGravity(Gravity.CENTER);
        status.setText("正在启动曲库服务…");
        box.addView(status);

        retry = new Button(this);
        retry.setText("重试");
        retry.setVisibility(View.GONE);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp.topMargin = pad / 2;
        retry.setLayoutParams(lp);
        retry.setOnClickListener(new View.OnClickListener() {
            @Override public void onClick(View v) { boot(); }
        });
        box.addView(retry);

        root.addView(box, new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        setContentView(root);
    }

    /** 授权后重启服务：没权限时扫到的曲库是空的，重启一次让它重新扫。 */
    private void boot() {
        status.setVisibility(View.VISIBLE);
        status.setText("正在启动曲库服务…");
        retry.setVisibility(View.GONE);

        if (Build.VERSION.SDK_INT >= 26) {
            startForegroundService(new Intent(this, PlaybackService.class));
        } else {
            startService(new Intent(this, PlaybackService.class));
        }

        new Thread(new Runnable() {
            @Override public void run() {
                int port = ServerRunner.start(MainActivity.this);
                runOnUiThread(new Runnable() {
                    @Override public void run() {
                        if (port > 0) {
                            status.setVisibility(View.GONE);
                            web.loadUrl("http://127.0.0.1:" + port + "/");
                        } else {
                            retry.setVisibility(View.VISIBLE);
                            status.setText("曲库服务没能启动。\n日志：" + ServerRunner.logFile(MainActivity.this).getAbsolutePath()
                                    + "\nABI：" + ServerRunner.abiNote());
                        }
                    }
                });
            }
        }, "mplay-boot").start();
    }

    private static boolean isEmulator() {
        return Build.FINGERPRINT.startsWith("generic")
                || Build.FINGERPRINT.contains("emulator")
                || Build.MODEL.contains("Emulator")
                || Build.MODEL.contains("Android SDK built for")
                || Build.HARDWARE.contains("ranchu")
                || Build.HARDWARE.contains("goldfish");
    }

    // ── 权限 ──────────────────────────────────────────────────────────────
    private void ensurePermissions() {
        List<String> want = new ArrayList<>();
        if (Build.VERSION.SDK_INT >= 33) {
            want.add("android.permission.READ_MEDIA_AUDIO");
            want.add("android.permission.READ_MEDIA_VIDEO");
            want.add("android.permission.POST_NOTIFICATIONS");
        } else {
            want.add("android.permission.READ_EXTERNAL_STORAGE");
        }
        List<String> ask = new ArrayList<>();
        for (String p : want) {
            if (checkSelfPermission(p) != PackageManager.PERMISSION_GRANTED) ask.add(p);
        }
        if (ask.isEmpty()) {
            boot();
        } else {
            requestPermissions(ask.toArray(new String[0]), REQ_PERMS);
        }
    }

    @Override
    public void onRequestPermissionsResult(int requestCode, String[] permissions, int[] results) {
        super.onRequestPermissionsResult(requestCode, permissions, results);
        if (requestCode == REQ_PERMS) boot();
    }

    /** Android 11+ 上 .lrc / 封面这类非媒体文件要用「所有文件访问」才读得到，引导一次就够。 */
    private void askAllFilesOnce() {
        if (Build.VERSION.SDK_INT < 30) {
            ensurePermissions();
            return;
        }
        if (Environment.isExternalStorageManager()) {
            ensurePermissions();
            return;
        }
        final SharedPreferences sp = getSharedPreferences("mplay", MODE_PRIVATE);
        if (sp.getBoolean("asked_all_files", false)) {
            ensurePermissions();
            return;
        }
        sp.edit().putBoolean("asked_all_files", true).apply();
        new AlertDialog.Builder(this)
                .setTitle("允许读取手机里的音乐")
                .setMessage("mplay 要扫描手机公共目录（Music / Download / Movies）里的歌和 .lrc 歌词。\n\n"
                        + "授予「所有文件访问」后，歌词、封面、字幕才能一起读出来；只给媒体权限也能播，但读不到旁挂歌词。")
                .setPositiveButton("去授权", new android.content.DialogInterface.OnClickListener() {
                    @Override public void onClick(android.content.DialogInterface d, int w) {
                        try {
                            startActivity(new Intent(Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION,
                                    Uri.parse("package:" + getPackageName())));
                        } catch (Exception e) {
                            startActivity(new Intent(Settings.ACTION_MANAGE_ALL_FILES_ACCESS_PERMISSION));
                        }
                        ensurePermissions();
                    }
                })
                .setNegativeButton("先跳过", new android.content.DialogInterface.OnClickListener() {
                    @Override public void onClick(android.content.DialogInterface d, int w) {
                        ensurePermissions();
                    }
                })
                .show();
    }

    // ── 生命周期 ──────────────────────────────────────────────────────────
    @Override
    public void onBackPressed() {
        if (customView != null) {
            web.getWebChromeClient().onHideCustomView();
            return;
        }
        if (web.canGoBack()) {
            web.goBack();
            return;
        }
        super.onBackPressed();
    }

    @Override
    protected void onDestroy() {
        if (isFinishing()) {
            ServerRunner.stop();
            stopService(new Intent(this, PlaybackService.class));
        }
        if (web != null) web.destroy();
        super.onDestroy();
    }
}
