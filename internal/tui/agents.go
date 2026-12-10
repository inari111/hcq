package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/inari111/hcq/internal/agents"
	"github.com/inari111/hcq/internal/herdr"
)

// エージェントの区画の読み込み
const (
	agentsEvery = 10 * time.Second
	screenLines = 8 // 詳細に出す画面の末尾の行数
)

// screenDelay は、選んでからこれだけ待って hc read を呼ぶ。j / k で流したときには呼ばない。テストでは短くする
var screenDelay = 400 * time.Millisecond

type agentsTickMsg struct{}

type agentsMsg struct {
	org    string
	shells bool
	all    bool
	snap   agents.Snapshot
	err    error
}

// screenTickMsg は選んでから screenDelay たったことを知らせる。seq が今と違えば、その間に選び直したので読まない
type screenTickMsg struct{ seq int }

type screenMsg struct {
	address string
	lines   []string
	err     error
}

// attachDoneMsg は hc attach から戻ったことを知らせる
type attachDoneMsg struct {
	address string
	err     error
}

func agentsTick() tea.Cmd {
	return tea.Tick(agentsEvery, func(time.Time) tea.Msg { return agentsTickMsg{} })
}

func (m Model) hasAgents() bool { return m.src != nil && m.src.Agents != nil }

// loadAgents は hc ls（と必要な hc get）を読む
func (m Model) loadAgents() tea.Cmd {
	if !m.hasAgents() {
		return nil
	}
	// Orgs には queue か requests がある org だけを渡す。司令塔の名前の org は Load が自分で見分ける（decide の規則 3）
	l, org, shells, all, orgs := m.src.Agents, m.org, m.shells, m.showAll, m.dirOrgs
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), hcTimeout)
		defer cancel()
		s, err := l.Load(ctx, agents.Options{Org: org, Shells: shells, All: all, Orgs: orgs})
		return agentsMsg{org: org, shells: shells, all: all, snap: s, err: err}
	}
}

func (m *Model) gotAgents(msg agentsMsg) tea.Cmd {
	m.agentsOK = true
	if msg.err != nil {
		// 前回読めた一覧は残し、区画の先頭にエラーを出す。司令塔の org（agentOrgs）も残し、
		// 一時的な失敗でタブが消えて all に戻らないようにする
		m.agentsErrFrom, m.agentsErr = errSource(msg.err)
		m.agentsPartial = false
	} else {
		m.agents = msg.snap
		m.agentsErrFrom, m.agentsErr, m.agentsPartial = "", "", false
		if e := msg.snap.Err; e != nil {
			// hc と Rex の片方だけ読めなかった。読めた分の一覧は新しい
			m.agentsErrFrom, m.agentsErr, m.agentsPartial = e.From, e.Err.Error(), true
		}
		// hc を読まなかったとき（Rex で動く org を選んでいるときなど）は、司令塔の org が分からないので前の値を使い続ける
		if msg.snap.OrgsOK {
			m.agentOrgs = msg.snap.Orgs
		}
	}
	if cmd := m.syncOrgs(); cmd != nil {
		return cmd
	}
	before := m.selAgent
	if m.selAgentIndex() < 0 {
		m.selAgent = ""
		if len(m.agents.Nodes) > 0 {
			m.selAgent = m.agents.Nodes[0].Address
		}
	}
	if m.selAgent != before {
		return m.scheduleScreen()
	}
	return nil
}

func (m Model) selAgentIndex() int {
	for i, n := range m.agents.Nodes {
		if n.Address == m.selAgent {
			return i
		}
	}
	return -1
}

func (m Model) selAgentNode() *agents.Node {
	if i := m.selAgentIndex(); i >= 0 {
		return &m.agents.Nodes[i]
	}
	return nil
}

func (m Model) moveAgent(delta int) (Model, tea.Cmd) {
	ns := m.agents.Nodes
	if len(ns) == 0 {
		return m, nil
	}
	i := max(0, min(len(ns)-1, m.selAgentIndex()+delta))
	if a := ns[i].Address; a != m.selAgent {
		m.selAgent, m.scroll = a, 0
		return m, m.scheduleScreen()
	}
	return m, nil
}

