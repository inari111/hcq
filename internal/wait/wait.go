// Package wait は、司令塔の側の待ち受け（hcq wait）。
// 司令塔の Claude Code が hook で起動し、その org の司令塔に知らせるものが出るまで裏で待つ。
// 出たら 1 件につき 1 行を返す。呼んだ側がその行を stderr に出して終了コード 2 で終わると、止まっていた司令塔が新しいターンを始める
package wait

import (
	"context"
	"errors"
	"time"

	"github.com/inari111/hcq/internal/deliver"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
)

// 既定の値
const (
	DefaultPoll      = time.Second // 記録を見直す間隔
	DefaultLockRetry = time.Second // ロックを取れなかったときに、もう一度試すまでの時間
)

// Config は待ち受け 1 つの設定
type Config struct {
	Queues *queue.Registry
	Org    string               // 待つ org（HCQ_ORG）
	To     string               // この名前が受け取るものだけを知らせる（HCQ_FROM）。org と同じ名前なら、子が from の項目も受け取る（queue.Item.DeliversTo）
	Policy queue.AnnouncePolicy // 知らせ直す間隔と回数
	Poll   time.Duration        // 0 なら DefaultPoll
	// LockRetry は、ロックを取れなかったときに、もう一度試すまでの時間。0 なら DefaultLockRetry
	LockRetry time.Duration
	// ParentGone は、待ち受けを起動した Claude Code がいなくなったかを返す。nil なら見ない
	ParentGone func() bool
}

// Run は、司令塔に知らせるものが出るまで待ち、知らせる文を 1 件 1 行で返す。
// 次のときは、何も返さずに終わる（呼んだ側は終了コード 0 で終わる）。
//
//   - 同じ org の待ち受けが先に動いている。hook はターンが終わるたびに起動されるので、絞らないとターンの数だけ増える
//   - org が Rex で動く org でない（印が無い）。印の無い org は hc send で届けるので、待ち受けが知らせると 2 回届く
//   - 起動した Claude Code がいなくなった。残ると、ロックを持ち続けて、新しい司令塔の待ち受けが始まらない
//   - ctx が終わった
func Run(ctx context.Context, c Config) ([]string, error) {
	if c.Queues.Dir != "" {
		return nil, errors.New("hcq wait は --dir（HCQ_DIR）では使えない。org のフォルダが無く、Rex で動く org の印を置けない")
	}
	if c.To == "" {
		return nil, errors.New("だれ宛てのものを知らせるかを --from か環境変数 HCQ_FROM で指定する")
	}
	sweep, err := sweeper(c)
	if err != nil {
		return nil, err
	}
	if !c.Queues.Rex(c.Org) {
		return nil, nil
	}
	unlock, ok, err := lock(ctx, c)
	if err != nil || !ok {
		return nil, err
	}
	defer unlock()

	poll := c.Poll
	if poll <= 0 {
		poll = DefaultPoll
	}
	for {
		// 印は見回りのたびに読む。待っているあいだに org を hc に戻したら、知らせるのをやめる
		if ctx.Err() != nil || (c.ParentGone != nil && c.ParentGone()) || !c.Queues.Rex(c.Org) {
			return nil, nil
		}
		lines, err := sweep()
		if err != nil || len(lines) > 0 {
			return lines, err
		}
		if !sleep(ctx, poll) {
			return nil, nil
		}
	}
}

// lock は org の待ち受けのロックを取る。取れなければ、少し待ってもう一度だけ試す。
// hcq の画面は、待ち受けが動いているかを同じロックを取って確かめる。その一瞬に起動した待ち受けが、何もせずに終わらないようにする
func lock(ctx context.Context, c Config) (func(), bool, error) {
	path := c.Queues.WaitLock(c.Org)
	unlock, ok, err := queue.TryLock(path)
	if err != nil || ok {
		return unlock, ok, err
	}
	retry := c.LockRetry
	if retry <= 0 {
		retry = DefaultLockRetry
	}
	if !sleep(ctx, retry) {
		return nil, false, nil
	}
	return queue.TryLock(path)
}

// sleep は d だけ待つ。ctx が先に終わったら false を返す
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// sweeper は、org のキューと依頼を 1 回見回って、知らせる文を返す関数を作る。
// キューと依頼の記録は、org にあるほうだけを見る。どちらも無い org はエラーにする（org の名前の打ち間違いに気づけるように）
func sweeper(c Config) (func() ([]string, error), error) {
	var items *queue.Sweeper
	var reqs *request.Sweeper
	if c.Queues.HasQueue(c.Org) {
		st, err := c.Queues.Store(c.Org)
		if err != nil {
			return nil, err
		}
		items = &queue.Sweeper{Store: st, To: c.To, Policy: c.Policy}
	}
	if dir, err := c.Queues.RequestsDir(c.Org); err == nil {
		st, err := request.Open(dir, c.Org)
		if err != nil {
			return nil, err
		}
		st.Rex = true
		if c.Queues.Now != nil {
			st.Now = c.Queues.Now
		}
		reqs = &request.Sweeper{Store: st, To: c.To, Policy: c.Policy}
	}
	if items == nil && reqs == nil {
		// キューが無い理由（org の指定が無い・名前が使えない・フォルダが無い）を、今あるエラーの文で返す
		_, err := c.Queues.Store(c.Org)
		return nil, err
	}
	return func() ([]string, error) {
		var lines []string
		if items != nil {
			got, err := items.Sweep()
			if err != nil {
				return nil, err
			}
			for _, it := range got {
				lines = append(lines, deliver.WaitMessage(it, items.Store.Ref, c.To))
			}
		}
		if reqs != nil {
			got, err := reqs.Sweep()
			// 項目をもう announced にしていたら、その行は返す。返さないと、次の知らせ直しまで司令塔に渡らない
			if err != nil && len(lines) == 0 {
				return nil, err
			}
			for _, r := range got {
				lines = append(lines, request.WaitMessage(r))
			}
		}
		return lines, nil
	}, nil
}
