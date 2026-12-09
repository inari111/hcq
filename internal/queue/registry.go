package queue

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ErrNoQueue は org が指定されていないか、その org のキューが無いことを表す
var ErrNoQueue = errors.New("キューが無い")

var orgPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidOrg は name を org の名前（<Root>/<org> のディレクトリ名）として使えるかを返す
func ValidOrg(name string) bool { return orgPattern.MatchString(name) }

// Registry は org ごとのキューをまとめて扱う
//
//	<Root>/<org>/queue      org のキュー
//	<Root>/<org>/requests   org の進行中の依頼（hcq req）
//
// org の一覧（Orgs）には queue か requests のどちらかがある org を出す。キューを扱うのは queue がある org だけ
//
// Dir を指定したときは、そのディレクトリ 1 つだけを扱い、org の名前は DirOrg() にする
type Registry struct {
	Root string
	Dir  string
	Org  string // Dir の表示名。空なら Dir のパスから決める
	Now  func() time.Time
}

// DirOrg は Dir を使うときの org の名前を返す。<x>/<org>/queue なら <org>
func (r *Registry) DirOrg() string {
	if r.Org != "" {
		return r.Org
	}
	d := filepath.Clean(r.Dir)
	if filepath.Base(d) == "queue" {
		return filepath.Base(filepath.Dir(d))
	}
	return filepath.Base(d)
}

// Orgs は queue か requests がある org を名前の順に返す
func (r *Registry) Orgs() ([]string, error) {
	return r.orgsWith("queue", "requests")
}

// Canonical は org を、一覧に載る org のディレクトリ名の綴りに直す。完全に一致する名前が無ければ、
// 大文字小文字を無視して当てる。綴りを直さないと、項目の org や依頼を閉じた知らせの送り先がディレクトリ名とずれ、
// 完全一致で比べる処理（プランなど）が通らない。当たる名前が無いときと Dir を使うときは、そのまま返す
func (r *Registry) Canonical(org string) string {
	if r.Dir != "" || org == "" {
		return org
	}
	orgs, err := r.Orgs()
	if err != nil || slices.Contains(orgs, org) {
		return org
	}
	for _, o := range orgs {
		if strings.EqualFold(o, org) {
			return o
		}
	}
	return org
}

// QueueOrgs はキュー（queue）がある org を名前の順に返す
func (r *Registry) QueueOrgs() ([]string, error) {
	return r.orgsWith("queue")
}

