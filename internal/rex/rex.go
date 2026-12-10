// Package rex は rex コマンドで、Rex のセッション・タブ・ペインと、ペインで動く Claude Code の状態を読む。
// 状態を変えるコマンド（new・send・window close など）は呼ばない
//
// Rex の CLI では、タブを window、ペインを block と呼ぶ。Rex で動く org では、Rex のセッションの名前が org になり、
// タブの名前が Claude Code の --name（司令塔は <org>-commander、worker は <org>-<作業>）になる
package rex

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// AppClaude は、Claude Code が program_status の記録に書く app の値
const AppClaude = "claude-code"

// CommanderTab は org の司令塔のタブの名前（= Claude Code の --name）。worker のタブは <org>-<作業>
func CommanderTab(org string) string { return org + "-commander" }

// NoAutostart は、rex の呼び出しにいつも付けるオプション。rex は、既定ではサーバーが無いと起動する（rex --help の Global options）。
// 10 秒おきに読み直す hcq の画面が、止めたサーバーを起動し直さないようにするため
const NoAutostart = "--autostart=false"

// terminalCreator は、ターミナルのペインを作った部品の名前（rex window ls の creator_name）。
// program_status は、ターミナルのペインにだけ聞く。ほかの種類のペインがこのメソッドを持つかは確かめていない
const terminalCreator = "com.superlogical.terminal"

// Session は Rex のセッション 1 つ（rex ls --json）
type Session struct {
	ID    string `json:"session_id"`
	Label string `json:"label"`
}

// Window はタブ 1 つ（rex window ls --json）
type Window struct {
	ID      string
	Label   string // タブの名前
	Focused string // 選ばれているペインの block ID
	Blocks  []Block
}

// Block はペイン 1 つ
type Block struct {
	ID      string
	Creator string // ペインを作った部品。ターミナルなら com.superlogical.terminal
}

// Record は program_status の記録 1 件。Claude Code は、作業中・あなた待ち・終わったを、自分で Rex に報告する
type Record struct {
	ID        string    `json:"id,omitempty"`        // 裏のコマンドごとの記録に付く。根の記録には無い
	App       string    `json:"app"`                 // Claude Code なら claude-code
	State     string    `json:"state"`               // working / done / idle / blocked
	Kind      string    `json:"kind,omitempty"`      // blocked のときの理由（question など）
	Msg       string    `json:"msg,omitempty"`       // いましていることの文
	UpdatedAt time.Time `json:"updated_at,omitzero"` // 報告が届いた時刻
}

// Claude は records のうち、Claude Code の根の記録（app が claude-code で、id の無いもの）を返す。
// この記録があれば、そのペインで Claude Code が動いている（design.md の「エージェントが動いているかの見分け方」）。
// Claude Code が終わると記録は消える。ウィンドウがあるかでは見分けない（起動し直された Claude Code が終わると、ウィンドウはシェルとして残るため）
func Claude(records []Record) (Record, bool) {
	for _, r := range records {
		if r.App == AppClaude && r.ID == "" {
			return r, true
		}
	}
	return Record{}, false
}

// Client は rex を読む。テストでは Fake を使う
type Client interface {
	List(ctx context.Context) ([]Session, error)
	Windows(ctx context.Context, session string) ([]Window, error)
	Status(ctx context.Context, session, block string) ([]Record, error)
	Capture(ctx context.Context, session, block string) (string, error)
}

// CLI は rex コマンドを呼ぶ Client。環境変数（REX_SERVER など）は、hcq の環境からそのまま rex に渡る
type CLI struct {
	Path    string        // rex の場所。空なら PATH から探し、無ければ Rex の置き場所（Installed）を見る
	Timeout time.Duration // 1 回の呼び出しの時間切れ。既定は 5 秒
	// Run は rex を引数 args で呼んで標準出力を返す。nil なら exec する（テストで差し替える）。args の先頭はいつも NoAutostart
	Run func(ctx context.Context, args []string) ([]byte, error)
}

// List は rex ls --json を呼ぶ
func (c CLI) List(ctx context.Context) ([]Session, error) {
	b, err := c.run(ctx, "ls", "--json")
	if err != nil {
		return nil, err
	}
	return ParseList(b)
}

// Windows は rex window ls -s <session> --json を呼ぶ
func (c CLI) Windows(ctx context.Context, session string) ([]Window, error) {
	if err := checkTarget("セッション", session); err != nil {
		return nil, err
	}
	b, err := c.run(ctx, "window", "ls", "-s", session, "--json")
	if err != nil {
		return nil, err
	}
	return ParseWindows(b)
}

