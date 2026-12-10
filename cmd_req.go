package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/inari111/hcq/internal/deliver"
	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/overview"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
	"github.com/inari111/hcq/internal/rex"
)

const reqUsage = `hcq req - 進行中の依頼（司令塔に頼んだこと）を記録する

使い方:
  hcq req add  --org <org> --title "<1 行>" [--summary "…"] [--plan <md のパス>]   id を出す
  hcq req set  <id> --org <org> [--state working|waiting|done|dropped] [--note "…"] [--plan <パス>] [--title …] [--summary …]
  hcq req done <id> --org <org> [--note "…"]          set --state done と同じ
  hcq req link <id> <キューの項目の id> --org <org>     キューの項目を依頼に紐づける（記録は依頼の側に持つ）
  hcq req child <id> --name <名前> [--block <block ID>] --org <org>
                                                     Rex で動く org の子（worker のタブ）を依頼に紐づける。--block が無ければ、名前で Rex から読む
  hcq req ls   --org <org> [--all] [--json]            既定は終わっていない依頼と、閉じたことを司令塔に知らせられていない依頼。子の状態を hc か Rex から読んで添える
  hcq req redeliver [<id>] --org <org>               閉じたことを司令塔に知らせられなかった依頼を送り直す（id が無ければ org のすべて）
  hcq req ack  <id> --org <org>                       ユーザーが閉じた知らせを読んで片付けたことを書く（Rex で動く org の司令塔が使う。書かないと、待ち受けがもう一度知らせる）

waiting にできるのは、紐づいた未回答の項目があるときだけ（先に hcq add で項目を出し、hcq req link で紐づける）
記録の場所: <HCQ_ROOT>/<org>/requests/<id>.json。requests ディレクトリが無い org ではエラーにする（作らない）
子の紐づけ: hc で動く org は、子を起こすときに hc run --label hcq.req=<id> を付ける。
  Rex で動く org（<HCQ_ROOT>/<org>/rex がある）は、hcq req child で依頼の記録に書く。子の状態は Rex から読み、hc は呼ばない
`

// hcClient は req ls が子の状態を読む hc。テストでは偽物に差し替える
var hcClient hc.Client = hc.CLI{}

// rexClient は、Rex で動く org の子の状態を読む rex。いつも --autostart=false を付けて呼ぶ。テストでは偽物に差し替える
var rexClient rex.Client = rex.CLI{}

// reqSender は req redeliver が司令塔に送る hc send。テストでは偽物に差し替える
var reqSender request.Sender = deliver.HC{}

func cmdReq(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Print(reqUsage)
		return nil
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "add":
		return cmdReqAdd(rest)
	case "set", "done":
		return cmdReqSet(sub, rest)
	case "link":
		return cmdReqLink(rest)
	case "child":
		return cmdReqChild(rest)
	case "ls":
		return cmdReqLs(rest)
	case "redeliver":
		return cmdReqRedeliver(rest)
	case "ack":
		return cmdReqAck(rest)
	}
	return fmt.Errorf("hcq req %s は無い\n\n%s", sub, reqUsage)
}

// requests は org の依頼の Store と、org の Registry を返す
func (w *where) requests() (*request.Store, *queue.Registry, string, error) {
	reg, org, err := w.resolve()
	if err != nil {
		return nil, nil, "", err
	}
	dir, err := reg.RequestsDir(org)
	if err != nil {
		return nil, nil, "", err
	}
	st, err := request.Open(dir, org)
	if err != nil {
		return nil, nil, "", err
	}
	st.Rex = reg.Rex(org)
	return st, reg, org, nil
}

func cmdReqAdd(args []string) error {
	fs, w := newFlags("req add")
	var in request.AddInput
	fs.StringVar(&in.Title, "title", "", "依頼の題（ユーザーの言葉で 1 行）。必須")
	fs.StringVar(&in.Summary, "summary", "", "要約")
	fs.StringVar(&in.Plan, "plan", "", "プランの md のパス（絶対パスにして持つ）")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	st, _, _, err := w.requests()
	if err != nil {
		return err
	}
	r, err := st.Add(in)
	if err != nil {
		return err
	}
	fmt.Println(r.ID)
	return nil
}

