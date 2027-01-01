package request

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/rex"
)

// ErrClosed は、done / dropped の依頼に子を紐づけようとしたことを表す
var ErrClosed = errors.New("依頼が閉じている（done か dropped）")

// CommanderName は org の司令塔の名前（Rex のタブの名前と、Claude Code の --name）
func CommanderName(org string) string { return rex.CommanderTab(org) }

// LinkChildResult は LinkChild がしたこと
type LinkChildResult struct {
	Request Request // 紐づけたあとの依頼
	Added   bool    // 子を足した。false なら、同じ block ID がもう紐づいていたので、何も変えていない
	// MovedFrom は、同じ block ID が紐づいていた、ほかの終わっていない依頼の id。そこから外した
	MovedFrom []string
}

// CheckChildName は、子の名前（Rex のタブの名前）に使えるかを確かめる。worker の名前はふつう <org>-<作業> だが、形は問わない。
// 手で起動した Claude Code のタブも紐づかない子に出るので、それも紐づけられるようにするため。
// 司令塔（<org>-commander）は子にしない。紐づかない子にも出さないので、紐づけると画面と食い違う
func CheckChildName(org, name string) error {
	switch {
	case name == "":
		return errors.New("子の名前が空（--name に、Rex のタブの名前を入れる）")
	case strings.IndexFunc(name, unicode.IsSpace) >= 0 || strings.IndexFunc(name, unicode.IsControl) >= 0:
		return fmt.Errorf("子の名前 %q に空白がある", name)
	case name == CommanderName(org):
		return fmt.Errorf("%s は司令塔なので、子にしない", name)
	}
	return nil
}

// checkBlock は、block ID が Rex の block ID の形（block:<id>）かを確かめる
func checkBlock(block string) error {
	if id, ok := strings.CutPrefix(block, "block:"); !ok || id == "" || strings.ContainsAny(id, " \t\r\n") {
		return fmt.Errorf("block ID %q が block:<id> の形でない", block)
	}
	return nil
}

// LinkChild は Rex のタブの子を依頼に紐づける（hcq req child）。起動した時刻には、呼んだ時刻を入れる
//
//   - 同じ block ID がもう紐づいていれば、何も変えない（Added が false）
//   - 同じ block ID が、ほかの終わっていない依頼に紐づいていれば、そちらから外して移す。閉じた依頼の記録は書き換えない
//   - 名前が同じでも block ID が違えば、別の子として足す（同じ名前で起動し直した worker）
//   - 依頼が無ければ ErrNotFound、閉じていれば ErrClosed を返す
func (s *Store) LinkChild(id, name, block string) (LinkChildResult, error) {
	if err := CheckChildName(s.Org, name); err != nil {
		return LinkChildResult{}, err
	}
	if err := checkBlock(block); err != nil {
		return LinkChildResult{}, err
	}
	sameBlock := func(c LinkedChild) bool { return c.Block == block }
	var res LinkChildResult
	r, err := s.update(id, func(r *Request) error {
		if !r.Active() {
			return fmt.Errorf("依頼 %s は %s: %w", id, r.State, ErrClosed)
		}
		if slices.ContainsFunc(r.LinkedChildren, sameBlock) {
			return nil
		}
		now := s.now()
		r.LinkedChildren = append(r.LinkedChildren, LinkedChild{Name: name, Block: block, StartedAt: now})
		r.UpdatedAt = now
		res.Added = true
		return nil
	})
	if err != nil {
		return LinkChildResult{}, err
	}
	res.Request = r
	if !res.Added {
		return res, nil
	}
	others, err := s.List(false)
	if err != nil {
		return res, fmt.Errorf("依頼 %s に紐づけたが、ほかの依頼から外せなかった: %w", id, err)
	}
	for _, o := range others {
		if o.ID == id || !slices.ContainsFunc(o.LinkedChildren, sameBlock) {
			continue
		}
		moved := false
		_, err := s.update(o.ID, func(r *Request) error {
			if !r.Active() {
				return nil // 読んでから閉じられた
			}
			n := len(r.LinkedChildren)
			r.LinkedChildren = slices.DeleteFunc(r.LinkedChildren, sameBlock)
			if len(r.LinkedChildren) != n {
				r.UpdatedAt = s.now()
				moved = true
			}
			return nil
		})
		if err != nil {
			return res, fmt.Errorf("依頼 %s に紐づけたが、依頼 %s から外せなかった: %w", id, o.ID, err)
		}
		if moved {
			res.MovedFrom = append(res.MovedFrom, o.ID)
		}
	}
	return res, nil
}

