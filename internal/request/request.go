// Package request は司令塔が記録する進行中の依頼（hcq req）を扱う
package request

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/inari111/hcq/internal/plain"
)

// 依頼の状態
const (
	StateWorking = "working" // 司令塔か子が動いている
	StateWaiting = "waiting" // ユーザーの判断・作業待ち
	StateDone    = "done"
	StateDropped = "dropped"
)

// States は使える状態を返す
func States() []string { return []string{StateWorking, StateWaiting, StateDone, StateDropped} }

var (
	ErrNotFound = errors.New("依頼が無い")
	idPattern   = regexp.MustCompile(`^\d{8}-\d{4}-\d{2,3}$`)
	newlines    = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")
)

// Note は依頼に足したメモ
type Note struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// Request は 1 つの依頼。<dir>/<id>.json に置く
type Request struct {
	ID      string `json:"id"`
	Org     string `json:"org"`
	Title   string `json:"title"`
	Summary string `json:"summary,omitempty"`
	State   string `json:"state"`
	Plan    string `json:"plan,omitempty"` // プランの md の絶対パス
	// Items は紐づいたキューの項目の id（hcq req link）。item.json には書かない
	Items []string `json:"items,omitempty"`
	// LinkedChildren は紐づけた子（hcq req child）。Rex で動く org の worker だけ。hc で動く org の子は、hc のラベル hcq.req で紐づく。
	// 欄の名前を children にしないのは、画面に出す依頼（overview.RequestView）の children（Rex や hc から読んだ子）に隠れるため
	LinkedChildren []LinkedChild `json:"linked_children,omitempty"`
	Notes          []Note        `json:"notes,omitempty"`
	CreatedAt      time.Time     `json:"created_at"`
	UpdatedAt      time.Time     `json:"updated_at"`
	// Delivery はユーザーが閉じたこと（Close）を司令塔に知らせた結果。閉じていなければ nil
	Delivery *Delivery `json:"delivery,omitempty"`
}

// LinkedChild は依頼に紐づけた子 1 つ（hcq req child）。Rex のタブ 1 つに当たる
type LinkedChild struct {
	Name      string    `json:"name"`       // タブの名前（<org>-<作業>。Claude Code の --name と同じ）
	Block     string    `json:"block"`      // Rex の block ID（block:<uuid>）。子を見分けるのはこれ
	StartedAt time.Time `json:"started_at"` // 起動した時刻（hcq req child を呼んだ時刻。agent-run --req は起動の直後に呼ぶ）
}

// Active は done / dropped でないかを返す
func (r Request) Active() bool { return r.State != StateDone && r.State != StateDropped }

// Store は 1 つの org の requests ディレクトリを扱う
//
//	<dir>/<id>.json     依頼
//	<dir>/.<id>.lock    依頼を書き換えるときのロック
type Store struct {
	Dir string
	Org string
	// Rex は、org が Rex で動くか（queue.Registry.Rex）。閉じた知らせを hc send で送らず、待ち受けに任せる
	Rex bool
	Now func() time.Time
}

// Open は requests ディレクトリの Store を返す。ディレクトリが無ければエラーにする（作らない）
func Open(dir, org string) (*Store, error) {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return nil, fmt.Errorf("%s が無い。使い始めるならこのディレクトリを作る", dir)
	}
	return &Store{Dir: dir, Org: org, Now: time.Now}, nil
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// AddInput は依頼を作るときの中身
type AddInput struct {
	Title   string
	Summary string
	Plan    string
}

// Add は依頼を作る。id は <日付>-<時分>-<連番>。状態は working から始める
func (s *Store) Add(in AddInput) (Request, error) {
	title := strings.TrimSpace(newlines.Replace(in.Title))
	if title == "" {
		return Request{}, errors.New("title が空")
	}
	if err := checkText(title, in.Summary); err != nil {
		return Request{}, err
	}
	plan, err := absPlan(in.Plan)
	if err != nil {
		return Request{}, err
	}
	if _, err := os.Stat(s.Dir); err != nil {
		return Request{}, err
	}
	now := s.now()
	r := Request{
		Org: s.Org, Title: title, Summary: in.Summary, State: StateWorking, Plan: plan,
		CreatedAt: now, UpdatedAt: now,
	}
	for n := 1; n <= 999; n++ {
		r.ID = fmt.Sprintf("%s-%02d", now.Format("20060102-1504"), n)
		err := s.create(r)
		if err == nil {
			return r, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return Request{}, err
		}
	}
	return Request{}, errors.New("id を決められない（同じ分に 999 件ある）")
}

// create は一時ファイルに書いてから link で置く。同じ id があれば os.ErrExist を返し、上書きしない
func (s *Store) create(r Request) error {
	tmp, err := s.writeTemp(r)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	return os.Link(tmp, s.path(r.ID))
}

func (s *Store) path(id string) string { return filepath.Join(s.Dir, id+".json") }

