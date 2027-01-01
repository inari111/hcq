package queue

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/inari111/hcq/internal/plain"
)

// やり取りの発言の主
const (
	RoleUser  = "user"  // ユーザーが AI に返したコメント
	RoleAgent = "agent" // AI（依頼元）の返事
)

// ボールの位置。open の項目だけに付く
const (
	TurnUser  = "user"  // ユーザーの番（回答か打ち返しを待っている）
	TurnAgent = "agent" // AI の番（打ち返しへの返事を待っている）
)

// ThreadEntry はやり取りの 1 発言
type ThreadEntry struct {
	Role    string    `json:"role"`
	Text    string    `json:"text"`
	Via     string    `json:"via,omitempty"`     // user の発言: tui / web / cli
	From    string    `json:"from,omitempty"`    // agent の発言: 返事をした terminal 名
	Changed []string  `json:"changed,omitempty"` // agent の発言: 一緒に直した項目（summary / options など）
	At      time.Time `json:"at"`
}

// threadFile はやり取りを 1 行 1 発言で追記するファイル。
// item.json とは分けて置く。古いバイナリは item.json を構造体で読んで丸ごと書き戻すので、
// item.json に足したフィールドは消されるが、別のファイルなら触られない
const threadFile = "thread.jsonl"

// turnOf はやり取りからボールの位置を導く。最後の発言が user なら AI の番、それ以外はユーザーの番
func turnOf(status string, th []ThreadEntry) string {
	if status != StatusOpen {
		return ""
	}
	if n := len(th); n > 0 && th[n-1].Role == RoleUser {
		return TurnAgent
	}
	return TurnUser
}

func (s *Store) readThread(id string) ([]ThreadEntry, error) {
	dir, err := s.itemDir(id)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(dir, threadFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var th []ThreadEntry
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 64*1024), 16<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		// 読めない行は、追記の途中で落ちて切れた行。その発言は書き終わっていないので飛ばす。
		// エラーにすると、この項目のある一覧（org と all）が全部読めなくなる
		var e ThreadEntry
		if err := json.Unmarshal(line, &e); err != nil {
			continue
		}
		th = append(th, e)
	}
	return th, sc.Err()
}

// appendThread は 1 発言を追記する。呼ぶ側は項目のロックを持っていること
func (s *Store) appendThread(id string, e ThreadEntry) error {
	dir, err := s.itemDir(id)
	if err != nil {
		return err
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, threadFile), os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	// 前の追記が途中で切れて改行で終わっていなければ、改行を足してから書く。
	// 続けて書くと、この発言も切れた行と同じ行に入り、一緒に読めなくなる
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	if n := st.Size(); n > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, n-1); err != nil {
			f.Close()
			return err
		}
		if last[0] != '\n' {
			b = append([]byte{'\n'}, b...)
		}
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Reply はユーザーのコメントを AI に返す。項目は open のまま、ボールは AI に移る。
// 配達の状態は item.json の delivery に書く（古いバイナリもこのフィールドは消さない）
func (s *Store) Reply(id, comment, via string) (Item, error) {
	comment = strings.TrimSpace(comment)
	if comment == "" {
		return Item{}, errors.New("AI に返すコメントが空")
	}
	var out Item
	var e ThreadEntry
	err := s.updateThen(id, func(it *Item) error {
		if it.Status != StatusOpen {
			return ErrAlreadyAnswered
		}
		e = ThreadEntry{Role: RoleUser, Text: comment, Via: via, At: s.Now()}
		it.Thread = append(it.Thread, e)
		it.Turn = TurnAgent
		it.SnoozeUntil = nil
		state := DeliveryPending
		if it.From == "" {
			state = DeliveryNoTarget
		}
		it.Delivery = &Delivery{State: state, At: e.At}
		it.Notice = it.DeliveryNotice(s.Rex)
		out = *it
		return nil
	}, func() error { return s.appendThread(id, e) })
	return out, err
}

