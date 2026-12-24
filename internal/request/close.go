package request

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/inari111/hcq/internal/plain"
	"github.com/inari111/hcq/internal/queue"
)

// 閉じたことを司令塔に知らせた結果（queue の配達の状態と同じ語）
const (
	DeliveryPending     = queue.DeliveryPending
	DeliveryAnnounced   = queue.DeliveryAnnounced // 待ち受けが知らせたが、司令塔がまだ読んでいない（Rex で動く org だけ）
	DeliveryDelivered   = queue.DeliveryDelivered
	DeliveryUndelivered = queue.DeliveryUndelivered
)

// ErrNotClosed は、まだ閉じていない依頼を送り直そうとしたことを表す
var ErrNotClosed = errors.New("ユーザーが閉じた依頼ではない")

// ErrAlreadyClosed は、done / dropped の依頼を閉じようとしたことを表す
var ErrAlreadyClosed = errors.New("依頼はもう終わっている")

// Delivery は、ユーザーが依頼を閉じたことを司令塔に知らせた結果
type Delivery struct {
	To       string    `json:"to"` // 送り先の terminal 名（org 名）
	State    string    `json:"state"`
	Error    string    `json:"error,omitempty"`
	Attempts int       `json:"attempts"`
	At       time.Time `json:"at"`
}

// core は、queue の届けの決まり（知らせる・読む・戻す）を当てるために、送り先を除いた形にする
func (d Delivery) core() queue.Delivery {
	return queue.Delivery{State: d.State, Error: d.Error, Attempts: d.Attempts, At: d.At}
}

// with は、決まりを当てた結果を、送り先を残して戻す
func (d Delivery) with(c queue.Delivery) Delivery {
	return Delivery{To: d.To, State: c.State, Error: c.Error, Attempts: c.Attempts, At: c.At}
}

// Sender は hc send で送る。deliver.HC がそのまま使える
type Sender interface {
	Send(ctx context.Context, to, msg string) error
}

// titleLimit は、知らせる文に入れる依頼の題の長さの上限（字）
const titleLimit = 100

// CloseMessage は、ユーザーが依頼を閉じたことを司令塔に知らせる文（1 行）。
// 題は入口でも 1 行にしているが、直接書かれた記録は通っていないので、ここでも 1 行にする
func CloseMessage(r Request) string {
	return fmt.Sprintf("hcq 依頼 %s（%s）をユーザーが閉じた。handoff.md の該当する進行中を片付ける", r.ID, plain.Cut(plain.Line(r.Title), titleLimit, "…"))
}

// WaitMessage は、待ち受け（hcq wait）が司令塔に出す文（1 行）。CloseMessage に、読んだ印の付け方を足す。
// 印を付けるコマンドを文に書くのは、動いている司令塔が skill を読み直していなくても、知らせ直しを止められるようにするため
func WaitMessage(r Request) string {
	return fmt.Sprintf("%s。片付けたら hcq req ack %s --org %s を実行する（実行しないと、もう一度知らされる）", CloseMessage(r), r.ID, r.Org)
}

// Undelivered は、閉じたことを知らせられていない（送り直しの対象）かを返す
func (r Request) Undelivered() bool {
	return r.Delivery != nil && r.Delivery.State == DeliveryUndelivered
}

// Stuck は、閉じた知らせの届けが進んでいないと分かったかを返す（queue.Delivery.Stuck）。
// 画面は、閉じた依頼でも、これに当たるものを既定の一覧に残す
func (r Request) Stuck(now time.Time) bool {
	return r.Delivery != nil && r.Delivery.core().Stuck(now)
}

// Notice は、閉じた知らせについて画面に出す区分（queue.NoticeUndelivered など）を返す。出すものが無ければ空。
// rex は、依頼の org が Rex で動くか。hc で動く org の pending は、hc send を実行しているあいだだけなので出さない
func (r Request) Notice(rex bool) string {
	if r.Delivery == nil {
		return ""
	}
	switch r.Delivery.State {
	case DeliveryUndelivered:
		return queue.NoticeUndelivered
	case DeliveryAnnounced:
		return queue.NoticeUnread
	case DeliveryPending:
		if rex {
			return queue.NoticeQueued
		}
	}
	return ""
}

// Close はユーザーが依頼を閉じる（TUI の x・ブラウザの x から呼ぶ）。
// 依頼を done にしてメモを足し、司令塔（org 名と同じ名前の terminal）に hc send で知らせる。
// 送れなかったときは Delivery を undelivered にして残し、エラーは返さない（Redeliver で送り直せる）。
// Rex で動く org では送らない。Delivery を pending のまま残し、司令塔の側の待ち受け（hcq wait）が拾う
func (s *Store) Close(ctx context.Context, sender Sender, id, via string) (Request, error) {
	r, err := s.update(id, func(r *Request) error {
		if !r.Active() {
			return ErrAlreadyClosed
		}
		now := s.now()
		text := "ユーザーが閉じた"
		if via != "" {
			text += "（" + via + "）"
		}
		r.State = StateDone
		r.Notes = append(r.Notes, Note{At: now, Text: text})
		r.Delivery = &Delivery{To: s.Org, State: DeliveryPending, At: now}
		r.UpdatedAt = now
		return nil
	})
	if err != nil {
		return Request{}, err
	}
	if s.Rex {
		return r, nil
	}
	return s.notify(ctx, sender, r)
}

