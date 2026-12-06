// kuwo_harvest.go 采集酷我官网榜单、歌手、歌单三个页面里的歌曲名。
//
// 三个页面本身都是 Nuxt SSR：rankList 只给榜单目录，singers 只给歌手目录，
// playlists 只给歌单目录，歌曲在各自的 Web API 里。酷我 Web API 要求
// Cookie + Secret 请求头，Secret 由页面下发的 Hm_Iuvt_* Cookie 计算得到。
// 本文件按前端算法复刻 Secret，只读公开榜单/歌手/歌单，不登录、不绕付费。
package music

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	kuwoWebBase = "https://www.kuwo.cn"
	kuwoSecretL = int64(1<<31 - 1)

	// 全量采集：不再限制榜单数/歌手数/歌单数，翻页直到接口返回的总数或空页。
	// harvestListMaxPages 只是防接口异常导致死循环的保险丝，远大于实际页数。
	kuwoRankPerList      = 50 // kbangserver 单页 50 首
	kuwoSingerListSize   = 30
	kuwoSingerSongs      = 15 // 每位歌手取前 15 首（全量歌手 × 15）
	kuwoPlaylistListSize = 10
	kuwoPlaylistSongs    = 30
	harvestListMaxPages  = 5000
)

var kuwoHarvestClient = &http.Client{
	Timeout: 12 * time.Second,
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
	},
}

// kuwoWeb 是一次采集会话：复用页面下发的 Hm_Iuvt_* Cookie 和 Secret 算法。
type kuwoWeb struct {
	cookieName  string
	cookieValue string
}

func newKuwoWeb(ctx context.Context) (*kuwoWeb, error) {
	k := &kuwoWeb{}
	if err := k.refresh(ctx); err != nil {
		return nil, err
	}
	return k, nil
}

// refresh 打开 rankList 页面拿一枚新的 Hm_Iuvt_* Cookie。
func (k *kuwoWeb) refresh(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, kuwoWebBase+"/rankList", nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", kuwoHarvestUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	resp, err := kuwoHarvestClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	for _, c := range resp.Cookies() {
		if strings.HasPrefix(c.Name, "Hm_Iuvt_") && c.Value != "" {
			k.cookieName, k.cookieValue = c.Name, c.Value
			return nil
		}
	}
	return fmt.Errorf("酷我页面没有下发 Hm_Iuvt Cookie")
}

const kuwoHarvestUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// get 调一个 /api/www 接口；遇到 illegal 时换 Cookie 重试一次。
func (k *kuwoWeb) get(ctx context.Context, path string, q url.Values, out any) error {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if k.cookieName == "" {
			if err := k.refresh(ctx); err != nil {
				return err
			}
		}
		if q == nil {
			q = url.Values{}
		}
		api := url.Values{}
		for key, vals := range q {
			for _, v := range vals {
				api.Add(key, v)
			}
		}
		api.Set("httpsStatus", "1")
		api.Set("reqId", randomHex(16))
		api.Set("plat", "web_www")
		api.Set("from", "")
		rawURL := kuwoWebBase + path + "?" + api.Encode()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", kuwoHarvestUA)
		req.Header.Set("Accept", "application/json, text/plain, */*")
		req.Header.Set("Origin", kuwoWebBase)
		req.Header.Set("Referer", kuwoWebBase+"/")
		req.Header.Set("Secret", kuwoSecret(k.cookieName, k.cookieValue, 0))
		req.Header.Set("Cookie", k.cookieName+"="+k.cookieValue)
		resp, err := kuwoHarvestClient.Do(req)
		if err != nil {
			return err
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if rerr != nil {
			return rerr
		}
		if resp.StatusCode != http.StatusOK {
			if resp.StatusCode >= 500 && attempt == 0 {
				time.Sleep(700 * time.Millisecond)
				continue
			}
			return fmt.Errorf("酷我 %s HTTP %d", path, resp.StatusCode)
		}
		var head struct {
			Code    int             `json:"code"`
			Message string          `json:"message"`
			Data    json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(body, &head); err != nil {
			return err
		}
		if head.Code != 200 {
			lastErr = fmt.Errorf("酷我 %s code=%d %s", path, head.Code, head.Message)
			if strings.Contains(strings.ToLower(head.Message), "illegal") && attempt == 0 {
				k.cookieName = ""
				continue
			}
			return lastErr
		}
		if out != nil && len(head.Data) > 0 && string(head.Data) != "null" {
			if err := json.Unmarshal(head.Data, out); err != nil {
				return err
			}
		}
		return nil
	}
	return lastErr
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b)
}

