// Package tui はキュー・進行中の依頼・プランをターミナルで見る画面
//
// ファイルの分け方:
//
//	tui.go       Model、読み込み、Update、区画をまたぐキー
//	agents.go    エージェントの区画（hc の terminal の木・詳細・hc attach）
//	queue.go     キューの区画（一覧・詳細・回答と打ち返し）
//	requests.go  進行中の区画（依頼の一覧・詳細・閉じる）
//	plans.go     プランの区画（一覧・詳細・md を開く）
//	layout.go    画面の組み立て（ダッシュボードとタブ）、ヘッダー、入力欄
//	column.go    1 列の画面（区画を縦に並べ、Enter で詳細を開く）と、並べ方の決め方
//	scroll.go    詳細のスクロール（詳細の大きさ、出している範囲、動かすキー）
//	help.go      キー一覧
package tui

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/inari111/hcq/internal/agents"
	"github.com/inari111/hcq/internal/deliver"
	"github.com/inari111/hcq/internal/overview"
	"github.com/inari111/hcq/internal/plan"
	"github.com/inari111/hcq/internal/queue"
)

type mode int

const (
	modeNormal mode = iota
	modeDraft       // コメントを下書きする
	modeReject      // 差し戻す理由を書く
	modeReply       // AI に返すコメントを書く（項目は開いたまま）
)

// pane は区画。ダッシュボードでは左に上から並び、狭い画面ではタブになる。並びは panes で決める
type pane int

const (
	paneRequests pane = iota // 進行中
	paneQueue                // キュー
	panePlans                // プラン
	paneAgents               // エージェント（hc の terminal の木）
)

// 読み直しの間隔。キューは手元のファイルだけなので短く、進行中は hc を呼ぶので長くする
const (
	queueEvery = 2 * time.Second
	boardEvery = 10 * time.Second
	plansEvery = 30 * time.Second
	hcTimeout  = 10 * time.Second
)

type Model struct {
	svc       *deliver.Service
	src       *overview.Source // 進行中の依頼とプランの出どころ。nil ならキューの区画だけを出す
	orgs      []string         // タブに並べる org（dirOrgs と agentOrgs を MergeOrgs で合わせたもの）。切り替えの並びは all, orgs[0], orgs[1] ...
	dirOrgs   []string         // queue か requests がある org（loadList で読む）
	agentOrgs []string         // live な司令塔の名前（loadAgents で読む）。queue も requests も無い org でも、これでタブに出す
	org       string           // 表示中の org。空なら all（全 org をまとめて出す）
	showAll   bool             // 回答済み・後回し・完了した依頼・終わったプラン・終わった terminal も出す
	focus     pane
	layout    string // --layout の値（auto / wide / column）。空ならキューだけの画面の並べ方
	showPlans bool   // プランの区画を出す（--plans）。既定では出さず、プランの走査もしない
	open      bool   // 1 列で、詳細を開いている

	// キュー
	items  []queue.Item
	selOrg string // 選んでいる項目の org。id はキューの中でしか一意でないので (org, id) で指す
	selID  string
	detail *queue.Item
	body   string
	drafts map[string]string // key は itemKey

	// 進行中
	board    overview.Board
	boardErr string
	boardOK  bool   // 一度でも読めたか。読めるまでは「読み込み中」と出す
	selReq   string // itemKey(org, id)
	closeArm string // x を 1 回押した依頼。もう一度 x で閉じる

	// プラン
	plans    []plan.Plan
	plansErr string
	plansOK  bool
	selPlan  string // プランの md の絶対パス

	// エージェント
	agents      agents.Snapshot
	agentsErr   string // hc ls が失敗した理由。前回読めた一覧は agents に残す
	agentsOK    bool
	selAgent    string // address
	shells      bool   // 素のシェルも出す（. で切り替える）
	self        string // hcq が動いている terminal の address（HC_TERMINAL_ID）。そこには入らない
	herdrWS     string // hcq が動いている herdr の workspace（HERDR_ENV=1 のときの HERDR_WORKSPACE_ID）。空なら herdr の外
	opening     bool   // o で herdr のタブを開いている途中。続けて押したときに、同じ名前のタブを 2 つ作らないため
	screenSeq   int    // 選び直すたびに増やす。古い screenTickMsg を捨てる
	screenAddr  string // screenLines を読んだ terminal
	screenOK    bool
	screenLines []string
	screenErr   string

	mode   mode
	input  editor
	status string
	busy   bool
	help   bool
	scroll int
	width  int
	height int
}

// New は画面を用意する。org は最初に選ぶ org（空なら all）
func New(svc *deliver.Service, org string) Model {
	return Model{svc: svc, org: org, drafts: map[string]string{}, focus: paneQueue, self: os.Getenv("HC_TERMINAL_ID"), herdrWS: herdrWorkspace()}
}

