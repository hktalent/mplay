// remotestream.go 回答一个问题：「一条在线歌的引用，现在还能不能播、播哪个地址」。
//
// 为什么需要它（v3.4.9 修):收藏和列表里只存 id 是正确的，但以前只有酷我和曲库
// 两种 id 会在响应时换回播放地址，网易云/酷狗/歌曲宝这些 id 换台机器、刷新一次
// 之后就「有歌、没地址」，于是收藏里一部分歌点了没声音。
//
// 规则：
//   - 已知音源（kuwo/netease/kugou/gequbao）一律换成服务端的解析路径，签名由
//     服务端现取现用，绝不把会过期的直链长期存下来；
//   - 其它音源（itunes/jamendo/archive/自定义音源）没有解析接口，只能沿用它
//     收藏时存下的直链，能播就播，过期了也没别的办法。
package server

import (
	"strings"

	"github.com/hktalent/mplay/internal/music"
)

// remoteStream 把 id + 存下来的直链换算成「现在可用的播放地址」。
// 返回的 sourceName 用于前端显示来源；不能播时 ok=false。
func remoteStream(id, stored string) (stream, sourceName string, ok bool) {
	// 已知音源：id 本身就是足够的信息，重新拼一条解析路径。
	switch {
	case strings.HasPrefix(id, "kuwo:"):
		if rid := strings.TrimPrefix(id, "kuwo:"); rid != "" {
			return music.KuwoStreamURL(rid), "酷我音乐", true
		}
	case strings.HasPrefix(id, "netease:"):
		if sid, valid := music.NeteaseID(strings.TrimPrefix(id, "netease:")); valid {
			return music.NeteaseStreamURL(sid), "网易云音乐", true
		}
	case strings.HasPrefix(id, "kugou:"):
		if hash, valid := music.KugouHash(strings.TrimPrefix(id, "kugou:")); valid {
			return music.KugouStreamURL(hash), "酷狗音乐", true
		}
	case strings.HasPrefix(id, "gequbao:"):
		if gid := strings.TrimPrefix(id, "gequbao:"); gid != "" {
			return music.GequbaoStreamURL(gid), "歌曲宝", true
		}
	}
	// 兜底：收藏时存下的地址（相对路径或第三方直链）。
	stored = strings.TrimSpace(stored)
	if stored == "" || strings.HasPrefix(stored, "//") {
		return "", "", false
	}
	return stored, "", true
}
