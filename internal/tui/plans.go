package tui

import (
	"fmt"
	"os/exec"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/inari111/hcq/internal/plan"
)

func (m *Model) gotPlans(msg plansMsg) {
	m.plansOK = true
	if msg.err != nil {
		m.plans, m.plansErr = nil, "読み込めない: "+msg.err.Error()
	} else {
		m.plans, m.plansErr = msg.plans, ""
	}
	if m.selPlanIndex() < 0 {
		m.selPlan = ""
		if len(m.plans) > 0 {
			m.selPlan = m.plans[0].Path
		}
	}
}

func (m Model) selPlanIndex() int {
	for i, p := range m.plans {
		if p.Path == m.selPlan {
			return i
		}
	}
	return -1
}

func (m Model) movePlan(delta int) Model {
	if len(m.plans) == 0 {
		return m
	}
	i := max(0, min(len(m.plans)-1, m.selPlanIndex()+delta))
	if p := m.plans[i].Path; p != m.selPlan {
		m.selPlan, m.scroll = p, 0
	}
	return m
}

// updatePlans はプランの区画を選んでいるときのキー
func (m Model) updatePlans(key string) (tea.Model, tea.Cmd) {
	i := m.selPlanIndex()
	if i < 0 {
		return m, nil
	}
	p := m.plans[i]
	path := p.Path
	switch {
	case key == "o" && !p.Missing:
		return m, m.run(func() (string, error) {
			return "プランを開いた", exec.Command("open", path).Run()
		})
	case key == "y":
		return m, m.run(func() (string, error) {
			return "md のパスをコピーした", clipboard(path)
		})
	}
	return m, nil
}

// bar は進み具合を [##--] の形で出す。長さは TODO の数（10 まで）
func bar(done, total int) string {
	if total <= 0 {
		return "[]"
	}
	n := min(total, 10)
	fill := done * n / total
	return "[" + strings.Repeat("#", fill) + strings.Repeat("-", n-fill) + "]"
}

// planWhere はプランの置き場所を短く出す
func planWhere(p plan.Plan) string {
	switch {
	case p.Repo != "":
		return p.Repo
	case p.Registered:
		return "登録"
	}
	return "org 直下"
}

// planNote はプランの 2 行目（次の TODO か、終わり・問題）
func planNote(p plan.Plan) string {
	var s string
	switch {
	case p.Missing:
		s = "見つからない（登録したファイルが無い）"
	case p.Err != "":
		s = "読めない: " + p.Err
	case !p.HasTODO:
		s = "TODO 節なし"
	case p.Finished():
		s = "完了"
		if p.State != "" {
			s = p.State
		}
	default:
		if t, ok := p.Next(); ok {
			s = "次: " + t.Text
		} else {
			s = "TODO が空"
		}
	}
	if p.TooMany() {
		s += " · TODO が多い"
	}
	return s
}

// planRows はプランの一覧。1 プラン 2 行
func (m Model) planRows(w int) (entries [][]string, sel int) {
	sel = -1
	focused := m.focus == panePlans
	for i, p := range m.plans {
		isSel := p.Path == m.selPlan
		if isSel {
			sel = i
		}
		head := " "
		if m.org == "" {
			head += p.Org + "  "
		}
		head += planWhere(p) + "  "
		prog := ""
		if p.HasTODO {
			done, total := p.Progress()
			prog = bar(done, total) + fmt.Sprintf(" %d/%d", done, total)
		}
		room := max(4, w-lipgloss.Width(head)-lipgloss.Width(prog)-2)
		name := truncate(p.Name(), room)
		switch {
		case isSel && focused:
			name = stSel.Render(name)
		case isSel:
			name = stBold.Render(name)
		case p.Finished():
			name = stMuted.Render(name)
		}
		note := planNote(p)
		style := stMuted
		if p.Missing || p.Err != "" {
			style = stWarn
		}
		entries = append(entries, []string{head + name + "  " + prog, style.Render(truncate("   "+note, w))})
	}
	return entries, sel
}

func (m Model) plansEmpty() string {
	if !m.plansOK {
		return "読み込み中…"
	}
	if m.plansErr != "" {
		return m.plansErr
	}
	if m.src != nil && m.src.Plans == nil {
		return "--dir のときはプランを出さない"
	}
	return "プランは無い（plans/<フォルダ>/*.md に ## TODO 節を書くと出る）"
}

// planDetail はプランの詳細。TODO の全行と状態
func (m Model) planDetail(w, h int) string {
	i := m.selPlanIndex()
	if i < 0 {
		return stMuted.Render(m.plansEmpty())
	}
	p := m.plans[i]
	wrap := lipgloss.NewStyle().Width(w)
	var b []string
	add := func(s string) { b = append(b, wrap.Render(s)) }
	meta := p.Org + " · " + planWhere(p)
	if p.Folder != "" {
		meta += " · " + p.Folder
	}
	add(stMuted.Render(meta))
	add(stBold.Render(p.Name()))
	if p.State != "" {
		add("状態: " + p.State)
	}
	switch {
	case p.Missing:
		add(stWarn.Render("登録したファイルが見つからない"))
	case p.Err != "":
		add(stWarn.Render("読めない: " + p.Err))
	case !p.HasTODO:
		add(stMuted.Render("TODO 節が無い（## TODO の下に - [ ] を書くと進み具合が出る）"))
	default:
		done, total := p.Progress()
		add("")
		add(stBold.Render(fmt.Sprintf("TODO %d/%d", done, total)) + "  " + bar(done, total))
		next, hasNext := p.Next()
		for _, t := range p.Todos {
			mark := "[ ]"
			text := t.Text
			if t.Done {
				mark = stOK.Render("[x]")
				text = stMuted.Render(text)
			}
			line := "  " + mark + " " + text
			if hasNext && !t.Done && t == next {
				line += stRec.Render("  ← 次")
				hasNext = false
			}
			add(line)
		}
		if p.TooMany() {
			add(stWarn.Render(fmt.Sprintf("TODO が多い（%d 行を超えている。段階か PR 1 本の粒度にまとめる）", plan.TooManyTodos)))
		}
	}
	add("")
	add(stMuted.Render(p.Path))
	if !p.Missing {
		add("")
		add(stMuted.Render("o md を開く · y パスをコピー"))
	}
	return m.window(b, h)
}
