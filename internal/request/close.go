package request

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/inari111/hcq/internal/queue"
)

// 閉じたことを司令塔に知らせた結果（queue の配達の状態と同じ語）
const (
	DeliveryPending     = "pending"
	DeliveryDelivered   = "delivered"
	DeliveryUndelivered = "undelivered"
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

// Sender は hc send で送る。deliver.HC がそのまま使える
type Sender interface {
	Send(ctx context.Context, to, msg string) error
}

// CloseMessage は、ユーザーが依頼を閉じたことを司令塔に知らせる文（1 行）
func CloseMessage(r Request) string {
	return fmt.Sprintf("hcq 依頼 %s（%s）をユーザーが閉じた。handoff.md の該当する進行中を片付ける", r.ID, r.Title)
}

// Undelivered は、閉じたことを知らせられていない（送り直しの対象）かを返す
func (r Request) Undelivered() bool {
	return r.Delivery != nil && r.Delivery.State == DeliveryUndelivered
}

// Close はユーザーが依頼を閉じる（TUI の x・ブラウザの x から呼ぶ）。
// 依頼を done にしてメモを足し、司令塔（org 名と同じ名前の terminal）に hc send で知らせる。
// 送れなかったときは Delivery を undelivered にして残し、エラーは返さない（Redeliver で送り直せる）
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
	return s.notify(ctx, sender, r)
}

// Redeliver は、閉じたことを知らせられなかった依頼を送り直す
func (s *Store) Redeliver(ctx context.Context, sender Sender, id string) (Request, error) {
	r, err := s.Get(id)
	if err != nil {
		return Request{}, err
	}
	if r.Delivery == nil {
		return Request{}, ErrNotClosed
	}
	if r.Delivery.State == DeliveryDelivered {
		return r, nil
	}
	return s.notify(ctx, sender, r)
}

// RedeliverAll は、閉じたことを知らせられなかった依頼をすべて送り直し、まだ届かない件数を返す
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
