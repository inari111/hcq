// Package deliver は回答を hc send でリードや参謀長に届ける。
// Rex で動く org（queue.Registry.Rex）では送らない。届けを pending のまま残し、司令塔の側の待ち受け（hcq wait）が拾う
package deliver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/inari111/hcq/internal/plain"
	"github.com/inari111/hcq/internal/queue"
)

type Sender interface {
	Send(ctx context.Context, to, msg string) error
}

// HC は hc send で送る
type HC struct {
	Bin string
}

func (h HC) Send(ctx context.Context, to, msg string) error {
	bin := h.Bin
	if bin == "" {
		bin = "hc"
	}
	cmd := exec.CommandContext(ctx, bin, "send", to, msg)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			// 3 not_found（再起動中・名前が無い）、9 blocked（hc が send を断る）
			return fmt.Errorf("hc send が exit %d で終わった: %s", ee.ExitCode(), strings.TrimSpace(stderr.String()))
		}
		return err
	}
	return nil
}

// Message は送る文を作る。hc send は貼り付けて enter を押すので 1 行にする。
// ref はキューを指す CLI の引数（--org acme など）で、hcq get / close / reply に付ける。
// 回答が無ければ、最後の打ち返し（AI に返したコメント）の配達文にする
func Message(it queue.Item, ref string) string {
	return message(it, ref, "hcq "+it.ID+" ")
}

// WaitMessage は、待ち受け（hcq wait）が to（司令塔）に知らせる文を作る。形は Message と同じ。
// 項目の from が to と違えば、id のあとに元の from を書く。Rex で動く org では、子が自分の名前を from にして足した項目も
// 司令塔に知らせるので、書かないと、司令塔はどの子が出した項目かを hcq get で読むまで分からない
func WaitMessage(it queue.Item, ref, to string) string {
	if it.From == to {
		return Message(it, ref)
	}
	return message(it, ref, "hcq "+it.ID+"（from: "+phrase(it.From, fromLimit)+"）")
}

