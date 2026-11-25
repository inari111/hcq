package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// setPlanEnv は <root>/acme/queue と <src>/Acme を作り、環境変数を向ける
func setPlanEnv(t *testing.T) (root, orgDir string) {
	t.Helper()
	root, src := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(root, "acme", "queue"), 0o700)
	setEnv(t, root)
	t.Setenv("HCQ_SRC", src)
	return root, filepath.Join(src, "Acme")
}

func writeMD(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPlanLs(t *testing.T) {
	_, orgDir := setPlanEnv(t)
	writeMD(t, filepath.Join(orgDir, "blog", "plans", "20261115-move", "move.md"),
		"# 記事 API の移行\n\n状態: 実装中\n\n## TODO\n\n- [x] 段階 1 新しい表\n- [ ] 段階 2 両方に書く\n- [ ] 段階 3 読む先を移す\n")
	writeMD(t, filepath.Join(orgDir, "blog", "plans", "20261101-old", "old.md"),
		"# 終わった計画\n\n## TODO\n\n- [x] 全部\n")
	writeMD(t, filepath.Join(orgDir, "blog", "plans", "20261115-audit", "audit.md"), "# 調査\n")

	out := capture(t, func() error { return cmdPlan([]string{"ls", "--org", "acme"}) })
	want := "blog           20261115-move              記事 API の移行  1/3  次: 段階 2 両方に書く\n"
	if out != want {
		t.Fatalf("plan ls:\n%q\nwant\n%q", out, want)
	}

	out = capture(t, func() error { return cmdPlan([]string{"ls", "--org", "acme", "--all"}) })
	if !strings.Contains(out, "終わった計画  1/1  [完了]") || strings.Count(out, "\n") != 2 {
		t.Fatalf("plan ls --all:\n%s", out)
	}

	out = capture(t, func() error { return cmdPlan([]string{"ls", "--org", "acme", "--json"}) })
	var got []struct {
		Org, Repo, Folder, Name, State, Next string
		Done, Total                          int
		Todos                                []struct{ Text string }
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(got) != 1 || got[0].Org != "acme" || got[0].Repo != "blog" || got[0].State != "実装中" ||
		got[0].Done != 1 || got[0].Total != 3 || got[0].Next != "段階 2 両方に書く" || len(got[0].Todos) != 3 {
		t.Fatalf("json = %+v", got)
	}
}

func TestPlanLsEmptyJSONIsArray(t *testing.T) {
	setPlanEnv(t)
	out := capture(t, func() error { return cmdPlan([]string{"ls", "--org", "acme", "--json"}) })
	if strings.TrimSpace(out) != "[]" {
		t.Fatalf("out = %q", out)
	}
}

func TestPlanAddRm(t *testing.T) {
	root, _ := setPlanEnv(t)
	md := writeMD(t, filepath.Join(t.TempDir(), "notes", "notes.md"), "# 決まりの外の計画\n")

	out := capture(t, func() error { return cmdPlan([]string{"add", md, "--org", "acme"}) })
	if out != "登録した: "+md+"\n" {
		t.Fatalf("add: %q", out)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "acme", "plans")); string(b) != md+"\n" {
		t.Fatalf("登録のファイル = %q", b)
	}
	out = capture(t, func() error { return cmdPlan([]string{"ls", "--org", "acme"}) })
	if !strings.Contains(out, "決まりの外の計画  TODO 節なし") || !strings.HasPrefix(out, "- ") {
		t.Fatalf("ls:\n%s", out)
	}
	os.Rename(md, md+".bak")
	out = capture(t, func() error { return cmdPlan([]string{"ls", "--org", "acme"}) })
	if !strings.Contains(out, "見つからない: "+md) {
		t.Fatalf("ls:\n%s", out)
	}
	out = capture(t, func() error { return cmdPlan([]string{"rm", "--org", "acme", md}) })
	if out != "登録を外した: "+md+"\n" {
		t.Fatalf("rm: %q", out)
	}
	if err := cmdPlan([]string{"rm", md, "--org", "acme"}); err == nil {
		t.Fatal("登録の無いパスの rm が通った")
	}
}

func TestPlanNeedsOrg(t *testing.T) {
	setPlanEnv(t)
	for _, args := range [][]string{
		{"ls"},
		{"ls", "--org", "blog"},
		{"ls", "--org", "../acme"},
	} {
		err := cmdPlan(args)
		if err == nil || !strings.Contains(err.Error(), "使える org: acme") {
			t.Errorf("%v: err = %v", args, err)
		}
	}
	t.Setenv("HCQ_DIR", t.TempDir())
	if err := cmdPlan([]string{"ls", "--org", "acme"}); err == nil || !strings.Contains(err.Error(), "--dir") {
		t.Errorf("HCQ_DIR で err = %v", err)
	}
	if err := cmdPlan([]string{"nope"}); err == nil {
		t.Error("知らないサブコマンドが通った")
	}
}
