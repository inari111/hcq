package queue

import (
	"strings"
	"time"
)

// DeliveryAnnounced は、待ち受け（hcq wait）が司令塔に知らせたが、司令塔がまだ読んでいない状態。
// Rex で動く org（<Root>/<org>/rex がある org）でだけ書く
const DeliveryAnnounced = "announced"

// UnreadError は、知らせたのに読まれなかった届けに付ける理由
const UnreadError = "知らせたが、司令塔が読んでいない"

// AnnouncePolicy は、待ち受けが知らせ直す間隔と回数
type AnnouncePolicy struct {
	Every time.Duration // 読まれないままこの時間がたったら、知らせ直す
	Max   int           // 知らせる回数の上限。これだけ知らせても読まれなければ、あきらめて undelivered にする
}

// DefaultAnnouncePolicy は 5 分おきに 3 回まで
func DefaultAnnouncePolicy() AnnouncePolicy {
	return AnnouncePolicy{Every: 5 * time.Minute, Max: 3}
}

// Step は、待ち受けが届けの 1 件に今すること
type Step int

const (
	StepWait     Step = iota // 何もしない
	StepAnnounce             // 司令塔に知らせる
	StepGiveUp               // 知らせるのをやめて、undelivered にする
)

// Next は、届けの状態から、待ち受けが今することを返す。
// 知らせ直しに間隔を置くのは、司令塔が読まないかぎり、ターンが終わるたびに次のターンが始まるのを防ぐため
func (p AnnouncePolicy) Next(d Delivery, now time.Time) Step {
	switch d.State {
	case DeliveryPending:
		return StepAnnounce
	case DeliveryAnnounced:
		if now.Sub(d.At) < p.Every {
			return StepWait
		}
		if d.Attempts >= p.Max {
			return StepGiveUp
		}
		return StepAnnounce
	}
	return StepWait
}

// Announce は、待ち受けが知らせたことを書いた届けを返す。
// 回数と時刻を記録に持つのは、待ち受けが知らせるたびに終わり、次は新しいプロセスで起動するため
func (d Delivery) Announce(now time.Time) Delivery {
	return Delivery{State: DeliveryAnnounced, Attempts: d.Attempts + 1, At: now}
}

// GiveUp は、上限まで知らせても読まれなかった届けを undelivered にして返す
func (d Delivery) GiveUp(now time.Time) Delivery {
	return Delivery{State: DeliveryUndelivered, Error: UnreadError, Attempts: d.Attempts, At: now}
}

// Read は、司令塔が読んだことを書いた届けを返す。まだ読まれていない届け（pending / announced / undelivered）だけ変える
func (d Delivery) Read(now time.Time) (Delivery, bool) {
	switch d.State {
	case DeliveryPending, DeliveryAnnounced, DeliveryUndelivered:
		return Delivery{State: DeliveryDelivered, Attempts: d.Attempts, At: now}, true
	}
	return d, false
}

// Requeue は、届かなかった届けを、待ち受けがもう一度知らせるように pending に戻して返す
func (d Delivery) Requeue(now time.Time) (Delivery, bool) {
	if d.State != DeliveryUndelivered {
		return d, false
	}
	return Delivery{State: DeliveryPending, At: now}, true
}

// Settle は、記録から読んだ届けを、今の org の届け方に合わせて直す。
//
//   - hc で動く org: 60 秒を過ぎた pending は、hc send の途中でプロセスが終わったものなので undelivered にする。
//     announced は、Rex から hc に戻した org に残ったもの。hc send で送り直せるように undelivered にする
//   - Rex で動く org: 直さない。待つ形では、司令塔が長いターンの途中なら pending が何十分も続く
func (d Delivery) Settle(rex bool, now time.Time) Delivery {
	if rex {
		return d
	}
	switch {
	case Abandoned(d.State, d.At, now):
		d.State, d.Error = DeliveryUndelivered, AbandonedError
	case d.State == DeliveryAnnounced:
		d.State, d.Error = DeliveryUndelivered, UnreadError
	}
	return d
}

// DeliversTo は、項目の回答・コメントを name（司令塔の HCQ_FROM）が受け取るかを返す。rex は、項目の org が Rex で動くか。
// 待ち受けが知らせる項目と、hcq get で読んだことにできる項目を、この決まりで揃える。
//
//   - 項目の from と同じ名前は、受け取る
//   - Rex で動く org では、org と同じ名前（司令塔）が、from がだれでも受け取る。
//     子が自分の名前を from にして足した項目は、子が回答より先に終わっていることが多い。司令塔が受け取らないと、回答がだれにも届かない
//
// hc で動く org は、hc send で from に届けるので、from と同じ名前だけにする
func (it Item) DeliversTo(name string, rex bool) bool {
	if name == "" {
		return false
	}
	return it.From == name || (rex && it.Org != "" && strings.EqualFold(it.Org, name))
}

// Announceable は、to 宛ての待ち受けが知らせる対象の項目かを返す。rex は、項目の org が Rex で動くか。
// 閉じた項目は、司令塔が処理を終えているので知らせない
func (it Item) Announceable(to string, rex bool) bool {
	if it.Delivery == nil || !it.DeliversTo(to, rex) || it.Status == StatusClosed {
		return false
	}
	return it.Answer != nil || it.Turn == TurnAgent
}

// StuckAfter は、待ち受けが知らせる前（pending）のまま、この時間がたったら、届けが進んでいないと見る時間。
// 待ち受けが動いていれば、pending はすぐ知らされる。長く続くのは、司令塔が長いターンの途中か、止まっているとき
const StuckAfter = 5 * time.Minute

// Stuck は、届けが進んでいないと分かったかを返す（届かなかった・知らせ直しても読まれていない・知らせる前のまま StuckAfter がたった）。
// 画面は、回答済みの項目や閉じた依頼でも、これに当たるものを既定の一覧に残す。
// 回答した直後や 1 回知らせただけのものを含めないのは、司令塔が読むまでの数秒のあいだ、回答するたびに一覧に戻ってくるのを防ぐため
func (d Delivery) Stuck(now time.Time) bool {
	switch d.State {
	case DeliveryUndelivered:
		return true
	case DeliveryAnnounced:
		return d.Attempts >= 2
	case DeliveryPending:
		return now.Sub(d.At) >= StuckAfter
	}
	return false
}

// Stuck は、回答・コメントの届けが進んでいないと分かった項目かを返す
func (it Item) Stuck(now time.Time) bool {
	if it.Delivery == nil || it.Status == StatusClosed {
		return false
	}
	return it.Delivery.Stuck(now)
}

// 届けについて画面に出す区分。ターミナルの画面と Web UI は、この値で印を決める
const (
	NoticeUndelivered = "undelivered" // 届かなかった。送り直せる
	NoticeUnread      = "unread"      // 待ち受けが知らせたが、司令塔がまだ読んでいない
	NoticeQueued      = "queued"      // 待ち受けが知らせる前
)

// DeliveryNotice は、項目の届けについて画面に出す区分を返す。出すものが無ければ空。
// rex は、項目の org が Rex で動くか
func (it Item) DeliveryNotice(rex bool) string {
	d := it.Delivery
	if d == nil || it.Status == StatusClosed {
		return ""
	}
	switch {
	case d.State == DeliveryUndelivered:
		return NoticeUndelivered
	case d.State == DeliveryAnnounced:
		return NoticeUnread
	// hc で動く org の pending は、hc send を実行しているあいだだけなので出さない
	case rex && d.State == DeliveryPending:
		return NoticeQueued
	}
	return ""
}
