package request

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/inari111/hcq/internal/queue"
)

// Sweeper は、待ち受け（hcq wait）が依頼を見回るときの記憶。
// queue.Sweeper と同じく、書き換わった依頼の記録だけを読み直す
type Sweeper struct {
	Store  *Store
	To     string // この名前宛ての知らせだけを出す（HCQ_FROM）
	Policy queue.AnnouncePolicy

	seen      map[string]swept
	refreshed time.Time
}

// swept は、見回りで読んだ依頼 1 件
type swept struct {
	stamp os.FileInfo     // 読んだときの依頼の記録
	d     *queue.Delivery // 知らせる候補のときだけ入る
}

// Sweep は、閉じたことを知らせる番の依頼を announced にして返す。上限まで知らせても読まれなかった依頼は undelivered にする（返さない）。
// 途中で書き込みに失敗しても、それまでに announced にした依頼は返す
func (w *Sweeper) Sweep() ([]Request, error) {
	entries, err := os.ReadDir(w.Store.Dir)
	if err != nil {
		return nil, err
	}
	now := w.Store.now()
	if now.Sub(w.refreshed) >= queue.SweepRefresh {
		w.seen, w.refreshed = nil, now
	}
	next := make(map[string]swept, len(entries))
	var out []Request
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !idPattern.MatchString(id) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue // 読む間に消えた
		}
		cur, ok := w.seen[id]
		if !ok || queue.Changed(cur.stamp, fi) {
			cur = swept{stamp: fi}
			// 読めない記録は飛ばす。1 件が壊れていても、ほかの依頼の知らせを止めない
			if r, err := w.Store.read(filepath.Join(w.Store.Dir, e.Name())); err == nil && r.Delivery != nil && w.To != "" && r.Delivery.To == w.To {
				if d := r.Delivery.core(); d.State == DeliveryPending || d.State == DeliveryAnnounced {
					cur.d = &d
				}
			}
		}
		next[id] = cur
		if cur.d == nil || w.Policy.Next(*cur.d, now) == queue.StepWait {
			continue
		}
		r, step, err := w.Store.Announce(id, w.To, w.Policy)
		if err != nil {
			if len(out) > 0 {
				break
			}
			return nil, err
		}
		if step == queue.StepAnnounce {
			out = append(out, r)
		}
	}
	w.seen = next
	return out, nil
}
