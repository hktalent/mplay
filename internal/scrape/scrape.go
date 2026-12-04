// Package scrape 是在线元数据刮削：MusicBrainz（按标签搜）+ AcoustID（按音频指纹搜）。
//
// 为什么先做这两个：
//   - MusicBrainz 免费、无需 API key、曲库够全，命中率靠「歌名 + 歌手」就有一大半；
//   - AcoustID 能救「文件名是哈希、标签全空」的那种文件，但需要 fpcalc（chromaprint）
//     和一个免费 client key，缺任何一个就自动跳过，不影响前者。
//
// 两个服务都有硬性礼貌要求：MusicBrainz 每秒最多 1 个请求、必须带可识别的 UA；
// AcoustID 同样限速。这里用一把全局节流器把整个进程的请求排成串，宁可慢，
// 也不要被封 IP。
package scrape

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Candidate 是一条候选元数据。
type Candidate struct {
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	Album       string `json:"album,omitempty"`
	AlbumArtist string `json:"albumArtist,omitempty"`
	Year        string `json:"year,omitempty"`
	Score       int    `json:"score"`
	Source      string `json:"source"` // musicbrainz | acoustid
	// MBID 便于人工核对/回查。
	MBID string `json:"mbid,omitempty"`
	// ReleaseID / ReleaseGroupID 用于按封面库（Cover Art Archive）取封面。
	ReleaseID      string `json:"releaseId,omitempty"`
	ReleaseGroupID string `json:"releaseGroupId,omitempty"`
}

// Result 是一次刮削的完整结果。
type Result struct {
	Candidates []Candidate `json:"items"`
	// Via 说明这次用了哪条路径：tags（按标签搜）/ fingerprint（按指纹）/ none
	Via  string `json:"via"`
	Note string `json:"note,omitempty"`
}

// Client 是刮削客户端。零值不可用，请用 New。
type Client struct {
	hc      *http.Client
	ua      string
	base    string
	acousti string // AcoustID client key，空表示不做指纹识别
	fpc     string // fpcalc 路径，空表示没装 chromaprint

	mu       sync.Mutex
	lastCall time.Time
}

// New 构造客户端。acoustiKey 可为空；fpcalc 会在第一次用时再探测。
func New(version, acoustiKey string) *Client {
	return &Client{
		hc:      &http.Client{Timeout: 12 * time.Second},
		ua:      fmt.Sprintf("mplay/%s ( https://github.com/hktalent/mplay )", version),
		base:    "https://musicbrainz.org/ws/2",
		acousti: strings.TrimSpace(acoustiKey),
	}
}

// SetAcoustIDKey 支持运行中改 key（设置页填了就立刻能用，不必重启）。
func (c *Client) SetAcoustIDKey(key string) {
	c.mu.Lock()
	c.acousti = strings.TrimSpace(key)
	c.mu.Unlock()
}

// throttle 保证两次请求之间至少间隔 1.05 秒（MusicBrainz 的硬要求）。
func (c *Client) throttle(ctx context.Context) error {
	c.mu.Lock()
	wait := time.Until(c.lastCall.Add(1050 * time.Millisecond))
	if wait < 0 {
		wait = 0
	}
	c.lastCall = time.Now().Add(wait)
	c.mu.Unlock()
	if wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (c *Client) getJSON(ctx context.Context, rawURL string, out any) error {
	if err := c.throttle(ctx); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusTooManyRequests {
		return errors.New("MusicBrainz 限速中，请稍后再试")
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("刮削服务返回 %d", resp.StatusCode)
	}
	return json.Unmarshal(body, out)
}

// ---------- MusicBrainz ----------

type mbArtistCredit struct {
	Name string `json:"name"`
}

type mbRelease struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Date  string `json:"date"`
	// ReleaseGroup 用来区分「专辑」和「单曲/精选」。
	ReleaseGroup struct {
		ID          string `json:"id"`
		PrimaryType string `json:"primary-type"`
	} `json:"release-group"`
}

type mbRecording struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Score        int    `json:"score"`
	ArtistCredit []struct {
		Name string `json:"name"`
	} `json:"artist-credit"`
	Releases []mbRelease `json:"releases"`
}

type mbSearchResp struct {
	Recordings []mbRecording `json:"recordings"`
}

