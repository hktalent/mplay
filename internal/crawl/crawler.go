package crawl

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/hktalent/mplay/internal/music"
)

// KuwoSearcher 是爬虫依赖的最小接口（方便在测试里换成假实现）。
type KuwoSearcher interface {
	SearchKuwoPage(ctx context.Context, q string, page, rn int) ([]music.Result, int, error)
}

// Options 是一次抓取任务的参数。
type Options struct {
	Queries []string // 关键词；空则用内置种子
	Pages   int      // 每个关键词翻几页（默认 3）
	Max     int      // 最多落盘多少条（默认 20000）
	DelayMS int      // 每次请求之间的间隔（默认 900ms）
}

// Status 是可序列化的运行状态（HTTP 层直接返回）。
type Status struct {
	Running    bool        `json:"running"`
	Query      string      `json:"query"`
	QueryIndex int         `json:"queryIndex"`
	QueryTotal int         `json:"queryTotal"`
	Page       int         `json:"page"`
	Pages      int         `json:"pages"`
	Fetched    int         `json:"fetched"`
	Saved      int         `json:"saved"`
	Skipped    int         `json:"skipped"`
	Errors     int         `json:"errors"`
	Max        int         `json:"max"`
	StartedAt  string      `json:"startedAt,omitempty"`
	UpdatedAt  string      `json:"updatedAt,omitempty"`
	LastError  string      `json:"lastError,omitempty"`
	FinishNote string      `json:"finishNote,omitempty"`
	Store      StoreStatus `json:"store"`
	Source     string      `json:"source"`
	ShardLimit int64       `json:"shardLimitBytes"`
}

// Crawler 是后台抓取器：Start 立刻返回，抓取在 goroutine 里跑。
type Crawler struct {
	search KuwoSearcher
	store  *Store

	mu     sync.Mutex
	st     Status
	cancel context.CancelFunc
	done   chan struct{}
}

// New 创建爬虫；dir 是分片库目录（通常 <cache>/kuwo-db）。
func New(dir string, search KuwoSearcher) (*Crawler, error) {
	store, err := NewStore(dir)
	if err != nil {
		return nil, err
	}
	c := &Crawler{search: search, store: store}
	c.st = Status{
		Source:     "kuwo.cn",
		ShardLimit: MaxShardBytes,
		Store:      store.Status(),
	}
	return c, nil
}

// Close 停止并刷盘。
func (c *Crawler) Close() {
	c.Stop()
	_ = c.store.Close()
}

// Seeds 是内置关键词：华语主流歌手 + 曲风 + 榜单常见词。
// 抓的是酷我搜索接口（www.kuwo.cn 站内搜索用的同一套），不是页面 HTML。
var Seeds = []string{
	"周杰伦", "林俊杰", "陈奕迅", "邓紫棋", "五月天", "张学友", "刘德华", "王菲",
	"那英", "孙燕姿", "蔡依林", "薛之谦", "李荣浩", "毛不易", "华晨宇", "张杰",
	"许嵩", "汪苏泷", "朴树", "赵雷", "宋冬野", "李志", "万晓利", "朴彩英",
	"流行", "摇滚", "民谣", "说唱", "电子", "古风", "纯音乐", "轻音乐",
	"粤语", "国语", "英语", "日语", "韩语", "钢琴", "吉他", "小提琴",
	"抖音热歌", "经典老歌", "伤感", "治愈", "睡眠", "白噪音", "爵士", "R&B",
}

// DefaultOptions 返回一组保守的默认参数（不猛打对方接口）。
func DefaultOptions() Options {
	return Options{Pages: 3, Max: 20000, DelayMS: 900}
}

func normalize(o Options) Options {
	def := DefaultOptions()
	if o.Pages <= 0 {
		o.Pages = def.Pages
	}
	if o.Pages > 20 {
		o.Pages = 20
	}
	if o.Max <= 0 {
		o.Max = def.Max
	}
	if o.Max > 500000 {
		o.Max = 500000
	}
	if o.DelayMS <= 0 {
		o.DelayMS = def.DelayMS
	}
	if o.DelayMS < 200 {
		o.DelayMS = 200
	}
	qs := make([]string, 0, len(o.Queries))
	for _, q := range o.Queries {
		q = SafeQuery(q)
		if q != "" {
			qs = append(qs, q)
		}
	}
	o.Queries = qs
	return o
}

