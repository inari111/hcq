package herdr

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

// herdr tab list の形（herdr 0.9.5 で確かめた形。値は置き換えた）
const tabsJSON = `{"id":"cli:tab:list","result":{"tabs":[
{"agent_status":"unknown","focused":true,"label":"1","number":1,"pane_count":2,"tab_id":"w1:t1","workspace_id":"w1"},
{"agent_status":"unknown","focused":false,"label":"hc:acme-review","number":2,"pane_count":1,"tab_id":"w1:t2","workspace_id":"w1"}
],"type":"tab_list"}}`

// herdr tab create の形
const createdJSON = `{"id":"cli:tab:create","result":{
"root_pane":{"agent_status":"unknown","cwd":"/src/acme/app","focused":true,"foreground_cwd":"/src/acme/app","pane_id":"w1:p9","revision":0,
"scroll":{"max_offset_from_bottom":0,"offset_from_bottom":0,"viewport_rows":71},"tab_id":"w1:t3","terminal_id":"term_1","workspace_id":"w1"},
"tab":{"agent_status":"unknown","focused":true,"label":"hc:acme-review","number":3,"pane_count":1,"tab_id":"w1:t3","workspace_id":"w1"},
"type":"tab_created"}}`

// herdr pane list の形
const panesJSON = `{"id":"cli:pane:list","result":{"panes":[
{"agent_status":"unknown","cwd":"/src/acme","focused":false,"foreground_cwd":"/src/acme","pane_id":"w1:p1","revision":0,"tab_id":"w1:t1","terminal_id":"term_a","workspace_id":"w1"},
{"agent_status":"unknown","cwd":"/src/acme","focused":false,"foreground_cwd":"/src/acme","pane_id":"w1:p2","revision":0,"tab_id":"w1:t1","terminal_id":"term_b","workspace_id":"w1"},
{"agent_status":"unknown","cwd":"/src/acme/app","focused":false,"foreground_cwd":"/src/acme/app","pane_id":"w1:p5","revision":0,"tab_id":"w1:t2","terminal_id":"term_c","workspace_id":"w1"}
],"type":"pane_list"}}`

// herdr pane process-info の形。前面で hc attach が動いているとき
const attachedJSON = `{"id":"cli:pane:process_info","result":{"process_info":{"foreground_process_group_id":200,
"foreground_processes":[{"argv":["hc","attach","t96"],"argv0":"hc","cmdline":"hc attach t96","cwd":"/src/acme/app","name":"herdr-core","pid":200}],
"pane_id":"w1:p5","shell_pid":100},"type":"pane_process_info"}}`

// シェルがプロンプトで待っているとき（前面のプロセスがシェルそのもの）
const idleJSON = `{"id":"cli:pane:process_info","result":{"process_info":{"foreground_process_group_id":100,
"foreground_processes":[{"argv":["-zsh"],"argv0":"zsh","cmdline":"-zsh","cwd":"/src/acme/app","name":"zsh","pid":100}],
"pane_id":"w1:p5","shell_pid":100},"type":"pane_process_info"}}`

// 前面で別のプログラムが動いているとき
const busyJSON = `{"id":"cli:pane:process_info","result":{"process_info":{"foreground_process_group_id":300,
"foreground_processes":[{"argv":["vim","notes.md"],"argv0":"vim","cmdline":"vim notes.md","cwd":"/src/acme/app","name":"vim","pid":300}],
"pane_id":"w1:p5","shell_pid":100},"type":"pane_process_info"}}`

func TestParseTabs(t *testing.T) {
	tabs, err := ParseTabs([]byte(tabsJSON))
	if err != nil {
		t.Fatal(err)
	}
	if len(tabs) != 2 || tabs[1].TabID != "w1:t2" || tabs[1].Label != "hc:acme-review" || tabs[1].WorkspaceID != "w1" || tabs[0].Label != "1" {
		t.Fatalf("tabs = %+v", tabs)
	}
	for _, bad := range []string{`{}`, `{"result":{}}`, `not json`} {
		if _, err := ParseTabs([]byte(bad)); err == nil {
			t.Errorf("%s を読めたことにした", bad)
		}
	}
}

