package playlists

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"time"
)

func timeNow() int64 { return time.Now().Unix() }

// node 是 plist 的通用节点：<dict>/<array>/<string>/<integer>/<true|false>。
type node struct {
	kind     string // dict | array | string | integer | bool
	text     string
	children map[string]*node
	items    []*node
}

// parsePlist 从 Library.xml 里抽出两样东西：
// 曲目表（Track ID → 字段）与播放列表（名字 + 曲目 ID 顺序）。
func parsePlist(data []byte) (map[string]map[string]string, []struct {
	name string
	ids  []string
}, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }

	var root *node
	stack := []*node{}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &node{kind: t.Name.Local, children: map[string]*node{}}
			if len(stack) > 0 {
				parent := stack[len(stack)-1]
				switch parent.kind {
				case "dict":
					// dict 里先遇到 <key>，再遇到值节点：key 自己挂在 items 末尾当占位，
					// 值节点一出现就按 key 的文字装进 children。
					if t.Name.Local == "key" {
						parent.items = append(parent.items, n)
					} else if len(parent.items) > 0 {
						key := parent.items[len(parent.items)-1]
						parent.children[strings.TrimSpace(key.text)] = n
						parent.items = parent.items[:len(parent.items)-1]
					}
				case "array", "plist":
					parent.items = append(parent.items, n)
				}
			} else {
				root = n
			}
			// key 自己也是节点，但只作为文字用
			if t.Name.Local == "key" {
				n.kind = "key"
			}
			stack = append(stack, n)
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].text += string(t)
			}
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	if root == nil {
		return nil, nil, errors.New("不是有效的 plist")
	}
	// 顶层可能是 <plist><dict>…</dict></plist>，也可能直接就是 <dict>。
	var dict *node
	if root.kind == "dict" {
		dict = root
	} else if len(root.items) > 0 && root.items[0].kind == "dict" {
		dict = root.items[0]
	}
	if dict == nil {
		return nil, nil, errors.New("plist 顶层不是 dict")
	}

	tracks := map[string]map[string]string{}
	if tn := dict.children["Tracks"]; tn != nil && tn.kind == "dict" {
		for id, item := range tn.children {
			if item.kind != "dict" {
				continue
			}
			m := map[string]string{}
			for k, v := range item.children {
				if v.kind == "dict" || v.kind == "array" {
					continue
				}
				m[k] = strings.TrimSpace(v.text)
			}
			tracks[id] = m
		}
	}

	var lists []struct {
		name string
		ids  []string
	}
	if pn := dict.children["Playlists"]; pn != nil && pn.kind == "array" {
		for _, pl := range pn.items {
			if pl.kind != "dict" {
				continue
			}
			name := ""
			if v := pl.children["Name"]; v != nil {
				name = strings.TrimSpace(v.text)
			}
			var ids []string
			if items := pl.children["Playlist Items"]; items != nil && items.kind == "array" {
				for _, it := range items.items {
					if it.kind != "dict" {
						continue
					}
					if v := it.children["Track ID"]; v != nil {
						id := strings.TrimSpace(v.text)
						if id != "" {
							ids = append(ids, id)
						}
					}
				}
			}
			lists = append(lists, struct {
				name string
				ids  []string
			}{name: name, ids: ids})
		}
	}
	return tracks, lists, nil
}
