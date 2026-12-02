package playlists

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// Imported 是「一次导入」的结果：一张或几张列表 + 没能解析的部分说明。
type Imported struct {
	Playlists []Playlist
	Skipped   int
	Note      string
}

// MusicDump 是 AppleScript 导出的一段纯文本，按行：
//
//	P <列表名>
//	T <歌名> <歌手> <专辑> <秒> <文件路径>
//
// 字段用 \t 分隔，字段内的制表符/换行在生成时已被压成空格（见 MusicScript）。
// 选这种格式而不是让 osascript 拼 JSON：JSON 在 AppleScript 里要手写转义，
// 歌名里的引号会把整段输出变成非法 JSON，而制表符几乎不会出现在标签里。
func ParseMusicDump(text string) Imported {
	var out Imported
	var cur *Playlist
	now := nowUnix()
	seen := map[string]*Playlist{}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		switch fields[0] {
		case "P":
			if len(fields) < 2 {
				continue
			}
			name := strings.TrimSpace(fields[1])
			if name == "" {
				continue
			}
			if p, ok := seen[name]; ok {
				cur = p
				continue
			}
			out.Playlists = append(out.Playlists, Playlist{
				Name: name, Source: "music", Tracks: []Track{}, CreatedAt: now, UpdatedAt: now,
			})
			cur = &out.Playlists[len(out.Playlists)-1]
			seen[name] = cur
		case "T":
			if cur == nil || len(fields) < 2 {
				continue
			}
			t := Track{Title: strings.TrimSpace(fields[1])}
			if len(fields) > 2 {
				t.Artist = strings.TrimSpace(fields[2])
			}
			if len(fields) > 3 {
				t.Album = strings.TrimSpace(fields[3])
			}
			if len(fields) > 4 {
				if v, err := strconv.ParseFloat(strings.TrimSpace(fields[4]), 64); err == nil && v > 0 {
					t.Duration = v
				}
			}
			if len(fields) > 5 {
				t.Path = strings.TrimSpace(fields[5])
			}
			if t.Title == "" {
				out.Skipped++
				continue
			}
			cur.Tracks = append(cur.Tracks, t)
		}
	}
	return out
}

// ParseM3U 解析 m3u / m3u8（EXTINF 行给时长与「歌手 - 歌名」）。
func ParseM3U(text string) Imported {
	var out Imported
	list := Playlist{Name: "导入的 M3U", Source: "m3u", Tracks: []Track{}, CreatedAt: nowUnix(), UpdatedAt: nowUnix()}
	var pending *Track
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#EXTM3U") {
			continue
		}
		if strings.HasPrefix(line, "#EXTINF:") {
			body := strings.TrimPrefix(line, "#EXTINF:")
			comma := strings.Index(body, ",")
			label := ""
			if comma >= 0 {
				if d, err := strconv.ParseFloat(strings.TrimSpace(body[:comma]), 64); err == nil && d > 0 {
					pending = &Track{Duration: d}
				} else {
					pending = &Track{}
				}
				label = strings.TrimSpace(body[comma+1:])
			} else {
				pending = &Track{}
			}
			if label != "" {
				if pending == nil {
					pending = &Track{}
				}
				if i := strings.Index(label, " - "); i > 0 {
					pending.Artist = strings.TrimSpace(label[:i])
					pending.Title = strings.TrimSpace(label[i+3:])
				} else {
					pending.Title = label
				}
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		t := Track{Path: line}
		if pending != nil {
			t = *pending
			t.Path = line
		}
		pending = nil
		if t.Title == "" {
			t.Title = guessTitleFromPath(line)
		}
		if t.Title == "" {
			out.Skipped++
			continue
		}
		list.Tracks = append(list.Tracks, t)
	}
	if len(list.Tracks) == 0 {
		return Imported{Skipped: out.Skipped, Note: "没有从 M3U 里读到曲目"}
	}
	out.Playlists = []Playlist{list}
	return out
}

func guessTitleFromPath(p string) string {
	if u, err := url.Parse(p); err == nil && u.Path != "" {
		p = u.Path
	}
	p = strings.ReplaceAll(p, "\\", "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		p = p[i+1:]
	}
	if i := strings.LastIndex(p, "."); i > 0 {
		p = p[:i]
	}
	return strings.TrimSpace(p)
}

// ParseLibraryXML 解析 macOS「音乐」App 导出的 Library.xml
// （文件 → 资料库 → 导出资料库…）。也兼容 iTunes 的老格式。
func ParseLibraryXML(data []byte) (Imported, error) {
	tracks, playlists, err := parsePlist(data)
	if err != nil {
		return Imported{}, err
	}
	var out Imported
	now := nowUnix()
	for _, pl := range playlists {
		if pl.name == "" || len(pl.ids) == 0 {
			continue
		}
		// 「最近添加」「最近播放」这类智能列表导出后是空的，跳过没内容的。
		p := Playlist{Name: pl.name, Source: "xml", Tracks: []Track{}, CreatedAt: now, UpdatedAt: now}
		for _, id := range pl.ids {
			raw, ok := tracks[id]
			if !ok {
				out.Skipped++
				continue
			}
			t := Track{Title: strings.TrimSpace(raw["Name"]), Artist: strings.TrimSpace(raw["Artist"]),
				Album: strings.TrimSpace(raw["Album"])}
			if t.Title == "" {
				out.Skipped++
				continue
			}
			if ms, err := strconv.ParseFloat(strings.TrimSpace(raw["Total Time"]), 64); err == nil && ms > 0 {
				t.Duration = ms / 1000
			}
			if loc := strings.TrimSpace(raw["Location"]); loc != "" {
				t.Path = fileURLToPath(loc)
			}
			p.Tracks = append(p.Tracks, t)
		}
		if len(p.Tracks) > 0 {
			out.Playlists = append(out.Playlists, p)
		}
	}
	if len(out.Playlists) == 0 {
		return out, errors.New("这个 XML 里没有可导入的播放列表（导出时请勾选「资料库 XML」）")
	}
	return out, nil
}

func fileURLToPath(loc string) string {
	if !strings.HasPrefix(loc, "file://") {
		return loc
	}
	if u, err := url.Parse(loc); err == nil && u.Path != "" {
		return u.Path
	}
	return strings.TrimPrefix(loc, "file://")
}

func nowUnix() int64 {
	return nowFn()
}

// nowFn 独立出来便于测试固定时间（默认就是 time.Now）。
var nowFn = func() int64 { return timeNow() }
