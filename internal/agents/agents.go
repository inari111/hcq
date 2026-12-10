// Package agents は hc の live な terminal（All なら終わった terminal も）と、Rex で動く org のタブを、親子の木にして並べる。
// TUI のエージェントの区画が使う
//
// hc ls を毎回読み、表示に出すものだけ hc get で title・labels・status_ms を足す。
// hc get は回数が増えるので、hc ls の中身が変わったものか、しばらくたったものだけ読み直す。
// Rex で動く org（<HCQ_ROOT>/<org>/rex がある org）のタブは、Rex のセッション <org> を読んで作り、hc は呼ばない
package agents

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/rex"
)

// MaxAge は hc get の結果を使い回す長さ。hc ls の中身が変わらなくても、これを過ぎたら読み直す（title が変わるため）
const MaxAge = 60 * time.Second

// getWorkers は hc get を同時に呼ぶ数
const getWorkers = 4

// Node は木の 1 行
type Node struct {
	hc.Terminal
	Depth    int  // 根が 0
	Shell    bool // 素のシェル（エージェントでない）
	Detailed bool // hc get で読めた（title・labels・status_ms が入っている）
	Children int  // 見えている子の数
}

// Snapshot は 1 回の読み込みの結果
type Snapshot struct {
	Nodes  []Node // 木を深さ優先で並べたもの
	Hidden int    // 範囲の中で、隠したシェルの数
	// Orgs は live な司令塔（template が commander）の名前を、名前の順に並べたもの。org で絞る前の hc ls から作るので、
	// どの org を選んでいても同じになる。TUI はこれを org のタブに足す（MergeOrgs）
	Orgs []string
	// OrgsOK は、Orgs を hc ls から作ったか。hc を読まなかったとき（Rex で動く org を選んでいるときなど）と、
	// hc から読めなかったときは false で、TUI は前の Orgs を使い続ける
	OrgsOK bool
	// Err は、読む先の一部（hc か、Rex で動く org のどれか）から読めなかった理由。そのぶんの行は Nodes に無い。全部読めたら nil
	Err *SourceError
}

// SourceError は、どこ（hc か Rex）から読めなかったかを添えたエラー
type SourceError struct {
	From string // hc か Rex。両方なら「hc・Rex」
	Err  error
}

func (e *SourceError) Error() string { return e.From + " から読めない: " + e.Err.Error() }
func (e *SourceError) Unwrap() error { return e.Err }

// Options は読み込みの指定
type Options struct {
	Org    string // 空なら all（全部）
	Shells bool   // 素のシェルも出す
	All    bool   // 終わった terminal も出す（hc ls --all）
	// Orgs は hcq が知っている org（キューか依頼の記録がある org）。名前の接頭辞（<org>-）で、ほかの org の terminal を見分けるのに使う
	Orgs []string
}

// Loader は hc と Rex から木を読む。キャッシュを持つのでポインタで使う。複数の goroutine から呼んでよい
type Loader struct {
	HC  hc.Client
	Rex *rex.Reader // Rex で動く org のタブを読む。nil なら、そうした org は「Rex から読めない」
	// Queues は、hcq が知っている org と、そのうち Rex で動く org（印のある org）を見分けるのに使う。nil なら全部 hc から読む
	Queues *queue.Registry
	Src    string           // HCQ_SRC。cwd で org を見分けるのに使う。空なら cwd では見分けない
	Now    func() time.Time // キャッシュの古さの判定に使う。nil なら time.Now

	mu    sync.Mutex
	cache map[string]entry
}

type entry struct {
	key string
	t   hc.Terminal
	at  time.Time
}

func (l *Loader) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

// shellNames は素のシェルとみなす agent
var shellNames = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "fish": true, "dash": true, "ksh": true,
	"tcsh": true, "csh": true, "nu": true, "pwsh": true, "login": true,
}

// IsShell は terminal が素のシェルかを返す。status を報告している・template がある・agent がシェル名でないものはエージェント
func IsShell(t hc.Terminal) bool {
	if t.Status != "" || t.Template != "" {
		return false
	}
	a := strings.TrimPrefix(filepath.Base(t.Agent), "-")
	return t.Agent == "" || shellNames[a]
}

// cacheKey は hc get を読み直すかを決める、hc ls の中身
func cacheKey(t hc.Terminal) string {
	return fmt.Sprintf("%s|%s|%d|%s|%s|%s", t.Status, t.State, t.Turn, t.Name, t.Parent, t.Template)
}

