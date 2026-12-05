// Package music 是在线搜歌的适配器层。
//
// 音源分两类：
//   - 公开授权源：Apple iTunes 的 30 秒试听、Internet Archive 的公有领域/CC
//     音频、Jamendo 的 CC 音乐；
//   - 站内接口源：酷我、网易云、酷狗。它们只走各平台自己的搜索接口和外链播放
//     地址，不破解加密、不绕过付费，播不了的曲目就如实报错。
//
// 另留一个通用 JSON 音源插件接口，让使用者把自己的接口（自建曲库、私有服务）
// 接进来。所有音源都在后台并发调用，单源超时/失败不影响其它源的结果。
package music

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hktalent/mplay/internal/config"
	"github.com/hktalent/mplay/internal/netguard"
)

// Result 是一条在线搜索结果。
type Result struct {
	Key        string  `json:"key"`
	Source     string  `json:"source"`
	SourceName string  `json:"sourceName"`
	Title      string  `json:"title"`
	Artist     string  `json:"artist"`
	Album      string  `json:"album,omitempty"`
	Duration   float64 `json:"duration"`
	Year       string  `json:"year,omitempty"`
	Cover      string  `json:"cover,omitempty"`
	Stream     string  `json:"stream,omitempty"`
	// Direct 是酷我这类临时 CDN 直链；只在 /api/search?direct=1 的响应里出现，
	// 不进搜索结果缓存（签名会过期）。常规播放/下载仍用 Stream 的稳定代理地址。
	Direct  string `json:"direct,omitempty"`
	Page    string `json:"page,omitempty"`
	Preview bool   `json:"preview"`
	Format  string `json:"format,omitempty"`
	Note    string `json:"note,omitempty"`
}

// Searcher 负责并发调用各音源并合并结果。
type Searcher struct {
	cfg  *config.Config
	http *http.Client

	// noRedirect 用来观察 302 的 Location（网易云外链、酷我直链这类
	// 「先跳转再给 CDN」的地址）。
	noRedirect *http.Client

	// cache 是落盘的搜索结果（v2.0.0）：命中就直接返回，不再打任何音源。
	cache *SearchCache

	// kuwoMu 保护直链缓存（签名地址约 1 小时过期，只缓存 30 分钟）。
	kuwoMu      sync.Mutex
	kuwoURLs    map[string]kuwoURL
	kuwoBlocked map[string]time.Time // 只返回客户端提示音的 rid，短时间内不再重试

	// netease/kugou 同理：直链带 CDN 时效参数，只放进程内。
	neteaseMu   sync.Mutex
	neteaseURLs map[string]neteaseURL
	kugouMu     sync.Mutex
	kugouURLs   map[string]kugouURL

	// gequbao 的直链同样是临时签名，只放进程内（20 分钟）。
	gequbaoMu   sync.Mutex
	gequbaoURLs map[string]gequbaoURL

	// srcMu 保护「单源结果缓存 + 并发单飞」：同一个查询在短时间内被反复搜索时，
	// 每个音源只真正请求一次；慢源/失败源也不会把整次搜索拖住。
	srcMu    sync.Mutex
	srcCache map[string]srcEntry
	srcCalls map[string]*srcCall

	// refreshMu 保护「后台刷新」的并发去重，避免同词被连点触发多次全量搜索。
	refreshMu  sync.Mutex
	refreshing map[string]bool

	// chartMu 保护热门榜单缓存（v3.5.0）：榜单按天/小时更新，15 分钟内不重复抓。
	chartMu    sync.Mutex
	chartCache []Chart
	chartAt    time.Time
	chartLimit int
}

// New 创建搜索器。
func New(cfg *config.Config) *Searcher {
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 9 * time.Second,
	}
	return &Searcher{
		cfg:         cfg,
		http:        &http.Client{Timeout: 9 * time.Second, Transport: tr},
		noRedirect:  &http.Client{Timeout: 9 * time.Second, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		kuwoURLs:    map[string]kuwoURL{},
		neteaseURLs: map[string]neteaseURL{},
		kugouURLs:   map[string]kugouURL{},
		srcCache:    map[string]srcEntry{},
		srcCalls:    map[string]*srcCall{},
		refreshing:  map[string]bool{},
	}
}

// SetCache 挂上持久化搜索缓存（server 启动时注入；测试里可以只留内存）。
func (s *Searcher) SetCache(c *SearchCache) { s.cache = c }