func TestParseCreated(t *testing.T) {
	c, err := ParseCreated([]byte(createdJSON))
	if err != nil {
		t.Fatal(err)
	}
	if c.TabID != "w1:t3" || c.PaneID != "w1:p9" {
		t.Fatalf("created = %+v", c)
	}
	if _, err := ParseCreated([]byte(`{"result":{"tab":{"tab_id":"w1:t3"}}}`)); err == nil {
		t.Error("root_pane の無いものを読めたことにした")
	}
}

func TestParsePanes(t *testing.T) {
	ps, err := ParsePanes([]byte(panesJSON))
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 3 || ps[2].PaneID != "w1:p5" || ps[2].TabID != "w1:t2" {
		t.Fatalf("panes = %+v", ps)
	}
	if _, err := ParsePanes([]byte(`{"result":{}}`)); err == nil {
		t.Error("panes の無いものを読めたことにした")
	}
}

func TestParseProcessInfo(t *testing.T) {
	attach := []string{"hc", "attach", "t96"}
	cases := []struct {
		name          string
		json          string
		running, idle bool
	}{
		{"hc attach が動いている", attachedJSON, true, false},
		{"シェルが待っている", idleJSON, false, true},
		{"別のプログラムが動いている", busyJSON, false, false},
	}
	for _, c := range cases {
		p, err := ParseProcessInfo([]byte(c.json))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if p.Running(attach) != c.running || p.ShellIdle() != c.idle {
			t.Errorf("%s: running=%v idle=%v %+v", c.name, p.Running(attach), p.ShellIdle(), p)
		}
	}
	p, _ := ParseProcessInfo([]byte(attachedJSON))
	if p.Running([]string{"hc", "attach", "t9"}) {
		t.Error("別の ID の hc attach を同じとした")
	}
	if _, err := ParseProcessInfo([]byte(`{"result":{}}`)); err == nil {
		t.Error("process_info の無いものを読めたことにした")
	}
}

func TestErrorMessage(t *testing.T) {
	got := ErrorMessage([]byte(`{"error":{"code":"pane_not_found","message":"pane w1:p9 not found"},"id":"cli:pane:get"}` + "\n"))
	if got != "pane w1:p9 not found" {
		t.Errorf("message = %q", got)
	}
	if got := ErrorMessage([]byte("  connection refused\n")); got != "connection refused" {
		t.Errorf("JSON でない stderr = %q", got)
	}
}

// fakeHerdr は herdr の代わり。呼ばれた引数を記録し、引数の先頭 2 つ（tab list など）ごとに用意した出力を返す
type fakeHerdr struct {
	calls   [][]string
	out     map[string]string // "tab list" → JSON
	process map[string]string // pane_id → process-info の JSON
	fail    map[string]error  // "tab create" → エラー
}

func (f *fakeHerdr) cli() CLI {
	return CLI{Run: func(ctx context.Context, args []string) ([]byte, error) {
		if _, ok := ctx.Deadline(); !ok {
			return nil, errors.New("時間切れが付いていない")
		}
		f.calls = append(f.calls, args)
		key := strings.Join(args[:2], " ")
		if err := f.fail[key]; err != nil {
			return nil, err
		}
		if key == "pane process-info" {
			return []byte(f.process[args[3]]), nil
		}
		if key == "tab focus" || key == "pane run" {
			return []byte(`{"result":{"type":"ok"}}`), nil
		}
		return []byte(f.out[key]), nil
	}}
}

func (f *fakeHerdr) called() []string {
	var out []string
	for _, c := range f.calls {
		out = append(out, strings.Join(c[:2], " "))
	}
	return out
}

// attachLine は hcq tui が打ち込む行と同じ形
const attachLine = ` hc attach t96; hc get t96 | grep -q '"state": *"live"' && exit`