// ReplyInput は AI の返事。ポインタと nil のスライスは「変えない」を表す
type ReplyInput struct {
	Message       string
	From          string
	Summary       *string
	Options       []Option // 指定したら全部を差し替える
	Recommend     string   // 推奨する選択肢の KEY。Options が無ければ今の選択肢の推奨だけを変える
	Body          *string
	EvidenceFiles []string // 足す
	Links         []string // 指定したら全部を差し替える
}

// checkText は、受け取った文に制御文字が無いかを確かめる。
// 今の項目の選択肢は確かめない。確かめると、確かめが無かったころの項目に返事ができなくなる
func (in ReplyInput) checkText() error {
	errs := []error{plain.CheckBlock("返事（--message）", in.Message), plain.CheckLine("from（--from）", in.From), checkOptionText(in.Options)}
	if in.Summary != nil {
		errs = append(errs, plain.CheckBlock("要約（--summary）", *in.Summary))
	}
	if in.Body != nil {
		errs = append(errs, plain.CheckBlock("本文（--body）", *in.Body))
	}
	return errors.Join(errs...)
}

// AgentReply は AI の返事を足し、必要なら項目を直す。ボールはユーザーに戻る
func (s *Store) AgentReply(id string, in ReplyInput) (Item, error) {
	in.Message = strings.TrimSpace(in.Message)
	if in.Message == "" {
		return Item{}, errors.New("返事（--message）が空")
	}
	if err := in.checkText(); err != nil {
		return Item{}, err
	}
	var out Item
	var e ThreadEntry
	err := s.updateThen(id, func(it *Item) error {
		if it.Status != StatusOpen {
			return fmt.Errorf("%w（状態: %s）。hcq get で回答を読む", ErrAlreadyAnswered, it.Status)
		}
		var changed []string
		if in.Summary != nil {
			it.Summary = *in.Summary
			changed = append(changed, "summary")
		}
		opts := it.Options
		if in.Options != nil {
			opts = slices.Clone(in.Options)
			changed = append(changed, "options")
		}
		if in.Recommend != "" || in.Options != nil {
			if in.Recommend != "" && !slices.ContainsFunc(opts, func(o Option) bool { return o.Key == in.Recommend }) {
				return fmt.Errorf("--recommend %q が選択肢に無い", in.Recommend)
			}
			opts = slices.Clone(opts)
			for i := range opts {
				opts[i].Recommended = opts[i].Key == in.Recommend
			}
			if in.Options == nil {
				changed = append(changed, "recommend")
			}
		}
		if err := validateOptions(it.Type, opts); err != nil {
			return err
		}
		it.Options = opts
		if in.Links != nil {
			it.Links = in.Links
			changed = append(changed, "links")
		}
		dir, err := s.itemDir(id)
		if err != nil {
			return err
		}
		if len(in.EvidenceFiles) > 0 {
			names, err := copyEvidence(filepath.Join(dir, "evidence"), in.EvidenceFiles, it.Evidence)
			if err != nil {
				return err
			}
			it.Evidence = append(it.Evidence, names...)
			changed = append(changed, "evidence")
		}
		if in.Body != nil {
			if err := writeFileAtomic(filepath.Join(dir, "body.md"), []byte(*in.Body)); err != nil {
				return err
			}
			changed = append(changed, "body")
		}
		e = ThreadEntry{Role: RoleAgent, Text: in.Message, From: in.From, Changed: changed, At: s.Now()}
		it.Thread = append(it.Thread, e)
		it.Turn = TurnUser
		// ユーザーの番に戻ったので、後回しを解いて一覧に出す
		it.SnoozeUntil = nil
		// 返事が来たので、打ち返しは届いている
		it.Delivery = nil
		out = *it
		return nil
	}, func() error { return s.appendThread(id, e) })
	return out, err
}

var changedNames = map[string]string{
	"summary": "要約", "options": "選択肢", "recommend": "推奨", "body": "本文", "evidence": "証跡", "links": "リンク",
}

// ChangedLabel は AI の返事で直した項目を日本語でつなぐ
func ChangedLabel(changed []string) string {
	var out []string
	for _, c := range changed {
		if n, ok := changedNames[c]; ok {
			out = append(out, n)
		} else {
			out = append(out, c)
		}
	}
	return strings.Join(out, "・")
}