// ResetCache 丢弃全部搜索缓存（音源开关或自定义音源改了之后调用）。
func (s *Searcher) ResetCache(stamp string) {
	if s.cache != nil {
		s.cache.Reset(stamp)
	}
}

// Cached 只查缓存，不打音源：给「先看本地/对端有没有现成结果」用。
func (s *Searcher) Cached(q string) (CacheEntry, bool) {
	if s.cache == nil {
		return CacheEntry{}, false
	}
	return s.cache.Get(q)
}

// SaveCached 把对端共享来的结果也记到本地缓存（下次自己搜就直接命中）。
func (s *Searcher) SaveCached(q string, limit int, results []Result, errs []string) {
	if s.cache != nil {
		s.cache.Put(q, limit, results, errs)
	}
}

// CacheSize 返回缓存条数。
func (s *Searcher) CacheSize() int {
	if s.cache == nil {
		return 0
	}
	return s.cache.Size()
}

// FlushCache 立刻落盘（退出前/手动刷新时用）。
func (s *Searcher) FlushCache() {
	if s.cache != nil {
		s.cache.Flush()
	}
}

// CacheStamp 返回当前搜索链路的指纹：音源开关、查询模板或解析版本一变，
// 旧缓存整体失效，避免用旧解析结果糊住新代码。
func CacheStamp(cfg *config.Config) string {
	var b strings.Builder
	b.WriteString("mplay-search-6")
	flag := func(name string, on bool) {
		b.WriteByte('|')
		b.WriteString(name)
		b.WriteByte('=')
		if on {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
	}
	flag("itunes", cfg.EnableITunes)
	flag("archive", cfg.EnableArchive)
	flag("kuwo", cfg.EnableKuwo)
	flag("netease", cfg.EnableNeteaseSong)
	flag("kugou", cfg.EnableKugouSearch)
	flag("gequbao", cfg.EnableGequbao)
	b.WriteString("|jam=" + cfg.JamendoClientID)
	for _, src := range cfg.Sources {
		b.WriteString("|src=" + src.ID + ":" + src.Search + ":" + src.Items)
	}
	sum := sha1.Sum([]byte(b.String()))
	return hex.EncodeToString(sum[:8])
}

// Search 聚合搜索。某个音源失败不会影响其它音源，错误会一并返回给前端展示。
//
// 现在的行为：
//   - 命中落盘缓存：立刻返回（哪怕已经有点旧），并顺手在后台刷新；
//   - 没有缓存：所有音源并发扇出，前台只等 2.5 秒，到点先交付已回来的结果，
//     剩下的慢源转后台继续跑，补齐后写回缓存。
func (s *Searcher) Search(ctx context.Context, q string, limit int) ([]Result, []string) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, []string{"搜索词为空"}
	}
	if limit <= 0 {
		limit = 24
	}
	if limit > SearchFetchLimit {
		limit = SearchFetchLimit
	}
	// 先看落盘缓存：Query → 结果保留，直到搜索链路指纹变化。
	// 旧条目（超过 refreshAfter）继续用，同时在后台补一次新结果。
	if s.cache != nil {
		if e, ok := s.cache.Get(q); ok {
			if time.Since(time.Unix(e.At, 0)) > refreshAfter {
				s.RefreshAsync(q, limit)
			}
			return TrimEntry(e, limit), e.Errors
		}
	}

	results, errs, complete := s.runSources(ctx, q, SearchFetchLimit, softBudget)
	// 缓存存完整结果集，前端翻页/换设备都直接读这里；返回值再按调用方 limit 截断。
	if s.cache != nil && (len(results) > 0 || len(errs) == 0) {
		s.cache.Put(q, SearchFetchLimit, results, errs)
	}
	if len(results) > limit {
		results = results[:limit]
	}
	// 慢源还没回来：前台先交付，后台补齐后写回缓存。
	if !complete {
		s.RefreshAsync(q, limit)
	}
	return results, errs
}

// LiveSearch 跳过缓存、强行现搜（手动刷新 / ?refresh=1 用）。
func (s *Searcher) LiveSearch(ctx context.Context, q string, limit int) ([]Result, []string) {
	q = strings.TrimSpace(q)
	if limit <= 0 {
		limit = 24
	}
	if limit > SearchFetchLimit {
		limit = SearchFetchLimit
	}
	results, errs, _ := s.liveSearch(ctx, q, limit)
	return results, errs
}

