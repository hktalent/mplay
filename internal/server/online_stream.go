// online_stream.go 是在线音源的播放出口（v3.1.0 / v3.2.0）。
//
// 搜索结果里的 stream 都是本机相对地址：
//
//	/api/kuwo/stream/<rid>     酷我
//	/api/netease/stream/<id>   网易云
//	/api/kugou/stream/<hash>   酷狗
//
// 这里不 302 到 CDN，而是把音频字节代理回本机同源：
//   - 音频要接 WebAudio 做频谱/波形，跨域媒体没有 CORS 会被浏览器按静音处理，
//     302 过去虽然能出声，但可视化全是 0；同源代理才拿得到 PCM。
//   - 同时透传 Range，拖动进度条仍然只取需要的片段，不是整首下载。
//
// v3.2.0 起多做了两件事：
//  1. 完整播放过的音频落盘到 <cache>/online-audio/，再次播放直接本地服务；
//  2. 酷我判定「只给客户端提示音」时，自动换网易云/酷狗的同曲版本（FallbackStream）。
package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/hktalent/mplay/internal/music"
)

// audioProxyClient 不能设整体 Timeout：一首歌要边下边播几分钟。
// 只限制建连和响应头，读 body 交给请求上下文。
var audioProxyClient = &http.Client{
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
	},
}

func (s *Server) handleNeteaseStream(w http.ResponseWriter, r *http.Request) {
	if !s.o.Cfg.EnableNeteaseSong {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "网易云音源已在设置里关闭"})
		return
	}
	id := r.PathValue("id")
	s.serveOnlineAudio(w, r, onlinePlay{
		referer:  "https://music.163.com/",
		cacheKey: "netease-" + id,
		resolve: func(ctx context.Context) (string, error) {
			return s.o.Search.ResolveNetease(ctx, id)
		},
		hint: "网易云只对免费曲目开放外链播放；会员曲目请换一个音源试试",
	})
}

func (s *Server) handleKugouStream(w http.ResponseWriter, r *http.Request) {
	if !s.o.Cfg.EnableKugouSearch {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "酷狗音源已在设置里关闭"})
		return
	}
	hash := r.PathValue("hash")
	if _, ok := music.KugouHash(hash); !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的酷狗歌曲 hash"})
		return
	}
	s.serveOnlineAudio(w, r, onlinePlay{
		referer:  "https://www.kugou.com/",
		cacheKey: "kugou-" + hash,
		resolve: func(ctx context.Context) (string, error) {
			return s.o.Search.ResolveKugou(ctx, hash)
		},
		hint: "酷狗只对免费曲目开放播放；付费曲目请换一个音源试试",
	})
}

// handleKuwoStream 现解析酷我直链；解析不到整首（客户端提示音）时换源。
func (s *Server) handleKuwoStream(w http.ResponseWriter, r *http.Request) {
	if !s.o.Cfg.EnableKuwo {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "酷我音源已在设置里关闭"})
		return
	}
	rid, ok := music.KuwoRID(strings.TrimSpace(r.PathValue("rid")))
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的酷我歌曲 ID"})
		return
	}
	s.serveOnlineAudio(w, r, onlinePlay{
		referer:  "https://www.kuwo.cn/",
		cacheKey: "kuwo-" + rid,
		resolve: func(ctx context.Context) (string, error) {
			return s.o.Search.ResolveKuwo(ctx, rid)
		},
		fallback: func(ctx context.Context) (music.Fallback, error) {
			return s.o.Search.FallbackStream(ctx, "kuwo:"+rid)
		},
		hint: "这首酷我只提供客户端提示音，已尝试换源；也可以直接下载到本地曲库",
	})
}

// handleGequbaoStream 走歌曲宝详情页 + /member/common-play-url 现解析签名直链。
// 站点有 Cloudflare 限流：解析失败时交给 FallbackStream 换源，不要硬等。
func (s *Server) handleGequbaoStream(w http.ResponseWriter, r *http.Request) {
	if !s.o.Cfg.EnableGequbao {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "歌曲宝音源已在设置里关闭"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的歌曲宝歌曲 ID"})
		return
	}
	s.serveOnlineAudio(w, r, onlinePlay{
		// 歌曲宝给的是酷我 CDN 直链，而该 CDN 只认酷我域名的 Referer：
		// 带 gequbao 的 Referer 会被 403（实测），所以这里按最终 CDN 来设。
		referer:  "https://www.kuwo.cn/",
		cacheKey: "gequbao-" + id,
		resolve: func(ctx context.Context) (string, error) {
			return s.o.Search.ResolveGequbao(ctx, id)
		},
		fallback: func(ctx context.Context) (music.Fallback, error) {
			return s.o.Search.FallbackStream(ctx, "gequbao:"+id)
		},
		hint: "歌曲宝暂时没给出可播放地址（限流或风控），已尝试换源；也可以稍后重试",
	})
}