// Status は rex block call -s <session> -b <block> program_status を呼ぶ。-b だけでは、
// 呼んだ側のペインがある Rex のセッションの中しか探さないので、-s も付ける（notes-unit2.md の「作りながら直したこと」）
func (c CLI) Status(ctx context.Context, session, block string) ([]Record, error) {
	if err := checkTarget("セッション", session); err != nil {
		return nil, err
	}
	if err := checkTarget("block", block); err != nil {
		return nil, err
	}
	b, err := c.run(ctx, "block", "call", "-s", session, "-b", block, "program_status")
	if err != nil {
		return nil, err
	}
	return ParseStatus(b)
}

// Capture は rex capture -s <session> -b <block> --trim を呼び、画面の文字を返す
func (c CLI) Capture(ctx context.Context, session, block string) (string, error) {
	if err := checkTarget("セッション", session); err != nil {
		return "", err
	}
	if err := checkTarget("block", block); err != nil {
		return "", err
	}
	b, err := c.run(ctx, "capture", "-s", session, "-b", block, "--trim")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// checkTarget は、rex に渡すセッション名と block ID が、オプションに読まれない値かを確かめる
func checkTarget(what, v string) error {
	if v == "" || strings.HasPrefix(v, "-") {
		return fmt.Errorf("%s %q は使えない", what, v)
	}
	return nil
}

// run は rex を呼ぶ。どの呼び出しも、ここを通って NoAutostart が付く
func (c CLI) run(ctx context.Context, args ...string) ([]byte, error) {
	name := "rex " + strings.Join(words(args), " ")
	args = append([]string{NoAutostart}, args...)
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(c.Timeout, 5*time.Second))
	defer cancel()
	if c.Run != nil {
		return c.Run(ctx, args)
	}
	path, err := c.path()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		return nil, fmt.Errorf("%s: %w: %s", name, err, msg)
	}
	return out, nil
}

// words は、エラーの文に出すサブコマンドの名前（オプションより前の語）
func words(args []string) []string {
	for i, a := range args {
		if strings.HasPrefix(a, "-") {
			return args[:i]
		}
	}
	return args
}

// Installed は、Rex Server.app の中の rex の場所（$HOME/Library/Application Support/com.superlogical.rex/RexServer/Versions/Current/Rex Server.app/Contents/MacOS/rex）。
// rex は Rex のペインの外では PATH に無い（Rex が、ペインの PATH に自分の置き場所を足している）。hcq の画面を Rex のペインの外で動かすときに使う
func Installed() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, "Library", "Application Support", "com.superlogical.rex", "RexServer", "Versions", "Current",
		"Rex Server.app", "Contents", "MacOS", "rex")
}

func (c CLI) path() (string, error) {
	if c.Path != "" {
		return c.Path, nil
	}
	if p, err := exec.LookPath("rex"); err == nil {
		return p, nil
	}
	p := Installed()
	if st, err := os.Stat(p); p != "" && err == nil && st.Mode().IsRegular() {
		return p, nil
	}
	return "", fmt.Errorf("rex が見つからない（PATH にも %s にも無い）", p)
}

// ParseList は rex ls --json の出力（{"sessions": […]}）を読む
func ParseList(b []byte) ([]Session, error) {
	var v struct {
		Sessions *[]Session `json:"sessions"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, fmt.Errorf("rex ls の出力を読めない: %w", err)
	}
	if v.Sessions == nil {
		return nil, errors.New("rex ls の出力に sessions が無い")
	}
	return *v.Sessions, nil
}

// ParseWindows は rex window ls --json の出力を読む。ペインは、layers の中の blocks から、出てきた順に拾う
func ParseWindows(b []byte) ([]Window, error) {
	var v struct {
		Windows *[]struct {
			ID      string `json:"window_id"`
			Label   string `json:"label"`
			Focused string `json:"focused_block_id"`
			Layers  []struct {
				Blocks []struct {
					ID      string `json:"block_id"`
					Creator string `json:"creator_name"`
				} `json:"blocks"`
			} `json:"layers"`
		} `json:"windows"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, fmt.Errorf("rex window ls の出力を読めない: %w", err)
	}
	if v.Windows == nil {
		return nil, errors.New("rex window ls の出力に windows が無い")
	}
	out := make([]Window, 0, len(*v.Windows))
	for _, w := range *v.Windows {
		win := Window{ID: w.ID, Label: w.Label, Focused: w.Focused}
		for _, l := range w.Layers {
			for _, bl := range l.Blocks {
				win.Blocks = append(win.Blocks, Block{ID: bl.ID, Creator: bl.Creator})
			}
		}
		out = append(out, win)
	}
	return out, nil
}

