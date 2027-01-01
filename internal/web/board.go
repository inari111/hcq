package web

import (
	"net/http"

	"github.com/inari111/hcq/internal/overview"
	"github.com/inari111/hcq/internal/plain"
	"github.com/inari111/hcq/internal/plan"
)

// boardRoutes はボード（依頼・項目・子を、あなたの番・要確認・作業中・完了の列に並べる表示）の経路を足す
func (s *Server) boardRoutes() {
	// ?org= で絞る（空なら一覧に載る全 org）。列は overview.BuildKanban が決める
	s.mux.HandleFunc("GET /api/board", s.auth(s.board))
}

// boardCard はボードのカード 1 枚。依頼のカードには、/api/requests の依頼と同じ形の記録を添える。
// 画面が、カードの詳細に進行中の詳細の描き方を使えるようにするため
type boardCard struct {
	overview.Card
	Request *requestView `json:"request,omitempty"`
}

// boardProgress は、終わっていない依頼 1 つの進み具合。プランの無い依頼と、TODO の無いプランでは、プランの欄を出さない
type boardProgress struct {
	overview.Progress
	PlanDone  int    `json:"plan_done,omitzero"`
	PlanTotal int    `json:"plan_total,omitzero"`
	PlanNext  string `json:"plan_next,omitempty"` // まだ済んでいない、最初の TODO
}

func (s *Server) board(w http.ResponseWriter, r *http.Request) {
	if s.src == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": errNoSource.Error()})
		return
	}
	org := s.svc.Queues.Canonical(r.URL.Query().Get("org"))
	if err := s.checkScope(org); err != nil {
		writeErr(w, err)
		return
	}
	k, err := s.src.LoadKanban(r.Context(), org)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := struct {
		Cards       []boardCard           `json:"cards"`
		Crew        []overview.CrewMember `json:"crew"`     // 動いている子
		Progress    []boardProgress       `json:"progress"` // 終わっていない依頼の進み具合
		HiddenDone  int                   `json:"hidden_done"`
		ChildErrors map[string]string     `json:"child_errors,omitempty"` // 子を読めなかった org と、その理由
	}{Cards: []boardCard{}, Crew: k.Crew, Progress: []boardProgress{}, HiddenDone: k.HiddenDone, ChildErrors: k.ChildErrors}
	plans := map[string]map[string]plan.Plan{} // org ごとに、パスからプラン
	for _, c := range k.Cards {
		bc := boardCard{Card: c}
		if c.Request != nil {
			rv := requestView{RequestView: *c.Request}
			if c.Request.Plan != "" {
				if p, ok := s.planFor(plans, c.Org, c.Request.Plan); ok {
					pv := toPlanView(p)
					rv.PlanProgress = &pv
				}
			}
			bc.Request = &rv
		}
		out.Cards = append(out.Cards, bc)
	}
	for _, p := range k.Progress {
		bp := boardProgress{Progress: p}
		if p.Plan != "" {
			if pl, ok := s.planFor(plans, p.Org, p.Plan); ok {
				v := toPlanView(pl)
				bp.PlanDone, bp.PlanTotal, bp.PlanNext = v.Done, v.Total, plain.Line(v.Next)
			}
		}
		out.Progress = append(out.Progress, bp)
	}
	writeJSON(w, http.StatusOK, out)
}