// kuwoSecret 复刻酷我前端 f(t,e)：t 为 Cookie 值，e 为 Cookie 名。
// 逐字符用当前伪随机流异或，最后拼上 8 位随机数；d 由调用方生成，
// 测试时可传入固定值。
func kuwoSecret(name, value string, d int64) string {
	var digits strings.Builder
	for _, r := range name {
		digits.WriteString(strconv.Itoa(int(r)))
	}
	n := digits.String()
	if len(n) < 6 {
		return ""
	}
	o := len(n) / 5
	pick := func(i int) string {
		if i >= 0 && i < len(n) {
			return n[i : i+1]
		}
		return ""
	}
	r, err := strconv.Atoi(pick(o) + pick(2*o) + pick(3*o) + pick(4*o) + pick(5*o))
	if err != nil || r < 2 {
		return ""
	}
	c := (len(name) + 1) / 2
	if d <= 0 {
		d = int64(randomUint32() % 100000000)
	}
	n += strconv.FormatInt(d, 10)
	for len(n) > 10 {
		// 前端这里用的是 parseInt，长数字会先变成双精度浮点再 toString；
		// 必须按 JS 语义复刻，否则超过 2^53 后结果会和浏览器不一致。
		a := jsParseInt(n[:10])
		b := jsParseInt(n[10:])
		n = jsNumberString(a + b)
	}
	seed, _ := strconv.ParseInt(n, 10, 64)
	seed = (int64(r)*seed + int64(c)) % kuwoSecretL

	var out strings.Builder
	for i := 0; i < len(value); i++ {
		x := int64(value[i]) ^ int64(math.Floor(float64(seed)/float64(kuwoSecretL)*255))
		out.WriteString(fmt.Sprintf("%02x", x))
		seed = (int64(r)*seed + int64(c)) % kuwoSecretL
	}
	ds := strconv.FormatInt(d, 16)
	for len(ds) < 8 {
		ds = "0" + ds
	}
	return out.String() + ds
}

func randomUint32() uint32 {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return uint32(time.Now().UnixNano())
	}
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

// jsParseInt 复刻 JS parseInt：跳过前导空白，读可选符号和连续数字，
// 遇到小数点/指数/其它字符立即停止；返回值是双精度浮点。
func jsParseInt(s string) float64 {
	s = strings.TrimLeft(s, " \t\n\r\v\f")
	sign := 1.0
	if strings.HasPrefix(s, "-") {
		sign = -1
		s = s[1:]
	} else if strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return math.NaN()
	}
	v, _ := strconv.ParseFloat(s[:i], 64)
	return sign * v
}

// jsNumberString 复刻 JS 数字转字符串的常用分支：
// 1e-6 ≤ |x| < 1e21 用普通十进制，其它用科学计数法（指数不补零）。
func jsNumberString(f float64) string {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "NaN"
	}
	if f == 0 {
		return "0"
	}
	abs := math.Abs(f)
	if abs >= 1e-6 && abs < 1e21 {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	s := strconv.FormatFloat(f, 'e', -1, 64)
	// Go 输出 e-07 / e+09，JS 是 e-7 / e+9；只去掉指数前导零。
	if i := strings.IndexByte(s, 'e'); i >= 0 {
		mant, exp := s[:i], s[i+1:]
		sign := ""
		if len(exp) > 0 && (exp[0] == '+' || exp[0] == '-') {
			sign, exp = exp[:1], exp[1:]
		}
		exp = strings.TrimLeft(exp, "0")
		if exp == "" {
			exp = "0"
		}
		s = mant + "e" + sign + exp
	}
	return s
}

