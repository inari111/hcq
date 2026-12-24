package queue

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/inari111/hcq/internal/plain"
)

var (
	ErrNotFound        = errors.New("項目が無い")
	ErrAlreadyAnswered = errors.New("回答済み")
	ErrNotRecorded     = errors.New("回答は書いたが、回答の記録（decisions.jsonl）に足せない")
	ErrChanged         = errors.New("見ていた後に AI が項目を直した。読み直したので、中身を確かめてから回答する")
)

// Store は 1 つのキューのディレクトリを扱う
//
//	<dir>/<id>/item.json   項目
//	<dir>/<id>/body.md     本文
//	<dir>/<id>/evidence/   証跡
//	<dir>/<id>/.lock       項目を書き換えるときのロック
//	<dir>/decisions.jsonl  回答の記録
type Store struct {
	Dir string
	Org string // 表示と項目の Org に使う名前。空でもよい
	Ref string // CLI でこのキューを指す引数（--org acme など）。配達文に書く
	// Rex は、org が Rex で動くか（Registry.Rex）。届けの状態の読み方（Delivery.Settle）と、画面に出す区分が変わる
	Rex bool
	Now func() time.Time
}

func NewStore(dir string) *Store {
	return &Store{Dir: dir, Now: time.Now}
}

type AddInput struct {
	Type            string
	Priority        string
	Area            string
	From            string
	Title           string
	Summary         string
	Body            string
	Options         []Option
	BrainPrediction *BrainPrediction
	EvidenceFiles   []string // コピー元のパス
	Links           []string
	Copy            string
}

func (in AddInput) validate() error {
	if _, ok := actionsByType[in.Type]; !ok {
		return fmt.Errorf("種類 %q は無い（%v）", in.Type, Types())
	}
	if !slices.Contains(priorities, in.Priority) {
		return fmt.Errorf("優先度 %q は無い（%v）", in.Priority, priorities)
	}
	if !areaPattern.MatchString(in.Area) {
		return fmt.Errorf("area %q は a-z 0-9 - の 32 文字以内にする", in.Area)
	}
	if strings.TrimSpace(in.Title) == "" {
		return errors.New("title が空")
	}
	if err := errors.Join(plain.CheckLine("見出し（--title）", in.Title), plain.CheckLine("from（--from）", in.From),
		plain.CheckBlock("要約（--summary）", in.Summary), plain.CheckBlock("本文（--body）", in.Body), plain.CheckBlock("コピーする文案（--copy）", in.Copy)); err != nil {
		return err
	}
	if err := checkOptionText(in.Options); err != nil {
		return err
	}
	return validateOptions(in.Type, in.Options)
}

func validateOptions(itemType string, opts []Option) error {
	if itemType == "decision" && len(opts) < 2 {
		return errors.New("decision には選択肢を 2 つ以上付ける")
	}
	seen := map[string]bool{}
	for _, o := range opts {
		if o.Key == "" || seen[o.Key] {
			return fmt.Errorf("選択肢のキー %q が空か重複している", o.Key)
		}
		seen[o.Key] = true
	}
	if len(opts) > 9 {
		return errors.New("選択肢は 9 個まで（キー 1〜9 で選ぶため）")
	}
	return nil
}

// checkOptionText は、新しく受け取った選択肢の文を確かめる。
// 選択肢の説明は司令塔に届く 1 行の文に入るので、改行も断る
func checkOptionText(opts []Option) error {
	for _, o := range opts {
		if err := plain.CheckLine("選択肢のキー（--option）", o.Key); err != nil {
			return err
		}
		if err := plain.CheckLine("選択肢 "+o.Key+" の説明（--option）", o.Label); err != nil {
			return err
		}
	}
	return nil
}

var newlines = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")

