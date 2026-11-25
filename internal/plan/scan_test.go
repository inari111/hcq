package plan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const todoMD = "# 記事 API の移行\n\n## TODO\n\n- [x] 段階 1\n- [ ] 段階 2\n"

// newScanner は <src>/Acme（大文字）と <root>/acme を作る
func newScanner(t *testing.T) (*Scanner, string) {
	t.Helper()
	src, root := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "acme", "queue"), 0o700); err != nil {
		t.Fatal(err)
	}
	orgDir := filepath.Join(src, "Acme")
	return &Scanner{Src: src, Root: root}, orgDir
}

func TestScanFindsPlansWithTODO(t *testing.T) {
	s, orgDir := newScanner(t)
	inRepo := write(t, filepath.Join(orgDir, "blog", "plans", "20261115-move", "move.md"), todoMD)
	atOrg := write(t, filepath.Join(orgDir, "plans", "20261110-roadmap", "roadmap.md"), "# 年内の計画\n\n## 2. TODO\n\n- [ ] 決める\n")
	write(t, filepath.Join(orgDir, "blog", "plans", "20261115-audit", "audit.md"), "# 調査\n\n## 結果\n")    // TODO 節なし
	write(t, filepath.Join(orgDir, "blog", "docs", "x", "x.md"), todoMD)                                 // plans の外
	write(t, filepath.Join(orgDir, "blog", "plans", "deep", "more", "x.md"), todoMD)                     // 深すぎる
	write(t, filepath.Join(filepath.Dir(orgDir), "other", "api", "plans", "20261115-x", "x.md"), todoMD) // 別の org

	ps, err := s.Scan("acme")
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 2 {
		t.Fatalf("plans = %+v", ps)
	}
	// org 直下（Repo が空）が先に並ぶ
	if ps[0].Path != atOrg || ps[0].Repo != "" || ps[0].Folder != "20261110-roadmap" || ps[0].Name() != "年内の計画" {
		t.Errorf("org 直下 = %+v", ps[0])
	}
	if ps[1].Path != inRepo || ps[1].Repo != "blog" || ps[1].Folder != "20261115-move" || ps[1].Org != "acme" {
		t.Errorf("リポジトリの中 = %+v", ps[1])
	}
	// 返すパスは実際のディレクトリ名（Acme）。macOS では acme でも開けるので、文字列で確かめる
	if !strings.Contains(ps[1].Path, string(filepath.Separator)+"Acme"+string(filepath.Separator)) {
		t.Errorf("path = %s", ps[1].Path)
	}
	if done, total := ps[1].Progress(); done != 1 || total != 2 {
		t.Errorf("progress = %d/%d", done, total)
	}
}

func TestScanPrefersExactOrgDir(t *testing.T) {
	s, _ := newScanner(t)
	exact := filepath.Join(s.Src, "acme")
	if err := os.Mkdir(exact, 0o700); err != nil {
		t.Skip("大文字小文字を区別しないファイルシステム")
	}
	os.Mkdir(filepath.Join(s.Src, "Acme"), 0o700)
	if d, err := s.orgDir("acme"); err != nil || d != exact {
		t.Fatalf("dir = %q err = %v", d, err)
	}
}

func TestScanNoSrcDirIsEmpty(t *testing.T) {
	s, _ := newScanner(t)
	s.Src = filepath.Join(s.Src, "nope")
	ps, err := s.Scan("acme")
	if err != nil || len(ps) != 0 {
		t.Fatalf("plans = %+v err = %v", ps, err)
	}
	if _, err := s.Scan("../acme"); err == nil {
		t.Fatal("../acme を通した")
	}
}

func TestScanCachesByMtime(t *testing.T) {
	s, orgDir := newScanner(t)
	p := write(t, filepath.Join(orgDir, "blog", "plans", "20261115-move", "move.md"), todoMD)
	old := time.Now().Add(-time.Hour)
	os.Chtimes(p, old, old)
	for range 3 {
		if _, err := s.Scan("acme"); err != nil {
			t.Fatal(err)
		}
	}
	if s.parsed != 1 {
		t.Fatalf("parsed = %d, want 1", s.parsed)
	}
	// 中身を変えて mtime を進めると読み直す
	write(t, p, strings.Replace(todoMD, "- [ ] 段階 2", "- [x] 段階 2", 1))
	os.Chtimes(p, old.Add(time.Minute), old.Add(time.Minute))
	ps, err := s.Scan("acme")
	if err != nil {
		t.Fatal(err)
	}
	if s.parsed != 2 || !ps[0].Finished() {
		t.Fatalf("parsed = %d plans = %+v", s.parsed, ps)
	}
}

