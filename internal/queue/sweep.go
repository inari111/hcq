package queue

import (
	"errors"
	"os"
	"path/filepath"
	"time"
)

// SweepRefresh は、見回りが、書き換わっていないと見た記録も読み直す間隔。
// 更新時刻の刻みが粗いファイルシステムで、書き換えを見落としたままにしないため
const SweepRefresh = time.Minute

// Sweeper は、待ち受け（hcq wait）がキューを見回るときの記憶。
// 見回りのたびに全部の項目を読むと、項目が増えた org で、待っているあいだじゅうディスクを読み続ける。
// そのため、item.json が書き換わった項目だけを読み直す
type Sweeper struct {
	Store  *Store
	To     string // この名前が受け取る項目だけを知らせる（HCQ_FROM。Item.DeliversTo）
	Policy AnnouncePolicy

	seen      map[string]swept
	refreshed time.Time
}

// swept は、見回りで読んだ項目 1 件
type swept struct {
	stamp os.FileInfo // 読んだときの item.json
	d     *Delivery   // 知らせる候補のときだけ入る
}

// Changed は、ファイルが a のときから書き換わったかを返す。項目と依頼の記録は rename で置き換えるので、書くたびに別のファイルになる
func Changed(a, b os.FileInfo) bool {
	return !os.SameFile(a, b) || !a.ModTime().Equal(b.ModTime()) || a.Size() != b.Size()
}

// candidate は、項目が知らせる候補かを、item.json だけから決める。
// ボールの位置（Turn）を見ないのは、コメントの書き込みが item.json、thread.jsonl の順で、
// そのあいだに読むと、届けは pending なのにボールがユーザーにある項目に見えるため。
// 知らせるかは、Store.Announce が項目のロックの中で読み直して決める
func candidate(it Item, to string, rex bool) bool {
	d := it.Delivery
	if d == nil || !it.DeliversTo(to, rex) || it.Status == StatusClosed {
		return false
	}
	return d.State == DeliveryPending || d.State == DeliveryAnnounced
}

// Sweep は、知らせる番の項目を announced にして返す。上限まで知らせても読まれなかった項目は undelivered にする（返さない）。
// 途中で書き込みに失敗しても、それまでに announced にした項目は返す。返さないと、その項目は次の知らせ直しまで司令塔に渡らない
func (w *Sweeper) Sweep() ([]Item, error) {
	entries, err := os.ReadDir(w.Store.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	now := w.Store.Now()
	if now.Sub(w.refreshed) >= SweepRefresh {
		w.seen, w.refreshed = nil, now
	}
	next := make(map[string]swept, len(entries))
	var out []Item
	for _, e := range entries {
		id := e.Name()
		if !e.IsDir() || !validID(id) {
			continue
		}
		fi, err := os.Stat(filepath.Join(w.Store.Dir, id, "item.json"))
		if err != nil {
			continue // 作っている途中の項目
		}
		cur, ok := w.seen[id]
		if !ok || Changed(cur.stamp, fi) {
			cur = swept{stamp: fi}
			// 読めない項目は飛ばす。1 件が壊れていても、ほかの項目の知らせを止めない（壊れた項目は、画面の一覧がエラーで出す）
			if it, err := w.Store.read(id); err == nil && candidate(it, w.To, w.Store.Rex) {
				cur.d = new(*it.Delivery)
			}
		}
		next[id] = cur
		if cur.d == nil || w.Policy.Next(*cur.d, now) == StepWait {
			continue
		}
		it, step, err := w.Store.Announce(id, w.To, w.Policy)
		if err != nil {
			if len(out) > 0 {
				break
			}
			return nil, err
		}
		if step == StepAnnounce {
			out = append(out, it)
		}
	}
	w.seen = next
	sortItems(out)
	return out, nil
}
