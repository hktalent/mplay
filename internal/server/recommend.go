// recommend.go 是「猜你喜欢」（v4.4.0）：收藏超过 5 首后，后台按收藏的口味
// 让 AI 总结出风格标签与检索词，再去现成的音源里捞同类歌，结果落在
// 缓存目录的 recommend-<owner>.json，首页「猜你喜欢」直接读。
//
// 三条纪律：
//  1. 收藏是私人的：文件名按 owner 哈希分桶，接口只返回 s.fav.ListFor(uid)。
//  2. 计算放在后台：GET 只读快照，过期/换了收藏才异步重建，绝不让人等 AI。
//  3. AI 只是「想检索词」：歌必须真的被音源搜出来、能播，绝不凭空编歌名。
package server

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hktalent/mplay/internal/favorites"
	"github.com/hktalent/mplay/internal/music"
)

const (
	recMinFavorites = 5                 // 少于这个数不谈「口味」
	recKeep         = 36                // 一次给多少首
	recTTL          = 6 * time.Hour     // 快照保鲜期
	recQueries      = 5                 // 最多打几个检索词
	recPerQuery     = 40                // 每个检索词取多少候选
	recBudget       = 100 * time.Second // 整轮构建的时间上限
	recSeedTextMax  = 30                // 喂给 AI 的收藏条数
)

// recProfile 是落盘的快照。
type recProfile struct {
	Owner   string         `json:"owner"`
	At      int64          `json:"at"`
	Sig     string         `json:"sig"` // 收藏集合指纹：收藏变了就要重算
	Seeds   int            `json:"seeds"`
	Tastes  []string       `json:"tastes"`
	Queries []string       `json:"queries"`
	Source  string         `json:"source"` // ai / artist
	Items   []music.Result `json:"items"`
	Error   string         `json:"error,omitempty"`
}

func recOwnerSlug(owner string) string {
	if owner == "" {
		return "local"
	}
	sum := sha1.Sum([]byte(owner))
	return hex.EncodeToString(sum[:])[:12]
}

// recFile 返回某个 owner 的快照路径（缓存目录下）。
func (s *Server) recFile(owner string) string {
	base := ""
	if s.o.Lib != nil {
		base = s.o.Lib.CacheDir()
	}
	if base == "" {
		return ""
	}
	return filepath.Join(base, "recommend-"+recOwnerSlug(owner)+".json")
}

func (s *Server) loadRec(owner string) *recProfile {
	p := s.recFile(owner)
	if p == "" {
		return nil
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var prof recProfile
	if err := json.Unmarshal(data, &prof); err != nil {
		return nil
	}
	return &prof
}

func (s *Server) saveRec(owner string, prof *recProfile) {
	path := s.recFile(owner)
	if path == "" || prof == nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	data, err := json.Marshal(prof)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".rec-*.tmp")
	if err != nil {
		return
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return
	}
	tmp.Close()
	_ = os.Rename(name, path)
}

