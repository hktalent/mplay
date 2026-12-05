package music

import (
	"strings"
	"testing"
)

func TestKuwoRelword(t *testing.T) {
	if got := kuwoRelword("周杰伦"); got != "周杰伦" {
		t.Fatalf("plain word: %q", got)
	}
	raw := "RELWORD=周深\r\nSNUM=28333400\r\nRNUM=1000\r\nTYPE=0"
	if got := kuwoRelword(raw); got != "周深" {
		t.Fatalf("relword: %q", got)
	}
	if got := kuwoRelword(""); got != "" {
		t.Fatalf("empty: %q", got)
	}
}

func TestCleanHarvestKeyword(t *testing.T) {
	cases := map[string]string{
		"  周杰伦  ":               "周杰伦",
		"周杰伦全部歌曲":               "周杰伦",
		"晴天 &amp; 雨天":           "晴天 & 雨天",
		"榜单":                    "榜单",
		"排行榜":                   "",
		"歌单":                    "",
		"RELWORD=周深":            "",
		strings.Repeat("长", 30): "",
	}
	for in, want := range cases {
		if got := cleanHarvestKeyword(in); got != want {
			t.Errorf("clean(%q)=%q want %q", in, got, want)
		}
	}
}

func TestParseGequbaoHotHTML(t *testing.T) {
	body := `<div class="rank">
		<a href="/s/%E5%91%A8%E6%9D%B0%E4%BC%A6">周杰伦</a>
		<a href="/s/晴天">晴天</a>
		<a href="/search/%E7%A8%BB%E9%A6%99">稻香</a>
		<a href="/music/123" title="七里香 - 周杰伦">七里香 - 周杰伦</a>
		<a href="/s/排行榜">排行榜</a>
	</div>`
	got := parseGequbaoHotHTML(body)
	want := []string{"周杰伦", "晴天", "稻香"}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

func TestParseGequbaoMusicHTML(t *testing.T) {
	body := `<a href="/music/67224589" class="song" title="慌啥子嘛 (赵本山版) - 赵本山">...</a>
	<a href="/music/67224589" class="download" title="下载/播放">下载</a>
	<a href="/music/66268996" class="song" title="海屿你 (求你别离开我) - 马也_crabbit - 小怡ya">...</a>
	<a href="/music/66268996" class="download" title="下载/播放">下载</a>`
	got := parseGequbaoMusicHTML(body)
	want := []string{"慌啥子嘛 (赵本山版)", "海屿你 (求你别离开我)"}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

func TestParseGequbaoSearchHTML(t *testing.T) {
	body := `<a href="https://www.gequbao.com/s/%E6%97%97%E5%B8%9C%E4%B8%8A%E7%9A%84%E4%B8%AD%E5%9B%BD" class="tag-pill">旗帜上的中国</a>
	<a href="/s/%E6%85%8C%E5%95%A5%E5%AD%90%E5%98%9B%20%E8%B5%B5%E6%9C%AC%E5%B1%B1" class="tag-pill">慌啥子嘛 赵本山</a>
	<a href="/s/%E6%97%97%E5%B8%9C%E4%B8%8A%E7%9A%84%E4%B8%AD%E5%9B%BD" class="tag-pill">重复</a>
	<a href="/s/搜索" class="button">搜索</a>`
	got := parseGequbaoSearchHTML(body)
	want := []string{"旗帜上的中国", "慌啥子嘛 赵本山"}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

func TestParseGequbaoMaxPage(t *testing.T) {
	if got := parseGequbaoMaxPage(`<input max="5"><b>1</b> / 5`); got != 5 {
		t.Fatalf("max attr: %d", got)
	}
	if got := parseGequbaoMaxPage(`<b>1</b> / 50`); got != 50 {
		t.Fatalf("page count: %d", got)
	}
	if got := parseGequbaoMaxPage(`<div>no pagination</div>`); got != 1 {
		t.Fatalf("default: %d", got)
	}
}

func TestKeywordCollectorDedupAndCap(t *testing.T) {
	c := &keywordCollector{seen: map[string]bool{}, max: 3}
	c.add("周杰伦", "a")
	c.add("周杰伦 ", "b")
	c.add("晴天", "a")
	c.add("稻香", "a")
	c.add("七里香", "a")
	if len(c.list) != 3 {
		t.Fatalf("cap failed: %+v", c.list)
	}
	if c.list[0].Text != "周杰伦" || c.list[0].Source != "a" {
		t.Fatalf("dedupe failed: %+v", c.list)
	}
}