// onlinePlay 描述一次在线播放：解析直链 + 可选的换源兜底。
type onlinePlay struct {
	referer  string
	cacheKey string
	resolve  func(context.Context) (string, error)
	fallback func(context.Context) (music.Fallback, error)
	hint     string
}

// serveOnlineAudio 先查本地缓存，未命中再解析/换源，最后把字节（含 Range）转发。
func (s *Server) serveOnlineAudio(w http.ResponseWriter, r *http.Request, p onlinePlay) {
	if f, st, ok := s.onlineCache.open(p.cacheKey); ok {
		defer f.Close()
		w.Header().Set("X-MPlay-Cache", "hit")
		http.ServeContent(w, r, st.Name(), st.ModTime(), f)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()

	link, err := p.resolve(ctx)
	cacheKey := p.cacheKey
	referer := p.referer
	if err != nil {
		if p.fallback == nil {
			errJSON(w, http.StatusBadGateway, err, p.hint)
			return
		}
		// 酷我只给客户端提示音时，用同曲的网易云/酷狗版本兜底。
		fb, ferr := p.fallback(ctx)
		if ferr != nil {
			errJSON(w, http.StatusBadGateway, err, p.hint)
			return
		}
		// 缓存仍按原始 key（kuwo-<rid>）落盘：下次请求还没解析就知道该读哪份，
		// 否则每次都得重新走一遍换源。
		link = fb.Link
		w.Header().Set("X-MPlay-Fallback", fb.Source)
	}

	s.streamRemoteAudio(w, r, link, referer, cacheKey, p.hint)
}

// streamRemoteAudio 转发远端音频；整段成功时顺手写进本地缓存。
func (s *Server) streamRemoteAudio(w http.ResponseWriter, r *http.Request, link, referer, cacheKey, hint string) {
	req, err := http.NewRequestWithContext(r.Context(), r.Method, link, nil)
	if err != nil {
		errJSON(w, http.StatusBadGateway, err, hint)
		return
	}
	clientRange := r.Header.Get("Range")
	if clientRange != "" {
		req.Header.Set("Range", clientRange)
	}
	if ir := r.Header.Get("If-Range"); ir != "" {
		req.Header.Set("If-Range", ir)
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/120 Safari/537.36")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}

	resp, err := audioProxyClient.Do(req)
	if err != nil {
		errJSON(w, http.StatusBadGateway, fmt.Errorf("取音频失败: %w", err), hint)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		errJSON(w, http.StatusBadGateway, fmt.Errorf("音源返回 HTTP %d", resp.StatusCode), hint)
		return
	}

	for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "audio/mpeg")
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", "inline")
	if resp.ContentLength > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return
	}

	// 只有「从头拿到尾」的整段才值得缓存：客户端拖进度条的局部 Range 不落盘。
	total, fromStart := fullRangeTotal(clientRange, resp)
	var tmp *os.File
	var cache *onlineCache
	if s.onlineCache != nil && cacheKey != "" && fromStart && total > 0 {
		if f, err := s.onlineCache.temp(); err == nil {
			tmp, cache = f, s.onlineCache
		}
	}

	var dst io.Writer = w
	if tmp != nil {
		dst = io.MultiWriter(w, tmp)
	}
	written, copyErr := io.Copy(dst, resp.Body)
	if tmp != nil {
		if copyErr == nil && written == total {
			cache.commit(tmp, cacheKey, written)
		} else {
			cache.discard(tmp)
		}
	}
}

// fullRangeTotal 判断这次响应是不是「整首」并返回总字节数。
// 200 且 Content-Length 已知 → 整首；206 且 Range 从 0 开始、覆盖到末尾 → 整首。
func fullRangeTotal(clientRange string, resp *http.Response) (int64, bool) {
	if resp.StatusCode == http.StatusOK {
		if resp.ContentLength > 0 {
			return resp.ContentLength, true
		}
		return 0, false
	}
	if resp.StatusCode != http.StatusPartialContent {
		return 0, false
	}
	cr := resp.Header.Get("Content-Range")
	slash := strings.LastIndex(cr, "/")
	if slash < 0 {
		return 0, false
	}
	total, err := strconv.ParseInt(strings.TrimSpace(cr[slash+1:]), 10, 64)
	if err != nil || total <= 0 {
		return 0, false
	}
	spec := strings.TrimSpace(clientRange)
	if !strings.HasPrefix(spec, "bytes=") || strings.Contains(spec, ",") {
		return 0, false
	}
	spec = strings.TrimPrefix(spec, "bytes=")
	parts := strings.SplitN(spec, "-", 2)
	start, err := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64)
	if err != nil || start != 0 {
		return 0, false
	}
	// 只要起点是 0 且响应一直给到结尾，就是完整的一份。
	dash := strings.Index(cr, "-")
	if dash < 0 {
		return 0, false
	}
	end, err := strconv.ParseInt(strings.TrimSpace(cr[dash+1:slash]), 10, 64)
	if err != nil || end != total-1 {
		return 0, false
	}
	return total, true
}
