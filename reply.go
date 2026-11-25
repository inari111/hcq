package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/inari111/hcq/internal/queue"
)

// cmdReply は AI（依頼元）が、ユーザーの打ち返しに返事をする。項目は open のまま、ボールはユーザーに戻る
func cmdReply(args []string) error {
	fs, w := newFlags("reply")
	var in queue.ReplyInput
	var options, evidence, links multi
	var summary, body, bodyFile string
	fs.StringVar(&in.Message, "message", "", "返事（必須）")
	fs.StringVar(&in.From, "from", os.Getenv("HCQ_FROM"), "返事をした hc の terminal 名（画面に出す。既定は環境変数 HCQ_FROM）")
	fs.StringVar(&summary, "summary", "", "要約を差し替える")
	fs.Var(&options, "option", "選択肢 KEY=説明（繰り返し可。指定したら全部を差し替える）")
	fs.StringVar(&in.Recommend, "recommend", "", "推奨する選択肢の KEY")
	fs.StringVar(&body, "body", "", "本文を差し替える")
	fs.StringVar(&bodyFile, "body-file", "", "本文を差し替えるファイル（- で標準入力）")
	fs.Var(&evidence, "evidence", "証跡を足す（繰り返し可）")
	fs.Var(&links, "link", "リンク（繰り返し可。指定したら全部を差し替える）")
	id, err := oneID(fs, args)
	if err != nil {
		return err
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["summary"] {
		in.Summary = &summary
	}
	if set["body"] {
		in.Body = &body
	}
	if bodyFile != "" {
		b, err := readArgFile(bodyFile)
		if err != nil {
			return err
		}
		in.Body = &b
	}
	for _, o := range options {
		k, label, ok := strings.Cut(o, "=")
		if !ok {
			return fmt.Errorf("--option %q は KEY=説明 で書く", o)
		}
		in.Options = append(in.Options, queue.Option{Key: k, Label: label})
	}
	in.EvidenceFiles = evidence
	if len(links) > 0 {
		in.Links = links
	}
	st, err := w.store()
	if err != nil {
		return err
	}
	it, err := st.AgentReply(id, in)
	if err != nil {
		return err
	}
	fmt.Printf("返した（%s はユーザーの番になった）\n", it.ID)
	if in.Summary != nil {
		if msg := summaryWarning(*in.Summary); msg != "" {
			fmt.Fprintln(os.Stderr, "hcq:", msg)
		}
	}
	return nil
}

// printThread は hcq get にやり取りを出す
func printThread(it queue.Item) {
	if len(it.Thread) == 0 {
		return
	}
	fmt.Println("やり取り:")
	for _, e := range it.Thread {
		who := "ユーザー"
		if e.Role == queue.RoleAgent {
			who = "AI"
			if e.From != "" {
				who += "（" + e.From + "）"
			}
		}
		extra := ""
		if len(e.Changed) > 0 {
			extra = "。直した: " + strings.Join(e.Changed, ", ")
		}
		fmt.Printf("- %s %s%s\n", who, e.At.Local().Format("2006-01-02 15:04"), extra)
		for _, l := range strings.Split(strings.TrimRight(e.Text, "\n"), "\n") {
			fmt.Printf("  %s\n", l)
		}
	}
	if it.Turn == queue.TurnAgent {
		fmt.Println("（AI の番: 返事を hcq reply で送る）")
	}
}