// SearchByTags 用「歌名 + 歌手」查 MusicBrainz，返回按匹配度排序的候选。
// 歌名为空时直接返回错误：没有歌名的搜索基本是噪声。
func (c *Client) SearchByTags(ctx context.Context, title, artist string, limit int) (Result, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return Result{Via: "none"}, errors.New("这首歌没有可用的歌名，先手动识别或直接用指纹识别")
	}
	if limit <= 0 || limit > 10 {
		limit = 5
	}
	// Lucene 语法：把引号里的引号转义掉，避免用户歌名里带 " 把查询搞坏。
	clean := func(s string) string { return strings.ReplaceAll(strings.TrimSpace(s), `"`, `\"`) }
	q := `recording:"` + clean(title) + `"`
	if a := strings.TrimSpace(artist); a != "" && !isUnknownArtist(a) {
		q += ` AND artist:"` + clean(a) + `"`
	}
	u := c.base + "/recording?fmt=json&limit=" + strconv.Itoa(limit) + "&query=" + url.QueryEscape(q)
	var resp mbSearchResp
	if err := c.getJSON(ctx, u, &resp); err != nil {
		return Result{Via: "tags"}, err
	}
	out := Result{Via: "tags"}
	for _, r := range resp.Recordings {
		cand := Candidate{
			Title:  r.Title,
			Score:  r.Score,
			Source: "musicbrainz",
			MBID:   r.ID,
		}
		var names []string
		for _, ac := range r.ArtistCredit {
			if n := strings.TrimSpace(ac.Name); n != "" {
				names = append(names, n)
			}
		}
		cand.Artist = strings.Join(names, " / ")
		if len(r.Releases) > 0 {
			// 优先取「Album」类型：单曲/合辑的标题常常不是用户想要的专辑名。
			best := r.Releases[0]
			for _, rel := range r.Releases {
				if strings.EqualFold(rel.ReleaseGroup.PrimaryType, "Album") {
					best = rel
					break
				}
			}
			cand.Album = best.Title
			cand.ReleaseID = best.ID
			cand.ReleaseGroupID = best.ReleaseGroup.ID
			if len(best.Date) >= 4 {
				cand.Year = best.Date[:4]
			}
		}
		out.Candidates = append(out.Candidates, cand)
	}
	if len(out.Candidates) == 0 {
		out.Note = "MusicBrainz 没有找到匹配，试试换个歌名或补上歌手"
	}
	return out, nil
}

func isUnknownArtist(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "", "未知", "未知歌手", "unknown", "unknown artist", "various artists", "va":
		return true
	}
	return false
}

// ---------- AcoustID ----------

// Fingerprint 用 fpcalc 算音频指纹。没装 fpcalc 时返回 ErrNoFpcalc。
var ErrNoFpcalc = errors.New("没有找到 fpcalc（chromaprint），装一个才能按指纹识别")

func (c *Client) findFpcalc() string {
	if c.fpc != "" {
		return c.fpc
	}
	if p, err := exec.LookPath("fpcalc"); err == nil {
		c.fpc = p
		return p
	}
	for _, p := range []string{"/opt/homebrew/bin/fpcalc", "/usr/local/bin/fpcalc", "/usr/bin/fpcalc"} {
		if _, err := exec.LookPath(p); err == nil {
			c.fpc = p
			return p
		}
	}
	return ""
}

type fpResult struct {
	Duration    float64 `json:"duration"`
	Fingerprint string  `json:"fingerprint"`
}

func (c *Client) fingerprint(ctx context.Context, path string) (fpResult, error) {
	bin := c.findFpcalc()
	if bin == "" {
		return fpResult{}, ErrNoFpcalc
	}
	ctx2, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx2, bin, "-json", "-length", "120", path).Output()
	if err != nil {
		return fpResult{}, fmt.Errorf("fpcalc 失败: %w", err)
	}
	var r fpResult
	if err := json.Unmarshal(out, &r); err != nil {
		return fpResult{}, fmt.Errorf("fpcalc 输出无法解析: %w", err)
	}
	return r, nil
}

