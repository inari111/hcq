package web

import (
	"net/http"

	"github.com/inari111/hcq/internal/overview"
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
		Cards       []boardCard       `json:"cards"`
		HiddenDone  int               `json:"hidden_done"`
		ChildErrors map[string]string `json:"child_errors,omitempty"` // 子を読めなかった org と、その理由
	}{Cards: []boardCard{}, HiddenDone: k.HiddenDone, ChildErrors: k.ChildErrors}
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
	writeJSON(w, http.StatusOK, out)
}