func cmdReqSet(sub string, args []string) error {
	fs, w := newFlags("req " + sub)
	var in request.SetInput
	if sub == "set" {
		fs.StringVar(&in.State, "state", "", "状態: "+strings.Join(request.States(), " / "))
		fs.StringVar(&in.Plan, "plan", "", "プランの md のパス")
		fs.StringVar(&in.Title, "title", "", "題を直す")
		fs.StringVar(&in.Summary, "summary", "", "要約を直す")
	}
	fs.StringVar(&in.Note, "note", "", "メモを 1 行足す")
	id, err := oneID(fs, args)
	if err != nil {
		return err
	}
	if sub == "done" {
		in.State = request.StateDone
	}
	st, reg, org, err := w.requests()
	if err != nil {
		return err
	}
	if in.State == request.StateWaiting {
		// 判断を送れる項目が無いまま waiting にすると、ユーザーは画面に「ユーザー待ち」を見ても何も返せない
		r, err := st.Get(id)
		if err != nil {
			return err
		}
		if overview.Unanswered((&overview.Source{Queues: reg}).LinkedItems(org, r)) == 0 {
			return fmt.Errorf("依頼 %s には、紐づいた未回答の項目が無い。このまま waiting にすると、ユーザーはキューから判断を送れない。"+
				"先に hcq add --org %s で項目を出し、hcq req link %s <項目の id> --org %s で紐づけてから waiting にする", id, org, id, org)
		}
	}
	r, err := st.Set(id, in)
	if err != nil {
		return err
	}
	fmt.Printf("%s  %s  %s\n", r.ID, r.State, r.Title)
	return nil
}

func cmdReqLink(args []string) error {
	fs, w := newFlags("req link")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return errors.New("依頼の id とキューの項目の id を指定する（hcq req link <id> <項目の id>）")
	}
	st, reg, org, err := w.requests()
	if err != nil {
		return err
	}
	// 項目がその org のキューにあることを確かめる
	q, err := reg.Store(org)
	if err != nil {
		return err
	}
	if _, _, err := q.Get(pos[1]); err != nil {
		return fmt.Errorf("項目 %s: %w", pos[1], err)
	}
	r, err := st.LinkItem(pos[0], pos[1])
	if err != nil {
		return err
	}
	fmt.Printf("%s に紐づけた（項目 %d 件）\n", r.ID, len(r.Items))
	return nil
}

func cmdReqLs(args []string) error {
	fs, w := newFlags("req ls")
	all := fs.Bool("all", false, "done / dropped も出す")
	asJSON := fs.Bool("json", false, "JSON で出す")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	_, reg, org, err := w.requests()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	src := &overview.Source{Queues: reg, HC: hcClient, Rex: &rex.Reader{Client: rexClient}}
	b, err := src.LoadRequests(ctx, org, *all)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(b)
	}
	for _, v := range b.Requests {
		fmt.Printf("%s  %s  %s  （%s に更新）\n", v.ID, v.ViewLabel, v.Title, v.UpdatedAt.Local().Format("01/02 15:04"))
		switch {
		case v.ChildrenError != "":
			fmt.Printf("    子: （%s から読めない）\n", v.ChildrenSource())
		case !v.Active():
		case len(v.Children) == 0:
			fmt.Println("    子: なし")
		default:
			for _, c := range v.Children {
				if c.Title != "" {
					fmt.Printf("    子 %s  %s  %s\n", c.Label(), childState(c), c.Title)
				} else {
					fmt.Printf("    子 %s  %s\n", c.Label(), childState(c))
				}
			}
		}
		if v.UserTurn > 0 {
			fmt.Printf("    判断待ち %d 件\n", v.UserTurn)
		}
		switch {
		case v.Undelivered():
			fmt.Printf("    閉じたことを司令塔に知らせられていない: %s\n", v.Delivery.Error)
		case v.Notice == queue.NoticeUnread:
			fmt.Printf("    閉じたことを司令塔に知らせたが、司令塔がまだ片付けていない（知らせ %d 回）\n", v.Delivery.Attempts)
		case v.Notice == queue.NoticeQueued:
			fmt.Println("    閉じたことを、待ち受けがまだ司令塔に知らせていない")
		}
	}
	for _, c := range b.Unlinked {
		fmt.Printf("依頼に紐づかない子: %s  %s%s\n", c.Label(), childState(c), unknownRequest(c))
	}
	if b.HCError != "" {
		fmt.Printf("hc から読めない: %s\n", b.HCError)
	}
	if b.RexError != "" {
		fmt.Printf("Rex から読めない: %s\n", b.RexError)
	}
	return nil
}

