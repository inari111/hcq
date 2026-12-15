package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/wait"
)

const waitUsage = `hcq wait - 司令塔に知らせるものが出るまで待つ（Rex で動く org の司令塔が、hook から起動する）

使い方:
  hcq wait [--org <org>] [--from <名前>]

知らせるものが出たら、1 件につき 1 行を stderr に出して、終了コード 2 で終わる。
Claude Code の hook（asyncRewake を付けた SessionStart と Stop）から起動すると、止まっていた司令塔がその行で新しいターンを始める。

知らせるもの: --from（既定は環境変数 HCQ_FROM）宛ての、項目への回答、項目へのコメント、依頼を閉じた知らせ
--from が org と同じ名前（司令塔）なら、from が子の名前の項目も知らせる。その行には、元の from を書く（hcq <id>（from: <子の名前>）に回答: …）
知らせたものを司令塔が読んだことにする操作: 項目は hcq get <id>、依頼は hcq req ack <id>
読まれないものは、5 分おきに 3 回まで知らせる。3 回知らせても読まれなければ、届かなかったものとして画面に出す

終了コード 0 で、何も出さずに終わるとき:
  同じ org の待ち受けが先に動いている / org に印（<HCQ_ROOT>/<org>/rex）が無い / 起動した Claude Code がいなくなった

環境変数:
  HCQ_REANNOUNCE_EVERY  知らせ直す間隔（既定は 5m。確かめのあいだだけ 30s などに短くする）
`

// exitStatus は、エラーの文を出さずに、決まった終了コードで終わることを表す
type exitStatus int

func (e exitStatus) Error() string { return "exit status " + strconv.Itoa(int(e)) }

// rewake は、Claude Code の asyncRewake の hook が、止まっているセッションを起こす終了コード
const rewake exitStatus = 2

func cmdWait(args []string) (err error) {
	// Go は panic で終了コード 2 を返す。待ち受けの終了コード 2 は「司令塔を起こす」なので、
	// panic の文で司令塔が新しいターンを始めないように、エラー（終了コード 1）に直す
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("hcq wait が異常終了した: %v", r)
		}
	}()
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		fmt.Print(waitUsage)
		return nil
	}
	fs, w := newFlags("wait")
	from := fs.String("from", os.Getenv("HCQ_FROM"), "この名前宛てのものだけを知らせる。org と同じ名前なら、from が子の名前の項目も知らせる（既定は環境変数 HCQ_FROM）")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return fmt.Errorf("hcq wait に位置引数は無い（%q）", pos)
	}
	reg, org, err := w.resolve()
	if err != nil {
		return err
	}
	policy := queue.DefaultAnnouncePolicy()
	if policy.Every, err = envDuration("HCQ_REANNOUNCE_EVERY", policy.Every); err != nil {
		return err
	}
	poll, err := envDuration("HCQ_WAIT_POLL", wait.DefaultPoll)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	// 親が終わると、OS が子の親を付け替える。親の pid が変わったら、起動した Claude Code はもういない
	parent := os.Getppid()
	lines, err := wait.Run(ctx, wait.Config{
		Queues: reg, Org: org, To: *from, Policy: policy, Poll: poll,
		ParentGone: func() bool { return os.Getppid() != parent },
	})
	if err != nil {
		return err
	}
	if len(lines) == 0 {
		return nil
	}
	for _, l := range lines {
		fmt.Fprintln(os.Stderr, l)
	}
	return rewake
}

// envDuration は環境変数の時間（30s、5m など）を読む。無ければ def を返す
func envDuration(name string, def time.Duration) (time.Duration, error) {
	v := os.Getenv(name)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, errors.New("環境変数 " + name + " は 30s や 5m の形の、0 より長い時間にする（今の値: " + v + "）")
	}
	return d, nil
}
