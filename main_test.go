package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/inari111/hcq/internal/queue"
)

func setEnv(t *testing.T, root string) {
	t.Helper()
	t.Setenv("HCQ_ROOT", root)
	t.Setenv("HCQ_DIR", "")
	t.Setenv("HCQ_ORG", "")
}

func TestStoreNeedsOrg(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "acme", "queue"), 0o700)
	setEnv(t, root)

	_, err := (&where{}).store()
	if !errors.Is(err, queue.ErrNoQueue) || !strings.Contains(err.Error(), "キューがある org: acme") {
		t.Fatalf("org なしで err = %v", err)
	}
	st, err := (&where{org: "acme"}).store()
	if err != nil || st.Org != "acme" {
		t.Fatalf("--org で st = %+v err = %v", st, err)
	}
	t.Setenv("HCQ_ORG", "acme")
	if st, err := (&where{}).store(); err != nil || st.Org != "acme" {
		t.Fatalf("HCQ_ORG で st = %+v err = %v", st, err)
	}
	if _, err := (&where{org: "inari111"}).store(); !errors.Is(err, queue.ErrNoQueue) {
		t.Fatalf("キューの無い org で err = %v", err)
	}
}

func TestStoreWithDirNeedsNoOrg(t *testing.T) {
	setEnv(t, t.TempDir())
	dir := filepath.Join(t.TempDir(), "q")
	t.Setenv("HCQ_DIR", dir)
	st, err := (&where{}).store()
	if err != nil || st.Dir != dir {
		t.Fatalf("st = %+v err = %v", st, err)
	}
}

func TestDirIsMadeAbsolute(t *testing.T) {
	setEnv(t, t.TempDir())
	t.Chdir(t.TempDir())
	st, err := (&where{dir: "q"}).store()
	if err != nil || !filepath.IsAbs(st.Dir) || !strings.HasPrefix(st.Ref, "--dir /") {
		t.Fatalf("st = %+v err = %v", st, err)
	}
}

func TestViewerStartsWithAll(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "acme", "queue"), 0o700)
	setEnv(t, root)
	if _, org, err := (&where{}).viewer(); err != nil || org != "" {
		t.Fatalf("org = %q err = %v", org, err)
	}
	if _, org, err := (&where{org: "acme"}).viewer(); err != nil || org != "acme" {
		t.Fatalf("org = %q err = %v", org, err)
	}
	if _, _, err := (&where{org: "nope"}).viewer(); !errors.Is(err, queue.ErrNoQueue) {
		t.Fatalf("err = %v", err)
	}
}

func TestSummaryWarning(t *testing.T) {
	long := strings.Repeat("あ", 201)
	if summaryWarning(long) == "" {
		t.Fatal("201 字の 1 行に警告が出ない")
	}
	if summaryWarning(strings.Repeat("あ", 200)) != "" {
		t.Fatal("200 字で警告が出た")
	}
	if summaryWarning(long+"\n2 行目") != "" {
		t.Fatal("改行のある summary に警告が出た")
	}
}

// capture は fn が標準出力に書いたものを返す
func capture(t *testing.T, fn func() error) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = w
	done := make(chan []byte)
	go func() {
		b, _ := io.ReadAll(r)
		done <- b
	}()
	ferr := fn()
	w.Close()
	os.Stdout = orig
	out := <-done
	if ferr != nil {
		t.Fatal(ferr)
	}
	return string(out)
}

func TestGetShowsMultilineComment(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "acme", "queue"), 0o700)
	setEnv(t, root)
	st, err := (&where{org: "acme"}).store()
	if err != nil {
		t.Fatal(err)
	}
	it, err := st.Add(queue.AddInput{Type: "review", Priority: "P2", Area: "blog", Title: "差分を見る"})
	if err != nil {
		t.Fatal(err)
	}
	comment := "1 行目\n" + strings.Repeat("長い", 200) + "\n3 行目"
	if _, err := st.Answer(it.ID, queue.Answer{Action: "reject", Comment: comment, Via: "tui"}); err != nil {
		t.Fatal(err)
	}

	out := capture(t, func() error { return cmdGet([]string{it.ID, "--org", "acme"}) })
	if !strings.Contains(out, "コメント:\n  "+strings.ReplaceAll(comment, "\n", "\n  ")+"\n") {
		t.Fatalf("コメントが全文・改行のまま出ていない:\n%s", out)
	}

	out = capture(t, func() error { return cmdGet([]string{it.ID, "--org", "acme", "--json"}) })
	var got queue.Item
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("JSON として読めない: %v\n%s", err, out)
	}
	if got.Answer == nil || got.Answer.Comment != comment {
		t.Fatalf("JSON のコメント = %+v", got.Answer)
	}
}

// org は大文字小文字を無視して <HCQ_ROOT> の下のディレクトリ名に当て、その綴りで扱う。
// 渡された綴りのまま使うと、項目の org や依頼を閉じた知らせの送り先がディレクトリ名とずれ、
// 大文字小文字を区別しないファイルシステムでも hcq plan ls のように完全一致で比べるコマンドが通らない
func TestOrgMatchesDirIgnoringCase(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "acme", "queue"), 0o700)
	setEnv(t, root)
	if _, org, err := (&where{org: "ACME"}).resolve(); err != nil || org != "acme" {
		t.Fatalf("org = %q err = %v", org, err)
	}
	// 当たるディレクトリが無い org は、エラーの文に出すためそのまま残す
	if _, org, err := (&where{org: "Example"}).resolve(); err != nil || org != "Example" {
		t.Fatalf("org = %q err = %v", org, err)
	}
}

// --status の綴り違いはエラーにする。何も出さずに 0 で終わると、司令塔は「処理していない回答は無い」と受け取る
func TestLsRejectsUnknownStatus(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "acme", "queue"), 0o700)
	setEnv(t, root)
	if err := run([]string{"ls", "--org", "acme", "--status", "answerd"}); err == nil || !strings.Contains(err.Error(), "--status") {
		t.Fatalf("err = %v", err)
	}
}
