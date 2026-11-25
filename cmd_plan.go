package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/inari111/hcq/internal/plan"
	"github.com/inari111/hcq/internal/queue"
)

const planUsage = `hcq plan - プランの TODO を読む

使い方:
  hcq plan ls  --org <org> [--all] [--json]   プランと TODO の進み具合を一覧する（既定は終わったものを隠す）
  hcq plan add <md のパス> --org <org>         決まりの外に置いたプランを登録する
  hcq plan rm  <md のパス> --org <org>         登録を外す

探す場所（<Org> は org 名と大文字小文字を無視して一致するディレクトリ）:
  <HCQ_SRC>/<Org>/*/plans/*/*.md   リポジトリの中。## TODO 節があるものだけ
  <HCQ_SRC>/<Org>/plans/*/*.md     org の直下。## TODO 節があるものだけ
  <HCQ_ROOT>/<org>/plans           hcq plan add で登録したパス。TODO 節が無くても出す
HCQ_SRC の既定は ~/dev/src/github.com
`

func cmdPlan(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Print(planUsage)
		return nil
	}
	switch args[0] {
	case "ls":
		return cmdPlanLs(args[1:])
	case "add", "rm":
		return cmdPlanEdit(args[0], args[1:])
	}
	return fmt.Errorf("hcq plan %s は無い\n\n%s", args[0], planUsage)
}

// planScanner は org を確かめ、プランを探す Scanner を返す
func (w *where) planScanner() (*plan.Scanner, string, error) {
	reg, org, err := w.resolve()
	if err != nil {
		return nil, "", err
	}
	if reg.Dir != "" {
		return nil, "", errors.New("プランは --dir / HCQ_DIR では扱えない（HCQ_ROOT の下の org を使う）")
	}
	if err := checkOrg(reg, org); err != nil {
		return nil, "", err
	}
	src, err := srcDir()
	if err != nil {
		return nil, "", err
	}
	return &plan.Scanner{Src: src, Root: reg.Root}, org, nil
}

// srcDir はリポジトリが並ぶ場所（HCQ_SRC。既定は ~/dev/src/github.com）
func srcDir() (string, error) {
	if src := os.Getenv("HCQ_SRC"); src != "" {
		return src, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "dev", "src", "github.com"), nil
}

// checkOrg は org が指定され、一覧に載る org であることを確かめる
func checkOrg(reg *queue.Registry, org string) error {
	orgs, err := reg.Orgs()
	if err != nil {
		return err
	}
	list := "なし"
	if len(orgs) > 0 {
		list = strings.Join(orgs, ", ")
	}
	if org == "" {
		return fmt.Errorf("org を --org か環境変数 HCQ_ORG で指定する（使える org: %s）", list)
	}
	if !slices.Contains(orgs, org) {
		return fmt.Errorf("org %q は使えない（使える org: %s）", org, list)
	}
	return nil
}

func cmdPlanLs(args []string) error {
	fs, w := newFlags("plan ls")
	all := fs.Bool("all", false, "終わったプランも出す")
	asJSON := fs.Bool("json", false, "JSON で出す")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	s, org, err := w.planScanner()
	if err != nil {
		return err
	}
	ps, err := s.Scan(org)
	if err != nil {
		return err
	}
	ps = plan.Visible(ps, *all)
	if *asJSON {
		out := []planJSON{}
		for _, p := range ps {
			out = append(out, toPlanJSON(p))
		}
		return printJSON(out)
	}
	for _, p := range ps {
		fmt.Println(planLine(p))
	}
	return nil
}

// planJSON は plan ls --json の 1 件。Plan に名前と進み具合を足す
type planJSON struct {
	plan.Plan
	Name     string `json:"name"`
	Done     int    `json:"done"`
	Total    int    `json:"total"`
	Next     string `json:"next,omitempty"`
	Finished bool   `json:"finished"`
	TooMany  bool   `json:"too_many"`
}

func toPlanJSON(p plan.Plan) planJSON {
	done, total := p.Progress()
	j := planJSON{Plan: p, Name: p.Name(), Done: done, Total: total, Finished: p.Finished(), TooMany: p.TooMany()}
	if n, ok := p.Next(); ok {
		j.Next = n.Text
	}
	return j
}

// planLine は plan ls の 1 行。リポジトリ（org 直下・決まりの外は -）、フォルダ、名前、進み具合、次の TODO
func planLine(p plan.Plan) string {
	repo := p.Repo
	if repo == "" {
		repo = "-"
	}
	head := fmt.Sprintf("%-14s %-26s %s", repo, p.Folder, p.Name())
	switch {
	case p.Missing:
		return head + "  見つからない: " + p.Path
	case p.Err != "":
		return head + "  読めない: " + p.Err
	case !p.HasTODO:
		return head + "  TODO 節なし"
	}
	done, total := p.Progress()
	s := fmt.Sprintf("%s  %d/%d", head, done, total)
	if n, ok := p.Next(); ok {
		s += "  次: " + n.Text
	}
	if p.Finished() {
		s += "  [完了]"
	}
	if p.TooMany() {
		s += fmt.Sprintf("  （TODO が多い: %d 行）", total)
	}
	return s
}

func cmdPlanEdit(sub string, args []string) error {
	fs, w := newFlags("plan " + sub)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("md のパスを 1 つ指定する")
	}
	s, org, err := w.planScanner()
	if err != nil {
		return err
	}
	if sub == "add" {
		abs, err := s.Add(org, pos[0])
		if err != nil {
			return err
		}
		fmt.Println("登録した:", abs)
		return nil
	}
	abs, err := s.Remove(org, pos[0])
	if err != nil {
		return err
	}
	fmt.Println("登録を外した:", abs)
	return nil
}