// orgsWith は subs のどれかのディレクトリがある org を返す
func (r *Registry) orgsWith(subs ...string) ([]string, error) {
	if r.Dir != "" {
		return []string{r.DirOrg()}, nil
	}
	entries, err := os.ReadDir(r.Root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var orgs []string
	for _, e := range entries {
		if !orgPattern.MatchString(e.Name()) {
			continue
		}
		for _, sub := range subs {
			if isDir(filepath.Join(r.Root, e.Name(), sub)) {
				orgs = append(orgs, e.Name())
				break
			}
		}
	}
	return orgs, nil
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// HasQueue は org にキューがあるかを返す。Dir を使うときは DirOrg() だけが true
func (r *Registry) HasQueue(org string) bool {
	if r.Dir != "" {
		return org == r.DirOrg()
	}
	return orgPattern.MatchString(org) && isDir(filepath.Join(r.Root, org, "queue"))
}

// rexMarker は、org が Rex で動くことを表す印（空のファイル）の名前
const rexMarker = "rex"

// Rex は、org が Rex で動くか（<Root>/<org>/rex のファイルがあるか）を返す。
// Rex で動く org では、回答・コメント・依頼を閉じた知らせを hc send で送らず、司令塔の側の待ち受け（hcq wait）が拾う。
// Dir を使うときは org のフォルダが無いので、いつも false（hc で動く org として扱う）
func (r *Registry) Rex(org string) bool {
	if r.Dir != "" || !orgPattern.MatchString(org) {
		return false
	}
	st, err := os.Stat(filepath.Join(r.Root, org, rexMarker))
	return err == nil && st.Mode().IsRegular()
}

// WaitLock は、org の待ち受け（hcq wait）が動いているあいだ持つロックのファイル（<Root>/<org>/wait.lock）を返す
func (r *Registry) WaitLock(org string) string {
	return filepath.Join(r.Root, org, "wait.lock")
}

// WaitStopped は、Rex で動く org のうち、待ち受けが動いていないものを名前の順に返す。org が空なら一覧に載る全 org を見る。
// 待ち受けのロックを取れたら、動いていない（取ったロックはすぐ外す）。
// 待ち受けが動いていないあいだ、その org の回答は司令塔に届かないので、画面に出す
func (r *Registry) WaitStopped(org string) []string {
	orgs := []string{org}
	if org == "" {
		orgs, _ = r.Orgs()
	}
	var out []string
	for _, o := range orgs {
		if !r.Rex(o) {
			continue
		}
		unlock, ok, err := TryLock(r.WaitLock(o))
		if err != nil || !ok {
			continue
		}
		unlock()
		out = append(out, o)
	}
	return out
}

// ErrNoRequests は org の requests ディレクトリが無いことを表す
var ErrNoRequests = errors.New("進行中の依頼の記録が無い")

// RequestsDir は org の進行中の依頼のディレクトリ（<Root>/<org>/requests）を返す。
// ディレクトリが無いときは、requests がある org の一覧を添えて ErrNoRequests を返す（作らない）
func (r *Registry) RequestsDir(org string) (string, error) {
	if r.Dir != "" {
		return "", errors.New("進行中の依頼は --dir / HCQ_DIR では扱えない（HCQ_ROOT の下の org を使う）")
	}
	list := "なし"
	if orgs, err := r.orgsWith("requests"); err == nil && len(orgs) > 0 {
		list = strings.Join(orgs, ", ")
	}
	if org == "" {
		return "", fmt.Errorf("%w: org を --org か環境変数 HCQ_ORG で指定する（requests がある org: %s）", ErrNoRequests, list)
	}
	if !orgPattern.MatchString(org) {
		return "", fmt.Errorf("%w: org %q は使えない（requests がある org: %s）", ErrNoRequests, org, list)
	}
	dir := filepath.Join(r.Root, org, "requests")
	if !isDir(dir) {
		return "", fmt.Errorf("%w: org %q の %s が無い。使い始めるならこのディレクトリを作る（requests がある org: %s）", ErrNoRequests, org, dir, list)
	}
	return dir, nil
}

// Store は org のキューを返す。org が空のときと、その org のキューが無いときは
// キューがある org の一覧を添えて ErrNoQueue を返す。Dir を使うときは org を見ない
func (r *Registry) Store(org string) (*Store, error) {
	if r.Dir != "" {
		return r.newStore(r.Dir, r.DirOrg(), "--dir "+shellQuote(r.Dir)), nil
	}
	if org == "" {
		return nil, r.noQueue("org を --org か環境変数 HCQ_ORG で指定する")
	}
	if !orgPattern.MatchString(org) {
		return nil, r.noQueue(fmt.Sprintf("org %q は使えない", org))
	}
	dir := filepath.Join(r.Root, org, "queue")
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, r.noQueue(fmt.Sprintf("org %q のキュー（%s）が無い。使い始めるならこのディレクトリを作る", org, dir))
	}
	return r.newStore(dir, org, "--org "+org), nil
}

func (r *Registry) newStore(dir, org, ref string) *Store {
	s := NewStore(dir)
	s.Org, s.Ref, s.Rex = org, ref, r.Rex(org)
	if r.Now != nil {
		s.Now = r.Now
	}
	return s
}

func (r *Registry) noQueue(msg string) error {
	list := "なし"
	if orgs, err := r.QueueOrgs(); err == nil && len(orgs) > 0 {
		list = strings.Join(orgs, ", ")
	}
	return fmt.Errorf("%w: %s（キューがある org: %s）", ErrNoQueue, msg, list)
}

// List は org のキューの項目を返す。org が空なら全 org の項目をまとめて返す。
// 一覧に載る org でも、キューが無ければ（requests だけなら）項目は無いものとして扱う
func (r *Registry) List(org string, f Filter) ([]Item, error) {
	if org != "" {
		if r.Dir == "" && !r.HasQueue(org) && orgPattern.MatchString(org) && isDir(filepath.Join(r.Root, org, "requests")) {
			return nil, nil
		}
		s, err := r.Store(org)
		if err != nil {
			return nil, err
		}
		return s.List(f)
	}
	orgs, err := r.QueueOrgs()
	if err != nil {
		return nil, err
	}
	var all []Item
	for _, o := range orgs {
		s, err := r.Store(o)
		if err != nil {
			return nil, err
		}
		items, err := s.List(f)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", o, err)
		}
		all = append(all, items...)
	}
	sortItems(all)
	return all, nil
}

// shellQuote は配達文に書くパスをシェルにそのまま貼れる形にする
func shellQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"\\$`!*?[]{}()<>|&;#~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