type acoustidResp struct {
	Status string `json:"status"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
	Results []struct {
		Score      float64 `json:"score"`
		Recordings []struct {
			ID     string `json:"id"`
			Title  string `json:"title"`
			Score  int    `json:"score"`
			Artist []struct {
				Name string `json:"name"`
			} `json:"artists"`
			ReleaseGroups []struct {
				ID    string `json:"id"`
				Title string `json:"title"`
				Type  string `json:"type"`
			} `json:"releasegroups"`
		} `json:"recordings"`
	} `json:"results"`
}

// SearchByFingerprint 先算指纹，再查 AcoustID，最后用 MusicBrainz 的 recording
// 元数据（AcoustID 返回的结果里已经带了歌名/歌手/发行组，够用了，不再二次请求）。
func (c *Client) SearchByFingerprint(ctx context.Context, path string) (Result, error) {
	c.mu.Lock()
	key := c.acousti
	c.mu.Unlock()
	if key == "" {
		return Result{Via: "fingerprint"}, errors.New("没有配置 AcoustID key，先去 https://acoustid.org/new-application 申请一个免费 key")
	}
	fp, err := c.fingerprint(ctx, path)
	if err != nil {
		return Result{Via: "fingerprint"}, err
	}
	if fp.Fingerprint == "" {
		return Result{Via: "fingerprint"}, errors.New("算不出指纹（文件可能太短或不是音频）")
	}
	u := "https://api.acoustid.org/v2/lookup?client=" + url.QueryEscape(key) +
		"&meta=recordings+releasegroups+compress&duration=" + strconv.Itoa(int(fp.Duration+0.5)) +
		"&fingerprint=" + url.QueryEscape(fp.Fingerprint)
	var resp acoustidResp
	if err := c.getJSON(ctx, u, &resp); err != nil {
		return Result{Via: "fingerprint"}, err
	}
	if resp.Status != "ok" {
		msg := "AcoustID 返回失败"
		if resp.Error != nil && resp.Error.Message != "" {
			msg = resp.Error.Message
		}
		return Result{Via: "fingerprint"}, errors.New(msg)
	}
	out := Result{Via: "fingerprint"}
	for _, res := range resp.Results {
		for _, rec := range res.Recordings {
			cand := Candidate{Title: rec.Title, Score: rec.Score, Source: "acoustid", MBID: rec.ID}
			var names []string
			for _, a := range rec.Artist {
				if n := strings.TrimSpace(a.Name); n != "" {
					names = append(names, n)
				}
			}
			cand.Artist = strings.Join(names, " / ")
			for _, rg := range rec.ReleaseGroups {
				if strings.EqualFold(rg.Type, "album") {
					cand.Album = rg.Title
					cand.ReleaseGroupID = rg.ID
					break
				}
			}
			if cand.Album == "" && len(rec.ReleaseGroups) > 0 {
				cand.Album = rec.ReleaseGroups[0].Title
				cand.ReleaseGroupID = rec.ReleaseGroups[0].ID
			}
			if cand.Title != "" {
				out.Candidates = append(out.Candidates, cand)
			}
			if len(out.Candidates) >= 5 {
				break
			}
		}
		if len(out.Candidates) >= 5 {
			break
		}
	}
	if len(out.Candidates) == 0 {
		out.Note = "指纹没有匹配到任何录音（独立发行的作品常常查不到）"
	}
	return out, nil
}

// ---------- Cover Art Archive ----------

// ErrNoCover 表示封面库没有这张图，不算错误。
var ErrNoCover = errors.New("封面库没有这张封面")

// FetchCover 从 Cover Art Archive 取 500px 封面。
// 先用 release（专辑具体版本），没有再退回 release-group（专辑本身）。
// CAA 与 MusicBrainz 是两个服务，不加 MB 的 1 秒节流，但同样带 UA。
func (c *Client) FetchCover(ctx context.Context, releaseID, groupID string) ([]byte, string, error) {
	ids := make([]string, 0, 2)
	if id := strings.TrimSpace(releaseID); id != "" {
		ids = append(ids, "release/"+id)
	}
	if id := strings.TrimSpace(groupID); id != "" {
		ids = append(ids, "release-group/"+id)
	}
	if len(ids) == 0 {
		return nil, "", ErrNoCover
	}
	lastErr := ErrNoCover
	for _, ref := range ids {
		data, mime, err := c.fetchCoverURL(ctx, "https://coverartarchive.org/"+ref+"/front-500")
		if err == nil {
			return data, mime, nil
		}
		lastErr = err
	}
	return nil, "", lastErr
}

func (c *Client) fetchCoverURL(ctx context.Context, rawURL string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "image/*")
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, "", ErrNoCover
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("封面库返回 %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 12<<20))
	if err != nil {
		return nil, "", err
	}
	mime := http.DetectContentType(body)
	if !strings.HasPrefix(mime, "image/") {
		return nil, "", ErrNoCover
	}
	return body, mime, nil
}

// Available 报告两条路径各自是否可用，前端据此决定按钮状态。
func (c *Client) Available() map[string]any {
	c.mu.Lock()
	key := c.acousti
	c.mu.Unlock()
	return map[string]any{
		"musicbrainz": true,
		"acoustid":    key != "",
		"fpcalc":      c.findFpcalc() != "",
	}
}