// favSig 用收藏的 id 列表算指纹：增删/换歌都会变，排序无关。
func favSig(items []favorites.Item) string {
	ids := make([]string, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	sort.Strings(ids)
	sum := sha1.Sum([]byte(strings.Join(ids, "\x00")))
	return hex.EncodeToString(sum[:])[:16]
}

// titleBase 去掉「(live)」「（纯音乐版）」这类后缀，用来判断是不是同一首歌。
func titleBase(title string) string {
	t := normName(title)
	if i := strings.IndexAny(t, "([【"); i > 0 {
		t = t[:i]
	}
	return strings.TrimSpace(t)
}

func songKey(title, artist string) string { return normName(title) + "|" + normName(artist) }

// handleRecommend 返回该账号的「猜你喜欢」快照；不够 5 首收藏时只回状态。
func (s *Server) handleRecommend(w http.ResponseWriter, r *http.Request) {
	need := recMinFavorites
	if s.fav == nil {
		writeJSON(w, http.StatusOK, map[string]any{"enough": false, "have": 0, "need": need, "items": []any{}})
		return
	}
	if s.needsLogin(r) {
		writeJSON(w, http.StatusOK, map[string]any{"enough": false, "have": 0, "need": need, "items": []any{}, "loginRequired": true})
		return
	}
	uid := s.userID(r)
	favs := s.fav.ListFor(uid)
	resp := map[string]any{
		"enough":  len(favs) >= need,
		"have":    len(favs),
		"need":    need,
		"local":   isLocal(r),
		"items":   []any{},
		"tastes":  []string{},
		"queries": []string{},
	}
	if len(favs) < need {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	sig := favSig(favs)
	prof := s.loadRec(uid)
	stale := prof == nil || prof.Sig != sig || time.Since(time.Unix(prof.At, 0)) > recTTL
	if (stale || r.URL.Query().Get("refresh") == "1") && !recBusy(uid) {
		// 后台算，接口立刻返回旧快照（甚至空），前端不需要转圈等 AI。
		s.startRecBuild(uid, favs, sig)
	}
	if prof != nil {
		resp["ready"] = len(prof.Items) > 0
		resp["at"] = prof.At
		resp["age"] = int(time.Since(time.Unix(prof.At, 0)).Seconds())
		resp["tastes"] = prof.Tastes
		resp["queries"] = prof.Queries
		resp["source"] = prof.Source
		resp["seeds"] = prof.Seeds
		resp["sig"] = prof.Sig
		if prof.Error != "" {
			resp["error"] = prof.Error
		}
		if len(prof.Items) > 0 {
			resp["items"] = prof.Items
		}
	} else {
		resp["ready"] = false
	}
	resp["stale"] = stale
	resp["building"] = recBusy(uid)
	if prof != nil {
		resp["matches"] = len(prof.Items)
	} else {
		resp["matches"] = 0
	}
	writeJSON(w, http.StatusOK, resp)
}

// recBusy / recMark 用一张小表做单飞：同一个 owner 同时只跑一轮。
var recFlight = struct {
	mu   sync.Mutex
	busy map[string]bool
}{busy: map[string]bool{}}

func recBusy(owner string) bool {
	recFlight.mu.Lock()
	defer recFlight.mu.Unlock()
	return recFlight.busy[owner]
}

func recBegin(owner string) bool {
	recFlight.mu.Lock()
	defer recFlight.mu.Unlock()
	if recFlight.busy[owner] {
		return false
	}
	recFlight.busy[owner] = true
	return true
}

func recEnd(owner string) {
	recFlight.mu.Lock()
	defer recFlight.mu.Unlock()
	delete(recFlight.busy, owner)
}

func (s *Server) startRecBuild(owner string, favs []favorites.Item, sig string) {
	if !recBegin(owner) {
		return
	}
	go func() {
		defer recEnd(owner)
		ctx, cancel := context.WithTimeout(context.Background(), recBudget)
		defer cancel()
		prof := s.buildRec(ctx, owner, favs, sig)
		s.saveRec(owner, prof)
	}()
}

// buildRec 是整条链路：收藏 → 口味标签/检索词 → 真搜 → 去重排序。
func (s *Server) buildRec(ctx context.Context, owner string, favs []favorites.Item, sig string) *recProfile {
	prof := &recProfile{Owner: owner, Sig: sig, Seeds: len(favs), At: time.Now().Unix()}
	tastes, queries, src := s.tasteProfile(ctx, favs)
	prof.Tastes, prof.Queries, prof.Source = tastes, queries, src
	if len(queries) == 0 {
		prof.Error = "没能从收藏里总结出检索词"
		return prof
	}

	// 已经拥有/收藏过的不再推荐：曲库里有 = 没必要再推。
	have := map[string]bool{}
	seedArtists := map[string]bool{}
	if s.o.Lib != nil {
		for _, e := range s.o.Lib.List() {
			have[songKey(e.Title, e.Artist)] = true
		}
	}
	for _, it := range favs {
		have[songKey(it.Title, it.Artist)] = true
		seedArtists[normName(it.Artist)] = true
	}

	// 有的音源会把「歌手/歌名」写反（酷狗尤其常见：title 是歌手名），
	// 这类脏数据一律不进推荐，否则整页都是「叶丽仪 - 问我」这种错位条目。
	buckets := make([][]music.Result, 0, len(queries))
	seen := map[string]bool{}
	titleUsed := map[string]int{}
	for _, q := range queries {
		if ctx.Err() != nil {
			break
		}
		raw, _ := s.o.Search.Search(ctx, q, recPerQuery)
		raw = s.o.Search.FilterKuwoBlocked(music.PlayableResults(raw))
		out := make([]music.Result, 0, len(raw))
		for _, it := range raw {
			if it.Duration > 0 && it.Duration < 45 {
				continue // 十几秒的试听片段不进推荐
			}
			k := strings.TrimSpace(it.Key)
			if k != "" && seen[k] {
				continue
			}
			if have[songKey(it.Title, it.Artist)] || seedArtists[normName(it.Title)] {
				continue
			}
			if k != "" {
				seen[k] = true
			}
			// 同一首歌的翻唱/换源最多留 2 个：否则「笑傲江湖」一个名字能塞满整页。
			nt := titleBase(it.Title)
			if titleUsed[nt] >= 2 {
				continue
			}
			titleUsed[nt]++
			it.Note = q // 让前端能说清「为什么推这首」
			out = append(out, it)
		}
		buckets = append(buckets, out)
	}

	// 轮流取：每个检索词各来一首，避免整页都是同一个歌手/同一张专辑。
	for i := 0; len(prof.Items) < recKeep; i++ {
		added := false
		for _, b := range buckets {
			if i >= len(b) {
				continue
			}
			it := b[i]
			if have[songKey(it.Title, it.Artist)] {
				continue
			}
			have[songKey(it.Title, it.Artist)] = true
			prof.Items = append(prof.Items, it)
			added = true
			if len(prof.Items) >= recKeep {
				break
			}
		}
		if !added {
			break
		}
	}
	if len(prof.Items) == 0 {
		prof.Error = "音源没搜到可播的同类歌"
	}
	return prof
}

// tasteProfile 让 AI 读一遍收藏，给出口味标签与检索词。
// AI 未配置或失败时退回「按收藏的歌手拓展」——这条路不花 AI 额度也能用。
func (s *Server) tasteProfile(ctx context.Context, favs []favorites.Item) (tastes, queries []string, source string) {
	seeds := make([]string, 0, recSeedTextMax)
	for i, it := range favs {
		if i >= recSeedTextMax {
			break
		}
		t := strings.TrimSpace(it.Title)
		a := strings.TrimSpace(it.Artist)
		if t == "" {
			continue
		}
		if a != "" {
			seeds = append(seeds, t+" - "+a)
		} else {
			seeds = append(seeds, t)
		}
	}
	if len(seeds) > 0 {
		if t, q, err := s.aiTasteProfile(ctx, seeds); err == nil && len(q) > 0 {
			return t, q, "ai"
		}
	}
	return fallbackTaste(favs)
}

// fallbackTaste 用收藏里出现最多的歌手当检索词。
func fallbackTaste(favs []favorites.Item) ([]string, []string, string) {
	count := map[string]int{}
	for _, it := range favs {
		a := strings.TrimSpace(it.Artist)
		if a == "" {
			continue
		}
		// 合唱曲的 "A/B"、"A、B" 拆开算，别把组合名当成一个人
		for _, part := range strings.FieldsFunc(a, func(r rune) bool {
			return r == '/' || r == '、' || r == ',' || r == '&' || r == ';'
		}) {
			part = strings.TrimSpace(part)
			if part != "" && len([]rune(part)) <= 24 {
				count[part]++
			}
		}
	}
	type kv struct {
		k string
		n int
	}
	list := make([]kv, 0, len(count))
	for k, n := range count {
		list = append(list, kv{k, n})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].n != list[j].n {
			return list[i].n > list[j].n
		}
		return list[i].k < list[j].k
	})
	queries := make([]string, 0, recQueries)
	for _, it := range list {
		if len(queries) >= recQueries {
			break
		}
		queries = append(queries, it.k)
	}
	return []string{"按你收藏的歌手拓展"}, queries, "artist"
}