// scheduleScreen は、エージェントの区画を選んでいるときに、少し待ってから選んだ行の画面を読む
func (m *Model) scheduleScreen() tea.Cmd {
	m.screenSeq++
	if m.focus != paneAgents || m.selAgent == "" {
		return nil
	}
	seq := m.screenSeq
	return tea.Tick(screenDelay, func(time.Time) tea.Msg { return screenTickMsg{seq} })
}

// loadScreen は選んでいる行の画面の末尾を読む
func (m Model) loadScreen() tea.Cmd {
	if !m.hasAgents() || m.selAgent == "" {
		return nil
	}
	n := m.selAgentNode()
	if n == nil {
		return nil
	}
	l, t := m.src.Agents, n.Terminal
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), hcTimeout)
		defer cancel()
		// Rex のタブは rex capture、hc の terminal は hc read で読む
		lines, err := l.ScreenOf(ctx, t, screenLines)
		return screenMsg{t.Address, lines, err}
	}
}

func (m *Model) gotScreen(msg screenMsg) {
	if msg.address != m.selAgent {
		return
	}
	m.screenAddr, m.screenOK = msg.address, true
	m.screenLines, m.screenErr = msg.lines, ""
	if msg.err != nil {
		m.screenLines, m.screenErr = nil, msg.err.Error()
	}
}

// errSource は、エージェントを読めなかったエラーを、読めなかった先（hc か Rex）と理由に分ける
func errSource(err error) (from, msg string) {
	var se *agents.SourceError
	if errors.As(err, &se) {
		return se.From, se.Err.Error()
	}
	return "hc", err.Error()
}

// scopeSources は、表示中の org（all なら一覧に載る org）の子とエージェントを、hc と Rex のどちらから読むかを返す。
// 読み込み中の文に使う
func (m Model) scopeSources() (fromHC, fromRex bool) {
	q := m.svc.Queues
	if m.org != "" {
		return !q.Rex(m.org), q.Rex(m.org)
	}
	for _, o := range m.dirOrgs {
		if q.Rex(o) {
			fromRex = true
		} else {
			fromHC = true
		}
	}
	return fromHC || !fromRex, fromRex
}

// attachCommand は hc attach を TUI を止めて実行する。テストでは差し替える
var attachCommand = func(address string) tea.Cmd {
	return tea.ExecProcess(exec.Command("hc", "attach", address), func(err error) tea.Msg {
		return attachDoneMsg{address, err}
	})
}

// openDoneMsg は herdr のタブを開き終えたことを知らせる
type openDoneMsg struct {
	label  string
	opened herdr.Opened
	err    error
}

func (msg openDoneMsg) text() string {
	o := msg.opened
	switch {
	case msg.err != nil:
		return "herdr で開けない: " + msg.err.Error()
	case !o.Existing:
		return msg.label + " のタブで開いた（ctrl+\\ で抜けるとタブも閉じる）"
	case o.Typed:
		return msg.label + " のタブへ移り、hc attach を打ち込み直した"
	case o.Busy:
		return msg.label + " のタブへ移った（別のプログラムが動いているので hc attach は打ち込んでいない）"
	}
	return msg.label + " のタブへ移った"
}

// openTab は herdr のタブを開く（同じ名前のタブがあればそこへ移る）。テストでは差し替える
var openTab = func(ctx context.Context, r herdr.OpenRequest) (herdr.Opened, error) {
	return herdr.CLI{}.Open(ctx, r)
}

// herdrWorkspace は hcq が herdr の pane の中で動いていれば、その workspace を返す
func herdrWorkspace() string {
	if os.Getenv("HERDR_ENV") != "1" {
		return ""
	}
	return os.Getenv("HERDR_WORKSPACE_ID")
}

// openRequest は、選んだ terminal を herdr のタブで開く引数。
// 打ち込む行の頭の空白は、zsh の HIST_IGNORE_SPACE が有効なときに履歴へ残さないため。
// hc attach は ctrl+\ で抜けたときも、入っている間に相手が終わったときも 0 で終わる。
// そのため終わり方ではなく、抜けたあとの hc get の state を見て、相手が live のとき（ctrl+\ で抜けた）だけシェルを終えてタブを閉じる。
// 相手が終わったときと入れなかったときは、[… finished] やエラーの文を読めるようにタブを残す。
// "state": の後ろの空白を 0 個以上で許すのは、hc の JSON の書き方が変わっても当たるようにするため
func (m Model) openRequest(n agents.Node) herdr.OpenRequest {
	return herdr.OpenRequest{
		Workspace: m.herdrWS,
		Label:     "hc:" + n.Label(),
		Cwd:       n.Cwd,
		Line:      attachLine(n.Address),
		Argv:      []string{"hc", "attach", n.Address},
	}
}