// WithLayout は並べ方（auto / wide / column）を決める
func (m Model) WithLayout(layout string) Model {
	m.layout = layout
	return m
}

// WithPlans はプランの区画を出すかを決める（--plans）。出さないときは、プランの走査もしない
func (m Model) WithPlans(on bool) Model {
	m.showPlans = on
	return m
}

// WithSource は進行中の依頼とプランの出どころを持たせる
func (m Model) WithSource(src *overview.Source) Model {
	m.src = src
	return m
}

// Run は画面を開く。layout は auto / wide / column。plans が true ならプランの区画も出す
func Run(svc *deliver.Service, src *overview.Source, org, layout string, plans bool) error {
	_, err := tea.NewProgram(New(svc, org).WithSource(src).WithLayout(layout).WithPlans(plans)).Run()
	return err
}

func itemKey(org, id string) string { return org + "/" + id }

func (m Model) selKey() string { return itemKey(m.selOrg, m.selID) }

// panes は出す区画を上から並べる
func (m Model) panes() []pane {
	if m.src == nil {
		return []pane{paneQueue}
	}
	var ps []pane
	if m.hasAgents() {
		ps = append(ps, paneAgents)
	}
	ps = append(ps, paneRequests, paneQueue)
	if m.showPlans {
		ps = append(ps, panePlans)
	}
	return ps
}

type tickMsg struct{}
type boardTickMsg struct{}
type plansTickMsg struct{}

type listMsg struct {
	org   string
	items []queue.Item
	orgs  []string
	err   error
}
type detailMsg struct {
	item queue.Item
	body string
	err  error
}
type boardMsg struct {
	org   string
	all   bool
	board overview.Board
	err   error
}
type plansMsg struct {
	org   string
	all   bool
	plans []plan.Plan
	err   error
}
type doneMsg struct {
	text        string
	reload      bool
	clearDraft  string // 送り終えた下書きの key。項目が一覧に残るので、下書きを消す
	reloadBoard bool   // 依頼を閉じた・送り直したので、進行中を読み直す
}

func tick() tea.Cmd {
	return tea.Tick(queueEvery, func(time.Time) tea.Msg { return tickMsg{} })
}

func boardTick() tea.Cmd {
	return tea.Tick(boardEvery, func(time.Time) tea.Msg { return boardTickMsg{} })
}

func plansTick() tea.Cmd {
	return tea.Tick(plansEvery, func(time.Time) tea.Msg { return plansTickMsg{} })
}

func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.loadList(), tick()}
	if m.src != nil {
		cmds = append(cmds, m.loadBoard(), boardTick())
	}
	if m.src != nil && m.showPlans {
		cmds = append(cmds, m.loadPlans(), plansTick())
	}
	if m.hasAgents() {
		cmds = append(cmds, m.loadAgents(), agentsTick())
	}
	return tea.Batch(cmds...)
}

func (m Model) loadList() tea.Cmd {
	qs, org, all := m.svc.Queues, m.org, m.showAll
	return func() tea.Msg {
		orgs, err := qs.Orgs()
		if err != nil {
			return listMsg{org: org, err: err}
		}
		// queue も requests も無い org（エージェントだけでタブに出た org）は、キューを空として返す。
		// タブから消えたかどうかは gotList と gotAgents の syncOrgs が決める
		if org != "" && !containsOrg(orgs, org) {
			return listMsg{org: org, orgs: orgs}
		}
		items, err := qs.List(org, queue.Filter{All: all})
		return listMsg{org, items, orgs, err}
	}
}

func (m Model) loadDetail() tea.Cmd {
	org, id, qs := m.selOrg, m.selID, m.svc.Queues
	if id == "" {
		return nil
	}
	return func() tea.Msg {
		st, err := qs.Store(org)
		if err != nil {
			return detailMsg{err: err}
		}
		it, body, err := st.Get(id)
		return detailMsg{it, body, err}
	}
}

// loadBoard は進行中の依頼を読む。hc を呼ぶので tea.Cmd の中で、時間を区切って呼ぶ
func (m Model) loadBoard() tea.Cmd {
	src, org, all := m.src, m.org, m.showAll
	if src == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), hcTimeout)
		defer cancel()
		b, err := src.LoadRequests(ctx, org, all)
		return boardMsg{org, all, b, err}
	}
}

// loadPlans はプランを走査する。プランの区画を出さないとき（--plans が無いとき）は走らせない
func (m Model) loadPlans() tea.Cmd {
	src, org, all := m.src, m.org, m.showAll
	if src == nil || !m.showPlans {
		return nil
	}
	return func() tea.Msg {
		ps, err := src.LoadPlans(org, all)
		return plansMsg{org, all, ps, err}
	}
}