// Start 启动一次后台抓取；已经在跑时返回错误。
func (c *Crawler) Start(o Options) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.st.Running {
		return errors.New("爬虫已经在运行")
	}
	o = normalize(o)
	if len(o.Queries) == 0 {
		o.Queries = append([]string(nil), Seeds...)
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.done = make(chan struct{})
	c.st = Status{
		Running:    true,
		QueryTotal: len(o.Queries),
		Pages:      o.Pages,
		Max:        o.Max,
		StartedAt:  time.Now().Format(time.RFC3339),
		UpdatedAt:  time.Now().Format(time.RFC3339),
		Store:      c.store.Status(),
		Source:     "kuwo.cn",
		ShardLimit: MaxShardBytes,
	}
	go c.run(ctx, o)
	return nil
}

// Stop 请求停止；返回后抓取 goroutine 会在当前请求结束后退出。
func (c *Crawler) Stop() {
	c.mu.Lock()
	cancel := c.cancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Status 返回当前快照。
func (c *Crawler) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.st
	st.Store = c.store.Status()
	return st
}

func (c *Crawler) update(fn func(*Status)) {
	c.mu.Lock()
	fn(&c.st)
	c.st.UpdatedAt = time.Now().Format(time.RFC3339)
	c.mu.Unlock()
}

func (c *Crawler) run(ctx context.Context, o Options) {
	defer func() {
		c.mu.Lock()
		c.st.Running = false
		c.st.Query = ""
		c.st.UpdatedAt = time.Now().Format(time.RFC3339)
		close(c.done)
		c.mu.Unlock()
		_ = c.store.Close() // 落索引 + 关文件，幂等
	}()

	saved := 0
	for qi, q := range o.Queries {
		if ctx.Err() != nil {
			return
		}
		c.update(func(st *Status) { st.Query = q; st.QueryIndex = qi + 1; st.Page = 0 })
		for page := 0; page < o.Pages; page++ {
			if ctx.Err() != nil {
				return
			}
			c.update(func(st *Status) { st.Page = page + 1 })
			res, _, err := c.search.SearchKuwoPage(ctx, q, page, 30)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				log.Printf("[crawl] %q page %d: %v", q, page, err)
				c.update(func(st *Status) { st.Errors++; st.LastError = err.Error() })
			}
			if len(res) == 0 && err == nil {
				c.sleep(ctx, o.DelayMS)
				break // 这一关键词已经翻到底
			}
			for _, r := range res {
				if ctx.Err() != nil {
					return
				}
				c.update(func(st *Status) { st.Fetched++ })
				rid := ridOf(r)
				rec := Record{
					RID:      rid,
					Title:    strings.TrimSpace(r.Title),
					Artist:   strings.TrimSpace(r.Artist),
					Album:    strings.TrimSpace(r.Album),
					Duration: r.Duration,
					Cover:    r.Cover,
					Query:    q,
					At:       time.Now().Format(time.RFC3339),
				}
				ok, aerr := c.store.Add(rec)
				if aerr != nil {
					c.update(func(st *Status) { st.Errors++; st.LastError = aerr.Error() })
					continue
				}
				if ok {
					saved++
					c.update(func(st *Status) { st.Saved = saved; st.Store = c.store.Status() })
				} else {
					c.update(func(st *Status) { st.Skipped++ })
				}
				if saved >= o.Max {
					c.update(func(st *Status) { st.FinishNote = "达到条数上限" })
					return
				}
			}
			c.sleep(ctx, o.DelayMS)
		}
	}
	c.update(func(st *Status) { st.FinishNote = "关键词跑完" })
}

func (c *Crawler) sleep(ctx context.Context, ms int) {
	t := time.NewTimer(time.Duration(ms) * time.Millisecond)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func ridOf(r music.Result) string {
	if rid, ok := music.KuwoRID(r.Key); ok {
		return rid
	}
	if s := strings.TrimPrefix(r.Stream, "/api/kuwo/stream/"); s != r.Stream {
		if rid, ok := music.KuwoRID(s); ok {
			return rid
		}
	}
	return ""
}
