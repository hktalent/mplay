package server

// dlna_wire.go 把 internal/dlna 接到曲库上（v3.4.2）。
//
// 分工：dlna 包只管协议（SSDP/SOAP/DIDL），不认识 media.Entry；
// 这里负责把曲库条目翻成它要的 Item，并给出拉流/封面的绝对地址。
// 拉流直接复用 /media/{id} —— 那是读接口，本来就不校验令牌，
// 电视/音箱这些「没有 Cookie 的客户端」才能直接播。

import (
	"context"
	"log"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/hktalent/mplay/internal/dlna"
	"github.com/hktalent/mplay/internal/media"
)

// dlnaItem 把曲库条目折成 DLNA 的 Item。
func dlnaItem(e media.Entry) dlna.Item {
	mimeType := mime.TypeByExtension(strings.ToLower(e.Ext))
	if mimeType == "" || !strings.HasPrefix(mimeType, "audio/") {
		mimeType = "audio/mpeg"
	}
	if i := strings.Index(mimeType, ";"); i > 0 {
		mimeType = strings.TrimSpace(mimeType[:i])
	}
	return dlna.Item{
		ID: e.ID, Title: firstNonEmptyStr(e.Title, e.Name), Artist: e.Artist,
		Album: e.Album, Duration: e.Duration, MIME: mimeType, Size: e.Size,
	}
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return "未命名"
}

// initDLNA 在配置开启时构建 DLNA 服务端并挂路由。
func (s *Server) initDLNA() {
	if s.o.Cfg == nil || !s.o.Cfg.DLNA || s.o.Lib == nil {
		return
	}
	name := strings.TrimSpace(s.o.Cfg.DLNAName)
	if name == "" {
		name = "mplay"
	}
	var d *dlna.Server
	d = dlna.New(dlna.Options{
		FriendlyName: name,
		Items: func() []dlna.Item {
			items := s.o.Lib.List()
			out := make([]dlna.Item, 0, len(items))
			for _, e := range items {
				if e.Kind != "audio" {
					continue
				}
				out = append(out, dlnaItem(e))
			}
			return out
		},
		Favorites: func() []dlna.Item {
			// 收藏默认不共享（v4.4.0）：DLNA 没有账号概念，暴露出去等于
			// 把登录者的私人口味播给整片局域网。
			if s.fav == nil || !s.o.Cfg.ShareFavorites {
				return nil
			}
			out := make([]dlna.Item, 0, 16)
			for _, it := range s.fav.List() {
				if e, ok := s.o.Lib.Get(it.ID); ok && e.Kind == "audio" {
					out = append(out, dlnaItem(e))
				}
			}
			return out
		},
		Playlists: func() []struct{ ID, Name string } {
			if s.play == nil {
				return nil
			}
			out := make([]struct{ ID, Name string }, 0, 8)
			for _, p := range s.play.List() {
				out = append(out, struct{ ID, Name string }{p.ID, p.Name})
			}
			return out
		},
		PlaylistItems: func(id string) []dlna.Item {
			if s.play == nil {
				return nil
			}
			pl, ok := s.play.Get(id)
			if !ok {
				return nil
			}
			out := make([]dlna.Item, 0, len(pl.Tracks))
			for _, t := range pl.Tracks {
				if e, ok := s.o.Lib.Get(t.ID); ok && e.Kind == "audio" {
					out = append(out, dlnaItem(e))
				}
			}
			return out
		},
		StreamURL: func(id string) string { return d.BaseURL() + "/media/" + id },
		CoverURL:  func(id string) string { return d.BaseURL() + "/cover/" + id },
	})
	s.dlna = d
	s.mux.Handle("/dlna/", d.Handler())
}

// StartDLNA 在拿到真实监听端口后启动 SSDP（端口被占用顺延时才对得上）。
//
// 只绑回环地址时故意不启动：SSDP 会把 LOCATION 报成本机局域网 IP，
// 但服务只监听 127.0.0.1，电视点开就是超时——那种「能发现、播不了」
// 比「发现不了」更难受。这种情况在状态接口里明确说明怎么改。
func (s *Server) StartDLNA(ctx context.Context, listenAddr string) {
	if s.dlna == nil {
		return
	}
	host, _, err := net.SplitHostPort(listenAddr)
	if err == nil {
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			s.dlnaSkip = "当前只监听 " + listenAddr + "（回环地址）"
			log.Printf("[mplay] DLNA 已关闭：%s，局域网设备连不上。要投送到电视/音箱，把 -addr 改成 0.0.0.0:<端口> 或本机局域网 IP", s.dlnaSkip)
			return
		}
	}
	s.dlna.Start(ctx, listenAddr)
}

// handleDLNAStatus 给设置页显示「DLNA 开没开、地址是什么」。
func (s *Server) handleDLNAStatus(w http.ResponseWriter, r *http.Request) {
	if s.dlna == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled": false,
			"hint":    "在设置里打开「DLNA 投送」，并在同一局域网内的电视/音箱里选 mplay",
		})
		return
	}
	if s.dlnaSkip != "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled": false,
			"reason":  s.dlnaSkip,
			"hint":    "把监听地址改成 0.0.0.0:<端口>（或本机局域网 IP）后重启，电视/音箱才连得上",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":     true,
		"description": s.dlna.BaseURL() + "/dlna/desc.xml",
		"base":        s.dlna.BaseURL(),
		"name":        s.o.Cfg.DLNAName,
		"port":        strconv.Itoa(s.dlna.Port()),
	})
}