// ParseStatus は rex block call … program_status の出力（{"records": […]}）を読む
func ParseStatus(b []byte) ([]Record, error) {
	var v struct {
		Records *[]Record `json:"records"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, fmt.Errorf("program_status の出力を読めない: %w", err)
	}
	if v.Records == nil {
		return nil, errors.New("program_status の出力に records が無い")
	}
	return *v.Records, nil
}

// Place は、Rex で動く org のタブ（司令塔か子）のいる場所。hcq は Rex.app のタブを開かない（Remote Control を使わない）ので、
// 画面にはこの場所を出し、ユーザーが Rex.app でタブを開く
type Place struct {
	Session   string    `json:"session"`             // Rex のセッションの名前（= org）
	Tab       string    `json:"tab"`                 // タブの名前（= Claude Code の --name）
	Block     string    `json:"block"`               // ペインの block ID
	StartedAt time.Time `json:"started_at,omitzero"` // 起動した時刻（依頼の記録の子の一覧から）。記録に無いタブでは空
	// Capture は、このタブの画面を読む rex capture のコマンド（CaptureCommand）。Web UI の y が写す
	Capture string `json:"capture"`
}

// NewPlace は、セッション session のタブ tab のペイン block の場所を作る
func NewPlace(session, tab, block string) *Place {
	p := &Place{Session: session, Tab: tab, Block: block}
	p.Capture = p.CaptureCommand()
	return p
}

// CaptureCommand は、このタブの画面を読む rex capture のコマンド。hcq の画面の y が写す。
// Rex のペインに貼ると、相手の画面の全部を読める（hcq の画面に出るのは末尾の数行だけ）
func (p Place) CaptureCommand() string {
	return "rex capture -s " + shellWord(p.Session) + " -w " + shellWord(p.Tab) + " --trim"
}

// Where は、場所を画面に出す文（「Rex のセッション acme のタブ acme-migrate」）
func (p Place) Where() string {
	return "Rex のセッション " + p.Session + " のタブ " + p.Tab
}

// shellWord は、シェルにそのまま貼れる形にする。org とタブの名前は a-z 0-9 - _ なので、ふつうは囲まない
func shellWord(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_.:") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Pane はペイン 1 つと、そこで動く Claude Code の状態
type Pane struct {
	Tab    string  // タブの名前
	Window string  // window ID
	Block  string  // block ID
	Claude *Record // Claude Code の根の記録。Claude Code が動いていなければ nil
}

// SessionState は Rex のセッション 1 つの、全部のペイン
type SessionState struct {
	Name   string
	Exists bool   // セッションがある。無いときは Panes が空で、Err も nil（読めなかったのではない）
	Panes  []Pane // タブの順。タブの中はペインの順
	Err    error  // Rex から読めなかった理由。nil なら読めた
}

// statusWorkers は program_status を同時に呼ぶ数
const statusWorkers = 4

// ReadSessions は、名前が names のセッションを読む。結果は names の順。
//
//   - rex ls を 1 回呼び、セッションがあるかを label で見る（rex のエラーの文では見分けない）
//   - あるセッションだけ、rex window ls を 1 回と、ターミナルのペインごとに program_status を 1 回呼ぶ。program_status は statusWorkers ずつ並べる
//   - rex ls が失敗したら、全部のセッションに Err を入れる。window ls か program_status が 1 つでも失敗したら、そのセッションだけに入れる。
//     読めなかったペインを「Claude Code が動いていない」とすると、動いている子を、終わったと見誤るため
func ReadSessions(ctx context.Context, c Client, names []string) []SessionState {
	out := make([]SessionState, len(names))
	for i, n := range names {
		out[i].Name = n
	}
	if len(names) == 0 {
		return out
	}
	ss, err := c.List(ctx)
	if err != nil {
		for i := range out {
			out[i].Err = err
		}
		return out
	}
	exists := map[string]bool{}
	for _, s := range ss {
		exists[s.Label] = true
	}
	for i := range out {
		if !exists[out[i].Name] {
			continue
		}
		out[i] = readSession(ctx, c, out[i].Name)
	}
	return out
}

// ReadSession はセッション 1 つを読む（ReadSessions と同じ決まり）
func ReadSession(ctx context.Context, c Client, name string) SessionState {
	return ReadSessions(ctx, c, []string{name})[0]
}

// readSession は、あると分かっているセッションのペインと、ペインごとの Claude Code の状態を読む
func readSession(ctx context.Context, c Client, name string) SessionState {
	st := SessionState{Name: name, Exists: true}
	ws, err := c.Windows(ctx, name)
	if err != nil {
		st.Err = err
		return st
	}
	var terminal []bool
	for _, w := range ws {
		for _, b := range w.Blocks {
			st.Panes = append(st.Panes, Pane{Tab: w.Label, Window: w.ID, Block: b.ID})
			// creator_name の無い出力（Rex の版の違い）でも聞くように、空はターミナルとみなす
			terminal = append(terminal, b.Creator == "" || b.Creator == terminalCreator)
		}
	}
	errs := make([]error, len(st.Panes))
	var wg sync.WaitGroup
	sem := make(chan struct{}, statusWorkers)
	for i := range st.Panes {
		if !terminal[i] {
			continue
		}
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			p := &st.Panes[i]
			rs, err := c.Status(ctx, name, p.Block)
			if err != nil {
				errs[i] = fmt.Errorf("タブ %s のペイン %s の状態を読めない: %w", p.Tab, p.Block, err)
				return
			}
			if r, ok := Claude(rs); ok {
				p.Claude = &r
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			st.Err = err
			break
		}
	}
	return st
}

// FindClaude は、セッション st の中で、名前が tab のタブにある、Claude Code が動いているペインを返す。
// hcq req child で --block が無いときに、名前から block ID を決めるのに使う。
// 1 つに決まらないとき（タブが無い・Claude Code が動いていない・2 つ以上動いている）はエラーにする。違う子を紐づけないため
func FindClaude(st SessionState, tab string) (Pane, error) {
	if st.Err != nil {
		return Pane{}, st.Err
	}
	if !st.Exists {
		return Pane{}, fmt.Errorf("Rex のセッション %s が無い", st.Name)
	}
	seen := false
	var found []Pane
	for _, p := range st.Panes {
		if p.Tab != tab {
			continue
		}
		seen = true
		if p.Claude != nil {
			found = append(found, p)
		}
	}
	switch {
	case !seen:
		return Pane{}, fmt.Errorf("Rex のセッション %s にタブ %s が無い", st.Name, tab)
	case len(found) == 0:
		return Pane{}, fmt.Errorf("タブ %s で Claude Code が動いていない", tab)
	case len(found) > 1:
		return Pane{}, fmt.Errorf("タブ %s で Claude Code が %d 個動いている。--block で選ぶ", tab, len(found))
	}
	return found[0], nil
}

// ErrNotConfigured は、rex を読む口が設定されていないことを表す
var ErrNotConfigured = errors.New("rex が設定されていない")

// Reader は、Rex のセッションを読む口。読んだ結果を TTL のあいだ使い回す。複数の goroutine から呼んでよい
//
// hcq の画面では、依頼の区画とエージェントの区画が、どちらも 10 秒おきに同じ org を読む。1 つの Reader を分け合って数秒使い回し、
// rex の起動を減らす。読み取りの最中に来た呼び出しは、読み終わるのを待ってから、その結果を使い回す。
// 読めなかった結果も使い回す（止まったサーバーに、続けて問い合わせないため）
type Reader struct {
	Client Client
	TTL    time.Duration    // 使い回す時間。0 なら使い回さない
	Now    func() time.Time // nil なら time.Now

	mu    sync.Mutex
	cache map[string]cachedSession
}

type cachedSession struct {
	st SessionState
	at time.Time
}

// Sessions は名前が names のセッションを読む（ReadSessions と同じ決まり）。結果は names の順。
// Reader か Client が nil なら、全部に ErrNotConfigured を入れる
func (r *Reader) Sessions(ctx context.Context, names []string) []SessionState {
	out := make([]SessionState, len(names))
	if r == nil || r.Client == nil {
		for i, n := range names {
			out[i] = SessionState{Name: n, Err: ErrNotConfigured}
		}
		return out
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	if r.Now != nil {
		now = r.Now()
	}
	var miss []string
	for i, n := range names {
		if c, ok := r.cache[n]; ok && now.Sub(c.at) < r.TTL {
			out[i] = c.st
			continue
		}
		if !slices.Contains(miss, n) {
			miss = append(miss, n)
		}
	}
	if len(miss) == 0 {
		return out
	}
	got := map[string]SessionState{}
	for _, st := range ReadSessions(ctx, r.Client, miss) {
		got[st.Name] = st
		if r.TTL > 0 {
			if r.cache == nil {
				r.cache = map[string]cachedSession{}
			}
			r.cache[st.Name] = cachedSession{st: st, at: now}
		}
	}
	for i, n := range names {
		if st, ok := got[n]; ok {
			out[i] = st
		}
	}
	return out
}

// Session はセッション 1 つを読む（Sessions と同じ決まり）
func (r *Reader) Session(ctx context.Context, name string) SessionState {
	return r.Sessions(ctx, []string{name})[0]
}

// Capture はペインの画面の文字を読む（rex capture）。画面は使い回さない
func (r *Reader) Capture(ctx context.Context, session, block string) (string, error) {
	if r == nil || r.Client == nil {
		return "", ErrNotConfigured
	}
	return r.Client.Capture(ctx, session, block)
}
