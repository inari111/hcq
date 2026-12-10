package agents

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/rex"
)

// rexLoader は、hc で動く org acme と、Rex で動く org inari111 がある Loader を作る
func rexLoader(t *testing.T) (*Loader, *hc.Fake, *rex.Fake) {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"acme/queue", "inari111/requests"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "inari111", "rex"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	hf := &hc.Fake{Terminals: []hc.Terminal{
		{Address: "t0a", Name: "acme", Agent: "claude-code", State: "live", Status: "done", Template: "commander"},
		{Address: "t1b", Name: "acme-migrate", Agent: "claude-code", Parent: "t0a", State: "live", Status: "working", Template: "worker"},
	}}
	at := time.Date(2026, 12, 9, 22, 47, 13, 0, time.Local)
	rf := &rex.Fake{Sessions: []rex.FakeSession{{Name: "inari111", Tabs: []rex.FakeTab{
		rex.ShellTab("inari111-tui", "block:t"),
		{Name: "inari111-unit3", Panes: []rex.FakePane{{Block: "block:u", Records: []rex.Record{{App: rex.AppClaude, State: "working", Msg: "テストを書いている", UpdatedAt: at}}, Screen: "> 作業中\n\n⏺ テストを書いている\n"}}},
		rex.ClaudeTab("inari111-commander", "block:c", "idle", at),
	}}}}
	return &Loader{HC: hf, Rex: &rex.Reader{Client: rf}, Queues: &queue.Registry{Root: root}}, hf, rf
}

func names(ns []Node) []string {
	var out []string
	for _, n := range ns {
		out = append(out, strings.Repeat("  ", n.Depth)+n.Name)
	}
	return out
}

func TestLoadRexOrg(t *testing.T) {
	l, hf, _ := rexLoader(t)
	ctx := context.Background()
	snap, err := l.Load(ctx, Options{Org: "inari111"})
	if err != nil {
		t.Fatal(err)
	}
	// 司令塔を根に、ほかの Claude Code のタブを子にする。Claude Code が動いていないタブ（hcq の画面）は、素のシェルとして隠す
	if got := names(snap.Nodes); !slices.Equal(got, []string{"inari111-commander", "  inari111-unit3"}) || snap.Hidden != 1 {
		t.Fatalf("木 = %q、隠したシェル %d", got, snap.Hidden)
	}
	c, u := snap.Nodes[0], snap.Nodes[1]
	if c.Children != 1 || c.Status != "idle" || !c.Live() || c.Rex == nil || c.Rex.Tab != "inari111-commander" {
		t.Errorf("司令塔 = %+v", c)
	}
	if u.Parent != "block:c" || u.Status != "working" || u.Title != "テストを書いている" || u.StatusAt().IsZero() || u.Shell ||
		u.Rex == nil || u.Rex.Capture != "rex capture -s inari111 -w inari111-unit3 --trim" {
		t.Errorf("worker = %+v", u)
	}
	// Rex で動く org を選んでいるときは hc を呼ばない。hc の司令塔の org は分からないので、前の値を使ってもらう
	if len(hf.Calls) != 0 || snap.OrgsOK {
		t.Errorf("hc の呼び出し %v、OrgsOK %v", hf.Calls, snap.OrgsOK)
	}

	snap, _ = l.Load(ctx, Options{Org: "inari111", Shells: true})
	if got := names(snap.Nodes); !slices.Equal(got, []string{"inari111-commander", "  inari111-tui", "  inari111-unit3"}) || !snap.Nodes[1].Shell {
		t.Fatalf("シェルも出した木 = %q", got)
	}

	// 画面の末尾は rex capture で読む
	lines, err := l.ScreenOf(ctx, u.Terminal, 8)
	if err != nil || !slices.Equal(lines, []string{"> 作業中", "⏺ テストを書いている"}) {
		t.Fatalf("画面 = %q, %v", lines, err)
	}
}

func TestLoadRexOrgWithoutCommander(t *testing.T) {
	l, _, rf := rexLoader(t)
	rf.Sessions[0].Tabs = rf.Sessions[0].Tabs[:2] // 司令塔のタブが無い
	snap, err := l.Load(context.Background(), Options{Org: "inari111"})
	if err != nil || !slices.Equal(names(snap.Nodes), []string{"inari111-unit3"}) {
		t.Fatalf("%q, %v", names(snap.Nodes), err)
	}
	// Rex のセッションがまだ無い org は、エラーではなく、エージェントがいないだけ
	rf.Sessions = nil
	if snap, err := l.Load(context.Background(), Options{Org: "inari111"}); err != nil || len(snap.Nodes) != 0 {
		t.Fatalf("セッションが無い: %+v, %v", snap, err)
	}
}

func TestLoadAllMixed(t *testing.T) {
	l, hf, rf := rexLoader(t)
	ctx := context.Background()
	snap, err := l.Load(ctx, Options{})
	if err != nil || snap.Err != nil {
		t.Fatal(err, snap.Err)
	}
	if got := names(snap.Nodes); !slices.Equal(got, []string{"acme", "  acme-migrate", "inari111-commander", "  inari111-unit3"}) {
		t.Fatalf("木 = %q", got)
	}
	if !snap.OrgsOK || !slices.Equal(snap.Orgs, []string{"acme"}) {
		t.Errorf("Orgs = %v（%v）", snap.Orgs, snap.OrgsOK)
	}

	// Rex が読めなくても、hc の行は出す
	rf.Err = errors.New("サーバーにつながらない")
	snap, err = l.Load(ctx, Options{})
	if err != nil || snap.Err == nil || snap.Err.From != "Rex" || !strings.Contains(snap.Err.Error(), "Rex から読めない: inari111: サーバーにつながらない") ||
		!slices.Equal(names(snap.Nodes), []string{"acme", "  acme-migrate"}) {
		t.Fatalf("Rex が読めない: %q %v %v", names(snap.Nodes), snap.Err, err)
	}
	rf.Err = nil

	// hc が読めなくても、Rex の行は出す。hc の司令塔の org は分からない
	hf.Err = errors.New("hc が見つからない")
	snap, err = l.Load(ctx, Options{})
	if err != nil || snap.Err == nil || snap.Err.From != "hc" || snap.OrgsOK ||
		!slices.Equal(names(snap.Nodes), []string{"inari111-commander", "  inari111-unit3"}) {
		t.Fatalf("hc が読めない: %q %v %v", names(snap.Nodes), snap.Err, err)
	}

	// どちらも読めなければエラー
	rf.Err = errors.New("サーバーにつながらない")
	_, err = l.Load(ctx, Options{})
	var se *SourceError
	if !errors.As(err, &se) || se.From != "hc・Rex" {
		t.Fatalf("どちらも読めない: %v", err)
	}
}

// 全部の org が Rex で動くときは、all でも hc を呼ばない
func TestLoadAllRexCallsNoHC(t *testing.T) {
	l, hf, _ := rexLoader(t)
	if err := os.WriteFile(filepath.Join(l.Queues.Root, "acme", "rex"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	snap, err := l.Load(context.Background(), Options{All: true})
	if err != nil || len(hf.Calls) != 0 || snap.OrgsOK {
		t.Fatalf("hc の呼び出し %v、err %v、OrgsOK %v", hf.Calls, err, snap.OrgsOK)
	}
	if !slices.Equal(names(snap.Nodes), []string{"inari111-commander", "  inari111-unit3"}) {
		t.Fatalf("木 = %q", names(snap.Nodes))
	}
}
