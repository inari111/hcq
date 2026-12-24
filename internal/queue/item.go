// Package queue はキュー項目をファイルで読み書きする
package queue

import (
	"fmt"
	"regexp"
	"slices"
	"time"
)

// 項目の状態
const (
	StatusOpen     = "open"     // 未回答
	StatusAnswered = "answered" // 回答済み。リードがまだ処理していない
	StatusClosed   = "closed"   // リードが処理した
)

// 配達の状態。Rex で動く org では、この 4 つに DeliveryAnnounced（delivery.go）が加わる
const (
	DeliveryPending     = "pending"
	DeliveryDelivered   = "delivered"
	DeliveryUndelivered = "undelivered"
	DeliveryNoTarget    = "no-target" // from が空で送り先が無い
)

// SendTimeout は hc send 1 回を待つ時間。過ぎたら送るのをやめて undelivered を書く
const SendTimeout = 30 * time.Second

// PendingLimit を過ぎても pending の配達は、送っていたプロセスが結果を書く前に終わったもの（ctrl+c や kill）。
// 時間切れでも結果は書くので、SendTimeout より長く待てば、まだ送っている最中のものと取り違えない
const PendingLimit = 2 * SendTimeout

// AbandonedError は、送っている途中で終わった配達に付ける理由
const AbandonedError = "送っている途中で hcq が終わった"

// Abandoned は、送っている途中でプロセスが終わり pending のまま残った配達かを返す。
// 読むときに undelivered に直さないと、送り直しの対象にも未配達の印にもならず、届かないまま残る
func Abandoned(state string, at, now time.Time) bool {
	return state == DeliveryPending && now.Sub(at) > PendingLimit
}

type Option struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Recommended bool   `json:"recommended,omitempty"`
}

type BrainPrediction struct {
	Choice string `json:"choice"`
	Why    string `json:"why,omitempty"`
}

type Answer struct {
	Action  string    `json:"action"`
	Choice  string    `json:"choice,omitempty"`
	Comment string    `json:"comment,omitempty"`
	Via     string    `json:"via,omitempty"` // tui / web / cli / cli-agent（ViaAgent）
	At      time.Time `json:"at"`
	// Seen は、回答した人が見ていた詳細のやり取りの件数。AI は項目を直すとき必ずやり取りに 1 件足すので、
	// 件数が今と違えば、見ていない中身に回答しようとしている。nil なら確かめない。記録には書かない
	Seen *int `json:"-"`
}

// ViaAgent は、エージェントの環境で実行された hcq answer の Via。
// 新しい欄を足さずに Via の値で表すのは、古いバイナリが item.json を書き戻すときに、知らない欄を消すため
const ViaAgent = "cli-agent"

// ByAgent は、エージェントが記録した回答かを返す
func (a Answer) ByAgent() bool { return a.Via == ViaAgent }

type Delivery struct {
	State    string    `json:"state"`
	Error    string    `json:"error,omitempty"`
	Attempts int       `json:"attempts"`
	At       time.Time `json:"at"`
}

type Item struct {
	ID              string           `json:"id"`
	Org             string           `json:"org,omitempty"` // 読み込んだキューの org。読むたびに Store.Org で上書きする
	Type            string           `json:"type"`
	Priority        string           `json:"priority"`
	Area            string           `json:"area"`
	From            string           `json:"from"`
	Title           string           `json:"title"`
	Summary         string           `json:"summary,omitempty"`
	Options         []Option         `json:"options,omitempty"`
	BrainPrediction *BrainPrediction `json:"brain_prediction,omitempty"`
	Evidence        []string         `json:"evidence,omitempty"`
	Links           []string         `json:"links,omitempty"`
	Copy            string           `json:"copy,omitempty"` // user-action でユーザーがコピーするコマンドや文案
	CreatedAt       time.Time        `json:"created_at"`
	Status          string           `json:"status"`
	Answer          *Answer          `json:"answer,omitempty"`
	Delivery        *Delivery        `json:"delivery,omitempty"`
	SnoozeUntil     *time.Time       `json:"snooze_until,omitempty"`
	Brain           bool             `json:"brain,omitempty"` // brain に覚えさせる印
	// Thread と Turn は thread.jsonl から読むたびに作る。item.json には書かない
	Thread []ThreadEntry `json:"thread,omitempty"` // やり取り（打ち返しと AI の返事）
	Turn   string        `json:"turn,omitempty"`   // open の項目のボール（user / agent）
	// Notice は、届けについて画面に出す区分（DeliveryNotice）。読むたびに作る。item.json には書かない
	Notice string `json:"notice,omitempty"`
}

// 種類ごとに受け付ける回答
var actionsByType = map[string][]string{
	"decision":    {"choose", "reject"},
	"review":      {"approve", "reject"},
	"commit":      {"approve", "reject"},
	"user-action": {"done", "cancel"},
	"blocked":     {"done"},
	"idea":        {"adopt", "decline"},
	"fyi":         {"ack"},
}

var priorities = []string{"P0", "P1", "P2", "P3"}

// Types は受け付ける種類の一覧を返す
func Types() []string {
	ts := make([]string, 0, len(actionsByType))
	for t := range actionsByType {
		ts = append(ts, t)
	}
	slices.Sort(ts)
	return ts
}

// Actions は種類ごとに受け付ける回答を返す
func Actions(itemType string) []string { return actionsByType[itemType] }

// PrimaryAction は「承認」キー（a）で送る回答を返す。decision は選択肢を選ぶので空
func PrimaryAction(itemType string) string {
	switch itemType {
	case "review", "commit":
		return "approve"
	case "user-action", "blocked":
		return "done"
	case "idea":
		return "adopt"
	case "fyi":
		return "ack"
	}
	return ""
}

// NegativeAction は「差し戻す」キー（r）で送る回答を返す
func NegativeAction(itemType string) string {
	switch itemType {
	case "decision", "review", "commit":
		return "reject"
	case "user-action":
		return "cancel"
	case "idea":
		return "decline"
	}
	return ""
}

func priorityRank(p string) int {
	if i := slices.Index(priorities, p); i >= 0 {
		return i
	}
	return len(priorities)
}

var safeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
var areaPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

func validID(id string) bool {
	return safeName.MatchString(id) && len(id) <= 80
}

func (it Item) validateAnswer(a Answer) error {
	if a.Seen != nil && *a.Seen != len(it.Thread) {
		return ErrChanged
	}
	if !slices.Contains(actionsByType[it.Type], a.Action) {
		return fmt.Errorf("%s には %q で回答できない（受け付けるのは %v）", it.Type, a.Action, actionsByType[it.Type])
	}
	if a.Action == "choose" {
		ok := slices.ContainsFunc(it.Options, func(o Option) bool { return o.Key == a.Choice })
		if !ok {
			return fmt.Errorf("選択肢 %q は無い", a.Choice)
		}
	}
	if a.Action == "reject" && a.Comment == "" {
		return fmt.Errorf("差し戻すときはコメントが要る")
	}
	return nil
}

// Snoozed は今後回しにされているかを返す
func (it Item) Snoozed(now time.Time) bool {
	return it.SnoozeUntil != nil && now.Before(*it.SnoozeUntil)
}