// Load は木を返す。hc で動く org の terminal は hc ls（と hc get）から、Rex で動く org のタブは Rex から読む
//
//   - org を選んでいて、その org が Rex で動くなら、Rex のセッション <org> だけを読み、hc は呼ばない
//   - all で、hcq が知っている org の全部が Rex で動くなら、hc は呼ばない。hc で動く org が 1 つでもあれば、今までどおり hc も読む
//   - 読む先が 1 つだけで、それが失敗したらエラーを返す。読む先が複数で、一部だけ失敗したら、読めた分の木と Snapshot.Err を返す。
//     全部失敗したら *SourceError を返す
//   - hc get の失敗は、その行を hc ls の情報だけで出す
func (l *Loader) Load(ctx context.Context, opt Options) (Snapshot, error) {
	rexOrgs, useHC := l.sources(opt.Org)
	if len(rexOrgs) == 0 {
		return l.loadHC(ctx, opt)
	}
	var snap Snapshot
	var from, msgs []string
	ok := 0
	if useHC {
		s, err := l.loadHC(ctx, opt)
		if err != nil {
			from, msgs = append(from, "hc"), append(msgs, err.Error())
		} else {
			snap, ok = s, ok+1
		}
	}
	for _, st := range l.Rex.Sessions(ctx, rexOrgs) {
		if st.Err != nil {
			from, msgs = append(from, "Rex"), append(msgs, st.Name+": "+st.Err.Error())
			continue
		}
		ok++
		nodes, hidden := rexNodes(st, opt.Shells)
		snap.Nodes = append(snap.Nodes, nodes...)
		snap.Hidden += hidden
	}
	if len(msgs) == 0 {
		return snap, nil
	}
	e := &SourceError{From: strings.Join(slices.Compact(from), "・"), Err: errors.New(strings.Join(msgs, " / "))}
	if ok == 0 {
		return Snapshot{}, e
	}
	snap.Err = e
	return snap, nil
}

// sources は読む先を決める。rexOrgs は Rex から読む org、useHC は hc も読むか
func (l *Loader) sources(org string) (rexOrgs []string, useHC bool) {
	q := l.Queues
	if q == nil || q.Dir != "" {
		return nil, true
	}
	if org != "" {
		if q.Rex(org) {
			return []string{org}, false
		}
		return nil, true
	}
	orgs, err := q.Orgs()
	if err != nil || len(orgs) == 0 {
		return nil, true
	}
	for _, o := range orgs {
		if q.Rex(o) {
			rexOrgs = append(rexOrgs, o)
		} else {
			useHC = true
		}
	}
	return rexOrgs, useHC
}

// rexNodes は、Rex のセッション 1 つ（Rex で動く org）のペインを木にする。司令塔のタブ（<org>-commander）で Claude Code が動いていれば、
// それを根にして、ほかのペインを子にする。司令塔がいなければ、全部を根にする。
// Claude Code が動いていないペインは素のシェルとして扱い、shells が false なら隠して数える
func rexNodes(st rex.SessionState, shells bool) (nodes []Node, hidden int) {
	var root *rex.Pane
	for i, p := range st.Panes {
		if p.Tab == rex.CommanderTab(st.Name) && p.Claude != nil {
			root = &st.Panes[i]
			break
		}
	}
	var kids []Node
	for _, p := range st.Panes {
		if root != nil && p.Block == root.Block {
			continue
		}
		t := paneTerminal(st.Name, p)
		if IsShell(t) && !shells {
			hidden++
			continue
		}
		kids = append(kids, Node{Terminal: t, Shell: IsShell(t), Detailed: true})
	}
	if root == nil {
		return kids, hidden
	}
	nodes = append(nodes, Node{Terminal: paneTerminal(st.Name, *root), Detailed: true, Children: len(kids)})
	for _, k := range kids {
		k.Depth = 1
		k.Parent = root.Block
		nodes = append(nodes, k)
	}
	return nodes, hidden
}

// paneTerminal は Rex のペインを木の行（hc.Terminal の形）にする。Claude Code が動いていれば、Rex に報告した状態・文・時刻を入れる。
// 動いていなければ、素のシェル（agent も status も無い、動いている terminal）にする
func paneTerminal(org string, p rex.Pane) hc.Terminal {
	t := hc.Terminal{Address: p.Block, Name: cmp.Or(p.Tab, p.Block), State: hc.StateLive, Rex: rex.NewPlace(org, p.Tab, p.Block)}
	if c := p.Claude; c != nil {
		t.Agent = rex.AppClaude
		t.Status = c.State
		t.Title = c.Msg
		if !c.UpdatedAt.IsZero() {
			t.StatusMS = c.UpdatedAt.UnixMilli()
		}
	}
	return t
}

