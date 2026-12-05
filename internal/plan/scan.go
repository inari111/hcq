package plan

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Plan は 1 つのプランの md
type Plan struct {
	Org        string `json:"org"`
	Path       string `json:"path"`             // 絶対パス
	Repo       string `json:"repo,omitempty"`   // <Org>/<Repo>/plans/… のリポジトリ名。org 直下や決まりの外なら空
	Folder     string `json:"folder,omitempty"` // md のあるディレクトリの名前（例: 20261115-hcq-improve）
	Registered bool   `json:"registered"`       // hcq plan add で登録したもの
	Missing    bool   `json:"missing"`          // 登録したが、ファイルが見つからない
	Err        string `json:"error,omitempty"`  // 読めなかったときの理由
	Doc
}

// Name はプランの名前。H1 が無ければファイル名
func (p Plan) Name() string {
	if p.Title != "" {
		return p.Title
	}
	return strings.TrimSuffix(filepath.Base(p.Path), ".md")
}

// Finished は既定の表示から隠すかを返す。見つからない・読めないものは隠さない
func (p Plan) Finished() bool {
	if p.Missing || p.Err != "" {
		return false
	}
	return p.Doc.Finished()
}

// Visible は all が false なら終わったプランを除く
func Visible(ps []Plan, all bool) []Plan {
	if all {
		return ps
	}
	var out []Plan
	for _, p := range ps {
		if !p.Finished() {
			out = append(out, p)
		}
	}
	return out
}

var orgPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// Scanner は org のプランを探す。md は mtime とサイズが変わったものだけを読み直す
//
//	<Src>/<Org>/*/plans/*/*.md   リポジトリの中。## TODO 節があるものだけ
//	<Src>/<Org>/plans/*/*.md     org の直下。## TODO 節があるものだけ
//	<Root>/<org>/plans           登録したパス（1 行 1 パス）。TODO 節が無くても出す
//
// <Org> は org 名と大文字小文字を無視して一致するディレクトリ
type Scanner struct {
	Src  string // HCQ_SRC。既定は ~/dev/src/github.com
	Root string // HCQ_ROOT。既定は ~/.claude/commander

	mu     sync.Mutex
	cache  map[string]cached
	parsed int // 読み直した回数（テスト用）
}

type cached struct {
	mod  time.Time
	size int64
	doc  Doc
}

// Scan は org のプランを、リポジトリ・フォルダ・パスの順に返す
func (s *Scanner) Scan(org string) ([]Plan, error) {
	if !orgPattern.MatchString(org) {
		return nil, fmt.Errorf("org %q は使えない", org)
	}
	reg, err := s.Registered(org)
	if err != nil {
		return nil, err
	}
	orgDir, err := s.orgDir(org)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []Plan
	if orgDir != "" {
		var paths []string
		for _, pat := range []string{
			filepath.Join(orgDir, "*", "plans", "*", "*.md"),
			filepath.Join(orgDir, "plans", "*", "*.md"),
		} {
			m, err := filepath.Glob(pat)
			if err != nil {
				return nil, err
			}
			paths = append(paths, m...)
		}
		for _, p := range paths {
			if seen[p] {
				continue
			}
			pl := s.plan(org, orgDir, p)
			if pl.Missing || !pl.HasTODO {
				// 走査で見つけたものは TODO 節があるものだけ。消えたものは出さない
				continue
			}
			seen[p] = true
			out = append(out, pl)
		}
	}
	for _, p := range reg {
		if seen[p] {
			out = markRegistered(out, p)
			continue
		}
		seen[p] = true
		pl := s.plan(org, orgDir, p)
		pl.Registered = true
		out = append(out, pl)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Repo != b.Repo {
			return a.Repo < b.Repo
		}
		if a.Folder != b.Folder {
			return a.Folder < b.Folder
		}
		return a.Path < b.Path
	})
	return out, nil
}

func markRegistered(ps []Plan, path string) []Plan {
	for i := range ps {
		if ps[i].Path == path {
			ps[i].Registered = true
		}
	}
	return ps
}

// orgDir は <Src> の下で org 名と大文字小文字を無視して一致するディレクトリを返す。無ければ空
func (s *Scanner) orgDir(org string) (string, error) {
	if s.Src == "" {
		return "", nil
	}
	entries, err := os.ReadDir(s.Src)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	found := ""
	for _, e := range entries {
		if !strings.EqualFold(e.Name(), org) {
			continue
		}
		p := filepath.Join(s.Src, e.Name())
		if st, err := os.Stat(p); err != nil || !st.IsDir() {
			continue
		}
		if e.Name() == org {
			return p, nil
		}
		if found == "" {
			found = p
		}
	}
	return found, nil
}

