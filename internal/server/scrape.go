package server

// 在线刮削的 HTTP 层（v3.4.1）。

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/hktalent/mplay/internal/media"
	"github.com/hktalent/mplay/internal/scrape"
)

type scrapeReq struct {
	// Mode: tags（默认，按歌名/歌手）/ fingerprint（按音频指纹）/ auto（先 tags，失败再指纹）
	Mode string `json:"mode"`
	// Apply 为 true 时把命中的第一条写回文件标签与曲库索引。
	Apply bool `json:"apply"`
	// Pick 指定用第几条候选（0 起），-1 或不填表示「信第一条」。
	Pick int `json:"pick"`
}

func (s *Server) handleScrapeStatus(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{}
	if s.scrape != nil {
		body = s.scrape.Available()
	}
	body["enabled"] = s.scrape != nil
	writeJSON(w, http.StatusOK, body)
}

// scrapeOne 对单曲跑一遍刮削；返回结果与「实际用了哪条」。
func (s *Server) scrapeOne(ctx context.Context, e media.Entry, mode string, apply bool, pick int) (scrape.Result, error) {
	if s.scrape == nil {
		return scrape.Result{}, errors.New("刮削未启用")
	}
	title := fallbackStr(e.Title, strings.TrimSuffix(e.Name, e.Ext))
	artist := e.Artist
	if strings.EqualFold(e.MetaSource, "filename") {
		// 元数据来自文件名时，歌名往往还带着「01.」「320k」这类噪声，
		// 交给 media 的清洗规则再过一遍，能显著提高 MusicBrainz 命中率。
		if cleaned := media.CleanName(title); cleaned != "" {
			// CleanName 只保证「去掉噪声」，形如「歌手 - 歌名」时顺手拆开。
			if parts := strings.SplitN(cleaned, " - ", 2); len(parts) == 2 && strings.TrimSpace(parts[0]) != "" {
				artist, title = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
			} else {
				title = cleaned
			}
		}
	}
	var res scrape.Result
	var err error
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "tags", "auto":
		res, err = s.scrape.SearchByTags(ctx, title, artist, 6)
		if (err != nil || len(res.Candidates) == 0) && mode != "tags" {
			if fr, ferr := s.scrape.SearchByFingerprint(ctx, e.Path); ferr == nil && len(fr.Candidates) > 0 {
				res = fr
				err = nil
			}
		}
	case "fingerprint":
		res, err = s.scrape.SearchByFingerprint(ctx, e.Path)
	default:
		return scrape.Result{}, errors.New("mode 只能是 tags / fingerprint / auto")
	}
	if err != nil {
		return res, err
	}
	if !apply || len(res.Candidates) == 0 {
		return res, nil
	}
	idx := 0
	if pick >= 0 && pick < len(res.Candidates) {
		idx = pick
	}
	c := res.Candidates[idx]
	// 只写「确实有值」的字段：MusicBrainz 常常没有专辑，不能因此把已有专辑清空。
	title2 := c.Title
	artist2 := c.Artist
	album2 := c.Album
	if strings.TrimSpace(title2) == "" {
		title2 = e.Title
	}
	if strings.TrimSpace(artist2) == "" {
		artist2 = e.Artist
	}
	if strings.TrimSpace(album2) == "" {
		album2 = e.Album
	}
	// 先写文件标签，再写索引：只写索引的话，文件 mtime 一变、重扫一遍
	// 刮削结果就全退回去了。写文件失败（M4A/MP4、只读介质、权限不足）
	// 不算失败，退回「只写索引」，并在 note 里说清楚。
	fileWrote := false
	writeErr := error(nil)
	if patch := scrapePatch(title2, artist2, album2, c.Year); !patch.Empty() {
		if err := media.ApplyTagPatch(e.Path, e.Ext, patch); err == nil {
			fileWrote = true
			// 以文件里的实际值为准（写入层可能做了截断/规范化）。
			t := media.ReadTags(e.Path, e.Ext)
			if v := strings.TrimSpace(t.Title); v != "" {
				title2 = v
			}
			if v := strings.TrimSpace(t.Artist); v != "" {
				artist2 = v
			}
			if v := strings.TrimSpace(t.Album); v != "" {
				album2 = v
			}
			if v := strings.TrimSpace(t.Year); v != "" {
				c.Year = v
			}
		} else {
			writeErr = err
		}
	}
	if s.o.Lib.UpdateMetaYear(e.ID, title2, artist2, album2, c.Year, "scrape") {
		res.Note = "已写入：" + title2 + " · " + artist2
		if album2 != "" {
			res.Note += " · " + album2
		}
		if c.Year != "" {
			res.Note += "（" + c.Year + "）"
		}
		if fileWrote {
			res.Note += " · 已写进文件标签"
		} else if writeErr != nil {
			res.Note += " · 仅写曲库（" + writeErr.Error() + "）"
		}
	}
	// 封面：文件里没有图时去封面库（Cover Art Archive）取一张，存进封面缓存，
	// 列表里就用它当图标。取封面要经过 archives.org，国内网络常常很慢甚至不通，
	// 所以放后台做，不拖慢「用这条」的响应；拿到后广播一次让列表刷新。
	if !e.HasCover && (c.ReleaseID != "" || c.ReleaseGroupID != "") {
		go func(id, releaseID, groupID string) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			data, mime, err := s.scrape.FetchCover(ctx, releaseID, groupID)
			if err != nil || len(data) == 0 {
				return
			}
			if s.o.Lib.SetCover(id, data, mime) {
				s.events.broadcast("library", map[string]any{"reason": "cover", "id": id})
			}
		}(e.ID, c.ReleaseID, c.ReleaseGroupID)
	}
	return res, nil
}