// liveSearch 是「等满预算」的版本：手动刷新和后台补全都用它。
func (s *Searcher) liveSearch(ctx context.Context, q string, limit int) ([]Result, []string, bool) {
	results, errs, complete := s.runSources(ctx, q, SearchFetchLimit, hardBudget)
	if s.cache != nil && (len(results) > 0 || len(errs) == 0) {
		s.cache.Put(q, SearchFetchLimit, results, errs)
	}
	if len(results) > limit {
		results = results[:limit]
	}
	return results, errs, complete
}

// Age 返回某条缓存结果的年龄；没有缓存时返回 0。
// CacheAge 返回缓存时间；第二个返回值表示是否真的有缓存。
// Age 只给展示用，拿不到缓存时也返回 0，夜间任务不能用它判断「已经预热过」。
func (s *Searcher) CacheAge(q string) (time.Duration, bool) {
	if s.cache == nil {
		return 0, false
	}
	e, ok := s.cache.Get(q)
	if !ok {
		return 0, false
	}
	return time.Since(time.Unix(e.At, 0)), true
}

func (s *Searcher) Age(q string) time.Duration {
	age, _ := s.CacheAge(q)
	return age
}

// trimEntry 让缓存里的结果按本次请求的 limit 截断（缓存按 query 存，不按 limit）。
func TrimEntry(e CacheEntry, limit int) []Result {
	if limit <= 0 || len(e.Results) <= limit {
		return e.Results
	}
	return e.Results[:limit]
}

func dedupe(in []Result) []Result {
	seen := map[string]bool{}
	out := make([]Result, 0, len(in))
	for _, r := range in {
		k := strings.ToLower(strings.TrimSpace(r.Title)) + "|" + strings.ToLower(strings.TrimSpace(r.Artist))
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, r)
	}
	return out
}

// SearchFetchLimit 是每个音源一次搜索最多拉取的条数，也是合并后保留的上限。
// 前端只按页取 20 条，但后端先把大结果集合并、去重、过滤好，翻页时不再重复请求音源。
const SearchFetchLimit = 1000

// MinPlayableDuration 低于这个秒数的结果不当作一首完整的歌。
const MinPlayableDuration = 45

// PlayableResult 判断一条结果是否值得送到前端：必须有稳定播放地址、
// 不是 30 秒试听、不是会员/付费/无法直连，也不能是十几秒的片段。
func PlayableResult(r Result) bool {
	if strings.TrimSpace(r.Stream) == "" || r.Preview {
		return false
	}
	if r.Duration > 0 && r.Duration < MinPlayableDuration {
		return false
	}
	note := r.Note
	for _, bad := range []string{"会员", "付费", "无法直接播放", "无法播放", "试听"} {
		if strings.Contains(note, bad) {
			return false
		}
	}
	return true
}

// PlayableResults 过滤掉不可播放的结果，保持原有顺序。
func PlayableResults(in []Result) []Result {
	out := make([]Result, 0, len(in))
	for _, r := range in {
		if PlayableResult(r) {
			out = append(out, r)
		}
	}
	return out
}

