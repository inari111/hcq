// Package overview は、TUI とブラウザが進行中の依頼とプランを出すための入口をまとめる。
// キュー（queue）・依頼（request）・プラン（plan）・hc の読み取り（hc）・Rex の読み取り（rex）をつなぐ
package overview

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sort"
	"time"

	"github.com/inari111/hcq/internal/agents"
	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/plan"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
	"github.com/inari111/hcq/internal/rex"
)

// Source は進行中とプランの出どころ。main で作って tui.Run と web.ListenAndServe に渡す
type Source struct {
	Queues *queue.Registry
	Plans  *plan.Scanner // nil ならプランは出さない（--dir のとき）
	HC     hc.Client     // hc で動く org の子の状態を読む。nil なら読まない（子の欄は「hc から読めない」）
	// Rex は Rex で動く org（<Root>/<org>/rex がある org）の子の状態を読む。そうした org では hc を呼ばない。
	// nil なら読まない（子の欄は「Rex から読めない」）。TUI では、エージェントの区画（Agents）と同じものを分け合う
	Rex    *rex.Reader
	Sender request.Sender   // 依頼を閉じたことを司令塔に知らせる（deliver.HC）
	Now    func() time.Time // 「要確認」の判定に使う。nil なら time.Now
	Agents *agents.Loader   // hc の terminal の木（TUI のエージェントの区画）。nil なら区画を出さない
}

// ErrNoHC は HC が設定されていないことを表す
var ErrNoHC = errors.New("hc が設定されていない")

// 子を読んだ先（RequestView.ChildrenFrom）
const (
	ChildrenFromHC  = "hc"  // hc で動く org。hc のラベル hcq.req で紐づいた子を hc から読む
	ChildrenFromRex = "rex" // Rex で動く org。依頼の記録の子の一覧（hcq req child）の子を Rex から読む
)

func (s *Source) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Requests は org の依頼の Store を返す。requests ディレクトリが無ければ queue.ErrNoRequests
func (s *Source) Requests(org string) (*request.Store, error) {
	dir, err := s.Queues.RequestsDir(org)
	if err != nil {
		return nil, err
	}
	st, err := request.Open(dir, org)
	if err != nil {
		return nil, err
	}
	st.Rex = s.Queues.Rex(org)
	return st, nil
}

// RequestOrgs は requests ディレクトリがある org を名前の順に返す（--dir のときは空）
func (s *Source) RequestOrgs() ([]string, error) {
	if s.Queues.Dir != "" {
		return nil, nil
	}
	orgs, err := s.Queues.Orgs()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, o := range orgs {
		if _, err := s.Queues.RequestsDir(o); err == nil {
			out = append(out, o)
		}
	}
	return out, nil
}

// LinkedItems は依頼に紐づいたキューの項目を、紐づけた順に返す。キューの無い org・消えた項目は飛ばす
func (s *Source) LinkedItems(org string, r request.Request) []queue.Item {
	if len(r.Items) == 0 || !s.Queues.HasQueue(org) {
		return nil
	}
	st, err := s.Queues.Store(org)
	if err != nil {
		return nil
	}
	var out []queue.Item
	for _, id := range r.Items {
		if it, _, err := st.Get(id); err == nil {
			out = append(out, it)
		}
	}
	return out
}

// UserTurn は紐づいた項目のうち、ユーザーの番のもの（open で、AI 対応中でないもの）を数える
func UserTurn(items []queue.Item) int {
	n := 0
	for _, it := range items {
		if it.Status == queue.StatusOpen && it.Turn == queue.TurnUser {
			n++
		}
	}
	return n
}

// Unanswered は紐づいた項目のうち、未回答（open）のものを数える。ユーザーが判断を送れる（回答を受け付ける）のはこれだけ。
// AI 対応中・後回しの項目も open なので数える
func Unanswered(items []queue.Item) int {
	n := 0
	for _, it := range items {
		if it.Status == queue.StatusOpen {
			n++
		}
	}
	return n
}

