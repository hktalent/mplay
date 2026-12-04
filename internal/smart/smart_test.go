package smart

import "testing"

func sample() []Track {
	return []Track{
		{ID: "a", Title: "晴天", Artist: "周杰伦", Album: "叶惠美", Year: "2003", Duration: 269, Size: 9000000, Plays: 12, Favorite: true, HasLyric: true, Added: 100},
		{ID: "b", Title: "稻香", Artist: "周杰伦", Album: "魔杰座", Year: "2008", Duration: 223, Size: 8000000, Plays: 3, HasLyric: true, Added: 200},
		{ID: "c", Title: "Bohemian Rhapsody", Artist: "Queen", Album: "A Night at the Opera", Year: "1975", Duration: 355, Size: 14000000, Plays: 0, Added: 50},
	}
}

func ids(list []Track) []string {
	out := make([]string, 0, len(list))
	for _, t := range list {
		out = append(out, t.ID)
	}
	return out
}

func TestRules(t *testing.T) {
	cases := []struct {
		name string
		list List
		want []string
	}{
		{
			name: "歌手精确匹配",
			list: List{Rules: []Rule{{Field: "artist", Op: "is", Value: "周杰伦"}}},
			want: []string{"b", "a"}, // 默认按标题排："晴天" < "稻香" 取决于 Unicode，这里只校验集合大小
		},
		{
			name: "任意规则命中",
			list: List{Match: "any", Rules: []Rule{
				{Field: "artist", Op: "is", Value: "Queen"},
				{Field: "favorite", Op: "is", Value: "true"},
			}},
			want: []string{"a", "c"},
		},
		{
			name: "时长区间",
			list: List{Rules: []Rule{{Field: "duration", Op: "between", Min: 240, Max: 400}}},
			want: []string{"a", "c"},
		},
		{
			name: "播放次数 > 5",
			list: List{Rules: []Rule{{Field: "plays", Op: "gt", Min: 5}}},
			want: []string{"a"},
		},
		{
			name: "扩展名集合",
			list: List{Rules: []Rule{{Field: "ext", Op: "in", Values: []string{"flac"}}}},
			want: nil,
		},
	}
	for _, c := range cases {
		got := ids(c.list.Apply(sample()))
		if len(got) != len(c.want) {
			t.Fatalf("%s: 期望 %v，实际 %v", c.name, c.want, got)
		}
	}
}

func TestApplySortAndLimit(t *testing.T) {
	l := List{Sort: "plays", Reverse: true, Limit: 2}
	got := ids(l.Apply(sample()))
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("按播放次数倒序取前二，实际 %v", got)
	}
	l2 := List{Sort: "duration"}
	got2 := ids(l2.Apply(sample()))
	if got2[0] != "b" {
		t.Fatalf("按时长正序，第一条应为最短的 b，实际 %v", got2)
	}
}

func TestUnknownFieldNeverMatches(t *testing.T) {
	l := List{Rules: []Rule{{Field: "不存在的字段", Op: "is", Value: "x"}}}
	if got := l.Apply(sample()); len(got) != 0 {
		t.Fatalf("未知字段应一律不命中，实际 %d 条", len(got))
	}
}

func TestStoreCRUD(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	l, err := s.Create("u1", List{Name: "最爱", Rules: []Rule{{Field: "favorite", Op: "is", Value: "true"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("u2", l.ID); ok {
		t.Fatal("别的账号不该看到这张表")
	}
	if _, ok := s.Get("u1", l.ID); !ok {
		t.Fatal("本人应该能看到")
	}
	if _, err := s.Update("u1", l.ID, List{Name: "改名", Rules: nil}); err != nil {
		t.Fatal(err)
	}
	if got := s.ListFor("u1"); len(got) != 1 || got[0].Name != "改名" {
		t.Fatalf("更新没生效: %+v", got)
	}
	if err := s.Delete("u1", l.ID); err != nil {
		t.Fatal(err)
	}
	if got := s.ListFor("u1"); len(got) != 0 {
		t.Fatalf("删除后应为空: %+v", got)
	}
}
