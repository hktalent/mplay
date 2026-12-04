// kuwo_link.go 暴露酷我「临时直链」的解析入口（v2.4.0）。
//
// 搜索结果里的 stream 是稳定的 /api/kuwo/stream/<rid>，适合播放和跨端共享；
// 如果调用方确实需要 CDN 的真实 URL（例如自己用 curl 拉文件），可以：
//
//	GET /api/kuwo/link/<rid>        → {"url":"https://...mp3","expiresIn":1800}
//	GET /api/search?q=xxx&direct=1  → 结果里每条酷我结果多一个 direct 字段
//
// 直链带签名、会过期，所以只放在响应里，不进 search-cache.json。
package server

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/hktalent/mplay/internal/music"
)

// kuwoLinkTTL 和 music 包的直链缓存保持一致，只用于给前端提示。
const kuwoLinkTTL = 30 * time.Minute

func (s *Server) handleKuwoLink(w http.ResponseWriter, r *http.Request) {
	rid, ok := music.KuwoRID(r.PathValue("rid"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的酷我歌曲 ID"})
		return
	}
	if s.o.Search == nil || !s.o.Cfg.EnableKuwo {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "酷我音源未启用"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	u, err := s.o.Search.ResolveKuwo(ctx, rid)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "解析酷我直链失败: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "rid": rid, "url": u, "expiresIn": int(kuwoLinkTTL.Seconds()),
		"expiresAt": time.Now().Add(kuwoLinkTTL).Unix(),
		"note":      "临时签名地址，过期后重新调用本接口；长期保存请走 /api/download",
	})
}

// withDirectLinks 给酷我结果补上临时直链。只在显式 direct=1 时调用：
// 一次搜索最多补前 3 条、并发 4。前 3 条正好是用户最可能点的，
// 直链解析和现有的 warmSearchStreams 预热重合，不会把整次搜索拖成几十次外网解析。
// 其余结果仍然用稳定的 /api/kuwo/stream 代理地址。
func (s *Server) withDirectLinks(ctx context.Context, in []music.Result) []music.Result {
	out := make([]music.Result, len(in))
	copy(out, in)
	if s.o.Search == nil {
		return out
	}
	limit := 3
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i := range out {
		if limit == 0 || out[i].Source != "kuwo" {
			continue
		}
		rid, ok := music.KuwoRID(strings.TrimPrefix(out[i].Key, "kuwo:"))
		if !ok {
			continue
		}
		limit--
		wg.Add(1)
		go func(i int, rid string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			c, cancel := context.WithTimeout(ctx, 6*time.Second)
			defer cancel()
			if u, err := s.o.Search.ResolveKuwo(c, rid); err == nil && strings.HasPrefix(u, "https://") {
				out[i].Direct = u
			}
		}(i, rid)
	}
	wg.Wait()
	return out
}