// RequestView は画面に出す依頼 1 件。記録に、子・紐づいた項目・表示上の状態を添える
type RequestView struct {
	request.Request
	View      string        `json:"view"`       // 表示上の状態（your-turn / stale / working など）
	ViewLabel string        `json:"view_label"` // 画面に出す語（あなたの番 / 要確認 / 作業中 など）
	Children  []hc.Terminal `json:"children"`   // 子（終わった子も含む。読めないときは空）
	// ChildrenFrom は子を読んだ先（ChildrenFromHC か ChildrenFromRex）
	ChildrenFrom string `json:"children_from"`
	// ChildrenError は子を読めなかった理由（「hc から読めない: …」か「Rex から読めない: …」）。読めたら空。
	// org ごとに決まるので、hc で動く org と Rex で動く org が混ざっても、読めなかった側の依頼にだけ付く
	ChildrenError string       `json:"children_error,omitempty"`
	Items         []queue.Item `json:"linked_items"`
	UserTurn      int          `json:"user_turn"`        // 紐づいた項目のうち、ユーザーの番のものの数
	Timeline      []Event      `json:"timeline"`         // 出来事を新しい順に（Timeline）
	Notice        string       `json:"notice,omitempty"` // 閉じた知らせについて画面に出す区分（request.Request.Notice）
}

// ChildrenSource は子を読んだ先の、画面に出す名前（hc か Rex）
func (v RequestView) ChildrenSource() string {
	if v.ChildrenFrom == ChildrenFromRex {
		return "Rex"
	}
	return "hc"
}

// Board は依頼の一覧と、どの依頼にも紐づかない子
type Board struct {
	Requests []RequestView `json:"requests"`
	// Unlinked はどの依頼にも紐づかない子。org は hc.Terminal.Org（hc の子は hc get で読んだ Labels["org"]、Rex の子は Rex.Session）
	Unlinked []hc.Terminal `json:"unlinked"`
	HCError  string        `json:"hc_error,omitempty"`  // hc で動く org の子を、hc から読めなかった理由（最初の 1 つ）
	RexError string        `json:"rex_error,omitempty"` // Rex で動く org の子を、Rex から読めなかった理由（最初の 1 つ）
}

// Listed は既定の一覧（all が false）に出すかを返す。終わっていない依頼と、
// 閉じたが司令塔に知らせられていない依頼（届かなかった・知らせ直しても読まれていない・知らせる前のまま 5 分たった）を出す。
// 届かなかったものは送り直せるように、読まれていないものは気づけるように残す
func Listed(r request.Request, now time.Time) bool { return r.Active() || r.Stuck(now) }