// reloadAll は org や tab を切り替えたときに、区画を読み直す
func (m Model) reloadAll() tea.Cmd {
	return tea.Batch(m.loadList(), m.loadBoard(), m.loadPlans(), m.loadAgents())
}

// containsOrg は orgs に org があるかを、大文字小文字を無視して返す。--org MyOrg のように、
// 大文字小文字を区別しないファイルシステムでディレクトリ名と違う綴りで選んだ org も、一覧にあるとみなす
func containsOrg(orgs []string, org string) bool {
	return slices.ContainsFunc(orgs, func(o string) bool { return strings.EqualFold(o, org) })
}

// syncOrgs はタブの並び（orgs）を作り直す。表示中の org がタブから消えたら（queue も requests も、
// live な司令塔も無くなったら）all に戻し、区画を読み直す Cmd を返す。エージェントを一度も読めていない間は、
// エージェントだけの org かどうかが分からないので戻さない
func (m *Model) syncOrgs() tea.Cmd {
	live := m.agentOrgs
	if m.svc.Queues.Dir != "" {
		live = nil // --dir / HCQ_DIR のときは、そのキュー 1 つだけを扱う
	}
	m.orgs = agents.MergeOrgs(m.dirOrgs, live)
	if m.org == "" || containsOrg(m.orgs, m.org) || (m.hasAgents() && !m.agentsOK) {
		return nil
	}
	m.status = "org " + m.org + " のキューも依頼の記録も、動いている司令塔も無くなったので all に戻した"
	m.org = ""
	m.scroll, m.open = 0, false
	return m.reloadAll()
}

// switchOrg は all, orgs[0], orgs[1] ... の並びで表示する org を delta だけ動かす
func (m Model) switchOrg(delta int) (tea.Model, tea.Cmd) {
	scopes := append([]string{""}, m.orgs...)
	i := 0
	for j, o := range scopes {
		if o == m.org {
			i = j
		}
	}
	i = (i + delta + len(scopes)) % len(scopes)
	m.org = scopes[i]
	m.scroll, m.open = 0, false
	return m, m.reloadAll()
}

// switchPane は区画を delta だけ動かす（v / V）。エージェントの区画に移ったら、選んでいる行の画面を読む
func (m Model) switchPane(delta int) (Model, tea.Cmd) {
	ps := m.panes()
	i := 0
	for j, p := range ps {
		if p == m.focus {
			i = j
		}
	}
	m.focus = ps[(i+delta+len(ps))%len(ps)]
	m.scroll, m.open = 0, false
	return m, m.scheduleScreen()
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case tickMsg:
		return m, tea.Batch(m.loadList(), tick())
	case boardTickMsg:
		return m, tea.Batch(m.loadBoard(), boardTick())
	case plansTickMsg:
		if !m.showPlans {
			return m, nil // プランの区画を出さないときは走査しない（Init でも始めない）
		}
		return m, tea.Batch(m.loadPlans(), plansTick())
	case agentsTickMsg:
		cmds := []tea.Cmd{m.loadAgents(), agentsTick()}
		if m.focus == paneAgents {
			cmds = append(cmds, m.loadScreen())
		}
		return m, tea.Batch(cmds...)
	case agentsMsg:
		if msg.org != m.org || msg.shells != m.shells || msg.all != m.showAll {
			return m, nil // 切り替える前に読み始めたもの
		}
		cmd := m.gotAgents(msg)
		return m, cmd
	case screenTickMsg:
		if msg.seq != m.screenSeq || m.focus != paneAgents {
			return m, nil
		}
		return m, m.loadScreen()
	case screenMsg:
		m.gotScreen(msg)
		return m, nil
	case attachDoneMsg:
		if msg.err != nil {
			m.status = "hc attach " + msg.address + " に失敗した: " + msg.err.Error()
		} else {
			m.status = "hc attach " + msg.address + " から戻った"
		}
		return m, tea.Batch(m.loadAgents(), m.loadScreen())
	case openDoneMsg:
		m.opening = false
		m.status = msg.text()
		return m, nil
	case listMsg:
		return m.gotList(msg)
	case detailMsg:
		if msg.err != nil {
			m.detail = nil
			m.status = msg.err.Error()
			return m, nil
		}
		if msg.item.Org != m.selOrg || msg.item.ID != m.selID {
			return m, nil
		}
		if m.detail == nil || itemKey(m.detail.Org, m.detail.ID) != m.selKey() {
			if m.focus == paneQueue {
				m.scroll = 0
			}
		}
		m.detail, m.body = &msg.item, msg.body
		return m, nil
	case boardMsg:
		if msg.org != m.org || msg.all != m.showAll {
			return m, nil // 切り替える前に読み始めたもの
		}
		m.gotBoard(msg)
		return m, nil
	case plansMsg:
		if msg.org != m.org || msg.all != m.showAll {
			return m, nil
		}
		m.gotPlans(msg)
		return m, nil
	case doneMsg:
		m.busy = false
		m.status = msg.text
		if msg.clearDraft != "" {
			delete(m.drafts, msg.clearDraft)
		}
		var cmds []tea.Cmd
		if msg.reload {
			cmds = append(cmds, m.loadList())
		}
		if msg.reloadBoard {
			cmds = append(cmds, m.loadBoard())
		}
		return m, tea.Batch(cmds...)
	case tea.KeyPressMsg:
		if m.mode != modeNormal {
			return m.updateInput(msg)
		}
		return m.updateNormal(msg)
	case tea.PasteMsg:
		// 貼り付けはキーとは別に、改行を含んだまま 1 つで届く。入力欄が開いていなければ捨てる
		if m.mode != modeNormal {
			m.input.insert([]rune(msg.Content))
		}
		return m, nil
	}
	return m, nil
}

