package hc

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// hc ls --json の形（2026-11-15 に確かめた形。名前は置き換えた）
const lsJSON = `{"hidden_finished":2,"terminals":[
{"address":"t2w","agent":"zsh","cwd":"/Users/u/dev/src/github.com/acme","state":"live","turn":2,"where":"Operator(acme) / Operator"},
{"address":"t65","agent":"claude-code","cwd":"/Users/u/dev/src/github.com/acme","name":"acme","state":"live","status":"done","template":"commander","turn":201},
{"address":"t6h","agent":"claude-code","cwd":"/Users/u/dev/src/github.com/acme/blog","name":"acme-migrate","parent":"t65","state":"live","status":"working","template":"worker","turn":3,"where":"Operator(acme) / 4"},
{"address":"t7j","agent":"zsh","cwd":"/Users/u/dev/src/github.com/acme/blog","name":"acme-shell","parent":"t65","state":"finished","turn":0}
]}`

// hc get --json の形。status はオブジェクト、labels と title がある
const getJSON = `{"address":"t6h","argv":["sh","-c","claude"],"cols":200,"created_ms":1794745667531,
"cwd":"/Users/u/dev/src/github.com/acme/blog","die_with_parent":true,"exit_code":null,"finished_ms":null,
"foreground":{"argv":["claude"],"cwd":"/Users/u/dev/src/github.com/acme/blog","name":"2.1.325","pid":81545},
"identity":"ghostty","keep":false,"labels":{"org":"acme","hcq.req":"20261115-1850-01"},"name":"acme-migrate","notify":true,
"parent":"t65","pid":81545,"reason":null,"reported":true,"rm":false,"rows":120,"screen":"exact","signal":null,
"state":"live","status":{"app":"claude-code","msg":"テストを走らせる","state":"working"},"status_ms":1794745669761,
"template":"worker","title":"記事 API の移行","turn":3}`

func TestParseList(t *testing.T) {
	ts, err := ParseList([]byte(lsJSON))
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 4 {
		t.Fatalf("terminals = %+v", ts)
	}
	if ts[0].Name != "" || ts[0].Status != "" || ts[0].Label() != "t2w" || !ts[0].Live() {
		t.Errorf("名前・status の無い terminal = %+v", ts[0])
	}
	c := ts[2]
	if c.Address != "t6h" || c.Name != "acme-migrate" || c.Parent != "t65" || c.Status != "working" ||
		c.Template != "worker" || c.Turn != 3 || c.Label() != "acme-migrate" {
		t.Errorf("子 = %+v", c)
	}
	if ts[3].Live() {
		t.Errorf("finished を live とした: %+v", ts[3])
	}
	for _, bad := range []string{`[]`, `{}`, `not json`, `{"terminals":[{"status":1}]}`} {
		if _, err := ParseList([]byte(bad)); err == nil {
			t.Errorf("%s を読めたことにした", bad)
		}
	}
	if ts, err := ParseList([]byte(`{"terminals":[]}`)); err != nil || len(ts) != 0 {
		t.Errorf("空の一覧: %v %v", ts, err)
	}
}

func TestParseGet(t *testing.T) {
	g, err := ParseGet([]byte(getJSON))
	if err != nil {
		t.Fatal(err)
	}
	if g.Status != "working" || g.Title != "記事 API の移行" || g.Labels["hcq.req"] != "20261115-1850-01" || g.Labels["org"] != "acme" {
		t.Fatalf("get = %+v", g)
	}
	if _, err := ParseGet([]byte(`{"name":"x"}`)); err == nil {
		t.Error("address の無いものを読めたことにした")
	}
}