// Add は項目を作る。id はディレクトリの作成で一意にする
func (s *Store) Add(in AddInput) (Item, error) {
	// title は一覧で 1 行に出すので、改行は空白にする
	in.Title = strings.TrimSpace(newlines.Replace(in.Title))
	if err := in.validate(); err != nil {
		return Item{}, err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return Item{}, err
	}
	now := s.Now()
	var id, dir string
	for n := 1; ; n++ {
		id = fmt.Sprintf("%s-%s-%02d", now.Format("20060102-1504"), in.Area, n)
		dir = filepath.Join(s.Dir, id)
		err := os.Mkdir(dir, 0o700)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) || n >= 999 {
			return Item{}, err
		}
	}
	it := Item{
		ID: id, Org: s.Org, Type: in.Type, Priority: in.Priority, Area: in.Area, From: in.From,
		Title: in.Title, Summary: in.Summary, Options: in.Options, BrainPrediction: in.BrainPrediction,
		Links: in.Links, Copy: in.Copy, CreatedAt: now, Status: StatusOpen,
	}
	if len(in.EvidenceFiles) > 0 {
		names, err := copyEvidence(filepath.Join(dir, "evidence"), in.EvidenceFiles, nil)
		if err != nil {
			os.RemoveAll(dir)
			return Item{}, err
		}
		it.Evidence = names
	}
	if err := writeFileAtomic(filepath.Join(dir, "body.md"), []byte(in.Body)); err != nil {
		os.RemoveAll(dir)
		return Item{}, err
	}
	// item.json は最後に書く。List は item.json の無いディレクトリを読み飛ばすので、作りかけの項目は見えない
	if err := s.write(it); err != nil {
		os.RemoveAll(dir)
		return Item{}, err
	}
	return it, nil
}

// copyEvidence は証跡をコピーし、付けた名前を返す。existing は既にある名前で、重ならないようにする
func copyEvidence(dst string, srcs []string, existing []string) ([]string, error) {
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return nil, err
	}
	var names []string
	for _, src := range srcs {
		base := filepath.Base(src)
		name := base
		ext := filepath.Ext(base)
		for n := 2; slices.Contains(names, name) || slices.Contains(existing, name); n++ {
			name = fmt.Sprintf("%s-%d%s", strings.TrimSuffix(base, ext), n, ext)
		}
		if !safeName.MatchString(name) {
			return nil, fmt.Errorf("証跡のファイル名 %q は使えない（英数字と . _ - だけにする）", base)
		}
		if err := copyFile(src, filepath.Join(dst, name)); err != nil {
			return nil, fmt.Errorf("証跡 %s: %w", src, err)
		}
		names = append(names, name)
	}
	return names, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("通常のファイルではない")
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func (s *Store) itemDir(id string) (string, error) {
	if !validID(id) {
		return "", fmt.Errorf("id %q は使えない", id)
	}
	return filepath.Join(s.Dir, id), nil
}