func (m Model) gotList(msg listMsg) (tea.Model, tea.Cmd) {
	if msg.org != m.org {
		return m, nil // 切り替える前に読み始めた一覧
	}
	if msg.err != nil {
		if errors.Is(msg.err, queue.ErrNoQueue) && m.org != "" {
			m.status = "org " + m.org + " のキューも依頼の記録も無くなったので all に戻した"
			m.org = ""
			return m, m.reloadAll()
		}
		m.status = "読み込めない: " + msg.err.Error()
		return m, nil
	}
	m.items, m.dirOrgs = msg.items, msg.orgs
	if cmd := m.syncOrgs(); cmd != nil {
		return m, cmd
	}
	if m.selIndex() < 0 {
		m.selOrg, m.selID = "", ""
		if len(m.items) > 0 {
			m.selectItem(m.items[0])
		}
	}
	if m.selID == "" {
		m.detail = nil
		return m, nil
	}
	return m, m.loadDetail()
}

func (m Model) updateNormal(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.help {
		m.help = false
		return m, nil
	}
	key := k.String()
	if key != "x" {
		m.closeArm = ""
	}
	switch key {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "esc":
		// 詳細の位置は残す。下の区画と広げた画面で、読んでいたところを続けて読める
		m.open = false
		return m, nil
	case "enter":
		// 1 列では、選んでいる項目の詳細を列いっぱいに開く。下の区画で読んでいた位置から出す
		if m.columnList() {
			m.open = true
		}
		return m, nil
	case "L":
		return m.toggleLayout(), nil
	}
	// 詳細を動かすキー。1 列で詳細を広げているときは j / k も詳細を動かすので、一覧の移動より先に見る
	if next, ok := m.updateScroll(key); ok {
		return next, nil
	}
	switch key {
	case "j", "down":
		return m.move(1)
	case "k", "up":
		return m.move(-1)
	case "n", "p":
		// 広げた詳細では j / k が詳細を動かすので、前後の項目へは n / p で移る（詳細は先頭から出す）。
		// ふだんの画面では j / k で移れるので、n / p は効かせない
		if !m.detailOpen() {
			return m, nil
		}
		if key == "n" {
			return m.move(1)
		}
		return m.move(-1)
	case "?":
		m.help = true
		return m, nil
	case "tab":
		m.showAll = !m.showAll
		return m, m.reloadAll()
	case "]", "right":
		return m.switchOrg(1)
	case "[", "left":
		return m.switchOrg(-1)
	case "v":
		return m.switchPane(1)
	case "V":
		return m.switchPane(-1)
	}
	switch m.focus {
	case paneAgents:
		return m.updateAgents(key)
	case paneRequests:
		return m.updateRequests(key)
	case panePlans:
		return m.updatePlans(key)
	}
	return m.updateQueue(key)
}

// move は選んでいる区画の中で delta だけ動く
func (m Model) move(delta int) (tea.Model, tea.Cmd) {
	switch m.focus {
	case paneAgents:
		return m.moveAgent(delta)
	case paneRequests:
		return m.moveRequest(delta), nil
	case panePlans:
		return m.movePlan(delta), nil
	}
	return m.moveItem(delta)
}

func (m Model) run(fn func() (string, error)) tea.Cmd {
	return func() tea.Msg {
		text, err := fn()
		if err != nil {
			return doneMsg{text: err.Error(), reload: true}
		}
		return doneMsg{text: text, reload: true}
	}
}

// now は経過時間の表示に使う時刻。テストでは Source.Now で固定できる
func (m Model) now() time.Time {
	if m.src != nil && m.src.Now != nil {
		return m.src.Now()
	}
	return time.Now()
}