func TestCLIArgs(t *testing.T) {
	var got [][]string
	c := CLI{Run: func(ctx context.Context, args []string) ([]byte, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("時間切れが付いていない")
		}
		got = append(got, args)
		if args[0] == "get" {
			return []byte(getJSON), nil
		}
		return []byte(lsJSON), nil
	}}
	ctx := context.Background()
	if _, err := c.List(ctx, ListOptions{All: true, Labels: map[string]string{"org": "acme", "hcq.req": "20261115-1850-01"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.List(ctx, ListOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, "t6h"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"ls --json --all --label hcq.req=20261115-1850-01 --label org=acme",
		"ls --json",
		"get --json t6h",
	}
	for i, w := range want {
		if i >= len(got) || strings.Join(got[i], " ") != w {
			t.Errorf("call %d = %v, want %s", i, got, w)
		}
	}
	if _, err := c.Get(ctx, "--all"); err == nil {
		t.Error("- で始まる terminal を通した")
	}
}

func TestCLIErrors(t *testing.T) {
	c := CLI{Path: "/nonexistent/hc"}
	if _, err := c.List(context.Background(), ListOptions{}); err == nil {
		t.Error("hc が無いのにエラーにならない")
	}
	boom := errors.New("boom")
	c = CLI{Run: func(context.Context, []string) ([]byte, error) { return nil, boom }}
	if _, err := c.Get(context.Background(), "t1"); !errors.Is(err, boom) {
		t.Errorf("err = %v", err)
	}
}

func TestFake(t *testing.T) {
	f := &Fake{Terminals: []Terminal{
		{Address: "t1", Name: "acme-a", State: "live", Labels: map[string]string{"org": "acme", "hcq.req": "r1"}, Title: "題"},
		{Address: "t2", Name: "acme-b", State: "finished", Labels: map[string]string{"org": "acme", "hcq.req": "r1"}},
		{Address: "t3", Name: "other", State: "live", Labels: map[string]string{"org": "blog"}},
	}}
	ctx := context.Background()
	ts, _ := f.List(ctx, ListOptions{Labels: map[string]string{"hcq.req": "r1"}})
	if len(ts) != 1 || ts[0].Address != "t1" || ts[0].Labels != nil || ts[0].Title != "" {
		t.Errorf("ls = %+v", ts)
	}
	ts, _ = f.List(ctx, ListOptions{All: true, Labels: map[string]string{"hcq.req": "r1"}})
	if len(ts) != 2 {
		t.Errorf("ls --all = %+v", ts)
	}
	if g, err := f.Get(ctx, "acme-a"); err != nil || g.Title != "題" {
		t.Errorf("get = %+v %v", g, err)
	}
	f.Err = errors.New("hc が無い")
	if _, err := f.List(ctx, ListOptions{}); err == nil {
		t.Error("Err を返さない")
	}
	// ラベルは AND で絞る（本物の hc ls --label を 2 つ付けたときと同じ）
	f.Err = nil
	if ts, _ := f.List(ctx, ListOptions{Labels: map[string]string{"hcq.req": "r1", "org": "blog"}}); len(ts) != 0 {
		t.Errorf("AND で絞っていない: %+v", ts)
	}
	f.Err = errors.New("hc が無い")
	if strings.Join(f.Calls, ",") != "ls,ls --all,get acme-a,ls,ls" {
		t.Errorf("calls = %v", f.Calls)
	}
}

func TestStatusAt(t *testing.T) {
	g, err := ParseGet([]byte(getJSON))
	if err != nil {
		t.Fatal(err)
	}
	if g.StatusMS != 1794745669761 || !g.StatusAt().Equal(time.UnixMilli(1794745669761)) {
		t.Errorf("status_ms = %d %v", g.StatusMS, g.StatusAt())
	}
	// シェルは status_ms があっても status が無い。経過は出さない
	sh := Terminal{Address: "t2w", StatusMS: 1794745669761}
	if !sh.StatusAt().IsZero() {
		t.Errorf("status の無いものに時刻を付けた: %v", sh.StatusAt())
	}
	// hc ls は status_ms を出さない
	ts, _ := ParseList([]byte(lsJSON))
	if ts[2].StatusMS != 0 || !ts[2].StatusAt().IsZero() {
		t.Errorf("ls に status_ms が入った: %+v", ts[2])
	}
}

func TestRead(t *testing.T) {
	var got []string
	c := CLI{Run: func(_ context.Context, args []string) ([]byte, error) {
		got = args
		return []byte(`{"complete":true,"how":"screen","text":"一行目\n二行目\n"}`), nil
	}}
	s, err := c.Read(context.Background(), "t6h")
	if err != nil || s != "一行目\n二行目\n" {
		t.Fatalf("read = %q %v", s, err)
	}
	if strings.Join(got, " ") != "read --json t6h" {
		t.Errorf("args = %v", got)
	}
	if _, err := c.Read(context.Background(), "-x"); err == nil {
		t.Error("- で始まる terminal を通した")
	}
	for _, bad := range []string{`{}`, `not json`} {
		if _, err := ParseRead([]byte(bad)); err == nil {
			t.Errorf("%s を読めたことにした", bad)
		}
	}
	f := &Fake{Screens: map[string]string{"t1": "画面"}}
	if s, err := f.Read(context.Background(), "t1"); err != nil || s != "画面" {
		t.Errorf("fake read = %q %v", s, err)
	}
	if _, err := f.Read(context.Background(), "t2"); err == nil {
		t.Error("無い terminal を読めたことにした")
	}
}