// loadHC は hc ls を読んで木を返す。hc ls が失敗したらエラーを返す
func (l *Loader) loadHC(ctx context.Context, opt Options) (Snapshot, error) {
	if l.HC == nil {
		return Snapshot{}, fmt.Errorf("hc が設定されていない")
	}
	live, err := l.HC.List(ctx, hc.ListOptions{All: opt.All})
	if err != nil {
		return Snapshot{}, err
	}
	labelled := map[string]bool{}
	if opt.Org != "" {
		ts, err := l.HC.List(ctx, hc.ListOptions{All: opt.All, Labels: map[string]string{"org": opt.Org}})
		if err != nil {
			return Snapshot{}, err
		}
		for _, t := range ts {
			labelled[t.Address] = true
		}
	}

	snap := Snapshot{OrgsOK: true}
	snap.Orgs = commanderOrgs(live)

	byAddr := map[string]hc.Terminal{}
	for _, t := range live {
		byAddr[t.Address] = t
	}
	// parent をたどる。live でない親で止まる。輪になっていても止まる
	ancestors := func(t hc.Terminal) []string {
		var out []string
		seen := map[string]bool{t.Address: true}
		for p := t.Parent; p != "" && !seen[p]; {
			pt, ok := byAddr[p]
			if !ok {
				break
			}
			seen[p] = true
			out = append(out, p)
			p = pt.Parent
		}
		return out
	}
	// decide は terminal 1 つだけで、選んだ org のものかが決まるかを返す。決まる順は
	//   1. label org=<org> がある（hc ls --label で見る。ほかの org の label は hc ls では見えない）
	//   2. 名前が既知の org と同じ（司令塔）か「<org>-」で始まる（司令塔が付ける子の名前）。長い org を先に当てる
	//   3. template が commander で名前がある（知らない org の司令塔）。選んだ org のものではない
	decide := func(t hc.Terminal) (in, ok bool) {
		if labelled[t.Address] {
			return true, true
		}
		if o := nameOrg(t.Name, append([]string{opt.Org}, opt.Orgs...)); o != "" {
			return strings.EqualFold(o, opt.Org), true
		}
		if t.Template == "commander" && t.Name != "" {
			return false, true
		}
		return false, false
	}
	// matched は、自分から親へたどって最初に決まったもので決める。どれでも決まらなければ、cwd が <HCQ_SRC>/<Org> の下にあるか
	// （自分か祖先）で決める。cwd を後にするのは、ほかの org の司令塔が同じディレクトリで動いていることがあるため
	matched := func(t hc.Terminal) bool {
		chain := []hc.Terminal{t}
		for _, a := range ancestors(t) {
			chain = append(chain, byAddr[a])
		}
		for _, c := range chain {
			if in, ok := decide(c); ok {
				return in
			}
		}
		for _, c := range chain {
			if l.underOrg(c.Cwd, opt.Org) {
				return true
			}
		}
		return false
	}

	visible := map[string]bool{}
	var order []hc.Terminal
	for _, t := range live {
		if opt.Org != "" && !matched(t) {
			continue
		}
		if IsShell(t) && !opt.Shells {
			snap.Hidden++
			continue
		}
		visible[t.Address] = true
		order = append(order, t)
	}

	details := l.details(ctx, order)

	// 見える親は、いちばん近い見える祖先
	children := map[string][]string{}
	var roots []string
	for _, t := range order {
		parent := ""
		for _, a := range ancestors(t) {
			if visible[a] {
				parent = a
				break
			}
		}
		if parent == "" {
			roots = append(roots, t.Address)
		} else {
			children[parent] = append(children[parent], t.Address)
		}
	}
	done := map[string]bool{}
	var walk func(addr string, depth int)
	walk = func(addr string, depth int) {
		if done[addr] {
			return
		}
		done[addr] = true
		t := byAddr[addr]
		n := Node{Terminal: t, Depth: depth, Shell: IsShell(t), Children: len(children[addr])}
		if g, ok := details[addr]; ok {
			n.Terminal = merge(t, g)
			n.Detailed = true
		}
		snap.Nodes = append(snap.Nodes, n)
		for _, c := range children[addr] {
			walk(c, depth+1)
		}
	}
	for _, r := range roots {
		walk(r, 0)
	}
	// parent が輪になっていて根から届かないものも落とさず、根として出す
	for _, t := range order {
		walk(t.Address, 0)
	}
	return snap, nil
}

// merge は hc ls の行に、hc get で読んだものを足す。status などは hc ls のほうが新しいので残す
func merge(ls, get hc.Terminal) hc.Terminal {
	out := ls
	out.Labels = get.Labels
	out.Title = get.Title
	if get.Status == ls.Status {
		out.StatusMS = get.StatusMS
	}
	if out.Template == "" {
		out.Template = get.Template
	}
	if out.Cwd == "" {
		out.Cwd = get.Cwd
	}
	return out
}

