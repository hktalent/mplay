// store.go 是搜索结果的永久缓存（v2.0.0）。
//
// 需求：搜过的东西不要每次都重新打一遍音源，而且换个设备、换个人连上来也能
// 直接用同一份结果 —— 所以缓存必须落在磁盘上，跟着 cache 目录一起备份/同步。
//
// 关键取舍：
//   - 按「规范化后的查询词」存，不按 limit：一次搜 24 条，下次要 40 条也能命中；
//   - 每条带上搜索链路指纹（stamp）：音源开关、查询模板、解析逻辑一变，
//     整份缓存作废重来，避免拿旧解析结果当成新结果；
//   - 写盘走临时文件 + rename，掉电最多丢最后几秒，不会留下半个坏文件；
//   - 只在内存里改，后台每 3 秒刷一次盘；进程退出时再刷一次。
package music

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// 搜索缓存是「可丢的加速层」，不能让磁盘上的历史结果拖垮启动：
// 早期每条缓存会存下 400+ 条结果，夜里预热几百个热词后文件能到 100MB+，
// 启动时 Unmarshal 要几十秒，进程看起来像挂了。这里给条数和单条结果数封顶，
// 并在读取时直接跳过超限的旧文件，避免再次卡启动。
const (
	maxCacheResults = 60
	maxCacheBytes   = 24 << 20
)

// CacheEntry 是一条搜索缓存。
type CacheEntry struct {
	Query   string   `json:"query"`
	Limit   int      `json:"limit"`
	At      int64    `json:"at"` // Unix 秒
	Results []Result `json:"results"`
	Errors  []string `json:"errors,omitempty"`
}

type cacheFile struct {
	Stamp   string       `json:"stamp"`
	SavedAt int64        `json:"savedAt"`
	Entries []CacheEntry `json:"entries"`
}

// SearchCache 是内存 + 磁盘的搜索结果缓存。零值不可用，请用 NewSearchCache。
type SearchCache struct {
	mu    sync.RWMutex
	path  string
	stamp string
	max   int
	m     map[string]CacheEntry
	dirty bool
	stop  chan struct{}
	wg    sync.WaitGroup
}

// NewSearchCache 打开（或初始化）dir/search-cache.json。dir 为空时只做内存缓存。
func NewSearchCache(dir, stamp string, max int) *SearchCache {
	if max <= 0 {
		max = 400
	}
	c := &SearchCache{
		stamp: stamp,
		max:   max,
		m:     map[string]CacheEntry{},
		stop:  make(chan struct{}),
	}
	if dir != "" {
		c.path = filepath.Join(dir, "search-cache.json")
		c.load()
	}
	c.wg.Add(1)
	go c.loop()
	return c
}

// Path 返回底层文件路径（测试用）。
func (c *SearchCache) Path() string { return c.path }

func normalizeQuery(q string) string { return strings.ToLower(strings.Join(strings.Fields(q), " ")) }

func (c *SearchCache) load() {
	if st, err := os.Stat(c.path); err == nil && st.Size() > maxCacheBytes {
		log.Printf("[mplay] 搜索缓存 %.1fMB 超过 %dMB，跳过加载并另存为 .oversize（下次搜索会重建精简缓存）",
			float64(st.Size())/(1<<20), maxCacheBytes>>20)
		_ = os.Rename(c.path, c.path+".oversize")
		return
	}
	b, err := os.ReadFile(c.path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("[mplay] 读取搜索缓存失败（本次从空缓存开始）: %v", err)
		}
		return
	}
	var f cacheFile
	if err := json.Unmarshal(b, &f); err != nil {
		log.Printf("[mplay] 搜索缓存损坏，已忽略: %v", err)
		return
	}
	if f.Stamp != c.stamp {
		// 搜索链路变了：旧结果不再可信，静默作废（下次写入会覆盖）。
		log.Printf("[mplay] 搜索链路指纹变化（%s → %s），旧搜索缓存已作废", f.Stamp, c.stamp)
		return
	}
	for _, e := range f.Entries {
		if e.Query == "" {
			continue
		}
		if len(e.Results) > maxCacheResults {
			e.Results = e.Results[:maxCacheResults]
		}
		c.m[normalizeQuery(e.Query)] = e
	}
	if len(c.m) > c.max {
		c.trimLocked()
	}
}

