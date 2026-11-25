package main

import (
	"github.com/inari111/hcq/internal/agents"
	"github.com/inari111/hcq/internal/deliver"
	"github.com/inari111/hcq/internal/overview"
	"github.com/inari111/hcq/internal/plan"
	"github.com/inari111/hcq/internal/queue"
)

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
// --dir のときはプランを出さない（依頼は Source.Requests がエラーを返す）
func viewSource(reg *queue.Registry) (*overview.Source, error) {
	src := &overview.Source{Queues: reg, HC: hcClient, Sender: deliver.HC{}, Agents: &agents.Loader{HC: hcClient}}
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
