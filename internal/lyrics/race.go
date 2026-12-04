// race.go 是「多源歌词并发、先到先得」的调度（v3.4.6）。
//
// 为什么改成并发：酷狗 / 网易云 / 歌曲宝 各自都要 1~3 秒，串行等待会把
// 补歌词拖到十几秒；三个源只要一个给出合格歌词就够了，其它请求应当立刻取消。
// 每个源内部仍然做「歌名 + 艺人 + 时长」校验，先到的不代表是错的。
package lyrics

import "context"

// bestRemoteConcurrent 并发查询所有已启用的歌词源，第一个合格结果胜出。
// 返回值第二项表示「有源明确判定为纯音乐」，供上层决定是否落 instrument 标记。
func (c *Client) bestRemoteConcurrent(ctx context.Context, variants []Variant, album string, duration float64) (*Match, bool) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	type outcome struct {
		m    *Match
		inst bool
	}
	ch := make(chan outcome, 3)
	sources := 0
	launch := func(fn func(context.Context) *Match) {
		sources++
		go func() {
			m := fn(ctx)
			select {
			case ch <- outcome{m: m, inst: m != nil && m.Instrumental}:
			case <-ctx.Done():
			}
		}()
	}
	if c.Kugou {
		launch(func(ctx context.Context) *Match { return c.bestKugou(ctx, variants, album, duration) })
	}
	if c.Netease {
		launch(func(ctx context.Context) *Match { return c.bestNetease(ctx, variants, album, duration) })
	}
	if c.Gequbao {
		launch(func(ctx context.Context) *Match { return c.bestGequbao(ctx, variants, album, duration) })
	}
	if sources == 0 {
		return nil, false
	}

	anyInstrumental := false
	for i := 0; i < sources; i++ {
		select {
		case r := <-ch:
			if r.m != nil && !r.inst {
				return r.m, false // 取消其它仍在跑的源
			}
			if r.inst {
				anyInstrumental = true
			}
		case <-ctx.Done():
			return nil, anyInstrumental
		}
	}
	return nil, anyInstrumental
}
