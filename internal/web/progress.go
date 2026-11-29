package web

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/overview"
	"github.com/inari111/hcq/internal/plan"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
)

// errNoSource は進行中とプランの出どころが渡されていないことを表す
var errNoSource = errors.New("進行中とプランは使えない（hcq serve から起動していない）")

// progressRoutes は進行中の依頼とプランの経路を足す
func (s *Server) progressRoutes() {
	// 依頼は ?org= で絞る（空なら requests がある全 org）。?all=1 で done / dropped も出す
	s.mux.HandleFunc("GET /api/requests", s.auth(s.listRequests))
	s.mux.HandleFunc("POST /api/orgs/{org}/requests/{id}/close", s.auth(s.closeRequest))
	s.mux.HandleFunc("POST /api/orgs/{org}/requests/{id}/redeliver", s.auth(s.redeliverRequest))
	// プランは ?org= で絞る（空なら一覧に載る全 org）。?all=1 で終わったものも出す
	s.mux.HandleFunc("GET /api/plans", s.auth(s.listPlans))
}

// planView はプラン 1 件。Plan に名前と進み具合を足す
type planView struct {
	plan.Plan
	Name     string `json:"name"`
	Done     int    `json:"done"`
	Total    int    `json:"total"`
	Next     string `json:"next,omitempty"`
	Finished bool   `json:"finished"`
	TooMany  bool   `json:"too_many"`
}

func toPlanView(p plan.Plan) planView {
	done, total := p.Progress()
	v := planView{Plan: p, Name: p.Name(), Done: done, Total: total, Finished: p.Finished(), TooMany: p.TooMany()}
	if n, ok := p.Next(); ok {
		v.Next = n.Text
	}
	return v
}

// requestView は依頼 1 件。紐づいたプランの進み具合を足す
type requestView struct {
	overview.RequestView
	PlanProgress *planView `json:"plan_progress,omitempty"`
}

// checkScope は ?org= を確かめる。空（all）か、一覧に載る org なら通す
func (s *Server) checkScope(org string) error {
	if org == "" {
		return nil
	}
	orgs, err := s.svc.Queues.Orgs()
	if err != nil {
		return err
	}
	if !slices.Contains(orgs, org) {
		return queue.ErrNoQueue
	}
	return nil
}

func (s *Server) listRequests(w http.ResponseWriter, r *http.Request) {
	if s.src == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": errNoSource.Error()})
		return
	}
	q := r.URL.Query()
	org := s.svc.Queues.Canonical(q.Get("org"))
	if err := s.checkScope(org); err != nil {
		writeErr(w, err)
		return
	}
	out := struct {
		overview.Board
		Requests []requestView `json:"requests"`
		Enabled  bool          `json:"enabled"` // その org（all なら どれかの org）に requests がある
	}{Requests: []requestView{}}
	out.Unlinked = []hc.Terminal{}
	if org == "" {
		orgs, err := s.src.RequestOrgs()
		if err != nil {
			writeErr(w, err)
			return
		}
		out.Enabled = len(orgs) > 0
	} else {
		_, err := s.src.Queues.RequestsDir(org)
		out.Enabled = err == nil
	}
	if out.Enabled {
		// 既定の一覧には、閉じたが司令塔に知らせられなかった依頼も入る（overview.Listed）
		b, err := s.src.LoadRequests(r.Context(), org, q.Get("all") == "1")
		if err != nil {
			writeErr(w, err)
			return
		}
		out.Board = b
		plans := map[string]map[string]plan.Plan{} // org ごとに、パスからプラン
		for _, v := range b.Requests {
			rv := requestView{RequestView: v}
			if v.Plan != "" {
				if p, ok := s.planFor(plans, v.Org, v.Plan); ok {
					pv := toPlanView(p)
					rv.PlanProgress = &pv
				}
			}
			out.Requests = append(out.Requests, rv)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// planFor は依頼に書かれたプランを読む。走査か登録で見つかればそれを使い、無ければ md を直接読む
func (s *Server) planFor(cache map[string]map[string]plan.Plan, org, path string) (plan.Plan, bool) {
	if s.src.Plans == nil {
		return plan.Plan{}, false
	}
	byPath, ok := cache[org]
	if !ok {
		byPath = map[string]plan.Plan{}
		if ps, err := s.src.Plans.Scan(org); err == nil {
			for _, p := range ps {
				byPath[p.Path] = p
			}
		}
		cache[org] = byPath
	}
	if p, ok := byPath[path]; ok {
		return p, true
	}
	p := plan.Plan{Org: org, Path: path, Folder: filepath.Base(filepath.Dir(path))}
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		p.Missing = true
	case err != nil:
		p.Err = err.Error()
	default:
		p.Doc = plan.Parse(b)
	}
	return p, true
}

func (s *Server) closeRequest(w http.ResponseWriter, r *http.Request) {
	if s.src == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": errNoSource.Error()})
		return
	}
	got, err := s.src.CloseRequest(r.Context(), r.PathValue("org"), r.PathValue("id"), "web")
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (s *Server) redeliverRequest(w http.ResponseWriter, r *http.Request) {
	if s.src == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": errNoSource.Error()})
		return
	}
	got, err := s.src.RedeliverRequest(r.Context(), r.PathValue("org"), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (s *Server) listPlans(w http.ResponseWriter, r *http.Request) {
	if s.src == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": errNoSource.Error()})
		return
	}
	q := r.URL.Query()
	org := s.svc.Queues.Canonical(q.Get("org"))
	if err := s.checkScope(org); err != nil {
		writeErr(w, err)
		return
	}
	ps, err := s.src.LoadPlans(org, q.Get("all") == "1")
	if err != nil {
		writeErr(w, err)
		return
	}
	out := []planView{}
	for _, p := range ps {
		out = append(out, toPlanView(p))
	}
	writeJSON(w, http.StatusOK, map[string]any{"plans": out})
}

// progressErrCode は依頼の操作のエラーを HTTP の状態にする。当たらなければ 0
func progressErrCode(err error) int {
	switch {
	case errors.Is(err, request.ErrNotFound), errors.Is(err, queue.ErrNoRequests):
		return http.StatusNotFound
	case errors.Is(err, request.ErrAlreadyClosed), errors.Is(err, request.ErrNotClosed):
		return http.StatusConflict
	}
	return 0
}
