// id3write.go 给「从在线音源下载下来的音频」写回标签（v2.0.0）。
//
// 为什么自己写：下载到的 mp3 常常只有「标题/歌手」两个标签甚至完全没有，
// 专辑、封面、来源都丢了；用户要的是「完整歌曲信息进库」，所以在落盘后
// 直接补一个 ID3v2.3 头（兼容性最好，所有播放器都认）。
//
// 只支持 ID3v2.3 + UTF-16LE（中文必需），不写 v2.4：v2.3 的帧长是普通
// 32 位大端，比 v2.4 的 syncsafe 更宽容，老播放器也不会读错。
package media

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"
)

// ID3Meta 是要写进文件的信息。空字段会被跳过（不覆盖成空标签）。
type ID3Meta struct {
	Title       string
	Artist      string
	Album       string
	AlbumArtist string
	Year        string
	Genre       string
	Comment     string
	Cover       []byte
	CoverMIME   string
	// Extra 写进 TXXX 帧，例如 KUWO_RID / KUWO_URL：既保留来源，也方便以后回溯。
	Extra map[string]string
}

// WriteMP3Tags 把 meta 写成文件开头的 ID3v2.3 标签，原有标签会被替换。
// 文件其余字节原样保留（音频帧一个不动），写入走临时文件 + rename。
func WriteMP3Tags(path string, meta ID3Meta) error {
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
	head := make([]byte, 10)
	if n, _ := io.ReadFull(f, head); n == 10 && string(head[0:3]) == "ID3" {
		audioStart = 10 + int64(syncsafe(head[6:10]))
		if head[5]&0x10 != 0 { // footer present
			audioStart += 10
		}
		if audioStart > st.Size() {
			audioStart = 0
		}
	}

	tag := buildID3v23(meta)

	tmp, err := os.CreateTemp(filepath.Dir(path), ".id3-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		if tmpName != "" {
			os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(tag); err != nil {
		tmp.Close()
		return err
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
	if err := os.Chmod(tmpName, st.Mode().Perm()); err != nil {
		// 权限设不上不该让下载失败：文件内容已经对了。
		_ = err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	tmpName = ""
	return nil
}

func buildID3v23(m ID3Meta) []byte {
	var frames bytes.Buffer
	add := func(id string, payload []byte) {
		if len(payload) == 0 {
			return
		}
		frames.WriteString(id)
		var sz [4]byte
		binary.BigEndian.PutUint32(sz[:], uint32(len(payload)))
		frames.Write(sz[:])
		frames.Write([]byte{0, 0}) // flags
		frames.Write(payload)
	}
	add("TIT2", id3TextPayload(m.Title))
	add("TPE1", id3TextPayload(m.Artist))
	add("TALB", id3TextPayload(m.Album))
	add("TPE2", id3TextPayload(m.AlbumArtist))
	add("TCON", id3TextPayload(m.Genre))
	if len(m.Year) >= 4 {
		add("TYER", id3TextPayload(m.Year[:4]))
	}
	if m.Comment != "" {
		// COMM：编码 + 语言(eng) + 短描述(空) + 正文
		p := []byte{0x01, 'e', 'n', 'g', 0}
		p = append(p, utf16Payload(m.Comment)...)
		add("COMM", p)
	}
	if len(m.Cover) > 0 {
		mime := strings.TrimSpace(m.CoverMIME)
		if mime == "" {
			mime = "image/jpeg"
		}
		// APIC：编码(latin1) + MIME + \0 + 图片类型(3=封面) + 描述(空) + 数据
		p := append([]byte{0x00}, []byte(mime)...)
		p = append(p, 0x00, 0x03, 0x00)
		p = append(p, m.Cover...)
		add("APIC", p)
	}
	if len(m.Extra) > 0 {
		for k, v := range m.Extra {
			if strings.TrimSpace(v) == "" {
				continue
			}
			// TXXX：编码 + 描述 + 0 + 值（都用 UTF-16）
			p := []byte{0x01}
			p = append(p, utf16Payload(strings.ToUpper(k))...)
			p = append(p, 0x00, 0x00)
			p = append(p, utf16Payload(v)...)
			add("TXXX", p)
		}
	}

	body := frames.Bytes()
	out := make([]byte, 0, 10+len(body))
	out = append(out, 'I', 'D', '3', 0x03, 0x00, 0x00)
	size := len(body)
	out = append(out,
		byte((size>>21)&0x7F), byte((size>>14)&0x7F),
		byte((size>>7)&0x7F), byte(size&0x7F))
	out = append(out, body...)
	return out
}

func id3TextPayload(s string) []byte {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return append([]byte{0x01}, utf16Payload(s)...)
}

// utf16Payload 输出 BOM(FFFE) + UTF-16LE，中文与 emoji 都能正确显示。
func utf16Payload(s string) []byte {
	units := utf16.Encode([]rune(s))
	b := make([]byte, 2+len(units)*2)
	b[0], b[1] = 0xFF, 0xFE
	for i, u := range units {
		binary.LittleEndian.PutUint16(b[2+i*2:], u)
	}
	return b
}

// SniffAudio 粗略判断下载到的字节是不是音频，避免把 HTML 错误页当 mp3 入库。
func SniffAudio(head []byte) bool {
	if len(head) >= 3 && string(head[0:3]) == "ID3" {
		return true
	}
	// MPEG 音频帧同步：11 个 1 位；跳过可能存在的 ID3v1 之外的杂字节不现实，
	// 这里只要求前 4 字节里出现同步字（很多 mp3 第 1 帧并不在 0 偏移）。
	for i := 0; i+1 < len(head) && i < 1024; i++ {
		if head[i] == 0xFF && head[i+1]&0xE0 == 0xE0 {
			return true
		}
	}
	return false
}

// humanSize 只是给错误日志用的简短描述。
func humanSize(n int64) string { return fmt.Sprintf("%.1fMB", float64(n)/(1<<20)) }
