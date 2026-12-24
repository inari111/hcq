package queue

import (
	"slices"

	"github.com/inari111/hcq/internal/plain"
)

// Printable は、画面と端末に出すために、文から制御文字を落とした写しを返す。1 行で出す欄は 1 行にする。
// 入口（Add と AgentReply）でも断るが、古い項目と直接書かれた item.json は確かめを通っていないので、出す側でも落とす。
// 選択肢のキーと証跡の名前も変わるので、回答やファイルを開くときは元の項目を使う
func (it Item) Printable() Item {
	for _, p := range []*string{&it.ID, &it.Org, &it.Type, &it.Priority, &it.Area, &it.From, &it.Title, &it.Status} {
		*p = plain.Line(*p)
	}
	it.Summary, it.Copy = plain.Block(it.Summary), plain.Block(it.Copy)
	it.Options = slices.Clone(it.Options)
	for i, o := range it.Options {
		it.Options[i].Key, it.Options[i].Label = plain.Line(o.Key), plain.Block(o.Label)
	}
	if p := it.BrainPrediction; p != nil {
		it.BrainPrediction = &BrainPrediction{Choice: plain.Line(p.Choice), Why: plain.Block(p.Why)}
	}
	it.Evidence, it.Links = lines(it.Evidence), lines(it.Links)
	if it.Answer != nil {
		a := *it.Answer
		a.Action, a.Choice, a.Via, a.Comment = plain.Line(a.Action), plain.Line(a.Choice), plain.Line(a.Via), plain.Block(a.Comment)
		it.Answer = &a
	}
	if it.Delivery != nil {
		d := *it.Delivery
		d.State, d.Error = plain.Line(d.State), plain.Block(d.Error)
		it.Delivery = &d
	}
	it.Thread = slices.Clone(it.Thread)
	for i, e := range it.Thread {
		e.From, e.Text, e.Changed = plain.Line(e.From), plain.Block(e.Text), lines(e.Changed)
		it.Thread[i] = e
	}
	return it
}

func lines(ss []string) []string {
	ss = slices.Clone(ss)
	for i, s := range ss {
		ss[i] = plain.Line(s)
	}
	return ss
}