// LoadRexChildren は、Rex で動く org の、終わっていない依頼ごとの子と、どの依頼にも紐づかない子を、
// Rex のセッション <org> を読んだ結果 st（rex.ReadSession か rex.Reader.Session）から決める。hc は呼ばない
//
//   - 子は、依頼の記録の子の一覧（LinkedChildren）にある block ID。そのペインで Claude Code が動いていれば生きている子、
//     ペインが無いか、Claude Code が動いていなければ終わった子
//   - 紐づかない子は、Claude Code が動いているペインのうち、どの依頼の記録にも無く（済んだ依頼も含む）、司令塔のタブでもないもの。
//     済んだ依頼の子を紐づかない子に出さないよう、reqs には済んだものも含めて org の依頼を全部渡す
//   - Rex のセッション <org> が無いときは、読めなかったのではない（印を置いてから司令塔を起動するまで、必ずこうなる）。
//     記録にある子は、全部終わった子になる
//   - Rex から読めなかったとき（st.Err）は、Err に理由を入れる。子なしにはしない
func LoadRexChildren(org string, st rex.SessionState, reqs []Request) Children {
	out := Children{ByRequest: map[string][]hc.Terminal{}}
	if st.Err != nil {
		out.Err = st.Err
		return out
	}
	panes := map[string]rex.Pane{}
	for _, p := range st.Panes {
		panes[p.Block] = p
	}
	linked := map[string]bool{}
	for _, r := range reqs {
		for _, lc := range r.LinkedChildren {
			linked[lc.Block] = true
		}
		if !r.Active() {
			continue
		}
		ts := make([]hc.Terminal, 0, len(r.LinkedChildren))
		for _, lc := range r.LinkedChildren {
			p, ok := panes[lc.Block]
			if !ok {
				p = rex.Pane{Tab: lc.Name, Block: lc.Block}
			}
			t := rexTerminal(org, p)
			t.Name = lc.Name
			t.Rex.StartedAt = lc.StartedAt
			ts = append(ts, t)
		}
		out.ByRequest[r.ID] = ts
	}
	for _, p := range st.Panes {
		if p.Claude == nil || linked[p.Block] || p.Tab == CommanderName(org) {
			continue
		}
		out.Unlinked = append(out.Unlinked, rexTerminal(org, p))
	}
	return out
}

// rexTerminal は、Rex のペインを、依頼の子の形（hc.Terminal）にする。ボードと画面が読む Name・Live・Status・StatusAt を埋める
func rexTerminal(org string, p rex.Pane) hc.Terminal {
	t := hc.Terminal{
		Address: p.Block,
		Name:    p.Tab,
		State:   hc.StateFinished,
		Rex:     rex.NewPlace(org, p.Tab, p.Block),
	}
	if p.Claude != nil {
		t.Agent = rex.AppClaude
		t.State = hc.StateLive
		t.Status = p.Claude.State
		t.Title = p.Claude.Msg
		if p.Claude.State == "blocked" {
			t.StopKind = p.Claude.Kind
		}
		if !p.Claude.UpdatedAt.IsZero() {
			t.StatusMS = p.Claude.UpdatedAt.UnixMilli()
		}
	}
	return t
}