// message は、head（「hcq <id> 」など、文の頭）に続けて、回答か打ち返しの文を作る
func message(it queue.Item, ref, head string) string {
	a := it.Answer
	if a == nil {
		return commentMessage(it, ref, head)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%sに回答: %s", head, a.Action)
	if a.Choice != "" {
		label := ""
		for _, o := range it.Options {
			if o.Key == a.Choice {
				label = o.Label
			}
		}
		fmt.Fprintf(&b, " %s（%s）", phrase(a.Choice, keyLimit), phrase(label, labelLimit))
	}
	// コメントより前に置く。司令塔が、ユーザーの承認と取り違えて先に進まないようにする
	if a.ByAgent() {
		b.WriteString("（エージェントの環境から hcq answer で記録された。ユーザー本人の回答かを確かめる）")
	}
	if a.Comment != "" {
		fmt.Fprintf(&b, "。コメント: %s", sentence(a.Comment))
	} else {
		b.WriteString("。")
	}
	fmt.Fprintf(&b, "詳細は %s で読み、処理したら %s を実行する", command("get", it.ID, ref), command("close", it.ID, ref))
	return b.String()
}

// commentMessage は打ち返しの配達文を作る。稼働中の司令塔がスキルを読み直していなくても返せるよう、返し方を文に書く
func commentMessage(it queue.Item, ref, head string) string {
	text := ""
	for i := len(it.Thread) - 1; i >= 0; i-- {
		if it.Thread[i].Role == queue.RoleUser {
			text = it.Thread[i].Text
			break
		}
	}
	return fmt.Sprintf("%sにコメント（回答ではない。項目は開いたまま）: %s%s で読んで対応し、返事は %s --message \"<返事>\" で送る。close はしない",
		head, sentence(text), command("get", it.ID, ref), command("reply", it.ID, ref))
}

func command(sub, id, ref string) string {
	c := "hcq " + sub + " " + id
	if ref != "" {
		c += " " + ref
	}
	return c
}

// sentence はコメントを 1 行にして 300 字で切り、文の終わりの記号を 1 つだけ付ける。
// 「。」で終わるコメントが「。。」に、「？」で終わるコメントが「？。」にならないようにする
func sentence(s string) string {
	s = plain.Cut(strings.TrimRight(oneLine(s), "。．."), commentLimit, "…（続きは hcq get で読む）")
	if strings.HasSuffix(s, "？") || strings.HasSuffix(s, "！") || strings.HasSuffix(s, "?") || strings.HasSuffix(s, "!") {
		return s
	}
	return s + "。"
}

// 届く文に入れる長さの上限（字）
const (
	commentLimit = 300
	labelLimit   = 100
	fromLimit    = 60
	keyLimit     = 20
)

// phrase は、項目を足したエージェントが書いた短い文（選択肢の説明・from など）を、届く文に入れる形にする。
// 司令塔は 1 行を 1 件の知らせとして読むので、改行が残ると、別の項目の知らせに見える
func phrase(s string, n int) string { return plain.Cut(oneLine(s), n, "…") }

func oneLine(s string) string {
	return strings.Join(strings.Fields(plain.Line(s)), " ")
}

// Service は回答の書き込みと配達をまとめる。項目は (org, id) で指す
type Service struct {
	Queues  *queue.Registry
	Sender  Sender
	Timeout time.Duration
}

// Answer は回答を書いてから送る。送れなかったときは undelivered として残し、エラーは返さない。
// Rex で動く org では送らずに戻る（届けは pending のまま）
func (s *Service) Answer(ctx context.Context, org, id string, a queue.Answer) (queue.Item, error) {
	st, err := s.Queues.Store(org)
	if err != nil {
		return queue.Item{}, err
	}
	it, err := st.Answer(id, a)
	// 回答の記録に足せなかっただけなら、回答は書けているので送る。送らないと、回答が依頼元に届かない
	if err != nil && !errors.Is(err, queue.ErrNotRecorded) {
		return queue.Item{}, err
	}
	if it.Delivery.State == queue.DeliveryNoTarget || st.Rex {
		return it, err
	}
	got, derr := s.deliver(ctx, st, it)
	return got, errors.Join(err, derr)
}

// Reply はユーザーのコメントを AI に返し（項目は open のまま）、送る。
// 送れなかったときは undelivered として残し、エラーは返さない。
// Rex で動く org では送らずに戻る（届けは pending のまま）
func (s *Service) Reply(ctx context.Context, org, id, comment, via string) (queue.Item, error) {
	st, err := s.Queues.Store(org)
	if err != nil {
		return queue.Item{}, err
	}
	it, err := st.Reply(id, comment, via)
	if err != nil {
		return queue.Item{}, err
	}
	if it.Delivery.State == queue.DeliveryNoTarget || st.Rex {
		return it, nil
	}
	return s.deliver(ctx, st, it)
}

// redeliverable は送り直しの対象かを返す。回答のほか、AI の番の項目に返したコメントも対象にする
func redeliverable(it queue.Item) bool {
	if it.Delivery == nil || it.Delivery.State != queue.DeliveryUndelivered {
		return false
	}
	return it.Answer != nil || it.Turn == queue.TurnAgent
}

// Redeliver は届いていない回答・打ち返しを送り直す。
// Rex で動く org では送らずに、届けを pending に戻す（あとは待ち受けが拾う）
func (s *Service) Redeliver(ctx context.Context, org, id string) (queue.Item, error) {
	st, err := s.Queues.Store(org)
	if err != nil {
		return queue.Item{}, err
	}
	it, _, err := st.Get(id)
	if err != nil {
		return queue.Item{}, err
	}
	if !redeliverable(it) {
		return it, fmt.Errorf("%s は送り直しの対象ではない", id)
	}
	if st.Rex {
		return st.Requeue(id)
	}
	return s.deliver(ctx, st, it)
}

// RedeliverAll は org の届いていない回答（answered）と打ち返し（AI の番の open）をすべて送り直し、まだ届かない件数を返す。
// Rex で動く org では、pending に戻した件数を返す（待ち受けが知らせるまでは届いていない）
func (s *Service) RedeliverAll(ctx context.Context, org string) (int, error) {
	st, err := s.Queues.Store(org)
	if err != nil {
		return 0, err
	}
	items, err := st.List(queue.Filter{All: true})
	if err != nil {
		return 0, err
	}
	left := 0
	for _, it := range items {
		if it.Status == queue.StatusClosed || !redeliverable(it) {
			continue
		}
		if st.Rex {
			if _, err := st.Requeue(it.ID); err != nil {
				return left, err
			}
			left++
			continue
		}
		got, err := s.deliver(ctx, st, it)
		if err != nil {
			return left, err
		}
		// Delivery が nil なのは、送っている間に AI が返事をしたとき。返事が来たので届いている
		if d := got.Delivery; d != nil && d.State != queue.DeliveryDelivered {
			left++
		}
	}
	return left, nil
}

func (s *Service) deliver(ctx context.Context, st *queue.Store, it queue.Item) (queue.Item, error) {
	timeout := s.Timeout
	if timeout == 0 {
		timeout = queue.SendTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	sendErr := s.Sender.Send(ctx, it.From, Message(it, st.Ref))
	return st.SetDelivery(it.ID, it.Delivery.At, sendErr)
}