// Get は項目と本文を返す
func (s *Store) Get(id string) (Item, string, error) {
	it, err := s.read(id)
	if err != nil {
		return Item{}, "", err
	}
	// 同じ id を s.read が確かめたので失敗しない
	dir, _ := s.itemDir(id)
	body, err := os.ReadFile(filepath.Join(dir, "body.md"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Item{}, "", err
	}
	return it, string(body), nil
}

// EvidencePath は証跡ファイルの絶対パスを返す。項目に登録された名前だけ受け付ける
func (s *Store) EvidencePath(it Item, name string) (string, error) {
	if !slices.Contains(it.Evidence, name) {
		return "", ErrNotFound
	}
	dir, err := s.itemDir(it.ID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "evidence", name), nil
}

type Filter struct {
	All    bool   // 回答済み・後回しも含める
	From   string // 送り元で絞る
	Status string // 状態で絞る（All より優先）
	Turn   string // open の項目をボールの位置（user / agent）で絞る
	// Stuck は、Rex で動く org の回答済みの項目のうち、届けが進んでいないと分かったもの（Item.Stuck）を含める（画面が使う）。
	// Rex で動く org では、回答が届かなかったことが、回答した何分もあとに決まる。
	// そのときに項目が一覧から消えたままだと、届かなかったことに気づけない
	Stuck bool
}

// List は項目を優先度、作成日時の順に返す
func (s *Store) List(f Filter) ([]Item, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	now := s.Now()
	var items []Item
	for _, e := range entries {
		if !e.IsDir() || !validID(e.Name()) {
			continue
		}
		it, err := s.read(e.Name())
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if f.From != "" && it.From != f.From {
			continue
		}
		switch {
		case f.Status != "":
			if it.Status != f.Status {
				continue
			}
		// Turn で絞るのは、司令塔が拾い漏れを確かめるとき。後回しはユーザーが隠しただけなので除かない。
		// open でない項目は Turn が空なので、下の Turn の比べで除かれる
		case !f.All && f.Turn == "":
			stuck := f.Stuck && s.Rex && it.Status == StatusAnswered && it.Stuck(now)
			if (it.Status != StatusOpen && !stuck) || it.Snoozed(now) {
				continue
			}
		}
		if f.Turn != "" && it.Turn != f.Turn {
			continue
		}
		items = append(items, it)
	}
	sortItems(items)
	return items, nil
}

// sortItems はユーザーの番を先に、AI の番を後にし、その中を優先度、作成日時、org、id の順に並べる
func sortItems(items []Item) {
	slices.SortStableFunc(items, func(a, b Item) int {
		if d := turnRank(a) - turnRank(b); d != 0 {
			return d
		}
		if d := priorityRank(a.Priority) - priorityRank(b.Priority); d != 0 {
			return d
		}
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		if c := strings.Compare(a.Org, b.Org); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
}

func turnRank(it Item) int {
	if it.Turn == TurnAgent {
		return 1
	}
	return 0
}

// Answer は未回答の項目にだけ回答を書き、回答の記録に 1 行足す。記録は item.json を書いた後に足す。
// 先に足すと、item.json を書けなかったときに、通らなかった回答が記録に残る。
// 記録に足せなかったときは、回答は書けているので項目を返し、ErrNotRecorded を包んだエラーも返す
func (s *Store) Answer(id string, a Answer) (Item, error) {
	var out Item
	err := s.update(id, func(it *Item) error {
		if it.Status != StatusOpen {
			return ErrAlreadyAnswered
		}
		if err := it.validateAnswer(a); err != nil {
			return err
		}
		a.At = s.Now()
		it.Answer = &a
		it.Status = StatusAnswered
		it.Turn = ""
		it.SnoozeUntil = nil
		state := DeliveryPending
		if it.From == "" {
			state = DeliveryNoTarget
		}
		it.Delivery = &Delivery{State: state, At: a.At}
		it.Notice = it.DeliveryNotice(s.Rex)
		out = *it
		return nil
	})
	if err != nil {
		return Item{}, err
	}
	if err := s.appendDecision(out); err != nil {
		return out, fmt.Errorf("%w: %w", ErrNotRecorded, err)
	}
	return out, nil
}

// errSuperseded は、送っている間にほかの回答や打ち返しが配達を書き換えたことを表す
var errSuperseded = errors.New("配達が新しくなった")

// SetDelivery は配達の結果を書く。sentAt は送った配達の At。送っている間にほかの回答や打ち返しが
// 配達を書き換えていたら、書かずに今の項目を返す。書くと、新しい配達の結果を古い送信の結果で上書きする
func (s *Store) SetDelivery(id string, sentAt time.Time, sendErr error) (Item, error) {
	var out Item
	err := s.update(id, func(it *Item) error {
		if it.Delivery == nil || !it.Delivery.At.Equal(sentAt) {
			out = *it
			return errSuperseded
		}
		d := Delivery{State: DeliveryDelivered, At: s.Now()}
		if it.Delivery != nil {
			d.Attempts = it.Delivery.Attempts
		}
		d.Attempts++
		if sendErr != nil {
			d.State = DeliveryUndelivered
			d.Error = sendErr.Error()
		}
		it.Delivery = &d
		it.Notice = it.DeliveryNotice(s.Rex)
		out = *it
		return nil
	})
	if errors.Is(err, errSuperseded) {
		return out, nil
	}
	return out, err
}

// errUnchanged は、項目を読んだが、書き換えるものが無かったことを表す
var errUnchanged = errors.New("変えるものが無い")

// Announce は、to 宛ての待ち受けが項目を知らせる番かを、項目のロックの中で読み直して決め、決めたことを書く。
// 見回りで読んだ項目から決めずに読み直すのは、その間に付いた新しいコメント（新しい pending）や、
// 司令塔が読んだこと（delivered）を、古い判断で上書きしないため。
//
//   - StepAnnounce: announced を書いた。呼んだ側は、返した項目から文を作って司令塔に知らせる
//   - StepGiveUp: undelivered を書いた
//   - StepWait: 何も書いていない
func (s *Store) Announce(id, to string, p AnnouncePolicy) (Item, Step, error) {
	var out Item
	step := StepWait
	err := s.update(id, func(it *Item) error {
		out = *it
		if !it.Announceable(to, s.Rex) {
			return errUnchanged
		}
		now := s.Now()
		var d Delivery
		switch step = p.Next(*it.Delivery, now); step {
		case StepAnnounce:
			d = it.Delivery.Announce(now)
		case StepGiveUp:
			d = it.Delivery.GiveUp(now)
		default:
			return errUnchanged
		}
		it.Delivery = &d
		it.Notice = it.DeliveryNotice(s.Rex)
		out = *it
		return nil
	})
	if errors.Is(err, errUnchanged) {
		return out, StepWait, nil
	}
	if err != nil {
		return Item{}, StepWait, err
	}
	return out, step, nil
}

// MarkRead は、reader（司令塔の名前）が項目を読んだことを書き、読んだ時点の項目を返す。
// delivered にするのは、reader が項目の届けを受け取る相手（Item.DeliversTo）で、まだ読まれていない届けがあるときだけ。
// 待ち受けが知らせる条件（Announceable）と揃えて、知らせたのに読んだことにできない項目を作らない
func (s *Store) MarkRead(id, reader string) (Item, error) {
	var out Item
	err := s.update(id, func(it *Item) error {
		out = *it
		if it.Delivery == nil || !it.DeliversTo(reader, s.Rex) {
			return errUnchanged
		}
		d, ok := it.Delivery.Read(s.Now())
		if !ok {
			return errUnchanged
		}
		it.Delivery = &d
		it.Notice = it.DeliveryNotice(s.Rex)
		out = *it
		return nil
	})
	if errors.Is(err, errUnchanged) {
		return out, nil
	}
	return out, err
}

// Requeue は、届かなかった項目を、待ち受けがもう一度知らせるように pending に戻す（Rex で動く org の送り直し）。
// 届かなかった項目でなければ、何も書かずに今の項目を返す
func (s *Store) Requeue(id string) (Item, error) {
	var out Item
	err := s.update(id, func(it *Item) error {
		out = *it
		if it.Delivery == nil {
			return errUnchanged
		}
		d, ok := it.Delivery.Requeue(s.Now())
		if !ok {
			return errUnchanged
		}
		it.Delivery = &d
		it.Notice = it.DeliveryNotice(s.Rex)
		out = *it
		return nil
	})
	if errors.Is(err, errUnchanged) {
		return out, nil
	}
	return out, err
}

// Snooze は until まで一覧から隠す
func (s *Store) Snooze(id string, until time.Time) (Item, error) {
	var out Item
	err := s.update(id, func(it *Item) error {
		if it.Status != StatusOpen {
			return ErrAlreadyAnswered
		}
		it.SnoozeUntil = &until
		out = *it
		return nil
	})
	return out, err
}

// ToggleBrain は「brain に覚えさせる」印を切り替える
func (s *Store) ToggleBrain(id string) (Item, error) {
	var out Item
	err := s.update(id, func(it *Item) error {
		it.Brain = !it.Brain
		out = *it
		return nil
	})
	return out, err
}

// Close はリードが回答を処理し終えたことを書く
func (s *Store) Close(id string) (Item, error) {
	var out Item
	err := s.update(id, func(it *Item) error {
		if it.Status == StatusOpen {
			return errors.New("まだ回答されていない")
		}
		it.Status = StatusClosed
		it.Turn = ""
		out = *it
		return nil
	})
	return out, err
}

// update は項目ごとのロックを取ってから読み、fn で変えて書き戻す
func (s *Store) update(id string, fn func(*Item) error) error {
	return s.updateThen(id, fn, nil)
}

// updateThen は update と同じく書き戻し、その後にロックを持ったまま then を呼ぶ（nil なら呼ばない）。
// やり取りの追記は then で、item.json の後にする。先に追記すると、item.json を書けなかったときに、
// 配達の印の無い打ち返しや、直っていない項目への「直した」がやり取りにだけ残る
func (s *Store) updateThen(id string, fn func(*Item) error, then func() error) error {
	dir, err := s.itemDir(id)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, "item.json")); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrNotFound
		}
		return err
	}
	unlock, err := lockFile(filepath.Join(dir, ".lock"))
	if err != nil {
		return err
	}
	defer unlock()
	it, err := s.read(id)
	if err != nil {
		return err
	}
	if err := fn(&it); err != nil {
		return err
	}
	if err := s.write(it); err != nil {
		return err
	}
	if then == nil {
		return nil
	}
	return then()
}

