package music

import "testing"

func TestKuwoSecret(t *testing.T) {
	// 固定 d=12345678，与 Node 版前端算法逐字对齐。
	got := kuwoSecret(
		"Hm_Iuvt_cdb524f42f23cer9b268564v7y735ewrq2324",
		"p8mHRFNtprrs5k2W8FKbs3Ej2BsKPj3P",
		12345678,
	)
	want := "5368e6ea4361265fae57d2e27ed1837a3089bab544c9d96d3bc208d2d6ec56dc00bc614e"
	if got != want {
		t.Fatalf("secret = %s, want %s", got, want)
	}
}

func TestJsParseIntAndNumberString(t *testing.T) {
	if got := jsNumberString(jsParseInt("8721442876")); got != "8721442876" {
		t.Fatalf("small number = %q", got)
	}
	// 前端在超过 2^53 后先丢精度，再以科学计数法参与下一轮 parseInt。
	if got := jsNumberString(jsParseInt("1711811695991009912345678901234567890")); got != "1.71181169599101e+36" {
		t.Fatalf("large number = %q", got)
	}
	if got := jsParseInt("59910099e+102"); got != 59910099 {
		t.Fatalf("parseInt exponent = %v", got)
	}
}
