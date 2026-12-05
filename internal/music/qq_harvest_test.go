package music

import "testing"

func TestQQSplitArtists(t *testing.T) {
	cases := map[string][]string{
		"周杰伦":               {"周杰伦"},
		"周深/薛之谦/刘宇宁":        {"周深", "薛之谦", "刘宇宁"},
		"Simon & Garfunkel": {"Simon", "Garfunkel"},
		"A feat. B":         {"A", "B"},
		"五月天、告五人":           {"五月天", "告五人"},
		"  ":                nil,
	}
	for in, want := range cases {
		got := qqSplitArtists(in)
		if len(got) != len(want) {
			t.Errorf("split(%q)=%v want %v", in, got, want)
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("split(%q)=%v want %v", in, got, want)
				break
			}
		}
	}
}

func TestAddQQSongAddsTitleAndArtists(t *testing.T) {
	c := &keywordCollector{seen: map[string]bool{}, max: 10}
	addQQSong(c, "qq-toplist", "晴天", "周杰伦")
	addQQSong(c, "qq-toplist", "晴天", "周杰伦")
	addQQSong(c, "qq-toplist", "后来的我们", "五月天/告五人")
	if len(c.list) != 5 {
		t.Fatalf("got %+v", c.list)
	}
	want := []string{"晴天", "周杰伦", "后来的我们", "五月天", "告五人"}
	for i, w := range want {
		if i >= len(c.list) || c.list[i].Text != w {
			t.Fatalf("index %d got %+v want %v", i, c.list, want)
		}
	}
}