// Get 命中则返回副本（调用方只读，但仍复制切片头避免并发写）。
func (c *SearchCache) Get(q string) (CacheEntry, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	e, ok := c.m[normalizeQuery(q)]
	return e, ok
}

// FindResult 在全部缓存条目里按 Result.Key 找一条曲目（v3.2.0 换源兜底用）。
// 播放入口只有 key（来源+id），拿不到歌名/歌手，靠这里回查。
func (c *SearchCache) FindResult(key string) (Result, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, e := range c.m {
		for _, r := range e.Results {
			if r.Key == key {
				return r, true
			}
		}
	}
	return Result{}, false
}

// Put 写入一条结果并标脏，真正的落盘由后台协程做。
func (c *SearchCache) Put(q string, limit int, results []Result, errs []string) {
	key := normalizeQuery(q)
	if key == "" {
		return
	}
	// 只缓存前 60 条：400+ 条的夜间热词结果会把缓存撑到上百 MB，
	// 而界面/共享实际用不到那么靠后的结果。
	if len(results) > maxCacheResults {
		results = results[:maxCacheResults]
	}
	e := CacheEntry{Query: strings.TrimSpace(q), Limit: limit, At: time.Now().Unix(), Results: results, Errors: errs}
	c.mu.Lock()
	c.m[key] = e
	if len(c.m) > c.max {
		c.trimLocked()
	}
	c.dirty = true
	c.mu.Unlock()
}

// trimLocked 按时间淘汰最旧的条目（调用方必须持写锁）。
func (c *SearchCache) trimLocked() {
	keys := make([]string, 0, len(c.m))
	for k := range c.m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return c.m[keys[i]].At < c.m[keys[j]].At })
	drop := len(keys) - c.max
	for i := 0; i < drop && i < len(keys); i++ {
		delete(c.m, keys[i])
	}
}

func (c *SearchCache) loop() {
	defer c.wg.Done()
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-c.stop:
			c.flush()
			return
		case <-t.C:
			c.flush()
		}
	}
}

// Flush 立刻落盘（测试与 /api/cache/run 会用到）。
func (c *SearchCache) Flush() { c.flush() }

func (c *SearchCache) flush() {
	c.mu.RLock()
	if !c.dirty || c.path == "" {
		c.mu.RUnlock()
		return
	}
	entries := make([]CacheEntry, 0, len(c.m))
	for _, e := range c.m {
		entries = append(entries, e)
	}
	stamp := c.stamp
	c.mu.RUnlock()

	sort.Slice(entries, func(i, j int) bool { return entries[i].At < entries[j].At })
	f := cacheFile{Stamp: stamp, SavedAt: time.Now().Unix(), Entries: entries}
	b, err := json.Marshal(f)
	if err != nil {
		log.Printf("[mplay] 序列化搜索缓存失败: %v", err)
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(c.path), ".search-cache-*.tmp")
	if err != nil {
		log.Printf("[mplay] 写搜索缓存失败: %v", err)
		return
	}
	_ = tmp.Chmod(0o644)
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		log.Printf("[mplay] 写搜索缓存失败: %v", err)
		return
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return
	}
	if err := os.Rename(tmp.Name(), c.path); err != nil {
		os.Remove(tmp.Name())
		log.Printf("[mplay] 替换搜索缓存失败: %v", err)
		return
	}
	c.mu.Lock()
	c.dirty = false
	c.mu.Unlock()
}

// Close 停止后台刷盘并做最后一次落盘。
func (c *SearchCache) Close() {
	select {
	case <-c.stop:
		return
	default:
	}
	close(c.stop)
	c.wg.Wait()
}

// Reset 换指纹并清空（音源开关变了时调用）：旧结果不再可信，直接作废。
func (c *SearchCache) Reset(stamp string) {
	c.mu.Lock()
	c.stamp = stamp
	c.m = map[string]CacheEntry{}
	c.dirty = true
	c.mu.Unlock()
	c.flush()
}

// Size 返回缓存条数（统计用）。
func (c *SearchCache) Size() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.m)
}
