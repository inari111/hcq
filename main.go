// hcq は司令塔・リードからユーザーへの判断の依頼を org ごとのキューに集める
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/inari111/hcq/internal/deliver"
	"github.com/inari111/hcq/internal/plain"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/tui"
	"github.com/inari111/hcq/internal/web"
)

const usage = `hcq - 判断キュー

使い方:
  hcq add     項目を足す（司令塔・リードが使う）。作った id を出す
  hcq ls      未回答の項目を一覧する（--all / --from <名前> / --status <状態> / --turn user|agent / --json）
  hcq get     項目を 1 件読む（hcq get <id> [--json]）。Rex で動く org では、HCQ_FROM が項目の from と同じなら、回答・コメントを読んだことにする
  hcq close   回答を処理し終えたことを書く（hcq close <id>）
  hcq answer  CLI から回答する（hcq answer <id> --action <回答> [--choice K] [--comment 文]）。環境変数 CLAUDECODE か HCQ_FROM があれば、エージェントが記録した回答として残す
  hcq redeliver  届いていない回答・打ち返しを送り直す（hcq redeliver [<id>]）。Rex で動く org では、待ち受けがもう一度知らせるように戻す
  hcq reply   打ち返しに返事をする（AI が使う。hcq reply <id> --message 文 [--summary / --option / --recommend / --body-file]）
  hcq tui     ターミナルの画面を開く。org の指定が無ければ全 org（all）から始める（--layout auto|wide|column、--plans でプランの区画も出す）
  hcq serve   ブラウザの画面を 127.0.0.1 で開く（--port N / --no-open）。org の扱いは tui と同じ
  hcq plan    プランの TODO を一覧する・決まりの外のプランを登録する（hcq plan -h）
  hcq req     進行中の依頼を記録する・一覧する（hcq req -h）
  hcq wait    司令塔に知らせるものが出るまで待つ。Rex で動く org の司令塔が hook から起動する（hcq wait -h）

org の指定: --org、なければ環境変数 HCQ_ORG。tui / serve 以外は org が無いとエラーにする
キューの場所: <HCQ_ROOT>/<org>/queue（HCQ_ROOT の既定は ~/.claude/commander）。このディレクトリがある org だけを扱う
  --dir か環境変数 HCQ_DIR を指定すると、そのディレクトリ 1 つだけを扱う（org の指定は要らない）
回答の届け方: <HCQ_ROOT>/<org>/rex（空のファイル）がある org は Rex で動く org。回答・コメント・依頼を閉じたことを hc send で送らず、司令塔の側の hcq wait が知らせる
  それ以外の org は、今までどおり hc send で送る
子の読み方: Rex で動く org の子（worker）の一覧と状態は、hc ではなく Rex から読む。依頼への紐づけは hcq req child（hcq req -h）
`

func main() {
	err := run(os.Args[1:])
	if code, ok := errors.AsType[exitStatus](err); ok {
		os.Exit(int(code))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "hcq:", err)
		os.Exit(1)
	}
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

// parse は位置引数とフラグが混ざっていても読む
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return pos, nil
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
}

// where はキューを指すフラグ
type where struct {
	dir, org string
}

func newFlags(name string) (*flag.FlagSet, *where) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	w := &where{}
	fs.StringVar(&w.dir, "dir", "", "キューのディレクトリ（指定するとこの 1 つだけを扱う。既定は環境変数 HCQ_DIR）")
	fs.StringVar(&w.org, "org", "", "org（既定は環境変数 HCQ_ORG）")
	return fs, w
}

// resolve はフラグと環境変数から、扱うキューの集まりと選ぶ org を決める
func (w *where) resolve() (*queue.Registry, string, error) {
	org := w.org
	if org == "" {
		org = os.Getenv("HCQ_ORG")
	}
	dir := w.dir
	if dir == "" {
		dir = os.Getenv("HCQ_DIR")
	}
	if dir != "" {
		// 配達文に書くので、受け取る側の cwd によらないパスにする
		abs, err := filepath.Abs(dir)
		if err != nil {
			return nil, "", err
		}
		return &queue.Registry{Dir: abs, Org: org}, org, nil
	}
	root := os.Getenv("HCQ_ROOT")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, "", err
		}
		root = filepath.Join(home, ".claude", "commander")
	}
	reg := &queue.Registry{Root: root}
	return reg, reg.Canonical(org), nil
}

