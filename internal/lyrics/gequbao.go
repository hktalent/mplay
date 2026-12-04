// gequbao.go 是「歌曲宝」歌词源（v3.4.6）。
//
// 站点详情页把整首 LRC 直接写在 <div id="content-lrc"> 里，不需要再调一次
// 歌词接口：搜索页找 ID → 详情页同时拿到 appData（歌名/歌手/时长）和歌词正文。
// 相比 LRCLIB，它覆盖大量华语流行与翻唱版本，正好补 LRCLIB 的短板。
//
// 约束：
//   - Cloudflare 有风控，请求随机 UA + 最小间隔（与搜索源共用同一套节流思路，
//     这里单独一份，避免两个包互相依赖）；
//   - 歌词必须带时间轴才采用，纯文本会让「同步歌词」退化成「文本」。
package lyrics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

const gequbaoBaseURL = "https://www.gequbao.com"

var gequbaoUAs = []string{
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/121.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/122.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.3 Safari/605.1.15",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:123.0) Gecko/20100101 Firefox/123.0",
	"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36 Edg/120.0.2210.91",
}

var gequbaoHTTP = &http.Client{
	Timeout: 15 * time.Second,
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
	},
}

var gequbaoGate struct {
	mu   sync.Mutex
	last time.Time
}

func gequbaoThrottle(ctx context.Context) error {
	gequbaoGate.mu.Lock()
	defer gequbaoGate.mu.Unlock()
	if d := 300*time.Millisecond - time.Since(gequbaoGate.last); d > 0 {
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	gequbaoGate.last = time.Now()
	return nil
}

func gequbaoGet(ctx context.Context, rawURL, referer string) (string, error) {
	if err := gequbaoThrottle(ctx); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", gequbaoUAs[rand.Intn(len(gequbaoUAs))])
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.6")
	if referer == "" {
		referer = gequbaoBaseURL + "/"
	}
	req.Header.Set("Referer", referer)
	resp, err := gequbaoHTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("歌曲宝返回 HTTP %d", resp.StatusCode)
	}
	buf := make([]byte, 0, 64<<10)
	tmp := make([]byte, 32<<10)
	for {
		n, rerr := resp.Body.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
			if len(buf) > 4<<20 {
				return "", errors.New("页面过大，已放弃解析")
			}
		}
		if rerr != nil {
			break
		}
	}
	return string(buf), nil
}

var gequbaoRowRe = regexp.MustCompile(`<a href="/music/(\d+)"[^>]*title="([^"]+)"`)

type gequbaoRow struct {
	ID     string
	Title  string
	Artist string
}

func gequbaoRows(page string) []gequbaoRow {
	seen := map[string]bool{}
	var out []gequbaoRow
	for _, m := range gequbaoRowRe.FindAllStringSubmatch(page, -1) {
		if seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		title, artist := strings.TrimSpace(m[2]), ""
		if i := strings.LastIndex(title, " - "); i > 0 {
			artist = strings.TrimSpace(title[i+3:])
			title = strings.TrimSpace(title[:i])
		}
		if title == "" {
			continue
		}
		out = append(out, gequbaoRow{ID: m[1], Title: title, Artist: artist})
	}
	return out
}

var gequbaoAppDataRe = regexp.MustCompile(`window\.appData = JSON\.parse\('(.*?)'\);`)
var gequbaoLRCRe = regexp.MustCompile(`(?s)<div class="content-lrc[^"]*" id="content-lrc">(.*?)</div>`)
var gequbaoTagRe = regexp.MustCompile(`<[^>]+>`)

// gequbaoDetail 读详情页：歌名/歌手/时长 + LRC 正文。
func gequbaoDetail(ctx context.Context, id string) (Record, error) {
	page, err := gequbaoGet(ctx, gequbaoBaseURL+"/music/"+url.PathEscape(id), "")
	if err != nil {
		return Record{}, err
	}
	m := gequbaoAppDataRe.FindStringSubmatch(page)
	if m == nil {
		return Record{}, errors.New("详情页结构变了：没有 appData")
	}
	raw := strings.ReplaceAll(m[1], `\u0022`, `"`)
	raw = strings.ReplaceAll(raw, `\\u`, `\u`)
	raw = strings.ReplaceAll(raw, `\\/`, `\/`)
	var d map[string]any
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return Record{}, fmt.Errorf("解析 appData 失败: %w", err)
	}
	rec := Record{Source: "gequbao"}
	rec.TrackName, _ = d["mp3_title"].(string)
	rec.ArtistName, _ = d["mp3_author"].(string)
	if s, ok := d["mp3_duration"].(string); ok {
		rec.Duration = clockSeconds(s)
	}
	rec.SyncedLyrics = extractLRC(page)
	if strings.TrimSpace(rec.SyncedLyrics) == "" {
		return Record{}, ErrNotFound
	}
	return rec, nil
}