// aiTasteProfile 调 OpenAI 兼容的 /chat/completions，要一段严格 JSON 回来。
func (s *Server) aiTasteProfile(ctx context.Context, seeds []string) ([]string, []string, error) {
	c := s.o.Cfg
	base := strings.TrimRight(strings.TrimSpace(c.AIBaseURL), "/")
	model := strings.TrimSpace(c.AIModel)
	if base == "" || model == "" {
		return nil, nil, errors.New("没有配置 AI 端点")
	}
	url := base
	if !strings.HasSuffix(url, "/chat/completions") {
		url += "/chat/completions"
	}
	sys := "你是音乐电台的选曲编辑。用户会给你一份收藏歌单（歌名 - 歌手）。" +
		"请总结他偏好的听感/风格/年代/语种（例如「荡气回肠」「大气磅礴」「古风侠义」「港乐怀旧」），" +
		"并给出 3-5 条适合去音乐网站搜索的检索词，词要短（2-8 个字）、能搜到同类歌，不要带书名号。" +
		"只输出 JSON：{\"tastes\":[\"...\"],\"queries\":[\"...\"]}，不要任何解释。"
	body := map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": sys},
			{"role": "user", "content": "我的收藏：\n" + strings.Join(seeds, "\n")},
		},
		"temperature": 0.6,
		"max_tokens":  600,
	}
	buf, err := json.Marshal(body)
	if err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(string(buf)))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if k := strings.TrimSpace(c.AIAPIKey); k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}
	client := &http.Client{Timeout: 45 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("AI 返回 %d", res.StatusCode)
	}
	var chatRes struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &chatRes); err != nil || len(chatRes.Choices) == 0 {
		return nil, nil, errors.New("AI 响应格式不对")
	}
	tastes, queries, err := parseTasteJSON(chatRes.Choices[0].Message.Content)
	if err != nil {
		return nil, nil, err
	}
	return tastes, queries, nil
}