// Redeliver は、閉じたことを知らせられなかった依頼を送り直す。
// Rex で動く org では送らずに、届かなかった依頼を pending に戻す（あとは待ち受けが拾う）
func (s *Store) Redeliver(ctx context.Context, sender Sender, id string) (Request, error) {
	r, err := s.Get(id)
	if err != nil {
		return Request{}, err
	}
	if r.Delivery == nil {
		return Request{}, ErrNotClosed
	}
	if s.Rex {
		return s.requeue(id)
	}
	if r.Delivery.State == DeliveryDelivered {
		return r, nil
	}
	return s.notify(ctx, sender, r)
}

// RedeliverAll は、閉じたことを知らせられなかった依頼をすべて送り直し、まだ届かない件数を返す。
// Rex で動く org では、pending に戻した件数を返す（待ち受けが知らせるまでは届いていない）
func (s *Store) RedeliverAll(ctx context.Context, sender Sender) (int, error) {
	rs, err := s.List(true)
	if err != nil {
		return 0, err
	}
	left := 0
	for _, r := range rs {
		if !r.Undelivered() {
			continue
		}
		if s.Rex {
			if _, err := s.requeue(r.ID); err != nil {
				return left, err
			}
			left++
			continue
		}
		got, err := s.notify(ctx, sender, r)
		if err != nil {
			return left, err
		}
		if got.Undelivered() {
			left++
		}
	}
	return left, nil
}

// errUnchanged は、依頼を読んだが、書き換えるものが無かったことを表す
var errUnchanged = errors.New("変えるものが無い")

// change は、依頼のロックの中で届け（Delivery）を fn で変えて書く。fn が false を返したら、何も書かずに今の依頼を返す
func (s *Store) change(id string, fn func(r *Request) bool) (Request, error) {
	var cur Request
	got, err := s.update(id, func(r *Request) error {
		cur = *r
		if !fn(r) {
			return errUnchanged
		}
		return nil
	})
	if errors.Is(err, errUnchanged) {
		return cur, nil
	}
	return got, err
}

// requeue は、届かなかった依頼を、待ち受けがもう一度知らせるように pending に戻す
func (s *Store) requeue(id string) (Request, error) {
	return s.change(id, func(r *Request) bool {
		if r.Delivery == nil {
			return false
		}
		d, ok := r.Delivery.core().Requeue(s.now())
		if ok {
			*r.Delivery = r.Delivery.with(d)
		}
		return ok
	})
}

// Announce は、to 宛ての待ち受けが、依頼を閉じたことを知らせる番かを、依頼のロックの中で読み直して決め、決めたことを書く。
// 決め方と返す Step は、キューの項目（queue.Store.Announce）と同じ
func (s *Store) Announce(id, to string, p queue.AnnouncePolicy) (Request, queue.Step, error) {
	step := queue.StepWait
	r, err := s.change(id, func(r *Request) bool {
		if r.Delivery == nil || to == "" || r.Delivery.To != to {
			return false
		}
		now := s.now()
		var d queue.Delivery
		switch step = p.Next(r.Delivery.core(), now); step {
		case queue.StepAnnounce:
			d = r.Delivery.core().Announce(now)
		case queue.StepGiveUp:
			d = r.Delivery.core().GiveUp(now)
		default:
			return false
		}
		*r.Delivery = r.Delivery.with(d)
		return true
	})
	if err != nil {
		return Request{}, queue.StepWait, err
	}
	return r, step, nil
}

// Ack は、ユーザーが依頼を閉じたことを、司令塔が読んだことにする（hcq req ack）。
// 依頼を閉じた知らせには、hcq get のように読み直すコマンドが無いので、読んだ印を付けるコマンドを別に持つ。
// 印が無いと、待ち受けが同じ知らせを出し直す
func (s *Store) Ack(id string) (Request, error) {
	r, err := s.change(id, func(r *Request) bool {
		if r.Delivery == nil {
			return false
		}
		d, ok := r.Delivery.core().Read(s.now())
		if ok {
			*r.Delivery = r.Delivery.with(d)
		}
		return ok
	})
	if err != nil {
		return Request{}, err
	}
	if r.Delivery == nil {
		return Request{}, ErrNotClosed
	}
	return r, nil
}

func (s *Store) notify(ctx context.Context, sender Sender, r Request) (Request, error) {
	to := s.Org
	if r.Delivery != nil && r.Delivery.To != "" {
		to = r.Delivery.To
	}
	var sendErr error
	if to == "" {
		sendErr = errors.New("送り先（org 名）が無い")
	} else {
		cctx, cancel := context.WithTimeout(ctx, queue.SendTimeout)
		sendErr = sender.Send(cctx, to, CloseMessage(r))
		cancel()
	}
	return s.update(r.ID, func(r *Request) error {
		d := r.Delivery
		if d == nil {
			d = &Delivery{To: to}
			r.Delivery = d
		}
		d.Attempts++
		d.At = s.now()
		if sendErr != nil {
			d.State, d.Error = DeliveryUndelivered, sendErr.Error()
		} else {
			d.State, d.Error = DeliveryDelivered, ""
		}
		return nil
	})
}