// attachLine は、herdr のタブのシェルに打ち込む行
func attachLine(addr string) string {
	return " hc attach " + addr + "; hc get " + addr + ` | grep -q '"state": *"live"' && exit`
}

// updateAgents はエージェントの区画を選んでいるときのキー
func (m Model) updateAgents(key string) (tea.Model, tea.Cmd) {
	if key == "." {
		m.shells = !m.shells
		if m.shells {
			m.status = "素のシェルも出した（. で隠す）"
		} else {
			m.status = "素のシェルを隠した（. で出す）"
		}
		return m, m.loadAgents()
	}
	n := m.selAgentNode()
	if n == nil {
		return m, nil
	}
	addr, label := n.Address, n.Label()
	if (key == "t" || key == "y" || key == "o") && !n.Live() {
		m.status = label + " は終わった terminal なので入れない・開けない"
		return m, nil
	}
	if p := n.Rex; p != nil {
		// Rex で動く org のタブは、hcq から開かない（Rex の Remote Control を使わない）。開く場所を出し、画面を読むコマンドを写す
		switch key {
		case "t", "o":
			m.status = "Rex.app で、" + p.Where() + " を開く（hcq からは開かない）"
			return m, nil
		case "y":
			text := p.Capture
			return m, m.run(func() (string, error) {
				return "「" + text + "」をコピーした（Rex のペインに貼ると、" + label + " の画面を読める。開くのは Rex.app で）", clipboard(text)
			})
		}
		return m, nil
	}
	switch key {
	case "t":
		if addr == m.self {
			m.status = "この hcq が動いている terminal なので入らない"
			return m, nil
		}
		m.status = "hc attach " + label + " に入る（ctrl+\\ で戻る）"
		return m, attachCommand(addr)
	case "o":
		if addr == m.self {
			m.status = "この hcq が動いている terminal なので開かない"
			return m, nil
		}
		if m.herdrWS == "" {
			m.status = "herdr の中で動いていないので開けない（t で入る・y でコピー）"
			return m, nil
		}
		if m.opening {
			m.status = "タブを開いている途中なので、終わってからもう一度押す"
			return m, nil
		}
		r := m.openRequest(*n)
		m.opening = true
		m.status = r.Label + " のタブを開いている…"
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), hcTimeout)
			defer cancel()
			o, err := openTab(ctx, r)
			return openDoneMsg{label: r.Label, opened: o, err: err}
		}
	case "y":
		text := "hc attach " + addr
		return m, m.run(func() (string, error) {
			return "「" + text + "」をコピーした（ターミナルのタブか分割に貼って開く。ctrl+\\ で戻れる）", clipboard(text)
		})
	}
	return m, nil
}

// agentStatus は hc の status を、色付きの語にする。status が無いものはシェルか、まだ報告していないエージェント
func agentStatus(n agents.Node) (string, lipgloss.Style) {
	switch {
	case !n.Live():
		return "終了", stMuted
	case n.Status == "" && n.Shell:
		return "シェル", stMuted
	case n.Status == "":
		return "-", stMuted
	}
	return n.Status, statusStyle(n.Status)
}

func statusStyle(s string) lipgloss.Style {
	switch s {
	case "working":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	case "blocked":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("3")).Bold(true)
	case "done", "idle": // idle は Rex で動く org の Claude Code が報告する、止まっている状態
		return lipgloss.NewStyle().Foreground(lipgloss.Color("4"))
	case "error":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Bold(true)
	case "exit", "exited", "finished":
		return stMuted
	}
	return lipgloss.NewStyle()
}

// agentCounts は見出しに出す、状態ごとの数（working と blocked と error だけ。終わった terminal は数えない）
func (m Model) agentCounts() string {
	c := map[string]int{}
	for _, n := range m.agents.Nodes {
		if n.Live() {
			c[n.Status]++
		}
	}
	var parts []string
	for _, s := range []string{"working", "blocked", "error"} {
		if c[s] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", s, c[s]))
		}
	}
	return strings.Join(parts, " · ")
}