func req(label, cwd string) OpenRequest {
	return OpenRequest{Workspace: "w1", Label: label, Cwd: cwd, Line: attachLine, Argv: []string{"hc", "attach", "t96"}}
}

func TestOpenCreatesTab(t *testing.T) {
	f := &fakeHerdr{out: map[string]string{"tab list": tabsJSON, "tab create": createdJSON}}
	o, err := f.cli().Open(context.Background(), req("hc:acme-api", "/src/acme/app"))
	if err != nil {
		t.Fatal(err)
	}
	if o != (Opened{TabID: "w1:t3", Typed: true}) {
		t.Errorf("opened = %+v", o)
	}
	want := [][]string{
		{"tab", "list", "--workspace", "w1"},
		{"tab", "create", "--workspace", "w1", "--cwd", "/src/acme/app", "--label", "hc:acme-api", "--focus"},
		{"pane", "run", "w1:p9", attachLine},
	}
	if !slices.EqualFunc(f.calls, want, slices.Equal) {
		t.Errorf("calls = %q", f.calls)
	}
}

func TestOpenLabelMatchesExactly(t *testing.T) {
	// hc:acme を探すときに hc:acme-review に当たらない
	f := &fakeHerdr{out: map[string]string{"tab list": tabsJSON, "tab create": createdJSON}}
	o, err := f.cli().Open(context.Background(), req("hc:acme", "/src/acme/app"))
	if err != nil || o.Existing {
		t.Fatalf("opened = %+v err=%v", o, err)
	}
	if got := f.called(); !slices.Equal(got, []string{"tab list", "tab create", "pane run"}) {
		t.Errorf("calls = %q", got)
	}
}

func TestOpenWithoutCwd(t *testing.T) {
	f := &fakeHerdr{out: map[string]string{"tab list": tabsJSON, "tab create": createdJSON}}
	if _, err := f.cli().Open(context.Background(), req("hc:t96", "")); err != nil {
		t.Fatal(err)
	}
	if got := f.calls[1]; slices.Contains(got, "--cwd") {
		t.Errorf("cwd が空なのに --cwd を付けた: %q", got)
	}
}

func TestOpenExistingTab(t *testing.T) {
	cases := []struct {
		name    string
		process string
		want    Opened
		calls   []string
	}{
		{"hc attach が動いていれば移るだけ", attachedJSON, Opened{TabID: "w1:t2", Existing: true},
			[]string{"tab list", "tab focus", "pane list", "pane process-info"}},
		{"シェルが待っていれば打ち込み直す", idleJSON, Opened{TabID: "w1:t2", Existing: true, Typed: true},
			[]string{"tab list", "tab focus", "pane list", "pane process-info", "pane run"}},
		{"別のプログラムが動いていれば打ち込まない", busyJSON, Opened{TabID: "w1:t2", Existing: true, Busy: true},
			[]string{"tab list", "tab focus", "pane list", "pane process-info"}},
	}
	for _, c := range cases {
		f := &fakeHerdr{
			out:     map[string]string{"tab list": tabsJSON, "pane list": panesJSON},
			process: map[string]string{"w1:p5": c.process},
		}
		o, err := f.cli().Open(context.Background(), req("hc:acme-review", "/src/acme/app"))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if o != c.want {
			t.Errorf("%s: opened = %+v", c.name, o)
		}
		if got := f.called(); !slices.Equal(got, c.calls) {
			t.Errorf("%s: calls = %q", c.name, got)
		}
		if f.calls[1][2] != "w1:t2" {
			t.Errorf("%s: 移った先 = %q", c.name, f.calls[1])
		}
		if c.want.Typed {
			if last := f.calls[len(f.calls)-1]; !slices.Equal(last, []string{"pane", "run", "w1:p5", attachLine}) {
				t.Errorf("%s: pane run = %q", c.name, last)
			}
		}
	}
}

