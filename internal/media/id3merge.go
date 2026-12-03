// id3merge.go 在写标签时「只换点名的帧」（v3.4.0）。
//
// 场景：用户批量把 200 首歌的专辑名改掉。如果像老路径那样整段重建标签，
// 那些文件里内嵌的歌词（USLT / SYLT）、作曲、封面就全没了。这里先解析原有
// 帧，把用户没点到的帧原样搬回去，再写回文件头（音频帧一个字节不动）。
package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var errNoID3 = errors.New("文件没有 ID3v2 标签")

type id3Frame struct {
	ID    string
	Flags uint16
	Data  []byte
}

type id3Tag struct {
	frames     []id3Frame
	audioStart int64 // 第一个音频字节的位置（旧标签总长）
}

func isFrameID(s string) bool {
	if len(s) != 4 {
		return false
	}
	for i := 0; i < 4; i++ {
		c := s[i]
		if !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// readID3Frames 读出开头 ID3v2 标签的全部帧。
func readID3Frames(path string) (*id3Tag, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	head := make([]byte, 10)
	if _, err := io.ReadFull(f, head); err != nil {
		return nil, errNoID3
	}
	if string(head[0:3]) != "ID3" {
		return nil, errNoID3
	}
	ver := head[3]
	flags := head[5]
	size := int64(syncsafe4(head[6:10]))
	total := int64(10) + size
	if flags&0x10 != 0 { // footer
		total += 10
	}
	if total > st.Size() || size <= 0 {
		return nil, errNoID3
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(f, body); err != nil {
		return nil, errNoID3
	}
	tag := &id3Tag{audioStart: total}
	p := 0
	for p+10 <= len(body) {
		id := string(body[p : p+4])
		if id == "\x00\x00\x00\x00" { // 进入 padding
			break
		}
		if !isFrameID(id) {
			break
		}
		var fsize int64
		if ver >= 4 {
			fsize = int64(syncsafe4(body[p+4 : p+8]))
		} else {
			fsize = int64(binary.BigEndian.Uint32(body[p+4 : p+8]))
		}
		fFlags := binary.BigEndian.Uint16(body[p+8 : p+10])
		start := p + 10
		if fsize < 0 || start+int(fsize) > len(body) {
			break
		}
		// 带压缩/加密标志的帧不搬：原样搬会写出一个读不了的文件，
		// 宁可丢这一帧也不要毁掉整个标签。
		if fFlags&0x00C0 == 0 && fFlags&0x0040 == 0 {
			tag.frames = append(tag.frames, id3Frame{ID: id, Flags: fFlags, Data: body[start : start+int(fsize)]})
		}
		p = start + int(fsize)
	}
	return tag, nil
}

func syncsafe4(b []byte) int {
	if len(b) < 4 {
		return 0
	}
	return int(b[0]&0x7F)<<21 | int(b[1]&0x7F)<<14 | int(b[2]&0x7F)<<7 | int(b[3]&0x7F)
}

// dropTXXX 删掉描述等于 keys 里的 TXXX 帧（改流派/风格这类自定义键用）。
func (t *id3Tag) dropTXXX(keys []string) {
	if t == nil || len(keys) == 0 {
		return
	}
	up := make(map[string]bool, len(keys))
	for _, k := range keys {
		up[strings.ToUpper(k)] = true
	}
	kept := t.frames[:0]
	for _, fr := range t.frames {
		if fr.ID == "TXXX" {
			desc := txxxDesc(fr.Data)
			if up[strings.ToUpper(desc)] {
				continue
			}
		}
		kept = append(kept, fr)
	}
	t.frames = kept
}

// txxxDesc 取 TXXX 帧里的「描述」部分（编码字节 + 描述 + 0）。
func txxxDesc(data []byte) string {
	if len(data) < 2 {
		return ""
	}
	switch data[0] {
	case 0x00, 0x03:
		if i := bytes.IndexByte(data[1:], 0); i >= 0 {
			return string(data[1 : 1+i])
		}
	case 0x01, 0x02:
		// UTF-16：以 0x00 0x00 结尾（不允许从代理对中间切）
		for i := 1; i+1 < len(data); i++ {
			if data[i] == 0 && data[i+1] == 0 {
				return utf16ToString(data[1:i], data[0] == 0x02)
			}
		}
	}
	return ""
}

// writeID3Merged 用 meta 的帧覆盖旧帧，其余旧帧原样保留。
func writeID3Merged(path string, old *id3Tag, meta ID3Meta, del map[string]bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	audioStart := int64(0)
	if old != nil {
		audioStart = old.audioStart
	}
	if audioStart > st.Size() {
		audioStart = 0
	}

	// 1) 新帧（由 meta 生成）
	fresh := buildID3v23(meta)
	var newFrames []id3Frame
	body := fresh[10:]
	for p := 0; p+10 <= len(body); {
		id := string(body[p : p+4])
		if !isFrameID(id) {
			break
		}
		size := int(binary.BigEndian.Uint32(body[p+4 : p+8]))
		if p+10+size > len(body) {
			break
		}
		newFrames = append(newFrames, id3Frame{ID: id, Data: body[p+10 : p+10+size]})
		p += 10 + size
	}

	// 2) 旧帧：被 meta 覆盖的、被点名删除的，都跳过
	over := map[string]bool{}
	for _, fr := range newFrames {
		over[fr.ID] = true
	}
	var oldFrames []id3Frame
	if old != nil {
		oldFrames = old.frames
	}
	kept := make([]id3Frame, 0, len(oldFrames)+len(newFrames))
	{
		for _, fr := range oldFrames {
			if del[fr.ID] || over[fr.ID] {
				continue
			}
			kept = append(kept, fr)
		}
	}
	all := append(kept, newFrames...)

	// 3) 序列化（不加 padding：省空间；ID3v2.3 允许没有 padding）
	var buf bytes.Buffer
	for _, fr := range all {
		buf.WriteString(fr.ID)
		var sz [4]byte
		binary.BigEndian.PutUint32(sz[:], uint32(len(fr.Data)))
		buf.Write(sz[:])
		buf.WriteString("\x00\x00")
		buf.Write(fr.Data)
	}
	size := buf.Len()
	out := make([]byte, 0, 10+size)
	out = append(out, 'I', 'D', '3', 0x03, 0x00, 0x00,
		byte((size>>21)&0x7F), byte((size>>14)&0x7F), byte((size>>7)&0x7F), byte(size&0x7F))
	out = append(out, buf.Bytes()...)

	tmp, err := os.CreateTemp(filepath.Dir(path), ".id3w-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() {
		if name != "" {
			os.Remove(name)
		}
	}()
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return fmt.Errorf("写标签失败: %w", err)
	}
	if _, err := f.Seek(audioStart, io.SeekStart); err != nil {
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
