package music

import "testing"

func TestSongKeyDedup(t *testing.T) {
	cases := [][2]string{
		{"晴天", "周杰伦"},
		{"晴天 (Live)", "周杰伦"},
		{"《晴天》", "周杰伦"},
		{"晴天", "周杰伦 / 杨瑞代"},
	}
	want := songKey(cases[0][0], cases[0][1])
	for _, c := range cases[1:] {
		if got := songKey(c[0], c[1]); got != want {
			t.Errorf("songKey(%q,%q)=%q, want %q", c[0], c[1], got, want)
		}
	}
	if songKey("晴天", "孙燕姿") == want {
		t.Errorf("different artists must not collide")
	}
}

func TestMergeChartTracksDedupAndInterleave(t *testing.T) {
	a := []ChartTrack{{Title: "A", Artist: "x"}, {Title: "B", Artist: "x"}, {Title: "C", Artist: "x"}}
	b := []ChartTrack{{Title: "B", Artist: "x"}, {Title: "D", Artist: "y"}, {Title: "E", Artist: "z"}}
	c := []ChartTrack{{Title: "A (Live)", Artist: "x"}, {Title: "F", Artist: "w"}}
	out := mergeChartTracks([][]ChartTrack{a, b, c}, 10)
	got := make([]string, 0, len(out))
	for _, tr := range out {
		got = append(got, tr.Title)
	}
	want := []string{"A", "B", "D", "F", "C", "E"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
		if out[i].Rank != i+1 {
			t.Errorf("rank[%d]=%d", i, out[i].Rank)
		}
	}
}