// details は ts の hc get を、キャッシュを使いながら読む。読めなかったものは結果に入れない
func (l *Loader) details(ctx context.Context, ts []hc.Terminal) map[string]hc.Terminal {
	now := l.now()
	out := map[string]hc.Terminal{}
	var need []hc.Terminal
	l.mu.Lock()
	if l.cache == nil {
		l.cache = map[string]entry{}
	}
	for _, t := range ts {
		if e, ok := l.cache[t.Address]; ok && e.key == cacheKey(t) && now.Sub(e.at) < MaxAge {
			out[t.Address] = e.t
		} else {
			need = append(need, t)
		}
	}
	l.mu.Unlock()

	type res struct {
		t   hc.Terminal
		key string
		g   hc.Terminal
		err error
	}
	results := make([]res, len(need))
	var wg sync.WaitGroup
	sem := make(chan struct{}, getWorkers)
	for i, t := range need {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			g, err := l.HC.Get(ctx, t.Address)
			results[i] = res{t, cacheKey(t), g, err}
		}()
	}
	wg.Wait()

	l.mu.Lock()
	defer l.mu.Unlock()
	for _, r := range results {
		if r.err != nil {
			continue
		}
		out[r.t.Address] = r.g
		l.cache[r.t.Address] = entry{key: r.key, t: r.g, at: now}
	}
	// 消えた terminal・今回出さなかった terminal のキャッシュは捨てる
	for addr := range l.cache {
		if _, ok := out[addr]; !ok {
			delete(l.cache, addr)
		}
	}
	return out
}

// commanderOrgs は live な司令塔（template が commander で名前がある）の名前を返す。decide の規則 3 と同じ見分け方。
// 子は親の司令塔で決まるので数えない。hc ls には labels が無いので、ラベル（org=<org>）だけの子からは作れない
func commanderOrgs(ts []hc.Terminal) []string {
	var out []string
	for _, t := range ts {
		if t.Live() && t.Template == "commander" && t.Name != "" && !slices.Contains(out, t.Name) {
			out = append(out, t.Name)
		}
	}
	slices.Sort(out)
	return out
}

// MergeOrgs は org のタブの並びを作る。known（キューか依頼の記録がある org）を今の順のまま先に、
// live の中で、並べ済みの org に名前で当たらないもの（nameOrg。同じ名前か「<org>-」で始まる名前。大文字小文字を無視）を
// 名前の順に後ろへ足す。myorg-x という司令塔は、エージェントの区画の判定（decide の規則 2）で myorg に入るので、別のタブにしない。
// org の名前に使えない名前は足さない
func MergeOrgs(known, live []string) []string {
	out := slices.Clone(known)
	for _, o := range live {
		if !queue.ValidOrg(o) || nameOrg(o, out) != "" {
			continue
		}
		out = append(out, o)
	}
	return out
}

// nameOrg は名前から org を決める。名前が org と同じか「<org>-」で始まるもの（大文字小文字を無視）。当たる org が複数あれば長いほう
func nameOrg(name string, orgs []string) string {
	n := strings.ToLower(name)
	best := ""
	for _, o := range orgs {
		lo := strings.ToLower(o)
		if lo == "" || len(lo) <= len(best) {
			continue
		}
		if n == lo || strings.HasPrefix(n, lo+"-") {
			best = lo
		}
	}
	return best
}

// underOrg は cwd が <Src>/<Org> かその下にあるかを、大文字小文字を無視して返す
func (l *Loader) underOrg(cwd, org string) bool {
	if l.Src == "" || cwd == "" || org == "" {
		return false
	}
	base := strings.ToLower(filepath.Clean(filepath.Join(l.Src, org)))
	c := strings.ToLower(filepath.Clean(cwd))
	return c == base || strings.HasPrefix(c, base+string(filepath.Separator))
}

// ScreenOf は行 t の画面の末尾 n 行を返す。Rex のタブは rex capture、hc の terminal は hc read で読む
func (l *Loader) ScreenOf(ctx context.Context, t hc.Terminal, n int) ([]string, error) {
	if t.Rex != nil {
		text, err := l.Rex.Capture(ctx, t.Rex.Session, t.Rex.Block)
		if err != nil {
			return nil, err
		}
		return TailLines(text, n), nil
	}
	return l.Screen(ctx, t.Address, n)
}

// Screen は terminal の画面の末尾 n 行を返す（hc read）。空行と制御文字は落とす
func (l *Loader) Screen(ctx context.Context, address string, n int) ([]string, error) {
	r, ok := l.HC.(hc.ScreenReader)
	if !ok {
		return nil, fmt.Errorf("この hc では画面を読めない")
	}
	text, err := r.Read(ctx, address)
	if err != nil {
		return nil, err
	}
	return TailLines(text, n), nil
}

// TailLines は text の空でない行のうち、末尾の n 行を返す。制御文字は落とし、NBSP とタブは空白にする
func TailLines(text string, n int) []string {
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimRight(clean(l), " ")
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == ' ':
			return ' '
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0):
			return -1
		}
		return r
	}, s)
}
