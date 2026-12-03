// flacwrite.go 写 FLAC 的 Vorbis comment（v3.4.0）。
//
// FLAC 的元数据是一串 block，音频帧紧跟在最后一个 block 后面。改注释的
// 正确做法是把整个元数据区重建、再把音频原样重写到新文件里——不能就地
// 覆盖，因为注释长度变了会把后面的 block 头冲掉。
//
// 不动的东西：STREAMINFO、封面（PICTURE）、以及用户没点名的其它注释键
// （常见的有 LYRICS、REPLAYGAIN_*、ENCODER）。
package media

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	flacMagic         = "fLaC"
	flacTypeStream    = 0
	flacTypeVorbisTag = 4
	flacTypePicture   = 6
)

type flacBlock struct {
	typ  byte
	data []byte
}

// UpdateFLACTags 修改 / 删除若干注释键。upd 的 value 为空表示删除该键。
func UpdateFLACTags(path string, upd map[string]string) error {
	if len(upd) == 0 {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	magic := make([]byte, 4)
	if _, err := io.ReadFull(f, magic); err != nil || string(magic) != flacMagic {
		return errors.New("不是有效的 FLAC 文件")
	}

	var blocks []flacBlock
	audioFrom := int64(4)
	for {
		hdr := make([]byte, 4)
		if _, err := io.ReadFull(f, hdr); err != nil {
			return fmt.Errorf("FLAC 元数据不完整: %w", err)
		}
		last := hdr[0]&0x80 != 0
		typ := hdr[0] & 0x7F
		n := int(binary.BigEndian.Uint32([]byte{0, hdr[1], hdr[2], hdr[3]}))
		if n < 0 || n > 1<<24 {
			return errors.New("FLAC 元数据块长度异常")
		}
		data := make([]byte, n)
		if n > 0 {
			if _, err := io.ReadFull(f, data); err != nil {
				return fmt.Errorf("FLAC 元数据块读取失败: %w", err)
			}
		}
		blocks = append(blocks, flacBlock{typ: typ, data: data})
		audioFrom += int64(4 + n)
		if last {
			break
		}
		if len(blocks) > 128 {
			return errors.New("FLAC 元数据块过多")
		}
	}
	if audioFrom > st.Size() {
		return errors.New("FLAC 文件被截断")
	}

	// 找到 vorbis comment（可能有多个：只改第一个，多余的保持不动）
	idx := -1
	for i, b := range blocks {
		if b.typ == flacTypeVorbisTag {
			idx = i
			break
		}
	}
	var vc vorbisComment
	if idx >= 0 {
		parsed, perr := parseVorbisComment(blocks[idx].data)
		if perr != nil {
			return perr
		}
		vc = *parsed
	} else {
		vc.Vendor = "mplay"
	}
	for k, v := range upd {
		vc.set(k, v)
	}
	block := flacBlock{typ: flacTypeVorbisTag, data: vc.build()}
	if idx >= 0 {
		blocks[idx] = block
	} else {
		// 没有注释块：插在 STREAMINFO 之后（规范要求 STREAMINFO 必须第一个）
		pos := 1
		if len(blocks) == 0 {
			pos = 0
		}
		blocks = append(blocks, flacBlock{})
		copy(blocks[pos+1:], blocks[pos:])
		blocks[pos] = block
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".flacw-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() {
		if name != "" {
			os.Remove(name)
		}
	}()
	if _, err := tmp.WriteString(flacMagic); err != nil {
		tmp.Close()
		return err
	}
	for i, b := range blocks {
		hdr := make([]byte, 4)
		if i == len(blocks)-1 {
			hdr[0] = 0x80 | (b.typ & 0x7F)
		} else {
			hdr[0] = b.typ & 0x7F
		}
		hdr[1] = byte(len(b.data) >> 16)
		hdr[2] = byte(len(b.data) >> 8)
		hdr[3] = byte(len(b.data))
		if _, err := tmp.Write(hdr); err != nil {
			tmp.Close()
			return err
		}
		if _, err := tmp.Write(b.data); err != nil {
			tmp.Close()
			return err
		}
	}
	if _, err := f.Seek(audioFrom, io.SeekStart); err != nil {
		tmp.Close()
		return err
	}
	if _, err := io.Copy(tmp, f); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(name, st.Mode().Perm())
	if err := os.Rename(name, path); err != nil {
		return err
	}
	name = ""
	return nil
}

// vorbisComment 是 Vorbis comment 的可编辑形式。
type vorbisComment struct {
	Vendor  string
	Entries []string // 每项 "KEY=value"，保持原始顺序
}

func parseVorbisComment(b []byte) (*vorbisComment, error) {
	if len(b) < 8 {
		return nil, errors.New("Vorbis 注释块太短")
	}
	vlen := int(binary.LittleEndian.Uint32(b[0:4]))
	if vlen < 0 || 4+vlen+4 > len(b) {
		return nil, errors.New("Vorbis 注释块损坏")
	}
	vc := &vorbisComment{Vendor: string(b[4 : 4+vlen])}
	p := 4 + vlen
	count := int(binary.LittleEndian.Uint32(b[p : p+4]))
	p += 4
	for i := 0; i < count; i++ {
		if p+4 > len(b) {
			return nil, errors.New("Vorbis 注释条目损坏")
		}
		n := int(binary.LittleEndian.Uint32(b[p : p+4]))
		p += 4
		if n < 0 || p+n > len(b) {
			return nil, errors.New("Vorbis 注释条目损坏")
		}
		vc.Entries = append(vc.Entries, string(b[p:p+n]))
		p += n
	}
	return vc, nil
}

func (vc *vorbisComment) build() []byte {
	var buf []byte
	putLE32 := func(v int) {
		buf = append(buf, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
	}
	putLE32(len(vc.Vendor))
	buf = append(buf, vc.Vendor...)
	putLE32(len(vc.Entries))
	for _, e := range vc.Entries {
		putLE32(len(e))
		buf = append(buf, e...)
	}
	return buf
}

func keyOf(entry string) string {
	i := strings.IndexByte(entry, '=')
	if i < 0 {
		return ""
	}
	return strings.ToUpper(strings.TrimSpace(entry[:i]))
}

// set 改一个键：value 为空则删除；已存在则就地替换（保留位置），否则追加。
func (vc *vorbisComment) set(key, value string) {
	k := strings.ToUpper(strings.TrimSpace(key))
	if k == "" {
		return
	}
	value = strings.Join(strings.Split(value, "\n"), " ")
	kept := vc.Entries[:0]
	replaced := false
	for _, e := range vc.Entries {
		if keyOf(e) == k {
			if value == "" || replaced {
				continue // 清空时全删；多值键只保留第一条
			}
			kept = append(kept, k+"="+value)
			replaced = true
			continue
		}
		kept = append(kept, e)
	}
	vc.Entries = kept
	if value != "" && !replaced {
		vc.Entries = append(vc.Entries, k+"="+value)
	}
}

// ReadFLACTags 读 Vorbis 注释（调试与「先读后改」兜底用）。
func ReadFLACTags(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	magic := make([]byte, 4)
	if _, err := io.ReadFull(f, magic); err != nil || string(magic) != flacMagic {
		return nil, errors.New("不是有效的 FLAC 文件")
	}
	out := map[string]string{}
	for {
		hdr := make([]byte, 4)
		if _, err := io.ReadFull(f, hdr); err != nil {
			return out, nil
		}
		last := hdr[0]&0x80 != 0
		typ := hdr[0] & 0x7F
		n := int(binary.BigEndian.Uint32([]byte{0, hdr[1], hdr[2], hdr[3]}))
		data := make([]byte, n)
		if n > 0 {
			if _, err := io.ReadFull(f, data); err != nil {
				return out, nil
			}
		}
		if typ == flacTypeVorbisTag {
			if vc, err := parseVorbisComment(data); err == nil {
				for _, e := range vc.Entries {
					if i := strings.IndexByte(e, '='); i > 0 {
						out[strings.ToUpper(e[:i])] = e[i+1:]
					}
				}
			}
			return out, nil
		}
		if last {
			return out, nil
		}
	}
}
