// online_cache.go 是在线音频的本地落盘缓存（v3.2.0）。
//
// 用户诉求：同一首歌反复听时，不要每次都回源解析、重复拉 CDN 字节。
// 这里把「完整播过一遍」的音频写到 <cache>/online-audio/<key>.mp3，
// 下次请求直接本地 ServeContent（自带 Range/HEAD/Last-Modified），
// 既快又省流量；只缓存本来就允许在线播放的内容，不做任何解密/绕过。
//
// v3.2.1 起不再设容量上限、也不按时间清理（用户自备大容量存储），
// 缓存只增不减；要清理直接删 online-audio 目录即可。
//
// key 由音源和 id 组成（kuwo-228908、netease-123、kugou-<hash>），
// 白名单字符，避免路径穿越。
package server

import (
	"os"
	"path/filepath"
	"strings"
)

// onlineCache 只做目录读写，不设容量上限、不自动清理。
type onlineCache struct {
	dir string
}

func newOnlineCache(dir string) *onlineCache {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil
	}
	return &onlineCache{dir: dir}
}

// validCacheKey 只允许字母数字、短横线、下划线和点。
func validCacheKey(key string) bool {
	if key == "" || len(key) > 96 {
		return false
	}
	for _, c := range key {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
		default:
			return false
		}
	}
	return true
}

func (c *onlineCache) path(key string) string {
	return filepath.Join(c.dir, key+".mp3")
}

func (c *onlineCache) open(key string) (*os.File, os.FileInfo, bool) {
	if c == nil || !validCacheKey(key) {
		return nil, nil, false
	}
	f, err := os.Open(c.path(key))
	if err != nil {
		return nil, nil, false
	}
	st, err := f.Stat()
	if err != nil || st.Size() < 64<<10 {
		// 太小基本是失败留下的半截文件，删掉重下。
		f.Close()
		_ = os.Remove(c.path(key))
		return nil, nil, false
	}
	return f, st, true
}

func (c *onlineCache) temp() (*os.File, error) {
	return os.CreateTemp(c.dir, "dl-*.part")
}

// commit 把临时文件转正；key 非法或文件为空时丢弃。
func (c *onlineCache) commit(tmp *os.File, key string, size int64) {
	if c == nil || !validCacheKey(key) || size <= 0 {
		tmp.Close()
		_ = os.Remove(tmp.Name())
		return
	}
	tmp.Close()
	if err := os.Rename(tmp.Name(), c.path(key)); err != nil {
		_ = os.Remove(tmp.Name())
		return
	}
}

func (c *onlineCache) discard(tmp *os.File) {
	tmp.Close()
	_ = os.Remove(tmp.Name())
}

// size 返回当前缓存占用，供 /api/stats 之类的接口展示。
func (c *onlineCache) size() int64 {
	if c == nil {
		return 0
	}
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return 0
	}
	var total int64
	for _, e := range entries {
		if info, err := e.Info(); err == nil && !e.IsDir() {
			total += info.Size()
		}
	}
	return total
}