// plan は md を読んで Plan にする。読めたものはキャッシュし、mtime かサイズが変わったら読み直す
func (s *Scanner) plan(org, orgDir, path string) Plan {
	p := Plan{Org: org, Path: path, Folder: filepath.Base(filepath.Dir(path))}
	if orgDir != "" {
		if rel, err := filepath.Rel(orgDir, path); err == nil && !strings.HasPrefix(rel, "..") {
			parts := strings.Split(rel, string(filepath.Separator))
			if len(parts) == 4 && parts[1] == "plans" {
				p.Repo = parts[0]
			}
		}
	}
	st, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		p.Missing = true
		return p
	}
	if err != nil {
		p.Err = err.Error()
		return p
	}
	if st.IsDir() {
		p.Err = "ディレクトリになっている"
		return p
	}
	s.mu.Lock()
	c, ok := s.cache[path]
	s.mu.Unlock()
	if ok && c.mod.Equal(st.ModTime()) && c.size == st.Size() {
		p.Doc = c.doc
		return p
	}
	b, err := os.ReadFile(path)
	if err != nil {
		p.Err = err.Error()
		return p
	}
	doc := Parse(b)
	s.mu.Lock()
	if s.cache == nil {
		s.cache = map[string]cached{}
	}
	s.cache[path] = cached{mod: st.ModTime(), size: st.Size(), doc: doc}
	s.parsed++
	s.mu.Unlock()
	p.Doc = doc
	return p
}

// registryFile は登録したパスを並べるファイル
func (s *Scanner) registryFile(org string) (string, error) {
	if !orgPattern.MatchString(org) {
		return "", fmt.Errorf("org %q は使えない", org)
	}
	if s.Root == "" {
		return "", errors.New("HCQ_ROOT が決まっていない")
	}
	return filepath.Join(s.Root, org, "plans"), nil
}

// Registered は登録したパスを、登録した順に返す
func (s *Scanner) Registered(org string) ([]string, error) {
	f, err := s.registryFile(org)
	if err != nil {
		return nil, err
	}
	return readLines(f)
}

func readLines(path string) ([]string, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []string
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l == "" || strings.HasPrefix(l, "#") || seen[l] {
			continue
		}
		seen[l] = true
		out = append(out, l)
	}
	return out, sc.Err()
}

// Add はプランの md を登録する。path は絶対パスにする。登録済みなら何もしない
// <Root>/<org> のディレクトリが無ければエラーにする（作らない）
func (s *Scanner) Add(org, path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if st.IsDir() {
		return "", fmt.Errorf("%s はディレクトリ。md のファイルを指定する", abs)
	}
	err = s.edit(org, func(lines []string) ([]string, error) {
		for _, l := range lines {
			if l == abs {
				return lines, nil
			}
		}
		return append(lines, abs), nil
	})
	return abs, err
}

// Remove は登録を外す。登録されていなければエラーにする
func (s *Scanner) Remove(org, path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	err = s.edit(org, func(lines []string) ([]string, error) {
		var out []string
		for _, l := range lines {
			if l != abs {
				out = append(out, l)
			}
		}
		if len(out) == len(lines) {
			return nil, fmt.Errorf("%s は登録されていない", abs)
		}
		return out, nil
	})
	return abs, err
}

// edit は登録のファイルをロックして読み、fn で変えて書き戻す
func (s *Scanner) edit(org string, fn func([]string) ([]string, error)) error {
	file, err := s.registryFile(org)
	if err != nil {
		return err
	}
	dir := filepath.Dir(file)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return fmt.Errorf("org %q のディレクトリ（%s）が無い", org, dir)
	}
	lock, err := os.OpenFile(filepath.Join(dir, ".plans.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	lines, err := readLines(file)
	if err != nil {
		return err
	}
	lines, err = fn(lines)
	if err != nil {
		return err
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	return writeFileAtomic(file, []byte(b.String()))
}

// writeFileAtomic は一時ファイルに書いてから rename で置き換え、失敗したら一時ファイルを消す（queue の同名の関数と同じ動き）
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, 0o600)
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		os.Remove(name)
	}
	return err
}