func (s *Store) read(id string) (Item, error) {
	dir, err := s.itemDir(id)
	if err != nil {
		return Item{}, err
	}
	b, err := os.ReadFile(filepath.Join(dir, "item.json"))
	if errors.Is(err, os.ErrNotExist) {
		return Item{}, ErrNotFound
	}
	if err != nil {
		return Item{}, err
	}
	var it Item
	if err := json.Unmarshal(b, &it); err != nil {
		return Item{}, fmt.Errorf("%s/item.json: %w", id, err)
	}
	if s.Org != "" {
		it.Org = s.Org
	}
	if it.Delivery != nil {
		d := it.Delivery.Settle(s.Rex, s.Now())
		it.Delivery = &d
	}
	th, err := s.readThread(id)
	if err != nil {
		return Item{}, err
	}
	it.Thread, it.Turn = th, turnOf(it.Status, th)
	it.Notice = it.DeliveryNotice(s.Rex)
	return it, nil
}

func (s *Store) write(it Item) error {
	// やり取りとボールは thread.jsonl にある。画面に出す区分は読むたびに作る。どれも item.json には書かない
	it.Thread, it.Turn, it.Notice = nil, "", ""
	b, err := json.MarshalIndent(it, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(s.Dir, it.ID, "item.json"), append(b, '\n'))
}

func (s *Store) appendDecision(it Item) error {
	rec := struct {
		ID              string           `json:"id"`
		Org             string           `json:"org,omitempty"`
		Type            string           `json:"type"`
		Area            string           `json:"area"`
		From            string           `json:"from"`
		Title           string           `json:"title"`
		Recommended     string           `json:"recommended,omitempty"`
		BrainPrediction *BrainPrediction `json:"brain_prediction,omitempty"`
		Answer          *Answer          `json:"answer"`
	}{ID: it.ID, Org: it.Org, Type: it.Type, Area: it.Area, From: it.From, Title: it.Title, BrainPrediction: it.BrainPrediction, Answer: it.Answer}
	for _, o := range it.Options {
		if o.Recommended {
			rec.Recommended = o.Key
		}
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	path := filepath.Join(s.Dir, "decisions.jsonl")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	_, err = f.Write(append(b, '\n'))
	return err
}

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

// TryLock は path のロックを、待たずに取る。ほかのプロセスが持っていれば ok は false。
// ロックは flock なので、持っているプロセスが終わると OS が外す（異常終了しても残らない）
func TryLock(path string) (unlock func(), ok bool, err error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, true, nil
}

// writeFileAtomic は一時ファイルに書いてから rename で置き換える
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
