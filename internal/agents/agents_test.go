package agents

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/hc"
)

// hc ls --json と hc get --json の形を写した固定の一覧（2026-11-16 に確かめた形。名前は置き換えた）。
// 司令塔 acme（t65）の下に worker 2 つとシェル 1 つ、シェルの下に worker 1 つ。blog は別の司令塔。
// t2w は親の無いシェル、t9z は親（t00）が live でない worker
const lsJSON = `{"hidden_finished":3,"terminals":[
{"address":"t2w","agent":"zsh","cwd":"/src/acme","state":"live","turn":2,"where":"Operator(acme) / Operator"},
{"address":"t65","agent":"claude-code","cwd":"/src/Acme","name":"acme","state":"live","status":"done","template":"commander","turn":201},
{"address":"t6h","agent":"claude-code","cwd":"/src/Acme/blog","name":"acme-migrate","parent":"t65","state":"live","status":"working","template":"worker","turn":3},
{"address":"t6k","agent":"zsh","cwd":"/src/Acme/blog","name":"acme-shell","parent":"t65","state":"live","turn":0},
{"address":"t6m","agent":"claude-code","cwd":"/tmp/x","name":"acme-under-shell","parent":"t6k","state":"live","status":"blocked","template":"worker","turn":1},
{"address":"t70","agent":"claude-code","cwd":"/src/Blog","name":"blog","state":"live","status":"working","template":"commander","turn":5},
{"address":"t71","agent":"claude-code","cwd":"/elsewhere","name":"blog-review","parent":"t70","state":"live","status":"error","template":"worker","turn":2},
{"address":"t9z","agent":"claude-code","cwd":"/src/acme-other/x","name":"orphan","parent":"t00","state":"live","turn":0},
{"address":"t9y","agent":"claude-code","cwd":"/elsewhere","name":"labelled","state":"live","status":"done","turn":4}
]}`

var gets = map[string]string{
	"t65": `{"address":"t65","agent":"claude-code","cwd":"/src/Acme","name":"acme","state":"live","status":{"app":"claude-code","state":"done"},"status_ms":1794745000000,"template":"commander","title":"acme の司令塔","labels":{}}`,
	"t6h": `{"address":"t6h","agent":"claude-code","cwd":"/src/Acme/blog","name":"acme-migrate","parent":"t65","state":"live","status":{"app":"claude-code","state":"working"},"status_ms":1794745600000,"template":"worker","title":"記事 API の移行","labels":{"org":"acme","hcq.req":"20261116-0900-01"}}`,
	"t6k": `{"address":"t6k","cwd":"/src/Acme/blog","name":"acme-shell","parent":"t65","state":"live","status":null,"status_ms":1794700000000,"title":"古い題"}`,
	"t6m": `{"address":"t6m","agent":"claude-code","cwd":"/tmp/x","name":"acme-under-shell","parent":"t6k","state":"live","status":{"state":"blocked"},"status_ms":1794745500000,"template":"worker","title":"許可待ち"}`,
	"t70": `{"address":"t70","name":"blog","state":"live","status":{"state":"working"},"status_ms":1794745000000,"template":"commander"}`,
	"t71": `{"address":"t71","name":"blog-review","parent":"t70","state":"live","status":{"state":"error"},"status_ms":1794745000000,"template":"worker","labels":{"org":"blog"}}`,
	"t9z": `{"address":"t9z","name":"orphan","parent":"t00","state":"live","title":"起動したところ"}`,
	"t9y": `{"address":"t9y","name":"labelled","state":"live","status":{"state":"done"},"status_ms":1794745000000,"labels":{"org":"acme"}}`,
	"t2w": `{"address":"t2w","cwd":"/src/acme","state":"live","status":null,"status_ms":1794700000000}`,
}

// fixture は固定の JSON から偽の hc を作る。Fake.List が labels・title・status_ms を落とすので、hc get の内容を入れておく
func fixture(t *testing.T) *hc.Fake {
	t.Helper()
	ls, err := hc.ParseList([]byte(lsJSON))
	if err != nil {
		t.Fatal(err)
	}
	for i, x := range ls {
		g, err := hc.ParseGet([]byte(gets[x.Address]))
		if err != nil {
			t.Fatalf("%s: %v", x.Address, err)
		}
		ls[i].Labels, ls[i].Title, ls[i].StatusMS = g.Labels, g.Title, g.StatusMS
	}
	return &hc.Fake{Terminals: ls}
}