// LoadRequests は org の依頼を読み、子と紐づいた項目を添える。org が空なら requests がある全 org をまとめる。
// all が false なら Listed のものだけ（done / dropped は、司令塔に知らせ終えていないものを除いて出さない）。
// 子は、Rex で動く org は Rex から、ほかの org は hc から読む。読めなくても、依頼の一覧は返す（ChildrenError と HCError・RexError に理由）
//
// hc と rex を呼ぶので、TUI では 10 秒ごとなど、キューの読み直しとは別に呼ぶ
func (s *Source) LoadRequests(ctx context.Context, org string, all bool) (Board, error) {
	b := Board{Requests: []RequestView{}, Unlinked: []hc.Terminal{}}
	orgs := []string{org}
	if org == "" {
		var err error
		if orgs, err = s.RequestOrgs(); err != nil {
			return b, err
		}
	}
	type orgRequests struct {
		org  string
		st   *request.Store
		reqs []request.Request
	}
	var list []orgRequests
	var rexOrgs []string
	for _, o := range orgs {
		st, err := s.Requests(o)
		if err != nil {
			return b, err
		}
		reqs, err := st.List(true)
		if err != nil {
			return b, err
		}
		list = append(list, orgRequests{o, st, reqs})
		if st.Rex {
			rexOrgs = append(rexOrgs, o)
		}
	}
	// Rex で動く org のセッションは、まとめて読む（rex ls は全部で 1 回）
	sessions := map[string]rex.SessionState{}
	if len(rexOrgs) > 0 {
		for _, ss := range s.Rex.Sessions(ctx, rexOrgs) {
			sessions[ss.Name] = ss
		}
	}
	for _, l := range list {
		o, st, reqs := l.org, l.st, l.reqs
		// 紐づかない子は、済んだ依頼とも比べて決める。絞った後の依頼を渡すと、済んだ依頼の子が紐づかない子に出る
		var ch request.Children
		from := ChildrenFromHC
		switch {
		case st.Rex:
			from = ChildrenFromRex
			ch = request.LoadRexChildren(o, sessions[o], reqs)
		case s.HC == nil:
			ch = request.Children{ByRequest: map[string][]hc.Terminal{}, Err: ErrNoHC}
		default:
			ch = request.LoadChildren(ctx, s.HC, o, reqs)
		}
		if !all {
			reqs = slices.DeleteFunc(reqs, func(r request.Request) bool { return !Listed(r, s.now()) })
		}
		childErr := ""
		if ch.Err != nil {
			if from == ChildrenFromRex {
				b.RexError = cmp.Or(b.RexError, ch.Err.Error())
				childErr = "Rex から読めない: " + ch.Err.Error()
			} else {
				b.HCError = cmp.Or(b.HCError, ch.Err.Error())
				childErr = "hc から読めない: " + ch.Err.Error()
			}
		}
		b.Unlinked = append(b.Unlinked, ch.Unlinked...)
		for _, r := range reqs {
			v := RequestView{Request: r, Children: ch.ByRequest[r.ID], ChildrenFrom: from, ChildrenError: childErr,
				Items: s.LinkedItems(o, r), Notice: r.Notice(st.Rex)}
			if v.Children == nil {
				v.Children = []hc.Terminal{}
			}
			if v.Items == nil {
				v.Items = []queue.Item{}
			}
			if r.Active() {
				v.UserTurn = UserTurn(v.Items)
			}
			v.Timeline = Timeline(r, v.Items, v.Children)
			v.View = request.View(r, request.ViewInput{Children: v.Children, HCOK: ch.OK(), UserTurn: v.UserTurn, Unanswered: Unanswered(v.Items), Now: s.now()})
			v.ViewLabel = request.ViewLabel(v.View)
			b.Requests = append(b.Requests, v)
		}
	}
	if org == "" {
		sort.SliceStable(b.Requests, func(i, j int) bool {
			return b.Requests[i].CreatedAt.Before(b.Requests[j].CreatedAt)
		})
	}
	return b, nil
}

// LoadPlans は org のプランを返す。org が空なら一覧に載る全 org をまとめる。all が false なら終わったものを除く
func (s *Source) LoadPlans(org string, all bool) ([]plan.Plan, error) {
	if s.Plans == nil {
		return nil, nil
	}
	orgs := []string{org}
	if org == "" {
		var err error
		if orgs, err = s.Queues.Orgs(); err != nil {
			return nil, err
		}
	}
	var out []plan.Plan
	for _, o := range orgs {
		ps, err := s.Plans.Scan(o)
		if err != nil {
			return nil, err
		}
		out = append(out, plan.Visible(ps, all)...)
	}
	return out, nil
}

// CloseRequest はユーザーが依頼を閉じる。done にして、司令塔（org 名の terminal）に hc send で知らせる。
// 送れなかったときは依頼に undelivered の印を残し、エラーは返さない（RedeliverRequest で送り直す）。
// Rex で動く org では送らず、司令塔の側の待ち受け（hcq wait）が知らせる。
// via は tui / web など、閉じた画面
func (s *Source) CloseRequest(ctx context.Context, org, id, via string) (request.Request, error) {
	st, err := s.Requests(org)
	if err != nil {
		return request.Request{}, err
	}
	return st.Close(ctx, s.Sender, id, via)
}

// RedeliverRequest は、閉じたことを知らせられなかった依頼を送り直す。
// Rex で動く org では、待ち受けがもう一度知らせるように pending に戻す
func (s *Source) RedeliverRequest(ctx context.Context, org, id string) (request.Request, error) {
	st, err := s.Requests(org)
	if err != nil {
		return request.Request{}, err
	}
	return st.Redeliver(ctx, s.Sender, id)
}