// agentsTitle は区画の見出し
func (m Model) agentsTitle() string {
	s := fmt.Sprintf("エージェント %d", len(m.agents.Nodes))
	if c := m.agentCounts(); c != "" {
		s += "  " + c
	}
	switch {
	case m.shells:
		s += " · シェルも表示"
	case m.agents.Hidden > 0:
		s += fmt.Sprintf(" · シェル %d 隠し", m.agents.Hidden)
	}
	if m.showAll {
		s += fmt.Sprintf(" · 終了 %d", m.finishedAgents())
	}
	return s
}

// finishedAgents は一覧のうち、終わった terminal の数（tab で出したとき）
func (m Model) finishedAgents() int {
	n := 0
	for _, a := range m.agents.Nodes {
		if !a.Live() {
			n++
		}
	}
	return n
}

// agentRows はエージェントの一覧。1 terminal 1 行で、子は字下げする。hc か Rex から読めないときは先頭にエラーの行
func (m Model) agentRows(w int) (entries [][]string, sel int) {
	sel = -1
	// エラーは一覧の行として出す（空の区画として畳まれないように）
	switch {
	case m.agentsErr != "" && m.agentsPartial:
		entries = append(entries, []string{stWarn.Render(truncate(" "+m.agentsErrFrom+" から読めない（そのぶんは出ていない）: "+m.agentsErr, w))})
	case m.agentsErr != "" && len(m.agents.Nodes) > 0:
		entries = append(entries, []string{stWarn.Render(truncate(" "+m.agentsErrFrom+" から読めない（前回の一覧）: "+m.agentsErr, w))})
	case m.agentsErr != "":
		entries = append(entries, []string{stWarn.Render(truncate(" "+m.agentsErrFrom+" から読めない: "+m.agentsErr, w))})
	}
	now := m.now()
	// terminal の ID（t96 など）は字下げの前に幅を揃えて出す。キューの本文に出る ID から行を探せるように
	idW := m.agentIDWidth()
	for _, n := range m.agents.Nodes {
		if n.Address == m.selAgent {
			sel = len(entries)
		}
		entries = append(entries, []string{m.agentLine(n, idW, w, now, "")})
	}
	return entries, sel
}

// agentIDWidth は一覧の ID の列の幅
func (m Model) agentIDWidth() int {
	idW := 0
	for _, n := range m.agents.Nodes {
		idW = max(idW, lipgloss.Width(agentID(n)))
	}
	return idW
}

// agentID は ID の列に出す文字。hc の terminal は address（t96 など）。Rex のタブは何も出さない（block ID は 42 文字と長いため）
func agentID(n agents.Node) string {
	if n.Rex != nil {
		return ""
	}
	return n.Address
}

// agentLine はエージェントの一覧の 1 行。extra は状態の後ろに添える知らせ（畳んだ子の数など）で、名前を切る前に幅に入れる
func (m Model) agentLine(n agents.Node, idW, w int, now time.Time, extra string) string {
	focused := m.focus == paneAgents
	isSel := n.Address == m.selAgent
	indent := strings.Repeat("  ", n.Depth)
	id := stMuted.Render(pad(agentID(n), idW))
	head := " " + pad(agentID(n), idW) + " " + indent
	st, style := agentStatus(n)
	since := ""
	if at := n.StatusAt(); !at.IsZero() {
		since = " " + ago(at, now)
	}
	mark := ""
	if extra != "" {
		mark = "  " + extra
	}
	if n.Address == m.self {
		mark += " （この画面）"
	}
	// 名前が無い terminal は ID がそのまま名前なので、ID の列を名前として出す（同じものを 2 度出さない）
	label := n.Name
	// 幅が足りなければ、名前を切る前に経過を落とす。ID は切らない
	if since != "" && lipgloss.Width(head)+lipgloss.Width(label)+2+lipgloss.Width(st+since+mark) > w {
		since = ""
	}
	tailW := 2 + lipgloss.Width(st+since+mark)
	if label != "" {
		label = truncate(label, max(4, w-lipgloss.Width(head)-tailW))
	}
	nameStyle := func(s string) string {
		switch {
		case isSel && focused:
			return stSel.Render(s)
		case isSel:
			return stBold.Render(s)
		case n.Shell:
			return stMuted.Render(s)
		}
		return s
	}
	line := " " + id + " " + indent + nameStyle(label) + "  " + style.Render(st) + stMuted.Render(since+mark)
	if label == "" {
		// 名前の無い行は ID の列を名前として扱い、選んでいることがそこでわかるようにする
		line = " " + nameStyle(pad(n.Address, idW)) + indent + "  " + style.Render(st) + stMuted.Render(since+mark)
	}
	if title := strings.Join(strings.Fields(n.Title), " "); title != "" {
		if left := w - lipgloss.Width(head) - lipgloss.Width(label) - tailW - 2; left >= 6 {
			line += "  " + stMuted.Render(truncate(title, left))
		}
	}
	return line
}

