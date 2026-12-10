package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/rex"
)

// setRexChildEnv は、acme を Rex で動く org にし、rex の作り物を f にする。hc は、呼ばれたら失敗するようにする
func setRexChildEnv(t *testing.T, f *rex.Fake) *hc.Fake {
	t.Helper()
	hf := &hc.Fake{Err: errors.New("hc は呼ばない")}
	root := setReqEnv(t, hf)
	if err := os.WriteFile(filepath.Join(root, "acme", "rex"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	orig := rexClient
	rexClient = f
	t.Cleanup(func() { rexClient = orig })
	return hf
}

func addReq(t *testing.T, org, title string) string {
	t.Helper()
	return strings.TrimSpace(capture(t, func() error { return cmdReq([]string{"add", "--org", org, "--title", title}) }))
}

func TestReqChild(t *testing.T) {
	at := time.Now()
	f := &rex.Fake{Sessions: []rex.FakeSession{{Name: "acme", Tabs: []rex.FakeTab{
		rex.ClaudeTab("acme-commander", "block:c", "idle", at),
		rex.ClaudeTab("acme-ok1", "block:o1", "working", at),
		rex.ClaudeTab("acme-ok2", "block:o2", "done", at),
		rex.ShellTab("acme-tui", "block:t"),
	}}}}
	hf := setRexChildEnv(t, f)
	id := addReq(t, "acme", "記事 API の移行")

	// --block を付けたときは、rex を呼ばない
	out := capture(t, func() error {
		return cmdReq([]string{"child", id, "--name", "acme-ok1", "--block", "block:o1", "--org", "acme"})
	})
	if want := id + " に子 acme-ok1（block:o1）を紐づけた（子 1 件）\n"; out != want {
		t.Fatalf("out = %q, want %q", out, want)
	}
	if calls := f.CallList(); len(calls) != 0 {
		t.Fatalf("--block があるのに rex を呼んだ: %v", calls)
	}
	// 同じ block ID は 1 件のまま
	out = capture(t, func() error {
		return cmdReq([]string{"child", id, "--name", "acme-ok1", "--block", "block:o1", "--org", "acme"})
	})
	if !strings.Contains(out, "もう紐づいている") {
		t.Fatalf("2 回目: %q", out)
	}

	// 依頼の下に子が状態つきで出る。紐づけていない Claude Code は紐づかない子に出て、紐づけるコマンドが添えられる。
	// 司令塔と、Claude Code の動いていないタブ（hcq の画面）は出ない
	out = capture(t, func() error { return cmdReq([]string{"ls", "--org", "acme"}) })
	for _, want := range []string{"    子 acme-ok1  working\n",
		"依頼に紐づかない子: acme-ok2  done（hcq req child <依頼 id> --name acme-ok2 --org acme で紐づける）\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("ls に %q が無い:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"acme-commander", "acme-tui", "読めない"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("ls に %q が出た:\n%s", unwanted, out)
		}
	}

	// --block が無ければ、名前で Rex から block ID を読む
	out = capture(t, func() error { return cmdReq([]string{"child", id, "--name", "acme-ok2", "--org", "acme"}) })
	if want := id + " に子 acme-ok2（block:o2）を紐づけた（子 2 件）\n"; out != want {
		t.Fatalf("名前で読む: %q", out)
	}
	out = capture(t, func() error { return cmdReq([]string{"ls", "--org", "acme"}) })
	if !strings.Contains(out, "    子 acme-ok2  done\n") || strings.Contains(out, "依頼に紐づかない子") {
		t.Errorf("付け直したあとの ls:\n%s", out)
	}
	if len(hf.Calls) != 0 {
		t.Errorf("Rex で動く org なのに hc を呼んだ: %v", hf.Calls)
	}

	// タブを閉じた子は、終わった子として出る
	f.Sessions[0].Tabs = f.Sessions[0].Tabs[:2]
	out = capture(t, func() error { return cmdReq([]string{"ls", "--org", "acme"}) })
	if !strings.Contains(out, "    子 acme-ok2  finished\n") || !strings.Contains(out, "    子 acme-ok1  working\n") {
		t.Errorf("タブを閉じたあとの ls:\n%s", out)
	}
}

func TestReqChildRefuses(t *testing.T) {
	at := time.Now()
	f := &rex.Fake{Sessions: []rex.FakeSession{{Name: "acme", Tabs: []rex.FakeTab{
		rex.ClaudeTab("acme-ok1", "block:o1", "working", at),
		rex.ShellTab("acme-tui", "block:t"),
	}}}}
	setRexChildEnv(t, f)
	id := addReq(t, "acme", "x")
	closed := addReq(t, "acme", "y")
	capture(t, func() error { return cmdReq([]string{"done", closed, "--org", "acme"}) })
	other := addReq(t, "inari111", "z")

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"child", "20990101-0000-01", "--name", "acme-ok1", "--org", "acme"}, "依頼が無い"},
		{[]string{"child", closed, "--name", "acme-ok1", "--org", "acme"}, "閉じている（done）"},
		{[]string{"child", id, "--name", "acme-none", "--org", "acme"}, "タブ acme-none が無い"},
		{[]string{"child", id, "--name", "acme-tui", "--org", "acme"}, "Claude Code が動いていない"},
		{[]string{"child", id, "--name", "acme-commander", "--block", "block:c", "--org", "acme"}, "司令塔"},
		{[]string{"child", id, "--name", "acme-ok1", "--block", "o1", "--org", "acme"}, "block:<id> の形でない"},
		{[]string{"child", id, "--org", "acme"}, "名前が空"},
		{[]string{"child", other, "--name", "inari111-x", "--block", "block:x", "--org", "inari111"}, "Rex で動く org ではない"},
	} {
		err := cmdReq(c.args)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v = %v。%q を含むエラーにする", c.args, err, c.want)
		}
	}

	// Rex から読めないときは、名前で読む紐づけを断る
	f.Err = errors.New("サーバーにつながらない")
	if err := cmdReq([]string{"child", id, "--name", "acme-ok1", "--org", "acme"}); err == nil || !strings.Contains(err.Error(), "サーバーにつながらない") {
		t.Errorf("Rex から読めない: %v", err)
	}
}

// Rex から読めないときは「子: なし」にせず「Rex から読めない」と出す。セッションがまだ無いときは「子: なし」
func TestReqLsRexUnreadable(t *testing.T) {
	f := &rex.Fake{}
	setRexChildEnv(t, f)
	id := addReq(t, "acme", "x")
	out := capture(t, func() error { return cmdReq([]string{"ls", "--org", "acme"}) })
	if !strings.Contains(out, id) || !strings.Contains(out, "    子: なし\n") || strings.Contains(out, "読めない") {
		t.Fatalf("セッションが無いとき:\n%s", out)
	}
	f.Err = errors.New("rex ls: exit status 1: サーバーにつながらない")
	out = capture(t, func() error { return cmdReq([]string{"ls", "--org", "acme"}) })
	for _, want := range []string{"    子: （Rex から読めない）\n", "Rex から読めない: rex ls: exit status 1: サーバーにつながらない\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("ls に %q が無い:\n%s", want, out)
		}
	}
	if strings.Contains(out, "hc から読めない") {
		t.Errorf("Rex で動く org なのに hc のことを出した:\n%s", out)
	}
}
