// tagpatch.go 是「批量改标签」的写入层（v3.4.0）。
//
// 为什么不是简单重写整个标签：
//   - 老文件里常有内嵌歌词（USLT / SYLT / FLAC LYRICS）、封面、来源标记；
//     一次「只改专辑名」把这些清掉是灾难，所以只替换用户点名要改的字段，
//     其余帧/注释原样搬回去。
//   - 写的格式只有两种：MP3（ID3v2.3）和 FLAC（Vorbis comment）。M4A/MP4
//     的 tag 是嵌套 atom，重写要移动 moov，风险远高于收益，这里明确报错，
//     让界面提示「这个格式暂不支持写标签」，而不是悄悄破坏文件。
package media

import (
	"errors"
	"strings"
)

// ErrTagWriteUnsupported 表示这个容器暂时不支持写标签（只读）。
var ErrTagWriteUnsupported = errors.New("这个格式暂不支持写标签（只支持 MP3 / FLAC）")

// TagPatch 描述一次修改：字段为 nil 表示不动，指向空串表示清空该字段。
type TagPatch struct {
	Title       *string
	Artist      *string
	Album       *string
	AlbumArtist *string
	Year        *string
	Genre       *string
	Comment     *string
}

// Keys 返回本次实际涉及的字段名（用于回报）。
func (p TagPatch) Keys() []string {
	out := make([]string, 0, 7)
	for _, f := range []struct {
		name string
		v    *string
	}{
		{"title", p.Title}, {"artist", p.Artist}, {"album", p.Album},
		{"albumArtist", p.AlbumArtist}, {"year", p.Year},
		{"genre", p.Genre}, {"comment", p.Comment},
	} {
		if f.v != nil {
			out = append(out, f.name)
		}
	}
	return out
}

// Empty 表示没有任何字段要改。
func (p TagPatch) Empty() bool { return len(p.Keys()) == 0 }

func valOr(p *string, fallback string) (string, bool) {
	if p == nil {
		return fallback, false
	}
	return strings.TrimSpace(*p), true
}

// ApplyTagPatch 按扩展名分派；写入走临时文件 + rename，原文件权限保留。
func ApplyTagPatch(path, ext string, p TagPatch) error {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext == "" {
		if i := strings.LastIndexByte(path, '.'); i >= 0 {
			ext = strings.ToLower(path[i:])
		}
	}
	if !strings.HasPrefix(ext, ".") && ext != "" {
		ext = "." + ext
	}
	if p.Empty() {
		return nil
	}
	switch ext {
	case ".mp3", ".ape", ".aac":
		// aac/ape 的文件里也常见 ID3v2 头，用同一套逻辑。
		return applyMP3Patch(path, p)
	case ".flac":
		return applyFLACPatch(path, p)
	}
	return ErrTagWriteUnsupported
}

// ── MP3 ─────────────────────────────────────────────

func applyMP3Patch(path string, p TagPatch) error {
	old := ReadTags(path, ".mp3")
	tag, err := readID3Frames(path)
	if err != nil {
		if !errors.Is(err, errNoID3) {
			return err
		}
		tag = &id3Tag{} // 没有标签：从空开始，audioStart=0
	}
	title, _ := valOr(p.Title, old.Title)
	artist, _ := valOr(p.Artist, old.Artist)
	album, _ := valOr(p.Album, old.Album)
	albumArtist, _ := valOr(p.AlbumArtist, old.AlbumArtist)
	year, _ := valOr(p.Year, old.Year)
	genre, _ := valOr(p.Genre, "")
	comment, _ := valOr(p.Comment, "")

	meta := ID3Meta{
		Title: title, Artist: artist, Album: album, AlbumArtist: albumArtist,
		Year: year, Genre: genre, Comment: comment,
	}
	// 封面只在「原本就有」时带上：新图会替换旧 APIC，没图则沿用旧 APIC。
	if len(old.Cover) > 0 {
		meta.Cover = old.Cover
		meta.CoverMIME = old.CoverMIME
	}

	del := map[string]bool{}
	if p.Title != nil && title == "" {
		del["TIT2"] = true
	}
	if p.Artist != nil && artist == "" {
		del["TPE1"] = true
	}
	if p.Album != nil && album == "" {
		del["TALB"] = true
	}
	if p.AlbumArtist != nil && albumArtist == "" {
		del["TPE2"] = true
	}
	if p.Year != nil && year == "" {
		del["TYER"] = true
	}
	if p.Genre != nil && genre == "" {
		del["TCON"] = true
	}
	if p.Comment != nil && comment == "" {
		del["COMM"] = true
	}
	return writeID3Merged(path, tag, meta, del)
}

// ── FLAC ────────────────────────────────────────────

func applyFLACPatch(path string, p TagPatch) error {
	upd := map[string]string{}
	for _, k := range []struct {
		key string
		v   *string
	}{
		{"TITLE", p.Title}, {"ARTIST", p.Artist}, {"ALBUM", p.Album},
		{"ALBUMARTIST", p.AlbumArtist}, {"DATE", p.Year},
		{"GENRE", p.Genre}, {"COMMENT", p.Comment},
	} {
		if k.v == nil {
			continue
		}
		// 空串 = 删除这个字段（UpdateFLACTags 里按空值处理）
		upd[k.key] = strings.TrimSpace(*k.v)
	}
	return UpdateFLACTags(path, upd)
}
