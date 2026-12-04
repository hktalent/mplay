// probe.go 是「这段音频到底是不是整首」的探测工具（v3.2.0）。
//
// 起因：酷我对收费/版权受限的曲目，解析接口仍会返回一个可播放的 mp3，
// 但内容是固定 11 秒的「请使用酷我客户端播放」提示音，而不是歌曲本身。
// 前端把它当普通音频播，表现就是「显示完整、点了只响一句提示」。
//
// 提示音的文件指纹（2026-12 实测）：
//
//	Content-Length: 181521
//	ETag: "43fe5f6460e49afdf0bc2340012fe7b5"
//	duration: 11.31s
//
// 这里用「读第一个字节拿 Content-Range 总长 + ETag」的方式判定，
// 只发 1 字节，代价很小；命中指纹就当作「不可播」，交给上层换源或报错。
package music

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// MinAudioBytes 是「小于这个体积一律不作为在线音频」的硬门槛。
// 酷我客户端提示音是 181521 字节，200KB 能覆盖它以及各种十几秒的残片；
// 正常的 47 秒 128kbps 歌曲约 750KB，不会被误伤。
const MinAudioBytes int64 = 200 << 10

// kuwoPromptSize / kuwoPromptETag 是酷我客户端提示音的固定指纹。
const (
	kuwoPromptSize int64 = 181521
	kuwoPromptETag       = `"43fe5f6460e49afdf0bc2340012fe7b5"`
)

// audioMeta 是探测结果。
type audioMeta struct {
	Total int64  // 音频总字节数；未知时为 0
	ETag  string // 服务端 ETag
	Type  string // Content-Type
}

// probeAudio 只取 1 个字节，拿到总长度与 ETag 后立即断开。
// 失败不算致命：调用方可以当「未知」继续播。
func probeAudio(ctx context.Context, client *http.Client, link, referer string) (audioMeta, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return audioMeta{}, err
	}
	req.Header.Set("Range", "bytes=0-0")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("User-Agent", kuwoUA)
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := client.Do(req)
	if err != nil {
		return audioMeta{}, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1))
	if resp.StatusCode >= 400 {
		return audioMeta{}, fmt.Errorf("音源返回 HTTP %d", resp.StatusCode)
	}
	m := audioMeta{ETag: resp.Header.Get("ETag"), Type: resp.Header.Get("Content-Type")}
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		if i := strings.LastIndex(cr, "/"); i >= 0 {
			if n, err := strconv.ParseInt(strings.TrimSpace(cr[i+1:]), 10, 64); err == nil {
				m.Total = n
			}
		}
	}
	if m.Total == 0 {
		m.Total = resp.ContentLength
	}
	return m, nil
}

// isKuwoClientPrompt 判断探测结果是不是酷我的「请使用客户端」提示音。
func isKuwoClientPrompt(m audioMeta) bool {
	etag := strings.TrimSpace(m.ETag)
	if etag != "" && etag == kuwoPromptETag {
		return true
	}
	return m.Total == kuwoPromptSize
}

// looksTruncated 用于换源后二次确认：小于 400KB 的 mp3 基本不可能是整首歌
// （128kbps 下 400KB 只有 25 秒）。仅在总长度已知时判断。
func looksTruncated(m audioMeta) bool {
	return m.Total > 0 && m.Total < 400<<10
}