func (s *Searcher) getJSON(ctx context.Context, rawURL string, headers map[string]string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; mplay/1.0; +https://m.51pwn.com)")
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return fmt.Errorf("HTTP %d %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
}

// ---------- Apple iTunes Search：30 秒合法试听 ----------

type itunesResp struct {
	Results []struct {
		TrackID       int64  `json:"trackId"`
		TrackName     string `json:"trackName"`
		ArtistName    string `json:"artistName"`
		Collection    string `json:"collectionName"`
		TrackTimeMsec int64  `json:"trackTimeMillis"`
		Artwork       string `json:"artworkUrl100"`
		Preview       string `json:"previewUrl"`
		ViewURL       string `json:"trackViewUrl"`
		ReleaseDate   string `json:"releaseDate"`
	} `json:"results"`
}

func (s *Searcher) searchITunes(ctx context.Context, q string, limit int) ([]Result, error) {
	// 同时查美区与中区：很多华语歌只在其中一个区有试听地址。
	countries := []string{"us", "cn"}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var out []Result
	var firstErr error
	for _, country := range countries {
		country := country
		wg.Add(1)
		go func() {
			defer wg.Done()
			v := url.Values{}
			v.Set("term", q)
			v.Set("media", "music")
			v.Set("entity", "song")
			v.Set("limit", strconv.Itoa(limit))
			v.Set("country", country)
			var r itunesResp
			if err := s.getJSON(ctx, "https://itunes.apple.com/search?"+v.Encode(), nil, &r); err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, it := range r.Results {
				if it.Preview == "" {
					continue
				}
				cover := strings.Replace(it.Artwork, "100x100bb", "300x300bb", 1)
				year := ""
				if len(it.ReleaseDate) >= 4 {
					year = it.ReleaseDate[:4]
				}
				out = append(out, Result{
					Key:        fmt.Sprintf("itunes:%d", it.TrackID),
					Source:     "itunes",
					SourceName: "Apple 试听",
					Title:      it.TrackName,
					Artist:     it.ArtistName,
					Album:      it.Collection,
					Duration:   float64(it.TrackTimeMsec) / 1000,
					Year:       year,
					Cover:      cover,
					Stream:     it.Preview,
					Page:       it.ViewURL,
					Preview:    true,
					Format:     "m4a",
					Note:       "30 秒试听（Apple 官方预览）",
				})
			}
		}()
	}
	wg.Wait()
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

// ---------- Internet Archive：公有领域 / CC 音频，可完整播放 ----------

func (s *Searcher) searchArchive(ctx context.Context, q string, limit int) ([]Result, error) {
	v := url.Values{}
	v.Set("q", fmt.Sprintf("(%s) AND mediatype:audio", q))
	v.Set("fl[]", "identifier")
	v.Add("fl[]", "title")
	v.Add("fl[]", "creator")
	v.Add("fl[]", "year")
	v.Set("rows", strconv.Itoa(minInt(limit, SearchFetchLimit)))
	v.Set("page", "1")
	v.Set("output", "json")
	var resp struct {
		Response struct {
			Docs []struct {
				Identifier any `json:"identifier"`
				Title      any `json:"title"`
				Creator    any `json:"creator"`
				Year       any `json:"year"`
			} `json:"docs"`
		} `json:"response"`
	}
	if err := s.getJSON(ctx, "https://archive.org/advancedsearch.php?"+v.Encode(), nil, &resp); err != nil {
		return nil, err
	}

	docs := resp.Response.Docs
	if len(docs) > 6 {
		docs = docs[:6] // 每个条目还要查一次元数据，限制并发量
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var out []Result
	for _, d := range docs {
		id := asString(d.Identifier)
		if id == "" {
			continue
		}
		meta := map[string]string{
			"title":  asString(d.Title),
			"artist": asString(d.Creator),
			"year":   asString(d.Year),
		}
		wg.Add(1)
		go func(id string, meta map[string]string) {
			defer wg.Done()
			track, err := s.archiveTrack(ctx, id, meta)
			if err != nil {
				return
			}
			mu.Lock()
			out = append(out, track)
			mu.Unlock()
		}(id, meta)
	}
	wg.Wait()
	if len(out) == 0 {
		return nil, errors.New("没有找到可播放的音频条目")
	}
	return out, nil
}

func (s *Searcher) archiveTrack(ctx context.Context, identifier string, meta map[string]string) (Result, error) {
	var md struct {
		Metadata struct {
			Title   any `json:"title"`
			Creator any `json:"creator"`
		} `json:"metadata"`
		Files []struct {
			Name   string `json:"name"`
			Format string `json:"format"`
			Length string `json:"length"`
			Title  string `json:"title"`
			Artist string `json:"artist"`
		} `json:"files"`
	}
	if err := s.getJSON(ctx, "https://archive.org/metadata/"+url.PathEscape(identifier), nil, &md); err != nil {
		return Result{}, err
	}
	title := meta["title"]
	if t := asString(md.Metadata.Title); t != "" {
		title = t
	}
	artist := meta["artist"]
	if a := asString(md.Metadata.Creator); a != "" {
		artist = a
	}
	var chosen *struct {
		Name   string `json:"name"`
		Format string `json:"format"`
		Length string `json:"length"`
		Title  string `json:"title"`
		Artist string `json:"artist"`
	}
	for i := range md.Files {
		f := &md.Files[i]
		low := strings.ToLower(f.Format)
		if strings.Contains(low, "mp3") || strings.Contains(low, "ogg") || strings.Contains(low, "mpeg") {
			if chosen == nil || strings.Contains(f.Name, "VBR") {
				chosen = f
			}
			if strings.Contains(low, "vbr mp3") {
				break
			}
		}
	}
	if chosen == nil {
		return Result{}, errors.New("条目里没有音频文件")
	}
	if chosen.Title != "" {
		title = chosen.Title
	}
	if chosen.Artist != "" {
		artist = chosen.Artist
	}
	stream := "https://archive.org/download/" + url.PathEscape(identifier) + "/" + escapePath(chosen.Name)
	return Result{
		Key:        "archive:" + identifier + "/" + chosen.Name,
		Source:     "archive",
		SourceName: "Internet Archive",
		Title:      title,
		Artist:     artist,
		Year:       meta["year"],
		Duration:   parseArchiveLength(chosen.Length),
		Cover:      "https://archive.org/services/img/" + url.PathEscape(identifier),
		Stream:     stream,
		Page:       "https://archive.org/details/" + url.PathEscape(identifier),
		Preview:    false,
		Format:     strings.TrimPrefix(strings.ToLower(fileExt(chosen.Name)), "."),
		Note:       "Internet Archive · 可完整播放",
	}, nil
}

var lengthRe = regexp.MustCompile(`^(\d+):(\d{2})(?::(\d{2}))?`)

func parseArchiveLength(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		return v
	}
	m := lengthRe.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	if m[3] != "" {
		h, _ := strconv.Atoi(m[1])
		mi, _ := strconv.Atoi(m[2])
		se, _ := strconv.Atoi(m[3])
		return float64(h*3600 + mi*60 + se)
	}
	mi, _ := strconv.Atoi(m[1])
	se, _ := strconv.Atoi(m[2])
	return float64(mi*60 + se)
}

// ---------- Jamendo：CC 音乐，可完整播放 ----------

func (s *Searcher) searchJamendo(ctx context.Context, q string, limit int) ([]Result, error) {
	v := url.Values{}
	v.Set("client_id", s.cfg.JamendoClientID)
	v.Set("format", "json")
	v.Set("limit", strconv.Itoa(minInt(limit, 20)))
	v.Set("search", q)
	v.Set("include", "musicinfo")
	v.Set("audioformat", "mp32")
	var resp struct {
		Results []struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			Artist    string `json:"artist_name"`
			Album     string `json:"album_name"`
			Duration  int    `json:"duration"`
			Image     string `json:"image"`
			Audio     string `json:"audio"`
			ShareURL  string `json:"shareurl"`
			LicenseCC string `json:"license_ccurl"`
			Released  string `json:"releasedate"`
		} `json:"results"`
	}
	if err := s.getJSON(ctx, "https://api.jamendo.com/v3.0/tracks/?"+v.Encode(), nil, &resp); err != nil {
		return nil, err
	}
	out := make([]Result, 0, len(resp.Results))
	for _, r := range resp.Results {
		year := ""
		if len(r.Released) >= 4 {
			year = r.Released[:4]
		}
		out = append(out, Result{
			Key:        "jamendo:" + r.ID,
			Source:     "jamendo",
			SourceName: "Jamendo",
			Title:      r.Name,
			Artist:     r.Artist,
			Album:      r.Album,
			Duration:   float64(r.Duration),
			Year:       year,
			Cover:      r.Image,
			Stream:     r.Audio,
			Page:       r.ShareURL,
			Preview:    false,
			Format:     "mp3",
			Note:       "Jamendo · CC 授权，可完整播放",
		})
	}
	return out, nil
}

// ---------- 通用 JSON 音源插件 ----------

func (s *Searcher) searchCustom(ctx context.Context, src config.Source, q string, limit int) ([]Result, error) {
	if strings.TrimSpace(src.Search) == "" {
		return nil, errors.New("音源缺少 searchUrl")
	}
	raw := strings.ReplaceAll(src.Search, "{q}", url.QueryEscape(q))
	raw = strings.ReplaceAll(raw, "{limit}", strconv.Itoa(limit))
	// 自定义音源是唯一「由配置决定的目标地址」，必须挡住内网/环回：
	// 否则任何能改配置的人都能让服务器替他请求 127.0.0.1 上的其它服务。
	if err := netguard.CheckURL(ctx, raw); err != nil {
		return nil, err
	}
	var payload any
	if err := s.getJSON(ctx, raw, src.Headers, &payload); err != nil {
		return nil, err
	}
	items := itemsAt(payload, src.Items)
	if items == nil {
		return nil, fmt.Errorf("itemsPath=%q 没有取到数组", src.Items)
	}
	fields := func(key string) string {
		if src.Fields == nil {
			return ""
		}
		return src.Fields[key]
	}
	out := make([]Result, 0, len(items))
	for i, item := range items {
		title := valueAt(item, fields("title"))
		stream := valueAt(item, fields("stream"))
		if title == "" || stream == "" {
			continue
		}
		if strings.HasPrefix(stream, "/") {
			if u, err := url.Parse(raw); err == nil {
				stream = u.Scheme + "://" + u.Host + stream
			}
		}
		dur := toFloat(valueAt(item, fields("duration")))
		if dur > 10000 { // 毫秒
			dur /= 1000
		}
		out = append(out, Result{
			Key:        fmt.Sprintf("%s:%s", src.ID, url.QueryEscape(title+"|"+valueAt(item, fields("artist"))+fmt.Sprint(i))),
			Source:     src.ID,
			SourceName: src.Name,
			Title:      title,
			Artist:     valueAt(item, fields("artist")),
			Album:      valueAt(item, fields("album")),
			Duration:   dur,
			Cover:      valueAt(item, fields("cover")),
			Stream:     stream,
			Page:       valueAt(item, fields("page")),
			Preview:    false,
			Note:       src.Note,
		})
	}
	return out, nil
}

// itemsAt 取点号路径（"data.list"）上的数组；留空表示根。
func itemsAt(payload any, path string) []any {
	v := walk(payload, path)
	switch t := v.(type) {
	case []any:
		return t
	case map[string]any:
		// 常见包装：{items:[...]} 之类，取第一个数组值
		for _, val := range t {
			if arr, ok := val.([]any); ok {
				return arr
			}
		}
	}
	return nil
}

func valueAt(item any, path string) string {
	if path == "" {
		return ""
	}
	return asString(walk(item, path))
}

func walk(v any, path string) any {
	if path == "" {
		return v
	}
	for _, seg := range strings.Split(path, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[seg]
	}
	return v
}

func toFloat(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v
}

// 有些站点把 identifier/title 写成数组，这里统一成字符串。
func asString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case []any:
		if len(t) > 0 {
			return asString(t[0])
		}
		return ""
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}