func TestOpenExistingTabWithTwoPanes(t *testing.T) {
	// pane が 2 つあるタブは、どちらにも hc attach が無ければ、どの pane に打ち込むか決まらないので打ち込まない
	tabs := strings.Replace(tabsJSON, `"label":"1"`, `"label":"hc:acme-review"`, 1)
	f := &fakeHerdr{
		out:     map[string]string{"tab list": tabs, "pane list": panesJSON},
		process: map[string]string{"w1:p1": idleJSON, "w1:p2": idleJSON},
	}
	o, err := f.cli().Open(context.Background(), req("hc:acme-review", ""))
	if err != nil {
		t.Fatal(err)
	}
	if o != (Opened{TabID: "w1:t1", Existing: true, Busy: true}) {
		t.Errorf("opened = %+v", o)
	}
	if slices.Contains(f.called(), "pane run") {
		t.Errorf("打ち込んだ: %q", f.calls)
	}
	// どちらかで hc attach が動いていれば、移るだけ
	f.calls, f.process["w1:p2"] = nil, attachedJSON
	o, err = f.cli().Open(context.Background(), req("hc:acme-review", ""))
	if err != nil || o != (Opened{TabID: "w1:t1", Existing: true}) {
		t.Errorf("opened = %+v err=%v", o, err)
	}
}

func TestOpenStopsOnError(t *testing.T) {
	boom := errors.New("herdr tab create: cwd not found")
	f := &fakeHerdr{out: map[string]string{"tab list": tabsJSON}, fail: map[string]error{"tab create": boom}}
	_, err := f.cli().Open(context.Background(), req("hc:acme-api", "/src/acme/app"))
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if got := f.called(); !slices.Equal(got, []string{"tab list", "tab create"}) {
		t.Errorf("tab create が失敗した後も呼んだ: %q", got)
	}

	f = &fakeHerdr{fail: map[string]error{"tab list": errors.New("herdr tab list: workspace w1 not found")}}
	if _, err := f.cli().Open(context.Background(), req("hc:acme-api", "")); err == nil || !strings.Contains(err.Error(), "workspace w1 not found") {
		t.Errorf("err = %v", err)
	}
	if len(f.calls) != 1 {
		t.Errorf("tab list が失敗した後も呼んだ: %q", f.calls)
	}

	f = &fakeHerdr{out: map[string]string{"tab list": tabsJSON, "tab create": createdJSON}, fail: map[string]error{"pane run": errors.New("pane w1:p9 not found")}}
	o, err := f.cli().Open(context.Background(), req("hc:acme-api", ""))
	if err == nil || !strings.Contains(err.Error(), "pane w1:p9 not found") || o.TabID != "w1:t3" || o.Typed {
		t.Errorf("pane run の失敗: opened = %+v err = %v", o, err)
	}
}

func TestCLIRejectsBadIDs(t *testing.T) {
	f := &fakeHerdr{}
	c := f.cli()
	ctx := context.Background()
	if _, err := c.Tabs(ctx, ""); err == nil {
		t.Error("空の workspace を通した")
	}
	if err := c.FocusTab(ctx, "--help"); err == nil {
		t.Error("- で始まる tab を通した")
	}
	if err := c.RunInPane(ctx, "-x", "ls"); err == nil {
		t.Error("- で始まる pane を通した")
	}
	if len(f.calls) != 0 {
		t.Errorf("herdr を呼んだ: %q", f.calls)
	}
}

func TestCLIErrorFromStderr(t *testing.T) {
	// 実物の exec の経路で、stderr の JSON の message をエラーに入れる。herdr の代わりに sh を使う
	c := CLI{Path: "/bin/sh"}
	_, err := c.run(context.Background(), []string{"-c", `echo '{"error":{"code":"tab_not_found","message":"tab w1:t9 not found"}}' >&2; exit 1`})
	if err == nil || !strings.Contains(err.Error(), "tab w1:t9 not found") {
		t.Errorf("err = %v", err)
	}
}