func load(t *testing.T, l *Loader, opt Options) Snapshot {
	t.Helper()
	s, err := l.Load(context.Background(), opt)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// tree は木を「字下げ + 名前」の行にする
func tree(s Snapshot) string {
	var out []string
	for _, n := range s.Nodes {
		out = append(out, strings.Repeat("  ", n.Depth)+n.Label())
	}
	return strings.Join(out, "\n")
}

func TestTreeHidesShells(t *testing.T) {
	l := &Loader{HC: fixture(t), Src: "/src"}
	s := load(t, l, Options{})
	want := strings.Join([]string{
		"acme",
		"  acme-migrate",
		"  acme-under-shell", // 親のシェルを隠したので、いちばん近い見える祖先の下に付く
		"blog",
		"  blog-review",
		"orphan", // 親が live でないので根
		"labelled",
	}, "\n")
	if got := tree(s); got != want {
		t.Errorf("木:\n%s\nwant:\n%s", got, want)
	}
	if s.Hidden != 2 {
		t.Errorf("隠したシェル = %d", s.Hidden)
	}
	if s.Nodes[0].Children != 2 {
		t.Errorf("acme の見えている子 = %d", s.Nodes[0].Children)
	}
}

func TestTreeWithShells(t *testing.T) {
	l := &Loader{HC: fixture(t), Src: "/src"}
	s := load(t, l, Options{Shells: true})
	want := strings.Join([]string{
		"t2w",
		"acme",
		"  acme-migrate",
		"  acme-shell",
		"    acme-under-shell",
		"blog",
		"  blog-review",
		"orphan",
		"labelled",
	}, "\n")
	if got := tree(s); got != want {
		t.Errorf("木:\n%s\nwant:\n%s", got, want)
	}
	if s.Hidden != 0 {
		t.Errorf("隠したシェル = %d", s.Hidden)
	}
	for _, n := range s.Nodes {
		if n.Shell != (n.Address == "t2w" || n.Address == "t6k") {
			t.Errorf("%s の Shell = %v", n.Address, n.Shell)
		}
	}
}

func TestOrgFilter(t *testing.T) {
	l := &Loader{HC: fixture(t), Src: "/src"}
	// acme: 名前が acme の司令塔、cwd が /src/Acme の下、label org=acme、とその子孫。acme-other は入らない
	s := load(t, l, Options{Org: "acme", Shells: true})
	want := strings.Join([]string{
		"t2w",
		"acme",
		"  acme-migrate",
		"  acme-shell",
		"    acme-under-shell",
		"labelled",
	}, "\n")
	if got := tree(s); got != want {
		t.Errorf("acme:\n%s\nwant:\n%s", got, want)
	}
	// 大文字小文字を無視する。blog の子 blog-review は cwd が外でも子孫として入る
	s = load(t, l, Options{Org: "BLOG"})
	if got := tree(s); got != "blog\n  blog-review" {
		t.Errorf("blog:\n%s", got)
	}
	// 名前・label・cwd のどれにも当たらない org は空
	s = load(t, l, Options{Org: "example"})
	if len(s.Nodes) != 0 || s.Hidden != 0 {
		t.Errorf("example: %+v", s)
	}
	// Src が無ければ cwd では見分けない（t2w は cwd でしか acme に当たらない）
	l2 := &Loader{HC: fixture(t)}
	s = load(t, l2, Options{Org: "acme", Shells: true})
	if strings.Contains(tree(s), "t2w") {
		t.Errorf("Src が無いのに cwd で当てた:\n%s", tree(s))
	}
}

func TestDetailsAndStatusAt(t *testing.T) {
	l := &Loader{HC: fixture(t), Src: "/src"}
	s := load(t, l, Options{Shells: true})
	by := map[string]Node{}
	for _, n := range s.Nodes {
		by[n.Address] = n
	}
	m := by["t6h"]
	if !m.Detailed || m.Title != "記事 API の移行" || m.Labels["org"] != "acme" || !m.StatusAt().Equal(time.UnixMilli(1794745600000)) {
		t.Errorf("t6h = %+v", m)
	}
	// シェルは status_ms があっても経過を出さない
	if sh := by["t6k"]; !sh.StatusAt().IsZero() || sh.Agent != "zsh" {
		t.Errorf("シェル = %+v（agent は hc ls のものを残す）", sh)
	}
}

func TestCache(t *testing.T) {
	f := fixture(t)
	now := time.Unix(1794745700, 0)
	l := &Loader{HC: f, Src: "/src", Now: func() time.Time { return now }}
	gets := func() []string {
		var out []string
		for _, c := range f.Calls {
			if strings.HasPrefix(c, "get ") {
				out = append(out, strings.TrimPrefix(c, "get "))
			}
		}
		sort.Strings(out)
		f.Calls = nil
		return out
	}
	load(t, l, Options{})
	if g := gets(); len(g) != 7 {
		t.Fatalf("初回の get = %v（見えている 7 つだけ読む）", g)
	}
	// 何も変わらなければ、hc get は呼ばない
	load(t, l, Options{})
	if g := gets(); len(g) != 0 {
		t.Errorf("変わっていないのに get = %v", g)
	}
	// status が変わったものだけ読み直す
	for i := range f.Terminals {
		if f.Terminals[i].Address == "t6h" {
			f.Terminals[i].Status = "done"
		}
	}
	s := load(t, l, Options{})
	if g := gets(); strings.Join(g, ",") != "t6h" {
		t.Errorf("status が変わったときの get = %v", g)
	}
	for _, n := range s.Nodes {
		if n.Address == "t6h" && n.Status != "done" {
			t.Errorf("t6h の status = %q", n.Status)
		}
	}
	// シェルを出すと、新しく見えたものだけ読む
	load(t, l, Options{Shells: true})
	if g := gets(); strings.Join(g, ",") != "t2w,t6k" {
		t.Errorf("シェルを出したときの get = %v", g)
	}
	// MaxAge を過ぎたら全部読み直す
	now = now.Add(MaxAge)
	load(t, l, Options{Shells: true})
	if g := gets(); len(g) != 9 {
		t.Errorf("古くなったときの get = %v", g)
	}
	// 消えた terminal のキャッシュは捨てる
	f.Terminals = f.Terminals[:3]
	load(t, l, Options{Shells: true})
	l.mu.Lock()
	n := len(l.cache)
	l.mu.Unlock()
	if n != 3 {
		t.Errorf("キャッシュ = %d 件", n)
	}
}

func TestGetFailureKeepsRow(t *testing.T) {
	f := fixture(t)
	f.GetErr = map[string]error{"t6h": errors.New("boom")}
	l := &Loader{HC: f, Src: "/src"}
	s := load(t, l, Options{})
	var got *Node
	for i := range s.Nodes {
		if s.Nodes[i].Address == "t6h" {
			got = &s.Nodes[i]
		}
	}
	if got == nil || got.Detailed || got.Status != "working" || got.Title != "" {
		t.Fatalf("get に失敗した行 = %+v", got)
	}
	// 失敗したものはキャッシュせず、次も読む
	f.Calls, f.GetErr = nil, nil
	load(t, l, Options{})
	if strings.Join(f.Calls, ",") != "ls,get t6h" {
		t.Errorf("calls = %v", f.Calls)
	}
}

func TestListFailure(t *testing.T) {
	f := fixture(t)
	f.Err = errors.New("hc: command not found")
	l := &Loader{HC: f}
	if _, err := l.Load(context.Background(), Options{}); err == nil || !strings.Contains(err.Error(), "command not found") {
		t.Errorf("err = %v", err)
	}
	if _, err := (&Loader{}).Load(context.Background(), Options{}); err == nil {
		t.Error("hc が無いのにエラーにならない")
	}
}

func TestParentCycle(t *testing.T) {
	f := &hc.Fake{Terminals: []hc.Terminal{
		{Address: "a", Agent: "claude-code", State: "live", Parent: "b"},
		{Address: "b", Agent: "claude-code", State: "live", Parent: "a"},
	}}
	s := load(t, &Loader{HC: f}, Options{})
	// 輪になっていても止まり、行を落とさない
	if got := tree(s); got != "a\n  b" {
		t.Errorf("木:\n%s", got)
	}
}

func TestIsShell(t *testing.T) {
	for _, c := range []struct {
		t    hc.Terminal
		want bool
	}{
		{hc.Terminal{Agent: "zsh"}, true},
		{hc.Terminal{Agent: "/bin/bash"}, true},
		{hc.Terminal{Agent: "-zsh"}, true},
		{hc.Terminal{}, true},
		{hc.Terminal{Agent: "claude-code"}, false}, // 起動したばかりで status がまだ無い
		{hc.Terminal{Agent: "zsh", Status: "working"}, false},
		{hc.Terminal{Agent: "zsh", Template: "worker"}, false},
		{hc.Terminal{Agent: "codex"}, false},
	} {
		if got := IsShell(c.t); got != c.want {
			t.Errorf("IsShell(%+v) = %v", c.t, got)
		}
	}
}

func TestScreen(t *testing.T) {
	f := &hc.Fake{Screens: map[string]string{"t6h": "一\n\n二\t三 \x1b[0m\n\n\n四   \n\n"}}
	l := &Loader{HC: f}
	got, err := l.Screen(context.Background(), "t6h", 2)
	if err != nil || strings.Join(got, "|") != "二 三 [0m|四" {
		t.Errorf("screen = %q %v", got, err)
	}
	if _, err := l.Screen(context.Background(), "t0", 2); err == nil {
		t.Error("無い terminal を読めたことにした")
	}
}

func TestLoadAllShowsFinished(t *testing.T) {
	f := fixture(t)
	// acme の司令塔の下に終わった worker（org のラベル付き）と、どこにも属さない終わった worker
	f.Terminals = append(f.Terminals,
		hc.Terminal{Address: "t6z", Name: "acme-done", Agent: "sh", Parent: "t65", State: "finished", Template: "worker", Labels: map[string]string{"org": "acme"}},
		hc.Terminal{Address: "t7z", Name: "lonely-done", Agent: "sh", Cwd: "/elsewhere", State: "finished", Template: "worker", Labels: map[string]string{"org": "acme"}},
	)
	l := &Loader{HC: f, Src: "/src"}
	if s := tree(load(t, l, Options{})); strings.Contains(s, "acme-done") || strings.Contains(s, "lonely-done") {
		t.Errorf("All でないのに終わった terminal が出た:\n%s", s)
	}
	s := load(t, l, Options{All: true})
	if got := tree(s); !strings.Contains(got, "\n  acme-done") || !strings.Contains(got, "lonely-done") {
		t.Errorf("All で終わった terminal が親の下に出ない:\n%s", got)
	}
	// org で絞っても、ラベルの付いた終わった terminal（親が acme でないものも）が出る
	got := tree(load(t, l, Options{Org: "acme", All: true}))
	if !strings.Contains(got, "acme-done") || !strings.Contains(got, "lonely-done") {
		t.Errorf("org=acme の All で終わった terminal が出ない:\n%s", got)
	}
	for _, c := range f.Calls {
		if strings.HasPrefix(c, "ls") && c != "ls" && c != "ls --all" {
			t.Errorf("想定外の呼び出し %q", c)
		}
	}
	if !strings.Contains(strings.Join(f.Calls, ","), "ls --all") {
		t.Errorf("hc ls --all を呼んでいない: %v", f.Calls)
	}
}

// myorgLike は 2026-11-17 の実物の形を写した一覧（名前は置き換えた）。
// 司令塔 myorg と review は、どちらも cwd が /src/MyOrg（review は別の org だが、同じリポジトリの集まりで動く）。
// myorg の子は org=myorg の label が付いたものと、label も接頭辞も無い子。review の子は org=review。
// 終わった review-pr1 は、親（t0g）が hc ls --all にも無い
func myorgLike() *hc.Fake {
	return &hc.Fake{Terminals: []hc.Terminal{
		{Address: "t0t", Name: "review", Agent: "claude-code", Cwd: "/src/MyOrg", State: "live", Status: "done", Template: "commander"},
		{Address: "t0v", Name: "review-pr2", Agent: "claude-code", Cwd: "/src/MyOrg/site", Parent: "t0t", State: "live", Status: "working", Template: "worker", Labels: map[string]string{"org": "review"}},
		{Address: "t0x", Name: "myorg", Agent: "claude-code", Cwd: "/src/MyOrg", State: "live", Status: "working", Template: "commander"},
		{Address: "t0z", Name: "myorg-plan", Agent: "claude-code", Cwd: "/src/MyOrg/web", Parent: "t0x", State: "live", Status: "done", Template: "worker", Labels: map[string]string{"org": "myorg"}},
		{Address: "t11", Name: "devtool", Agent: "claude-code", Cwd: "/elsewhere", Parent: "t0x", State: "live", Status: "working", Template: "worker"},
		{Address: "t0y", Name: "inari111", Agent: "claude-code", Cwd: "/src/inari111", State: "live", Status: "done", Template: "commander"},
		{Address: "t13", Name: "inari111-hcq", Agent: "claude-code", Cwd: "/src/inari111/hcq", Parent: "t0y", State: "live", Status: "working", Template: "worker", Labels: map[string]string{"org": "inari111"}},
		{Address: "t2h", Name: "review-pr1", Agent: "sh", Cwd: "/src/MyOrg/site", Parent: "t0g", State: "finished", Template: "worker", Labels: map[string]string{"org": "review"}},
		{Address: "t3v", Agent: "zsh", Cwd: "/src/MyOrg", State: "live"},
	}}
}

func TestOrgFilterMyorgLike(t *testing.T) {
	l := &Loader{HC: myorgLike(), Src: "/src"}
	orgs := []string{"myorg", "inari111", "other", "review"}
	for _, c := range []struct {
		org  string
		want string
	}{
		// review の司令塔は cwd が /src/MyOrg でも myorg には入れない。label の無い子 devtool は、親の司令塔で myorg に入る
		{"myorg", "myorg\n  myorg-plan\n  devtool"},
		{"review", "review\n  review-pr2\nreview-pr1"},
		{"inari111", "inari111\n  inari111-hcq"},
		{"other", ""},
	} {
		s := load(t, l, Options{Org: c.org, Orgs: orgs, All: true})
		if got := tree(s); got != c.want {
			t.Errorf("org=%s:\n%s\nwant:\n%s", c.org, got, c.want)
		}
	}
	// 素のシェル（label も名前も無い）は cwd で決める
	if s := load(t, l, Options{Org: "myorg", Orgs: orgs, Shells: true}); !strings.HasPrefix(tree(s), "myorg") || !strings.Contains(tree(s), "t3v") {
		t.Errorf("myorg のシェル:\n%s", tree(s))
	}
	// Orgs を知らなくても、司令塔（template が commander）で review を見分ける。終わった review-pr1 だけは cwd で myorg に入る
	if got := tree(load(t, l, Options{Org: "myorg"})); got != "myorg\n  myorg-plan\n  devtool" {
		t.Errorf("Orgs なしの myorg:\n%s", got)
	}
	if got := tree(load(t, l, Options{Org: "myorg", All: true})); !strings.Contains(got, "review-pr1") || strings.Contains(got, "review-pr2") {
		t.Errorf("Orgs なし・All の myorg:\n%s", got)
	}
}

func TestNameOrg(t *testing.T) {
	orgs := []string{"acme", "acme-blog", "review"}
	for name, want := range map[string]string{
		"acme": "acme", "ACME-migrate": "acme", "acme-blog-x": "acme-blog", "review-pr2": "review", "reviewer": "", "": "", "blog": "",
	} {
		if got := nameOrg(name, orgs); got != want {
			t.Errorf("nameOrg(%q) = %q, want %q", name, got, want)
		}
	}
}

// all では org で絞らず、いちばん新しく立てた司令塔（hc ls の最後）とその子も木に入る。
// 木の根は hc ls の順（address の順）なので、新しい司令塔は木の最後に並ぶ。表示の高さが足りないと末尾から切れるのは TUI の側
func TestAllKeepsNewestCommanderLast(t *testing.T) {
	f := &hc.Fake{Terminals: []hc.Terminal{
		{Address: "t2w", Agent: "zsh", Cwd: "/src/globex", State: "live"},
		{Address: "t108", Name: "audit", Agent: "claude-code", Cwd: "/src/Acme", State: "live", Status: "done", Template: "commander"},
		{Address: "t109", Name: "acme", Agent: "claude-code", Cwd: "/src/Acme", State: "live", Status: "done", Template: "commander"},
		{Address: "t10f", Name: "acme-sync", Agent: "claude-code", Cwd: "/src/Acme/blog", Parent: "t109", State: "live", Status: "working", Template: "worker"},
		{Address: "t10n", Name: "audit-pr1", Agent: "claude-code", Cwd: "/src/Acme/blog", Parent: "t108", State: "live", Status: "done", Template: "worker"},
		{Address: "t10p", Name: "globex", Agent: "claude-code", Cwd: "/src/globex", State: "live", Status: "working", Template: "commander"},
		{Address: "t10q", Name: "globex-agents", Agent: "claude-code", Cwd: "/src/globex/hcq", Parent: "t10p", State: "live", Status: "working", Template: "worker", Labels: map[string]string{"org": "globex"}},
	}}
	l := &Loader{HC: f, Src: "/src"}
	orgs := []string{"acme", "globex"}
	if got, want := tree(load(t, l, Options{Orgs: orgs})), "audit\n  audit-pr1\nacme\n  acme-sync\nglobex\n  globex-agents"; got != want {
		t.Errorf("all:\n%s\nwant:\n%s", got, want)
	}
	if got, want := tree(load(t, l, Options{Org: "globex", Orgs: orgs})), "globex\n  globex-agents"; got != want {
		t.Errorf("org=globex:\n%s\nwant:\n%s", got, want)
	}
}

// Snapshot.Orgs は live な司令塔の名前。org で絞る前の hc ls から作るので、どの org を選んでいても同じになる
func TestSnapshotOrgs(t *testing.T) {
	f := &hc.Fake{Terminals: []hc.Terminal{
		{Address: "t2w", Agent: "zsh", State: "live"},
		{Address: "t20", Name: "myorg", Agent: "claude-code", State: "live", Status: "done", Template: "commander"},
		{Address: "t21", Name: "review", Agent: "claude-code", State: "live", Status: "done", Template: "commander"},
		{Address: "t22", Name: "review-pr1", Agent: "claude-code", Parent: "t21", State: "live", Status: "working", Template: "worker",
			Labels: map[string]string{"org": "review"}},
		{Address: "t140", Name: "solo-worker", Agent: "claude-code", State: "live", Status: "working", Template: "worker"},
		{Address: "t150", Name: "gone", Agent: "claude-code", State: "finished", Template: "commander"},
	}}
	l := &Loader{HC: f}
	want := []string{"myorg", "review"}
	for _, opt := range []Options{{}, {Org: "myorg", Orgs: []string{"myorg"}}, {Org: "review"}, {All: true}} {
		if got := load(t, l, opt).Orgs; !slices.Equal(got, want) {
			t.Errorf("%+v: Orgs = %v, want %v", opt, got, want)
		}
	}
	// ラベルの無い司令塔も、名前が選んだ org と同じなので木に入る
	if got := tree(load(t, l, Options{Org: "review", Orgs: []string{"myorg"}})); got != "review\n  review-pr1" {
		t.Errorf("org=review:\n%s", got)
	}
}

func TestMergeOrgs(t *testing.T) {
	for _, c := range []struct {
		known, live, want []string
	}{
		{[]string{"myorg", "acme"}, []string{"myorg", "acme", "review"}, []string{"myorg", "acme", "review"}},
		{[]string{"acme"}, []string{"alpha", "review"}, []string{"acme", "alpha", "review"}},        // 既存の並びの後ろに足す
		{[]string{"myorg"}, []string{"MyOrg"}, []string{"myorg"}},                                   // 大文字小文字だけ違う名前は足さない
		{[]string{"myorg"}, []string{"myorg-x", "review", "review-y"}, []string{"myorg", "review"}}, // <org>- で始まる名前はその org の区画に入るので足さない
		{nil, []string{"bad name", "-x", "ok"}, []string{"ok"}},                                     // org の名前に使えない名前は足さない
		{[]string{"acme"}, nil, []string{"acme"}},
	} {
		if got := MergeOrgs(c.known, c.live); !slices.Equal(got, c.want) {
			t.Errorf("MergeOrgs(%v, %v) = %v, want %v", c.known, c.live, got, c.want)
		}
	}
}