func escapePath(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

func fileExt(p string) string {
	i := strings.LastIndex(p, ".")
	if i < 0 {
		return ""
	}
	return p[i:]
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Sources 返回各音源的启用状态，前端「设置」页展示用。
func (s *Searcher) Sources() []map[string]any {
	out := []map[string]any{
		{"id": "netease", "name": "网易云音乐", "enabled": s.cfg.EnableNeteaseSong, "kind": "builtin", "note": "站内搜索 + 官方外链播放（免费曲目）"},
		{"id": "kuwo", "name": "酷我音乐", "enabled": s.cfg.EnableKuwo, "kind": "builtin", "note": "站内搜索 + 直链现解析"},
		{"id": "kugou", "name": "酷狗音乐", "enabled": s.cfg.EnableKugouSearch, "kind": "builtin", "note": "站内搜索 + 直链现解析（付费曲目会失败）"},
		{"id": "gequbao", "name": "歌曲宝", "enabled": s.cfg.EnableGequbao, "kind": "builtin", "note": "聚合搜索页 + 直链现解析（随机 UA、有站内限流）"},
		{"id": "itunes", "name": "Apple 试听", "enabled": s.cfg.EnableITunes, "kind": "builtin", "note": "30 秒试听，合法公开"},
		{"id": "archive", "name": "Internet Archive", "enabled": s.cfg.EnableArchive, "kind": "builtin", "note": "公有领域 / CC 音频"},
		{"id": "jamendo", "name": "Jamendo", "enabled": s.cfg.JamendoClientID != "", "kind": "builtin", "note": "需要配置 client_id"},
	}
	for _, src := range s.cfg.Sources {
		out = append(out, map[string]any{"id": src.ID, "name": src.Name, "enabled": true, "kind": "custom", "note": src.Note})
	}
	return out
}