func extractLRC(page string) string {
	m := gequbaoLRCRe.FindStringSubmatch(page)
	if m == nil {
		return ""
	}
	body := strings.ReplaceAll(m[1], "<br />", "\n")
	body = strings.ReplaceAll(body, "<br/>", "\n")
	body = strings.ReplaceAll(body, "<br>", "\n")
	body = gequbaoTagRe.ReplaceAllString(body, "")
	body = strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#39;", "'", "&nbsp;", " ").Replace(body)
	body = strings.TrimSpace(body)
	if !strings.Contains(body, "[") {
		return ""
	}
	return body
}

func clockSeconds(s string) float64 {
	parts := strings.Split(strings.TrimSpace(s), ":")
	switch len(parts) {
	case 2:
		var m, sec float64
		fmt.Sscanf(parts[0], "%f", &m)
		fmt.Sscanf(parts[1], "%f", &sec)
		return m*60 + sec
	case 3:
		var h, m, sec float64
		fmt.Sscanf(parts[0], "%f", &h)
		fmt.Sscanf(parts[1], "%f", &m)
		fmt.Sscanf(parts[2], "%f", &sec)
		return h*3600 + m*60 + sec
	}
	return 0
}

// bestGequbao 是并发歌词源里的一员：先按「歌名+艺人」搜，逐条过相似度门槛，
// 命中最像的那几条再取详情页；拿到带时间轴的歌词才算成功。
func (c *Client) bestGequbao(ctx context.Context, variants []Variant, album string, duration float64) *Match {
	if !c.Gequbao {
		return nil
	}
	queries := 0
	for _, v := range variants {
		if ctx.Err() != nil {
			return nil
		}
		title := strings.TrimSpace(v.Title)
		if title == "" {
			continue
		}
		if queries >= 2 {
			break
		}
		queries++
		kw := strings.TrimSpace(title + " " + v.Artist)
		page, err := gequbaoGet(ctx, gequbaoBaseURL+"/s/"+url.PathEscape(kw), "")
		if err != nil {
			continue
		}
		rows := gequbaoRows(page)
		type cand struct {
			row   gequbaoRow
			score float64
		}
		var cands []cand
		for _, r := range rows {
			tSim := similarity(coreTitle(v.Title), coreTitle(r.Title))
			if tSim < minTitleSim {
				continue
			}
			aSim := 0.0
			if v.Artist != "" {
				aSim = artistSimilarity(v.Artist, r.Artist)
				if aSim < minArtistSim {
					continue
				}
			}
			score := tSim*100 + aSim*60
			if noisyName(r.Title) || noisyName(r.Artist) {
				score -= 30
			}
			cands = append(cands, cand{row: r, score: score})
		}
		if len(cands) == 0 {
			continue
		}
		// 详情页只能一条条取：最多试 3 条，按分数从高到低。
		for i := 0; i < len(cands) && i < 3; i++ {
			for j := i + 1; j < len(cands); j++ {
				if cands[j].score > cands[i].score {
					cands[i], cands[j] = cands[j], cands[i]
				}
			}
			rec, err := gequbaoDetail(ctx, cands[i].row.ID)
			if err != nil || !rec.HasSynced() {
				continue
			}
			if rec.TrackName == "" {
				rec.TrackName = cands[i].row.Title
			}
			if rec.ArtistName == "" {
				rec.ArtistName = cands[i].row.Artist
			}
			tSim := similarity(coreTitle(v.Title), coreTitle(rec.TrackName))
			aSim := 0.0
			if v.Artist != "" {
				aSim = artistSimilarity(v.Artist, rec.ArtistName)
			}
			score := cands[i].score
			if duration > 0 && rec.Duration > 0 {
				d := duration - rec.Duration
				if d < 0 {
					d = -d
				}
				if d <= 2 {
					score += 12
				} else if d > 20 {
					score -= 15
				}
			}
			return &Match{
				Record:    rec,
				Variant:   v,
				TitleSim:  tSim,
				ArtistSim: aSim,
				Score:     score,
				TitleOnly: v.Artist == "",
			}
		}
	}
	return nil
}