// store は 1 つの org のキューを返す。org が無ければ、キューがある org の一覧を添えてエラーにする
func (w *where) store() (*queue.Store, error) {
	reg, org, err := w.resolve()
	if err != nil {
		return nil, err
	}
	return reg.Store(org)
}

// service は回答を届けるコマンド用。org は 1 つに決まっていなければならない
func (w *where) service() (*deliver.Service, string, error) {
	reg, org, err := w.resolve()
	if err != nil {
		return nil, "", err
	}
	if _, err := reg.Store(org); err != nil {
		return nil, "", err
	}
	return &deliver.Service{Queues: reg, Sender: deliver.HC{}}, org, nil
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Print(usage)
		return nil
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "add":
		return cmdAdd(rest)
	case "ls":
		return cmdLs(rest)
	case "get":
		return cmdGet(rest)
	case "close":
		return cmdClose(rest)
	case "answer":
		return cmdAnswer(rest)
	case "reply":
		return cmdReply(rest)
	case "redeliver":
		return cmdRedeliver(rest)
	case "tui":
		return cmdTUI(rest)
	case "serve":
		return cmdServe(rest)
	case "plan":
		return cmdPlan(rest)
	case "req":
		return cmdReq(rest)
	case "wait":
		return cmdWait(rest)
	}
	return fmt.Errorf("コマンド %q は無い\n\n%s", cmd, usage)
}

func cmdAdd(args []string) error {
	fs, w := newFlags("add")
	var in queue.AddInput
	var options, evidence, links multi
	var recommend, brainChoice, brainWhy, bodyFile, copyText, copyFile string
	fs.StringVar(&in.Type, "type", "", "種類: "+strings.Join(queue.Types(), " / "))
	fs.StringVar(&in.Priority, "priority", "P2", "優先度 P0〜P3")
	fs.StringVar(&in.Area, "area", "", "テーマ（a-z 0-9 -）")
	fs.StringVar(&in.From, "from", os.Getenv("HCQ_FROM"), "回答を届ける hc の terminal 名（既定は環境変数 HCQ_FROM）")
	fs.StringVar(&in.Title, "title", "", "見出し")
	fs.StringVar(&in.Summary, "summary", "", "2〜3 行の要約")
	fs.StringVar(&in.Body, "body", "", "本文")
	fs.StringVar(&bodyFile, "body-file", "", "本文のファイル（- で標準入力）")
	fs.Var(&options, "option", "選択肢 KEY=説明（繰り返し可）")
	fs.StringVar(&recommend, "recommend", "", "推奨する選択肢の KEY")
	fs.StringVar(&brainChoice, "brain-choice", "", "brain による予測の KEY")
	fs.StringVar(&brainWhy, "brain-why", "", "予測の根拠（brain.md のどの項目か）")
	fs.Var(&evidence, "evidence", "証跡のファイル（繰り返し可。キューにコピーする）")
	fs.Var(&links, "link", "リンク（繰り返し可）")
	fs.StringVar(&copyText, "copy", "", "user-action でユーザーがコピーするコマンド・文案")
	fs.StringVar(&copyFile, "copy-file", "", "コピーするコマンド・文案のファイル")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if bodyFile != "" {
		b, err := readArgFile(bodyFile)
		if err != nil {
			return err
		}
		in.Body = b
	}
	in.Copy = copyText
	if copyFile != "" {
		b, err := readArgFile(copyFile)
		if err != nil {
			return err
		}
		in.Copy = b
	}
	for _, o := range options {
		k, label, ok := strings.Cut(o, "=")
		if !ok {
			return fmt.Errorf("--option %q は KEY=説明 で書く", o)
		}
		in.Options = append(in.Options, queue.Option{Key: k, Label: label, Recommended: k == recommend})
	}
	if recommend != "" && !containsKey(in.Options, recommend) {
		return fmt.Errorf("--recommend %q が選択肢に無い", recommend)
	}
	if brainChoice != "" {
		in.BrainPrediction = &queue.BrainPrediction{Choice: brainChoice, Why: brainWhy}
	}
	in.EvidenceFiles, in.Links = evidence, links
	st, err := w.store()
	if err != nil {
		return err
	}
	it, err := st.Add(in)
	if err != nil {
		return err
	}
	fmt.Println(it.ID)
	if msg := summaryWarning(in.Summary); msg != "" {
		fmt.Fprintln(os.Stderr, "hcq:", msg)
	}
	return nil
}