// Get は依頼を 1 件読む
func (s *Store) Get(id string) (Request, error) {
	if !idPattern.MatchString(id) {
		return Request{}, fmt.Errorf("id %q は使えない", id)
	}
	return s.read(s.path(id))
}

func (s *Store) read(path string) (Request, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Request{}, ErrNotFound
	}
	if err != nil {
		return Request{}, err
	}
	var r Request
	if err := json.Unmarshal(b, &r); err != nil {
		return Request{}, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	if s.Org != "" {
		r.Org = s.Org
	}
	if d := r.Delivery; d != nil {
		*d = d.with(d.core().Settle(s.Rex, s.now()))
	}
	return r, nil
}

// List は依頼を作った順に返す。all が false なら done / dropped を除く
func (s *Store) List(all bool) ([]Request, error) {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil, err
	}
	var out []Request
	for _, e := range entries {
		name := e.Name()
		id, ok := strings.CutSuffix(name, ".json")
		if !ok || !idPattern.MatchString(id) {
			continue
		}
		r, err := s.read(filepath.Join(s.Dir, name))
		if errors.Is(err, ErrNotFound) {
			continue // 読む間に消えた
		}
		if err != nil {
			return nil, err
		}
		if all || r.Active() {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// checkText は、受け取った題と要約に制御文字が無いかを確かめる。題は司令塔に届く 1 行の文に入る
func checkText(title, summary string) error {
	return errors.Join(plain.CheckLine("題（--title）", title), plain.CheckBlock("要約（--summary）", summary))
}

// SetInput は依頼を変えるときの中身。空のものは変えない
type SetInput struct {
	State   string
	Note    string
	Plan    string
	Title   string
	Summary string
}

func (in SetInput) empty() bool { return in == SetInput{} }

// Set は依頼を変える。メモは足す
func (s *Store) Set(id string, in SetInput) (Request, error) {
	if in.empty() {
		return Request{}, errors.New("変えるものが無い（--state / --note / --plan / --title / --summary）")
	}
	if in.State != "" && !slices.Contains(States(), in.State) {
		return Request{}, fmt.Errorf("状態 %q は無い（%s）", in.State, strings.Join(States(), " / "))
	}
	plan, err := absPlan(in.Plan)
	if err != nil {
		return Request{}, err
	}
	title := strings.TrimSpace(newlines.Replace(in.Title))
	if in.Title != "" && title == "" {
		return Request{}, errors.New("title が空")
	}
	if err := checkText(title, in.Summary); err != nil {
		return Request{}, err
	}
	return s.update(id, func(r *Request) error {
		now := s.now()
		if in.State != "" {
			r.State = in.State
		}
		if plan != "" {
			r.Plan = plan
		}
		if title != "" {
			r.Title = title
		}
		if in.Summary != "" {
			r.Summary = in.Summary
		}
		if strings.TrimSpace(in.Note) != "" {
			r.Notes = append(r.Notes, Note{At: now, Text: strings.TrimSpace(in.Note)})
		}
		r.UpdatedAt = now
		return nil
	})
}

// LinkItem はキューの項目の id を依頼に紐づける。紐づけ済みなら何もしない
func (s *Store) LinkItem(id, itemID string) (Request, error) {
	if itemID == "" {
		return Request{}, errors.New("項目の id が空")
	}
	return s.update(id, func(r *Request) error {
		if !slices.Contains(r.Items, itemID) {
			r.Items = append(r.Items, itemID)
			r.UpdatedAt = s.now()
		}
		return nil
	})
}

// update は依頼ごとのロックを取ってから読み、fn で変えて書き戻す
func (s *Store) update(id string, fn func(*Request) error) (Request, error) {
	if !idPattern.MatchString(id) {
		return Request{}, fmt.Errorf("id %q は使えない", id)
	}
	if _, err := os.Stat(s.path(id)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Request{}, ErrNotFound
		}
		return Request{}, err
	}
	unlock, err := lockFile(filepath.Join(s.Dir, "."+id+".lock"))
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	r, err := s.read(s.path(id))
	if err != nil {
		return Request{}, err
	}
	if err := fn(&r); err != nil {
		return Request{}, err
	}
	tmp, err := s.writeTemp(r)
	if err != nil {
		return Request{}, err
	}
	if err := os.Rename(tmp, s.path(id)); err != nil {
		os.Remove(tmp)
		return Request{}, err
	}
	return r, nil
}

// writeTemp は依頼を requests ディレクトリの一時ファイルに書き、そのパスを返す
func (s *Store) writeTemp(r Request) (string, error) {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(s.Dir, ".tmp-*")
	if err != nil {
		return "", err
	}
	name := tmp.Name()
	_, err = tmp.Write(append(b, '\n'))
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, 0o600)
	}
	if err != nil {
		os.Remove(name)
		return "", err
	}
	return name, nil
}

// lockFile は queue の同名の関数と同じ作り（flock）
func lockFile(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

func absPlan(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	return filepath.Abs(p)
}