// scrapePatch 组一次标签补丁：只带「确实有值」的字段，空值绝不清空已有内容。
func scrapePatch(title, artist, album, year string) media.TagPatch {
	var p media.TagPatch
	if v := strings.TrimSpace(title); v != "" {
		p.Title = &v
	}
	if v := strings.TrimSpace(artist); v != "" {
		p.Artist = &v
	}
	if v := strings.TrimSpace(album); v != "" {
		p.Album = &v
	}
	if v := strings.TrimSpace(year); v != "" {
		if len(v) > 4 {
			v = v[:4]
		}
		p.Year = &v
	}
	return p
}

func (s *Server) handleScrapeTrack(w http.ResponseWriter, r *http.Request) {
	e, ok := s.o.Lib.Get(r.PathValue("id"))
	if !ok || !s.visibleFor(s.userID(r), e) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "曲目不存在"})
		return
	}
	var req scrapeReq
	_ = decodeBody(r, &req)
	req.Pick = maxInt(req.Pick, -1)
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	res, err := s.scrapeOne(ctx, e, req.Mode, req.Apply, req.Pick)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "via": res.Via})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "via": res.Via, "items": res.Candidates, "note": res.Note,
		"track": map[string]any{"id": e.ID, "title": e.Title, "artist": e.Artist, "album": e.Album},
	})
}

type scrapeBatchReq struct {
	IDs         []string `json:"ids"`
	Limit       int      `json:"limit"`
	OnlyMissing bool     `json:"onlyMissing"`
	Apply       bool     `json:"apply"`
}

// handleScrapeLibrary 批量刮削：一首 1 秒左右的节流决定了它只能是「小批量」。
// 上限 10 首，够用来处理「刚拖进来的一批专辑」，也更不容易被 MusicBrainz 限速。
func (s *Server) handleScrapeLibrary(w http.ResponseWriter, r *http.Request) {
	var req scrapeBatchReq
	if err := decodeBody(r, &req); err != nil {
		errJSON(w, http.StatusBadRequest, err, "请求体必须是 JSON")
		return
	}
	if req.Limit <= 0 || req.Limit > 10 {
		req.Limit = 5
	}
	items := s.o.Lib.List()
	if s.multiUser() {
		items = s.filterVisible(r, items)
	}
	want := map[string]bool{}
	for _, id := range req.IDs {
		want[id] = true
	}
	var targets []media.Entry
	for _, e := range items {
		if len(want) > 0 && !want[e.ID] {
			continue
		}
		if req.OnlyMissing && !strings.EqualFold(e.MetaSource, "filename") && e.Artist != "" {
			continue
		}
		targets = append(targets, e)
		if len(targets) >= req.Limit {
			break
		}
	}
	if len(targets) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": []any{}, "note": "没有需要刮削的曲目"})
		return
	}
	type row struct {
		ID      string `json:"id"`
		Title   string `json:"title"`
		OK      bool   `json:"ok"`
		Applied string `json:"applied,omitempty"`
		Error   string `json:"error,omitempty"`
		Count   int    `json:"count"`
	}
	out := make([]row, 0, len(targets))
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	for _, e := range targets {
		res, err := s.scrapeOne(ctx, e, "tags", req.Apply, -1)
		rw := row{ID: e.ID, Title: fallbackStr(e.Title, e.Name), Count: len(res.Candidates)}
		if err != nil {
			rw.Error = err.Error()
		} else {
			rw.OK = true
			if req.Apply && len(res.Candidates) > 0 {
				c := res.Candidates[0]
				rw.Applied = c.Title + " · " + c.Artist
			}
		}
		out = append(out, rw)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": out, "note": "刮削完成"})
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
