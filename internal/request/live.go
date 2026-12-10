package request

import (
	"context"
	"time"

	"github.com/inari111/hcq/internal/hc"
)

// LabelKey は子の terminal を依頼に紐づける hc のラベル（hc run --label hcq.req=<id>）
const LabelKey = "hcq.req"

// StaleAfter は working のまま生きている子が無く、この時間更新が無い依頼に「要確認」を付ける
const StaleAfter = 2 * time.Hour

// 表示上の状態。記録された状態（working など）に重ねて決める
const (
	ViewYourTurn = "your-turn" // 紐づいたキューの項目に、ユーザーの番のものがある
	ViewStale    = "stale"     // working なのに生きている子が無く、StaleAfter 以上更新が無い
	// ViewNoUnanswered は、waiting なのに紐づいた未回答の項目が無いこと。ユーザーはキューから判断を送れない
	ViewNoUnanswered = "no-unanswered"
)

// ViewInput は表示上の状態を決める材料
type ViewInput struct {
	Children []hc.Terminal // その依頼の子（hc で動く org は hc から、Rex で動く org は Rex から読んだもの）
	HCOK     bool          // 子を読めたか（hc か Rex から）。読めなければ「要確認」を付けない
	UserTurn int           // 紐づいたキューの項目のうち、ユーザーの番のものの数（数えるのは呼ぶ側）
	// Unanswered は紐づいたキューの項目のうち、未回答のものの数（数えるのは呼ぶ側）
	Unanswered int
	Now        time.Time
}

// View は表示上の状態を返す。ViewYourTurn / ViewNoUnanswered / ViewStale か、記録された状態そのもの
//
//   - done / dropped はそのまま
//   - ユーザーの番の項目があれば ViewYourTurn
//   - waiting で、未回答の項目が無ければ ViewNoUnanswered
//   - working で、hc から読めて、生きている子が無く、StaleAfter 以上更新が無ければ ViewStale
func View(r Request, in ViewInput) string {
	if !r.Active() {
		return r.State
	}
	if in.UserTurn > 0 {
		return ViewYourTurn
	}
	if r.State == StateWaiting && in.Unanswered == 0 {
		return ViewNoUnanswered
	}
	if r.State == StateWorking && in.HCOK && in.Now.Sub(r.UpdatedAt) >= StaleAfter {
		live := false
		for _, c := range in.Children {
			if c.Live() {
				live = true
				break
			}
		}
		if !live {
			return ViewStale
		}
	}
	return r.State
}

// ViewLabel は表示上の状態を画面に出す語にする
func ViewLabel(v string) string {
	switch v {
	case ViewYourTurn:
		return "あなたの番"
	case ViewStale:
		return "要確認"
	case ViewNoUnanswered:
		return "未回答なし"
	case StateWorking:
		return "作業中"
	case StateWaiting:
		return "ユーザー待ち"
	case StateDone:
		return "完了"
	case StateDropped:
		return "取り下げ"
	}
	return v
}

// Children は依頼の子。hc で動く org は hc から（LoadChildren）、Rex で動く org は Rex から（LoadRexChildren）読む
type Children struct {
	ByRequest map[string][]hc.Terminal // 依頼の id ごとの子（終わった子も含む）。生きている子には Title と StatusMS が入る
	// Unlinked はどの依頼にも紐づかない、生きている子。hc で動く org では、org のラベルは付いているが、hcq.req のラベルが無いか、
	// その値に当たる依頼が無いもの。Rex で動く org では、Claude Code が動いているタブのうち、どの依頼の記録にも無く、司令塔でもないもの
	Unlinked []hc.Terminal
	Err      error // hc か Rex から読めなかったときの理由。nil なら読めた
}

// OK は hc か Rex から読めたかを返す
func (c Children) OK() bool { return c.Err == nil }

// LoadChildren は終わっていない依頼ごとの子と、どの依頼にも紐づかない子を hc から読む
//
//   - 依頼ごとに hc ls --all --label hcq.req=<id> --label org=<org> を 1 回（id は org の中でしか一意でない）。
//     そのうち生きている子は hc get で title を読む（終わった子には読まない。失敗したら title は空）
//   - hc ls --label org=<org> を 1 回。上で見つからなかった子だけ hc get でラベルを確かめ、
//     hcq.req が無いものと、その値が reqs のどの依頼にも当たらないもの（id の打ち間違いなど）を Unlinked にする。
//     済んだ依頼の子は Unlinked に出さないので、reqs には済んだものも含めて org の依頼を全部渡す
//
// hc が無い・失敗したときは Err に理由を入れて返す。依頼の一覧は呼ぶ側で出し続ける
func LoadChildren(ctx context.Context, c hc.Client, org string, reqs []Request) Children {
	out := Children{ByRequest: map[string][]hc.Terminal{}}
	known := map[string]bool{}
	ids := map[string]bool{}
	for _, r := range reqs {
		ids[r.ID] = true
		if !r.Active() {
			continue
		}
		// 依頼の id は org ごとの連番なので、別の org に同じ id がある。org のラベルでも絞る（hc の --label は AND）
		ts, err := c.List(ctx, hc.ListOptions{All: true, Labels: map[string]string{LabelKey: r.ID, "org": org}})
		if err != nil {
			out.Err = err
			return out
		}
		for i, t := range ts {
			known[t.Address] = true
			// title と status_ms（タイムラインに出す、今の状態になった時刻）は hc get でしか取れない。
			// 生きている子だけ読む。失敗したら空になるだけ
			if t.Live() {
				if g, err := c.Get(ctx, t.Address); err == nil {
					ts[i].Title, ts[i].StatusMS = g.Title, g.StatusMS
				}
			}
		}
		out.ByRequest[r.ID] = ts
	}
	ts, err := c.List(ctx, hc.ListOptions{Labels: map[string]string{"org": org}})
	if err != nil {
		out.Err = err
		return out
	}
	for _, t := range ts {
		if known[t.Address] {
			continue
		}
		g, err := c.Get(ctx, t.Address)
		if err != nil {
			// ラベルが分からないので、紐づかない子として出す（気づけるほうに倒す）
			out.Unlinked = append(out.Unlinked, t)
			continue
		}
		// ラベルの無い子は値が空で、空の id の依頼は無いので、ここで一緒に拾う
		if !ids[g.Labels[LabelKey]] {
			out.Unlinked = append(out.Unlinked, g)
		}
	}
	return out
}