// parseTasteJSON 从模型输出里抠出第一个 {...} 并校验内容。
func parseTasteJSON(s string) ([]string, []string, error) {
	from := strings.Index(s, "{")
	to := strings.LastIndex(s, "}")
	if from < 0 || to <= from {
		return nil, nil, errors.New("AI 没有给出 JSON")
	}
	var out struct {
		Tastes  []string `json:"tastes"`
		Queries []string `json:"queries"`
	}
	if err := json.Unmarshal([]byte(s[from:to+1]), &out); err != nil {
		return nil, nil, err
	}
	clean := func(in []string, max int, maxRune int) []string {
		seen := map[string]bool{}
		res := make([]string, 0, len(in))
		for _, v := range in {
			v = strings.TrimSpace(strings.Trim(v, "\"'。.，, "))
			if v == "" || len([]rune(v)) > maxRune || seen[strings.ToLower(v)] {
				continue
			}
			seen[strings.ToLower(v)] = true
			res = append(res, v)
			if len(res) >= max {
				break
			}
		}
		return res
	}
	tastes := clean(out.Tastes, 6, 20)
	queries := clean(out.Queries, recQueries, 24)
	if len(queries) == 0 {
		return tastes, nil, errors.New("AI 没给出检索词")
	}
	return tastes, queries, nil
}

// handleRecommendDownload 是本机专用的「多选后台下载」入口。
// 只在 127.0.0.1 直连时开放：下载会把文件落到这台机器的磁盘上，
// 公网/局域网访客不该有这种能力。
func (s *Server) handleRecommendDownload(w http.ResponseWriter, r *http.Request) {
	if !isLocal(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "只有本机直连（127.0.0.1）才能后台下载"})
		return
	}
	if s.dl == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "下载队列未初始化（没有曲库）"})
		return
	}
	var in struct {
		Items []downloadReq `json:"items"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体格式错误: " + err.Error()})
		return
	}
	if len(in.Items) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "没有选中任何歌"})
		return
	}
	if len(in.Items) > 60 {
		in.Items = in.Items[:60]
	}
	job, err := s.dl.startBatch(in.Items, "recommend", "", true)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "jobId": job.ID, "total": job.Total})
}
