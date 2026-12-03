package music

import "testing"

func TestKuwoParse(t *testing.T) {
	raw := `{'ARTISTPIC':'','TOTAL':'3600','abslist':[{'ARTIST':'Guns N' Roses','NAME':'Don't Cry','DURATION':'210','MUSICRID':'MUSIC_123','FORMATS':'MP3128|MP3H','num':1,'nested':{'a':'b'},'web_albumpic_short':''},{'ARTIST':'周杰伦','NAME':'花海','MUSICRID':'MUSIC_474678847'}]}`
	v, err := parseKuwo(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	m := v.(map[string]any)
	list := m["abslist"].([]any)
	if len(list) != 2 {
		t.Fatalf("len=%d", len(list))
	}
	e := list[0].(map[string]any)
	if e["NAME"] != "Don't Cry" || e["ARTIST"] != "Guns N' Roses" {
		t.Fatalf("bad strings: %#v", e)
	}
}

func TestKuwoCleanUnescapesAmp(t *testing.T) {
	cases := map[string]string{
		"烟嗓船长u0026DJ佳丽": "烟嗓船长&DJ佳丽",
		"a u0026 b":     "a & b",
		"正常歌名":          "正常歌名",
	}
	for in, want := range cases {
		if got := CleanKuwoText(in); got != want {
			t.Errorf("CleanKuwoText(%q)=%q want %q", in, got, want)
		}
	}
}