func (m Model) agentsEmpty() string {
	switch {
	case !m.agentsOK:
		switch fromHC, fromRex := m.scopeSources(); {
		case fromHC && fromRex:
			return "読み込み中…（hc ls と Rex から読んでいる）"
		case fromRex:
			return "読み込み中…（Rex から読んでいる）"
		}
		return "読み込み中…（hc ls を読んでいる）"
	case m.agentsErr != "":
		return m.agentsErrFrom + " から読めない: " + m.agentsErr
	case m.agents.Hidden > 0:
		return fmt.Sprintf("エージェントはいない（シェル %d を隠している。. で出す）", m.agents.Hidden)
	}
	return "エージェントはいない"
}

// agentDetail は選んでいる terminal の詳細
func (m Model) agentDetail(w, h int) string {
	n := m.selAgentNode()
	if n == nil {
		return stMuted.Render(m.agentsEmpty())
	}
	wrap := lipgloss.NewStyle().Width(w)
	var b []string
	add := func(s string) { b = append(b, wrap.Render(s)) }
	now := m.now()
	add(stBold.Render(n.Label()))
	meta := []string{n.Address}
	if n.Rex != nil {
		// Rex のタブは、hcq から開かないので、Rex.app で開く場所をいつも出す
		meta = []string{n.Rex.Where()}
	}
	for _, s := range []string{n.Template, n.Agent} {
		if s != "" {
			meta = append(meta, s)
		}
	}
	if n.Address == m.self {
		meta = append(meta, "この hcq が動いている terminal")
	}
	add(stMuted.Render(strings.Join(meta, " · ")))
	if n.Title != "" {
		add(n.Title)
	}
	add("")
	st, style := agentStatus(*n)
	line := "状態: " + style.Render(st)
	if at := n.StatusAt(); !at.IsZero() {
		line += stMuted.Render(fmt.Sprintf("（%s から、%s）", at.Local().Format("01/02 15:04"), ago(at, now)))
	}
	add(line)
	if n.Parent != "" {
		add("親: " + m.agentName(n.Parent))
	}
	if n.Children > 0 {
		add(fmt.Sprintf("子: %d", n.Children))
	}
	if n.Cwd != "" {
		add("cwd: " + shortHome(n.Cwd))
	}
	if len(n.Labels) > 0 {
		keys := make([]string, 0, len(n.Labels))
		for k := range n.Labels {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var kv []string
		for _, k := range keys {
			kv = append(kv, k+"="+n.Labels[k])
		}
		add("labels: " + strings.Join(kv, " "))
	}
	if !n.Detailed {
		add(stMuted.Render("（hc get が読めていないので、題・labels・経過は出ていない）"))
	}
	add("")
	if n.Rex != nil {
		add(stBold.Render("画面の末尾") + stMuted.Render("（rex capture）"))
	} else {
		add(stBold.Render("画面の末尾") + stMuted.Render("（hc read）"))
	}
	switch {
	case m.screenAddr != n.Address || !m.screenOK:
		add("  " + stMuted.Render("読み込み中…"))
	case m.screenErr != "":
		add("  " + stWarn.Render("読めない: "+m.screenErr))
	case len(m.screenLines) == 0:
		add("  " + stMuted.Render("（空）"))
	}
	if m.screenAddr == n.Address && m.screenOK {
		for _, l := range m.screenLines {
			// 画面の行は折り返さず、幅で切る（折り返すと行数が読めなくなる）
			b = append(b, stMuted.Render(truncate("  "+l, w)))
		}
	}
	add("")
	var keys []string
	switch {
	case n.Rex != nil:
		keys = append(keys, "t・o Rex.app で開く場所を出す（hcq からは開かない）", "y 画面を読む rex capture をコピー")
	case n.Live():
		keys = append(keys, "t 入る（hc attach。ctrl+\\ で戻る）", "o 新しいタブで開く（herdr）", "y hc attach をコピー")
	}
	if m.shells {
		keys = append(keys, ". シェルを隠す")
	} else {
		keys = append(keys, ". シェルも出す")
	}
	add(stMuted.Render(strings.Join(keys, " · ")))
	return m.window(b, h)
}

// shortHome はホームディレクトリの下のパスを ~ から書く
func shortHome(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if p == home {
		return "~"
	}
	if strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}

// agentName は address を「名前（address）」にする。読んだ一覧に無ければ address だけ
func (m Model) agentName(addr string) string {
	for _, n := range m.agents.Nodes {
		if n.Address == addr && n.Name != "" {
			return n.Name + "（" + addr + "）"
		}
	}
	return addr
}

// wordRe は本文から terminal の ID（t96 など）の候補を切り出す。英数字の連なりを 1 語とする
var wordRe = regexp.MustCompile(`[0-9A-Za-z]+`)

// agentRefs は texts に出てくる terminal の ID のうち、エージェントの一覧にあるものを「t96 = 名前（状態）」にして並べる。
// 一覧の address と完全に一致した語だけを拾う（the や tui のような語を ID と取り違えない）。一覧に無い ID（終わった terminal・隠したシェル・ほかの org）は出さない
func (m Model) agentRefs(texts ...string) string {
	if len(m.agents.Nodes) == 0 {
		return ""
	}
	byAddr := make(map[string]agents.Node, len(m.agents.Nodes))
	for _, n := range m.agents.Nodes {
		byAddr[n.Address] = n
	}
	seen := map[string]bool{}
	var parts []string
	for _, t := range texts {
		for _, w := range wordRe.FindAllString(t, -1) {
			n, ok := byAddr[w]
			if !ok || seen[w] {
				continue
			}
			seen[w] = true
			st, _ := agentStatus(n)
			s := w
			if n.Name != "" {
				s += " = " + n.Name
			}
			parts = append(parts, s+"（"+st+"）")
		}
	}
	return strings.Join(parts, " · ")
}

// agentWindow は、エージェントの一覧（幅 w で作った agentRows の entries と sel）を h 行に収める。
// 全部が収まるときはそのまま出す。収まらないときは、末尾から切る代わりに、どの根（司令塔）の行も残し、
// 入らない子孫は根ごとに「… 子 N（working 2）」の 1 行に畳む。選んでいる行はいつも出す（j / k で動かしたとき）。
//   - 畳んだ行は根の並びの順に配る。行が足りず畳んだ行を置けない根は、根の行に同じ知らせを添える
//   - 子孫は根ごとに順番に 1 行ずつ、木の並び（深さ優先）の先頭から開く。最後の 1 つは畳んだ行と入れ替えて開く
//   - 根だけでも h 行を超えるときは、子孫をすべて隠して根だけを並べ（子孫のある根には知らせを添える）、選んでいる行が見えるように切る
//
// note は区画の見出しに添える、畳んだ（隠した）ことの知らせ
func (m Model) agentWindow(w int, entries [][]string, sel, h int) (lines []string, note string) {
	if h <= 0 || len(entries) == 0 {
		return nil, ""
	}
	total := 0
	for _, e := range entries {
		total += len(e)
	}
	nodes := m.agents.Nodes
	off := len(entries) - len(nodes) // 先頭のエラーの行
	if total <= h || off < 0 {
		l, first, last := windowEntries(entries, sel, h)
		return l, rangeNote(first, last, len(entries))
	}
	var head []string
	for _, e := range entries[:off] {
		head = append(head, e...)
	}
	budget := h - len(head)
	selNode := sel - off
	if selNode < 0 || selNode >= len(nodes) {
		selNode = -1
	}

	// 根ごとのまとまり。nodes は深さ優先なので、次の根までが子孫
	type group struct {
		root  int
		desc  []int
		shown map[int]bool
		fold  bool // 畳んだ行を置く
	}
	var groups []*group
	for i, n := range nodes {
		if n.Depth == 0 || len(groups) == 0 {
			groups = append(groups, &group{root: i, shown: map[int]bool{}})
			continue
		}
		g := groups[len(groups)-1]
		g.desc = append(g.desc, i)
		if i == selNode {
			g.shown[i] = true // 選んでいる子孫はいつも出す
		}
	}
	hiddenOf := func(g *group) []agents.Node {
		var out []agents.Node
		for _, d := range g.desc {
			if !g.shown[d] {
				out = append(out, nodes[d])
			}
		}
		return out
	}
	shownCount := 0
	for _, g := range groups {
		shownCount += len(g.shown)
	}
	idW := m.agentIDWidth()
	now := m.now()
	// rootLine は根の行。畳んだ行を置かずに子孫を隠した根には、知らせを添える
	rootLine := func(g *group) string {
		if hidden := hiddenOf(g); len(hidden) > 0 && !g.fold {
			return m.agentLine(nodes[g.root], idW, w, now, foldSummary(hidden))
		}
		return entries[off+g.root][0]
	}
	// render は根・出す子孫・畳んだ行の順に並べた行と、選んでいる行の位置を返す
	render := func() (out [][]string, at int) {
		at = -1
		for _, g := range groups {
			if g.root == selNode {
				at = len(out)
			}
			out = append(out, []string{rootLine(g)})
			for _, d := range g.desc {
				if g.shown[d] {
					if d == selNode {
						at = len(out)
					}
					out = append(out, entries[off+d])
				}
			}
			if g.fold {
				out = append(out, []string{" " + pad("", idW) + "   " + stMuted.Render(foldSummary(hiddenOf(g)))})
			}
		}
		return out, at
	}
	hiddenTotal := len(nodes) - len(groups) - shownCount

	if len(groups)+shownCount > budget {
		// 根だけでも収まらない。根（と選んでいる子孫）だけを並べ、選んでいる行が見えるように切る
		short, at := render()
		l, first, last := windowEntries(short, at, budget)
		return append(head, l...), fmt.Sprintf("（子 %d を隠した · %d〜%d / %d）", hiddenTotal, first+1, last, len(short))
	}

	left := budget - len(groups) - shownCount
	// 畳んだ行を根の順に配る。置けなかった根は、根の行に知らせを添える
	for _, g := range groups {
		if len(g.desc) > len(g.shown) && left > 0 {
			g.fold = true
			left--
		}
	}
	// 子孫を根ごとに 1 行ずつ開く。隠したものが 1 つだけなら、畳んだ行と入れ替える（行は増えない）
	for {
		opened := false
		for _, g := range groups {
			hidden := len(g.desc) - len(g.shown)
			if hidden == 0 || !g.fold {
				continue
			}
			next := -1
			for _, d := range g.desc {
				if !g.shown[d] {
					next = d
					break
				}
			}
			switch {
			case hidden == 1:
				g.shown[next], g.fold = true, false
			case left > 0:
				g.shown[next] = true
				left--
			default:
				continue
			}
			opened = true
		}
		if !opened {
			break
		}
	}
	out, _ := render()
	folded := 0
	for _, g := range groups {
		folded += len(g.desc) - len(g.shown)
	}
	lines = head
	for _, e := range out {
		lines = append(lines, e...)
	}
	return lines, fmt.Sprintf("（子 %d を畳んだ）", folded)
}

// foldSummary は畳んだ子孫の 1 行。working・blocked・error の数を添える（終わった terminal は数えない）
func foldSummary(hidden []agents.Node) string {
	c := map[string]int{}
	for _, n := range hidden {
		if n.Live() {
			c[n.Status]++
		}
	}
	var parts []string
	for _, s := range []string{"working", "blocked", "error"} {
		if c[s] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", s, c[s]))
		}
	}
	s := fmt.Sprintf("… 子 %d", len(hidden))
	if len(parts) > 0 {
		s += "（" + strings.Join(parts, " · ") + "）"
	}
	return s
}