// summaryLimit を超えて改行の無い summary には警告を出す
const summaryLimit = 200

func summaryWarning(s string) string {
	n := utf8.RuneCountInString(s)
	if n <= summaryLimit || strings.Contains(s, "\n") {
		return ""
	}
	return fmt.Sprintf("警告: summary が改行なしの %d 字ある。1 行 1 文で改行して区切るか、箇条が多いときは --body-file に移す（項目は作った）", n)
}

func containsKey(opts []queue.Option, k string) bool {
	for _, o := range opts {
		if o.Key == k {
			return true
		}
	}
	return false
}

func readArgFile(p string) (string, error) {
	if p == "-" {
		b, err := io.ReadAll(os.Stdin)
		return string(b), err
	}
	b, err := os.ReadFile(p)
	return string(b), err
}

func cmdLs(args []string) error {
	fs, w := newFlags("ls")
	var f queue.Filter
	asJSON := fs.Bool("json", false, "JSON で出す")
	fs.BoolVar(&f.All, "all", false, "回答済み・後回しも出す")
	fs.StringVar(&f.From, "from", "", "送り元で絞る")
	fs.StringVar(&f.Status, "status", "", "状態で絞る（open / answered / closed）")
	fs.StringVar(&f.Turn, "turn", "", "open の項目をボールの位置で絞る（user: ユーザーの番 / agent: AI の番。打ち返しへの返事がまだ）")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if f.Status != "" && f.Status != queue.StatusOpen && f.Status != queue.StatusAnswered && f.Status != queue.StatusClosed {
		return fmt.Errorf("--status は open / answered / closed のどれか（%q は使えない）", f.Status)
	}
	if f.Turn != "" && f.Turn != queue.TurnUser && f.Turn != queue.TurnAgent {
		return fmt.Errorf("--turn は user か agent（%q は使えない）", f.Turn)
	}
	st, err := w.store()
	if err != nil {
		return err
	}
	items, err := st.List(f)
	if err != nil {
		return err
	}
	if *asJSON {
		if items == nil {
			items = []queue.Item{}
		}
		return printJSON(items)
	}
	for _, it := range items {
		it = it.Printable()
		extra := ""
		if it.Status != queue.StatusOpen {
			extra = " [" + it.Status
			if it.Delivery != nil {
				extra += " " + it.Delivery.State
			}
			extra += "]"
		} else if it.Turn == queue.TurnAgent {
			extra = " [AI 対応中]"
		}
		fmt.Printf("%s  %s %-11s %-8s %s%s\n", it.ID, it.Priority, it.Type, it.Area, it.Title, extra)
	}
	return nil
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func oneID(fs *flag.FlagSet, args []string) (string, error) {
	pos, err := parse(fs, args)
	if err != nil {
		return "", err
	}
	if len(pos) != 1 {
		return "", errors.New("id を 1 つ指定する")
	}
	return pos[0], nil
}

func cmdGet(args []string) error {
	fs, w := newFlags("get")
	asJSON := fs.Bool("json", false, "JSON で出す")
	id, err := oneID(fs, args)
	if err != nil {
		return err
	}
	st, err := w.store()
	if err != nil {
		return err
	}
	// Rex で動く org では、届け先の司令塔が読んだら、回答・コメントが届いたことにする。
	// 印が無いと、待ち受け（hcq wait）が同じ知らせを出し直す。
	// 印を書けなくても、読むのは続ける。読めないほうが、知らせ直されるより困る
	if from := os.Getenv("HCQ_FROM"); st.Rex && from != "" {
		if _, err := st.MarkRead(id, from); err != nil && !errors.Is(err, queue.ErrNotFound) {
			fmt.Fprintln(os.Stderr, "hcq: 読んだ印を書けなかった（もう一度知らされる）:", err)
		}
	}
	it, body, err := st.Get(id)
	if err != nil {
		return err
	}
	var paths []string
	for _, name := range it.Evidence {
		// it.Evidence にある名前を、読めた項目（id は確かめ済み）で引くので失敗しない
		p, _ := st.EvidencePath(it, name)
		paths = append(paths, p)
	}
	if *asJSON {
		return printJSON(struct {
			queue.Item
			Body          string   `json:"body"`
			EvidencePaths []string `json:"evidence_paths,omitempty"`
		}{it, body, paths})
	}
	it, body = it.Printable(), plain.Block(body)
	fmt.Printf("id: %s  org: %s\n種類: %s  優先度: %s  テーマ: %s  from: %s\n状態: %s\n見出し: %s\n", it.ID, it.Org, it.Type, it.Priority, it.Area, it.From, it.Status, it.Title)
	switch {
	case strings.Contains(it.Summary, "\n"):
		fmt.Printf("要約:\n%s\n", indent(it.Summary))
	case it.Summary != "":
		fmt.Printf("要約: %s\n", it.Summary)
	}
	for _, o := range it.Options {
		rec := ""
		if o.Recommended {
			rec = "（推奨）"
		}
		fmt.Printf("選択肢 %s: %s%s\n", o.Key, strings.TrimSpace(indent(o.Label)), rec)
	}
	if a := it.Answer; a != nil {
		fmt.Printf("回答: %s", a.Action)
		if a.Choice != "" {
			fmt.Printf(" %s", a.Choice)
		}
		via := a.Via
		if a.ByAgent() {
			via = "エージェントが hcq answer で記録"
		}
		fmt.Printf("（%s, %s）\n", via, a.At.Local().Format("2006-01-02 15:04"))
		if a.Comment != "" {
			fmt.Printf("コメント:\n%s\n", indent(a.Comment))
		}
	}
	printThread(it)
	if it.Copy != "" {
		fmt.Printf("コマンド・文案:\n%s\n", indent(it.Copy))
	}
	for _, p := range paths {
		fmt.Printf("証跡: %s\n", plain.Line(p))
	}
	for _, l := range it.Links {
		fmt.Printf("リンク: %s\n", l)
	}
	if strings.TrimSpace(body) != "" {
		fmt.Printf("\n本文:\n%s\n", indent(body))
	}
	return nil
}

// indent は、項目の複数行の文を字下げする。
// 字下げしないと、項目の文に書かれた「回答: …」の行を、hcq が出した回答の行と見分けられない
func indent(s string) string { return plain.Indent(strings.TrimRight(s, "\n"), "  ") }

func cmdClose(args []string) error {
	fs, w := newFlags("close")
	id, err := oneID(fs, args)
	if err != nil {
		return err
	}
	st, err := w.store()
	if err != nil {
		return err
	}
	_, err = st.Close(id)
	return err
}

func cmdAnswer(args []string) error {
	fs, w := newFlags("answer")
	var a queue.Answer
	fs.StringVar(&a.Action, "action", "", "回答（choose / approve / reject / done / cancel / adopt / decline / ack）")
	fs.StringVar(&a.Choice, "choice", "", "choose のときの選択肢の KEY")
	fs.StringVar(&a.Comment, "comment", "", "コメント")
	id, err := oneID(fs, args)
	if err != nil {
		return err
	}
	svc, org, err := w.service()
	if err != nil {
		return err
	}
	a.Via = "cli"
	if agentEnv() {
		a.Via = queue.ViaAgent
	}
	it, err := svc.Answer(context.Background(), org, id, a)
	if err != nil {
		return err
	}
	fmt.Printf("回答した（配達: %s", it.Delivery.State)
	if it.Delivery.Error != "" {
		fmt.Printf(", %s", it.Delivery.Error)
	}
	if it.Notice == queue.NoticeQueued {
		fmt.Print("。司令塔には、待ち受け（hcq wait）が知らせる")
	}
	fmt.Println("）")
	if a.ByAgent() {
		fmt.Println("エージェントの環境（CLAUDECODE か HCQ_FROM がある）で実行したので、エージェントが記録した回答として残した")
	}
	return nil
}

// agentEnv は、エージェントの環境で動いているかを返す。CLAUDECODE は Claude Code が子プロセスに付け、
// HCQ_FROM は司令塔の設定で付ける。ユーザーのシェルには、どちらも入らない
func agentEnv() bool { return os.Getenv("CLAUDECODE") != "" || os.Getenv("HCQ_FROM") != "" }

func cmdRedeliver(args []string) error {
	fs, w := newFlags("redeliver")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	svc, org, err := w.service()
	if err != nil {
		return err
	}
	rex := svc.Queues.Rex(org)
	if len(pos) == 1 {
		it, err := svc.Redeliver(context.Background(), org, pos[0])
		if err != nil {
			return err
		}
		// Delivery が nil なのは、送っている間に AI が返事をしたとき。返事が来たので届いている
		if it.Delivery == nil {
			fmt.Println(queue.DeliveryDelivered)
			return nil
		}
		if rex && it.Delivery.State == queue.DeliveryPending {
			fmt.Println(it.Delivery.State, "待ち受け（hcq wait）がもう一度知らせる")
			return nil
		}
		fmt.Println(it.Delivery.State, it.Delivery.Error)
		return nil
	}
	left, err := svc.RedeliverAll(context.Background(), org)
	if err != nil {
		return err
	}
	if rex {
		fmt.Printf("待ち受け（hcq wait）がもう一度知らせるように戻したもの: %d 件\n", left)
		return nil
	}
	fmt.Printf("届いていないもの: %d 件\n", left)
	return nil
}

func cmdTUI(args []string) error {
	fs, w := newFlags("tui")
	layout := fs.String("layout", tui.LayoutAuto, "画面の並べ方: auto（幅で決める）/ wide（一覧と詳細の 2 列）/ column（1 列。端末を左右に分けて使う）")
	plans := fs.Bool("plans", false, "プランの区画も出す（既定では出さない。hcq plan ls と hcq serve は今までどおり）")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if !slices.Contains(tui.Layouts(), *layout) {
		return fmt.Errorf("--layout は %s のどれか（%q は使えない）", strings.Join(tui.Layouts(), " / "), *layout)
	}
	svc, org, err := w.viewer()
	if err != nil {
		return err
	}
	src, err := viewSource(svc.Queues)
	if err != nil {
		return err
	}
	return tui.Run(svc, src, org, *layout, *plans)
}

// viewer は tui / serve 用。org が無ければ全 org（all）から始める。
// 指定された org は、キューか進行中の依頼（requests）のどちらかが要る
func (w *where) viewer() (*deliver.Service, string, error) {
	reg, org, err := w.resolve()
	if err != nil {
		return nil, "", err
	}
	if err := checkViewOrg(reg, org); err != nil {
		return nil, "", err
	}
	return &deliver.Service{Queues: reg, Sender: deliver.HC{}}, org, nil
}

func cmdServe(args []string) error {
	fs, w := newFlags("serve")
	port := fs.Int("port", 0, "ポート（0 なら空いているポート）")
	noOpen := fs.Bool("no-open", false, "ブラウザを開かない")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	svc, org, err := w.viewer()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	src, err := viewSource(svc.Queues)
	if err != nil {
		return err
	}
	return web.ListenAndServe(ctx, svc, src, *port, org, func(s *web.Server) {
		where := svc.Queues.Root
		if svc.Queues.Dir != "" {
			where = svc.Queues.Dir
		}
		fmt.Printf("hcq: %s で開いています（キュー: %s）\n", s.URL(), where)
		if !*noOpen {
			if err := exec.Command("open", s.URL()).Start(); err != nil {
				fmt.Fprintln(os.Stderr, "hcq: ブラウザを開けない（上の URL を開く）:", err)
			}
		}
	})
}
