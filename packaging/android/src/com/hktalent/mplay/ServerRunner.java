package com.hktalent.mplay;

import android.content.Context;
import android.os.Build;
import android.util.Log;

import java.io.File;
import java.io.IOException;
import java.io.FileOutputStream;
import java.net.InetSocketAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;

/**
 * 把 Go 版 mplay 作为子进程拉起来。
 *
 * <p>二进制以 lib/&lt;abi&gt;/libmplay.so 的名字打进 APK：Android 只允许从
 * nativeLibraryDir 执行文件，改成 lib*.so 才能在 extractNativeLibs 之后直接 exec，
 * 这样不需要 NDK、不需要 gomobile，一份静态编译的纯 Go 二进制就能跑。
 */
final class ServerRunner {

    private static final String TAG = "mplay";
    private static Process process;
    private static int port = 0;

    private ServerRunner() {}

    static synchronized int port() { return port; }

    static synchronized boolean running() {
        return process != null && process.isAlive();
    }

    /** 起服务，返回实际监听端口；失败返回 0。 */
    static synchronized int start(Context ctx) {
        if (running()) return port;

        File bin = new File(ctx.getApplicationInfo().nativeLibraryDir, "libmplay.so");
        if (!bin.exists()) {
            Log.e(TAG, "找不到可执行文件: " + bin);
            return 0;
        }
        bin.setExecutable(true);

        port = freePort();
        if (port == 0) {
            Log.e(TAG, "没有可用端口");
            return 0;
        }

        List<String> cmd = new ArrayList<>();
        cmd.add(bin.getAbsolutePath());
        cmd.add("-addr");
        cmd.add("127.0.0.1:" + port);
        cmd.add("-cache");
        cmd.add(new File(ctx.getFilesDir(), "cache").getAbsolutePath());
        for (String dir : mediaDirs(ctx)) {
            cmd.add("-media");
            cmd.add(dir);
        }

        ProcessBuilder pb = new ProcessBuilder(cmd);
        pb.directory(ctx.getFilesDir());
        pb.environment().put("HOME", ctx.getFilesDir().getAbsolutePath());
        pb.environment().put("TMPDIR", ctx.getCacheDir().getAbsolutePath());
        pb.environment().put("XDG_CACHE_HOME", ctx.getCacheDir().getAbsolutePath());
        pb.redirectErrorStream(true);

        File logFile = logFile(ctx);
        pb.redirectOutput(ProcessBuilder.Redirect.appendTo(logFile));
        try {
            process = pb.start();
        } catch (IOException e) {
            Log.e(TAG, "启动失败", e);
            process = null;
            return 0;
        }

        if (!waitForPort(port, 25000)) {
            Log.e(TAG, "服务 25 秒内没有监听 " + port + "，日志见 " + logFile);
            stop();
            return 0;
        }
        Log.i(TAG, "mplay 已启动: http://127.0.0.1:" + port + "/");
        return port;
    }

    static synchronized void stop() {
        Process p = process;
        process = null;
        port = 0;
        if (p == null) return;
        try {
            p.destroy();
            if (!p.waitFor(3, java.util.concurrent.TimeUnit.SECONDS)) p.destroyForcibly();
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        }
    }

    static File logFile(Context ctx) {
        File dir = ctx.getExternalFilesDir(null);
        if (dir == null) dir = ctx.getFilesDir();
        if (!dir.exists()) dir.mkdirs();
        return new File(dir, "mplay.log");
    }

    /** 手机上没有「媒体目录」概念，直接扫公共目录；读不到的子目录会被服务端跳过。 */
    private static List<String> mediaDirs(Context ctx) {
        Set<String> set = new LinkedHashSet<>();
        String root = "/storage/emulated/0";
        for (String sub : new String[]{"Music", "Download", "Movies", "Podcasts", "Recordings"}) {
            File f = new File(root, sub);
            if (f.isDirectory()) set.add(f.getAbsolutePath());
        }
        File ext = ctx.getExternalFilesDir(null);
        if (ext != null) {
            File own = new File(ext, "music");
            if (!own.exists()) own.mkdirs();
            set.add(own.getAbsolutePath());
        }
        return new ArrayList<>(set);
    }

    private static int freePort() {
        for (int i = 0; i < 20; i++) {
            try (ServerSocket s = new ServerSocket()) {
                s.bind(new InetSocketAddress("127.0.0.1", 0));
                return s.getLocalPort();
            } catch (IOException ignored) {
                // 换一轮再试
            }
        }
        return 0;
    }

    private static boolean waitForPort(int port, long timeoutMs) {
        long deadline = System.currentTimeMillis() + timeoutMs;
        while (System.currentTimeMillis() < deadline) {
            if (process == null || !process.isAlive()) return false;
            try (Socket s = new Socket()) {
                s.connect(new InetSocketAddress("127.0.0.1", port), 300);
                return true;
            } catch (IOException e) {
                try {
                    Thread.sleep(150);
                } catch (InterruptedException ie) {
                    Thread.currentThread().interrupt();
                    return false;
                }
            }
        }
        return false;
    }

    static String abiNote() {
        return Build.SUPPORTED_ABIS.length > 0 ? Build.SUPPORTED_ABIS[0] : "unknown";
    }
}