func TestRegisterAddRemove(t *testing.T) {
	s, orgDir := newScanner(t)
	scanned := write(t, filepath.Join(orgDir, "blog", "plans", "20261115-move", "move.md"), todoMD)
	outside := write(t, filepath.Join(t.TempDir(), ".claude", "plan", "notes.md"), "# メモの計画\n\n本文だけ\n")
	gone := write(t, filepath.Join(t.TempDir(), "gone.md"), todoMD)

	// 相対パスは絶対パスにする
	t.Chdir(filepath.Dir(outside))
	if abs, err := s.Add("acme", "notes.md"); err != nil || abs != outside {
		t.Fatalf("abs = %q err = %v", abs, err)
	}
	for _, p := range []string{outside, scanned, gone} {
		if _, err := s.Add("acme", p); err != nil {
			t.Fatal(err)
		}
	}
	reg, _ := s.Registered("acme")
	if len(reg) != 3 {
		t.Fatalf("登録 = %v（重複が残った？）", reg)
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}

	ps, err := s.Scan("acme")
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]Plan{}
	for _, p := range ps {
		by[p.Path] = p
	}
	if len(ps) != 3 {
		t.Fatalf("plans = %+v", ps)
	}
	if p := by[scanned]; !p.Registered || p.Repo != "blog" {
		t.Errorf("走査と登録の両方 = %+v", p)
	}
	if p := by[outside]; !p.Registered || p.HasTODO || p.Name() != "メモの計画" || p.Folder != "plan" || p.Finished() {
		t.Errorf("TODO 節の無い登録 = %+v", p)
	}
	if p := by[gone]; !p.Missing || p.Finished() || p.Name() != "gone" {
		t.Errorf("消えたファイル = %+v", p)
	}
	// 消えたファイルを勝手に登録から外さない
	if reg, _ := s.Registered("acme"); len(reg) != 3 {
		t.Errorf("登録 = %v", reg)
	}

	if _, err := s.Remove("acme", gone); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Remove("acme", gone); err == nil || !strings.Contains(err.Error(), "登録されていない") {
		t.Fatalf("2 回目の rm: err = %v", err)
	}
	if reg, _ := s.Registered("acme"); len(reg) != 2 {
		t.Errorf("登録 = %v", reg)
	}
}

func TestRegisterErrors(t *testing.T) {
	s, _ := newScanner(t)
	md := write(t, filepath.Join(t.TempDir(), "x.md"), todoMD)
	if _, err := s.Add("blog", md); err == nil || !strings.Contains(err.Error(), "ディレクトリ") {
		t.Errorf("org のディレクトリが無いのに err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.Root, "blog")); err == nil {
		t.Error("org のディレクトリを作った")
	}
	if _, err := s.Add("acme", filepath.Join(t.TempDir(), "nope.md")); err == nil {
		t.Error("無いファイルを登録した")
	}
	if _, err := s.Add("acme", t.TempDir()); err == nil {
		t.Error("ディレクトリを登録した")
	}
	if _, err := s.Add("../x", md); err == nil {
		t.Error("../x を通した")
	}
}

func TestVisibleHidesFinished(t *testing.T) {
	ps := []Plan{
		{Path: "a", Doc: Doc{HasTODO: true, Todos: []Todo{{"x", true}}}},
		{Path: "b", Doc: Doc{HasTODO: true, Todos: []Todo{{"x", false}}}},
		{Path: "c", Doc: Doc{State: "完了"}},
		{Path: "d", Missing: true},
	}
	got := Visible(ps, false)
	if len(got) != 2 || got[0].Path != "b" || got[1].Path != "d" {
		t.Fatalf("visible = %+v", got)
	}
	if len(Visible(ps, true)) != 4 {
		t.Fatal("all で隠した")
	}
}