// kuwoBangSongs 直接读酷我榜单公开接口，pn 从 0 开始。
func kuwoBangSongs(ctx context.Context, bangID string, pn, rn int) ([]string, error) {
	u := "http://kbangserver.kuwo.cn/ksong.s?from=pc&fmt=json&pn=" + strconv.Itoa(pn) +
		"&rn=" + strconv.Itoa(rn) + "&type=bang&data=content&id=" + url.QueryEscape(bangID) +
		"&show_copyright_off=0&pcmp4=1&isbang=1"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", kuwoHarvestUA)
	resp, err := kuwoHarvestClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("酷我榜单 HTTP %d", resp.StatusCode)
	}
	var data struct {
		MusicList []struct {
			Name string `json:"name"`
		} `json:"musiclist"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&data); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(data.MusicList))
	for _, x := range data.MusicList {
		out = append(out, x.Name)
	}
	return out, nil
}

// HarvestKuwoRanks 采集 rankList 页的榜单目录，再逐个榜单取歌名。
func (s *Searcher) HarvestKuwoRanks(ctx context.Context, c *keywordCollector) HarvestSource {
	before := c.len()
	k, err := newKuwoWeb(ctx)
	if err != nil {
		return HarvestSource{ID: "kuwo-rank", Error: err.Error()}
	}
	var menu []struct {
		List []struct {
			Name     string `json:"name"`
			SourceID string `json:"sourceid"`
		} `json:"list"`
	}
	if err := k.get(ctx, "/api/www/bang/bang/bangMenu", nil, &menu); err != nil {
		return HarvestSource{ID: "kuwo-rank", Error: err.Error()}
	}
	seen := map[string]bool{}
	var ids []string
	for _, g := range menu {
		for _, it := range g.List {
			id := strings.TrimSpace(it.SourceID)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return HarvestSource{ID: "kuwo-rank", Error: "榜单目录为空"}
	}
	var firstErr error
	for _, id := range ids {
		if c.len() >= c.max || ctx.Err() != nil {
			break
		}
		// 每个榜单翻到空页为止；kbangserver 是公开老接口，优先走它。
		var songs []string
		kbOK := true
		for pn := 0; pn/kuwoRankPerList < harvestListMaxPages; pn += kuwoRankPerList {
			time.Sleep(150 * time.Millisecond)
			got, err := kuwoBangSongs(ctx, id, pn, kuwoRankPerList)
			if err != nil {
				kbOK = false
				break
			}
			if len(got) == 0 {
				break
			}
			songs = append(songs, got...)
			if len(got) < kuwoRankPerList {
				break
			}
		}
		if !kbOK {
			// 退回 Web API，同样翻页到空页。
			var data struct {
				Num       string `json:"num"`
				MusicList []struct {
					Name string `json:"name"`
				} `json:"musicList"`
			}
			for pn := 1; pn <= harvestListMaxPages; pn++ {
				q := url.Values{}
				q.Set("bangId", id)
				q.Set("pn", strconv.Itoa(pn))
				q.Set("rn", strconv.Itoa(kuwoRankPerList))
				if apiErr := k.get(ctx, "/api/www/bang/bang/musicList", q, &data); apiErr != nil {
					if firstErr == nil {
						firstErr = apiErr
					}
					break
				}
				if len(data.MusicList) == 0 {
					break
				}
				for _, x := range data.MusicList {
					songs = append(songs, x.Name)
				}
				if len(data.MusicList) < kuwoRankPerList {
					break
				}
				time.Sleep(150 * time.Millisecond)
			}
		}
		for _, song := range songs {
			if c.len() >= c.max || ctx.Err() != nil {
				break
			}
			if w := cleanHarvestKeyword(song); w != "" {
				c.add(w, "kuwo-rank")
			}
		}
	}
	src := HarvestSource{ID: "kuwo-rank", Count: c.len() - before}
	if firstErr != nil {
		src.Error = firstErr.Error()
	}
	return src
}

// HarvestKuwoSingers 采集 singers 页的歌手目录（含分页），再取每位歌手的热门歌曲。
func (s *Searcher) HarvestKuwoSingers(ctx context.Context, c *keywordCollector) HarvestSource {
	before := c.len()
	k, err := newKuwoWeb(ctx)
	if err != nil {
		return HarvestSource{ID: "kuwo-singers", Error: err.Error()}
	}
	var artists []struct {
		ID   json.Number `json:"id"`
		Name string      `json:"name"`
	}
	var firstErr error
	for page := 1; page <= harvestListMaxPages; page++ {
		var data struct {
			Total      json.Number `json:"total"`
			ArtistList []struct {
				ID   json.Number `json:"id"`
				Name string      `json:"name"`
			} `json:"artistList"`
		}
		q := url.Values{}
		q.Set("category", "0")
		q.Set("pn", strconv.Itoa(page))
		q.Set("rn", strconv.Itoa(kuwoSingerListSize))
		if err := k.get(ctx, "/api/www/artist/artistInfo", q, &data); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			break
		}
		artists = append(artists, data.ArtistList...)
		if len(data.ArtistList) == 0 {
			break
		}
		if total, _ := data.Total.Int64(); total > 0 && int64(page*kuwoSingerListSize) >= total {
			break
		}
	}
	for _, a := range artists {
		if c.len() >= c.max || ctx.Err() != nil {
			break
		}
		id := a.ID.String()
		if id == "" || id == "0" {
			continue
		}
		var data struct {
			List []struct {
				Name string `json:"name"`
			} `json:"list"`
		}
		time.Sleep(150 * time.Millisecond)
		q := url.Values{}
		q.Set("artistid", id)
		q.Set("pn", "1")
		q.Set("rn", strconv.Itoa(kuwoSingerSongs))
		if err := k.get(ctx, "/api/www/artist/artistMusic", q, &data); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for i, song := range data.List {
			if i >= kuwoSingerSongs {
				break
			}
			c.add(song.Name, "kuwo-singers")
		}
	}
	src := HarvestSource{ID: "kuwo-singers", Count: c.len() - before}
	if firstErr != nil {
		src.Error = firstErr.Error()
	}
	return src
}

// HarvestKuwoPlaylists 采集 playlists 页的歌单目录（含分页），再取每个歌单前 30 首。
func (s *Searcher) HarvestKuwoPlaylists(ctx context.Context, c *keywordCollector) HarvestSource {
	before := c.len()
	k, err := newKuwoWeb(ctx)
	if err != nil {
		return HarvestSource{ID: "kuwo-playlists", Error: err.Error()}
	}
	var ids []string
	var firstErr error
	for page := 1; page <= harvestListMaxPages; page++ {
		var data struct {
			Total json.Number `json:"total"`
			Data  []struct {
				ID json.Number `json:"id"`
			} `json:"data"`
		}
		q := url.Values{}
		q.Set("order", "new")
		q.Set("pn", strconv.Itoa(page))
		q.Set("rn", strconv.Itoa(kuwoPlaylistListSize))
		if err := k.get(ctx, "/api/www/classify/playlist/getRcmPlayList", q, &data); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			break
		}
		for _, p := range data.Data {
			if id := p.ID.String(); id != "" && id != "0" {
				ids = append(ids, id)
			}
		}
		if len(data.Data) == 0 {
			break
		}
		if total, _ := data.Total.Int64(); total > 0 && int64(page*kuwoPlaylistListSize) >= total {
			break
		}
	}
	for _, id := range ids {
		if c.len() >= c.max || ctx.Err() != nil {
			break
		}
		var data struct {
			MusicList []struct {
				Name string `json:"name"`
			} `json:"musicList"`
		}
		time.Sleep(150 * time.Millisecond)
		q := url.Values{}
		q.Set("pid", id)
		q.Set("pn", "1")
		q.Set("rn", strconv.Itoa(kuwoPlaylistSongs))
		if err := k.get(ctx, "/api/www/playlist/playListInfo", q, &data); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for i, song := range data.MusicList {
			if i >= kuwoPlaylistSongs {
				break
			}
			c.add(song.Name, "kuwo-playlists")
		}
	}
	src := HarvestSource{ID: "kuwo-playlists", Count: c.len() - before}
	if firstErr != nil {
		src.Error = firstErr.Error()
	}
	return src
}
