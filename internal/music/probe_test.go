package music

import "testing"

func TestIsKuwoClientPrompt(t *testing.T) {
	if !isKuwoClientPrompt(audioMeta{Total: 181521}) {
		t.Fatal("固定长度应判定为提示音")
	}
	if !isKuwoClientPrompt(audioMeta{ETag: `"43fe5f6460e49afdf0bc2340012fe7b5"`}) {
		t.Fatal("固定 ETag 应判定为提示音")
	}
	if isKuwoClientPrompt(audioMeta{Total: 3841924, ETag: `"x"`}) {
		t.Fatal("整首歌不应误判")
	}
}

func TestNormTitle(t *testing.T) {
	cases := map[string]string{
		"  晴天 (Live) ": "晴天live",
		"《告白气球》":       "告白气球",
		"Hello，World！": "helloworld",
	}
	for in, want := range cases {
		if got := normTitle(in); got != want {
			t.Fatalf("normTitle(%q)=%q want %q", in, got, want)
		}
	}
}
