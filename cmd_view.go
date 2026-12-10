package main

import (
	"time"

	"github.com/inari111/hcq/internal/agents"
	"github.com/inari111/hcq/internal/deliver"
	"github.com/inari111/hcq/internal/overview"
	"github.com/inari111/hcq/internal/plan"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/rex"
)

// rexShare は、Rex から読んだセッションを使い回す時間。hcq の画面の依頼の区画とエージェントの区画は、
// どちらも 10 秒おきに同じ org を読むので、続けて読むときは 1 回の読み取りを分け合う
const rexShare = 3 * time.Second

// checkViewOrg は tui / serve の --org を確かめる。空（all）は通す。
// キューか requests のどちらかがあればよい。どちらも無ければ、今までどおりキューが無いエラーにする
func checkViewOrg(reg *queue.Registry, org string) error {
	if org == "" || reg.Dir != "" || reg.HasQueue(org) {
		return nil
	}
	if _, err := reg.RequestsDir(org); err == nil {
		return nil
	}
	_, err := reg.Store(org)
	return err
}

// viewSource は tui / serve に渡す、進行中とプランの出どころを作る。
// --dir のときはプランを出さない（依頼は Source.Requests がエラーを返す）。
// Rex で動く org の子とタブは、依頼の区画とエージェントの区画が同じ rex.Reader から読む
func viewSource(reg *queue.Registry) (*overview.Source, error) {
	rx := &rex.Reader{Client: rexClient, TTL: rexShare}
	src := &overview.Source{Queues: reg, HC: hcClient, Rex: rx, Sender: deliver.HC{},
		Agents: &agents.Loader{HC: hcClient, Rex: rx, Queues: reg}}
	if reg.Dir == "" {
		dir, err := srcDir()
		if err != nil {
			return nil, err
		}
		src.Plans = &plan.Scanner{Src: dir, Root: reg.Root}
		src.Agents.Src = dir
	}
	return src, nil
}