// cmdReqChild は、Rex で動く org の子（worker のタブ）を依頼に紐づける。agent-run の --req は、worker を起動した直後にこれを呼ぶ
func cmdReqChild(args []string) error {
	fs, w := newFlags("req child")
	name := fs.String("name", "", "子の名前（Rex のタブの名前。Claude Code の --name と同じ）。必須")
	block := fs.String("block", "", "子の block ID（agent-run の結果の block_id）。無ければ、名前で Rex から読む")
	id, err := oneID(fs, args)
	if err != nil {
		return err
	}
	st, reg, org, err := w.requests()
	if err != nil {
		return err
	}
	if !st.Rex {
		return fmt.Errorf("org %s は Rex で動く org ではない（%s が無い）。hc で動く org の子は、hc のラベル %s=<依頼 id> で紐づく",
			org, filepath.Join(reg.Root, org, "rex"), request.LabelKey)
	}
	if err := request.CheckChildName(org, *name); err != nil {
		return err
	}
	// 依頼が無いときと閉じているときは、Rex を読む前に断る
	r, err := st.Get(id)
	if err != nil {
		return err
	}
	if !r.Active() {
		return fmt.Errorf("依頼 %s は閉じている（%s）。動いている子を見えるようにするなら、hcq req set %s --state working --org %s で開き直してから紐づける",
			id, r.State, id, org)
	}
	b := *block
	if b == "" {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		p, err := rex.FindClaude(rex.ReadSession(ctx, rexClient, org), *name)
		if err != nil {
			return fmt.Errorf("子 %s の block ID を Rex から読めない: %w", *name, err)
		}
		b = p.Block
	}
	res, err := st.LinkChild(id, *name, b)
	if err != nil {
		return err
	}
	switch {
	case !res.Added:
		fmt.Printf("%s には、子 %s（%s）がもう紐づいている\n", id, *name, b)
	case len(res.MovedFrom) > 0:
		fmt.Printf("子 %s（%s）を、依頼 %s から %s に移した\n", *name, b, strings.Join(res.MovedFrom, "・"), id)
	default:
		fmt.Printf("%s に子 %s（%s）を紐づけた（子 %d 件）\n", id, *name, b, len(res.Request.LinkedChildren))
	}
	return nil
}

func cmdReqRedeliver(args []string) error {
	fs, w := newFlags("req redeliver")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return errors.New("id は 1 つまで（hcq req redeliver [<id>]）")
	}
	st, _, _, err := w.requests()
	if err != nil {
		return err
	}
	ctx := context.Background()
	if len(pos) == 1 {
		r, err := st.Redeliver(ctx, reqSender, pos[0])
		if err != nil {
			return err
		}
		if st.Rex && r.Delivery.State == request.DeliveryPending {
			fmt.Println(r.Delivery.State, "待ち受け（hcq wait）がもう一度知らせる")
			return nil
		}
		fmt.Println(r.Delivery.State, r.Delivery.Error)
		return nil
	}
	left, err := st.RedeliverAll(ctx, reqSender)
	if err != nil {
		return err
	}
	if st.Rex {
		fmt.Printf("待ち受け（hcq wait）がもう一度知らせるように戻したもの: %d 件\n", left)
		return nil
	}
	fmt.Printf("届いていないもの: %d 件\n", left)
	return nil
}

// cmdReqAck は、ユーザーが依頼を閉じた知らせを、司令塔が読んだことにする
func cmdReqAck(args []string) error {
	fs, w := newFlags("req ack")
	id, err := oneID(fs, args)
	if err != nil {
		return err
	}
	st, _, _, err := w.requests()
	if err != nil {
		return err
	}
	r, err := st.Ack(id)
	if err != nil {
		return err
	}
	fmt.Printf("%s  %s  %s\n", r.ID, r.Delivery.State, r.Title)
	return nil
}

// childState は子の状態を 1 語で出す。終わっていれば finished、生きていれば status
func childState(t hc.Terminal) string {
	if !t.Live() {
		return t.State
	}
	if t.Status == "" {
		return "live"
	}
	return t.Status
}

// unknownRequest は、紐づかない子に hcq.req のラベルが付いていれば、その値を添える。
// 打ち間違えた id のまま付け直さないと、子はどの依頼にも出ない。Rex で動く org の子には、紐づけるコマンドを添える
func unknownRequest(t hc.Terminal) string {
	if t.Rex != nil {
		return "（hcq req child <依頼 id> --name " + t.Name + " --org " + t.Rex.Session + " で紐づける）"
	}
	if v := t.Labels[request.LabelKey]; v != "" {
		return "（hcq.req=" + v + " の依頼が無い）"
	}
	return ""
}
