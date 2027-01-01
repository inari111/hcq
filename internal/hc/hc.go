// Package hc は hc ls / hc get を読む。状態を変えるコマンド（send・run・label など）は呼ばない
package hc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/inari111/hcq/internal/rex"
)

// terminal の state
const (
	StateLive     = "live"     // プログラムが動いている
	StateFinished = "finished" // プログラムが終わった
)

// Terminal は hc の terminal 1 つ。hc ls と hc get の両方から読む。
// 依頼の子とエージェントの区画の行にも使う。Rex で動く org の子とタブも、この形にして渡す（Rex に場所が入る）
type Terminal struct {
	Address  string            `json:"address"` // Rex のタブでは block ID
	Agent    string            `json:"agent,omitempty"`
	Cwd      string            `json:"cwd,omitempty"`
	Name     string            `json:"name,omitempty"` // Rex のタブでは、タブの名前（= Claude Code の --name）
	Parent   string            `json:"parent,omitempty"`
	State    string            `json:"state,omitempty"`  // live / finished。Rex のタブでは、Claude Code が動いていれば live
	Status   string            `json:"status,omitempty"` // working / done / blocked など。プログラムが報告しないときは空。Rex のタブでは working / done / idle / blocked
	Template string            `json:"template,omitempty"`
	Turn     int               `json:"turn,omitempty"`
	Where    string            `json:"where,omitempty"`
	Labels   map[string]string `json:"labels,omitempty"`    // hc get のときだけ入る
	Title    string            `json:"title,omitempty"`     // hc get のときだけ入る。Claude Code が付ける端末の題。Rex のタブでは、いましていることの文（program_status の msg）
	StatusMS int64             `json:"status_ms,omitempty"` // hc get のときだけ入る。status が変わった時刻（Unix ミリ秒）。Rex のタブでは、Claude Code が最後に報告した時刻（updated_at）
	StopKind string            `json:"stop_kind,omitempty"` // Rex のタブだけ。blocked の理由（program_status の kind。question など）
	// Rex は、Rex で動く org のタブのいる場所。hcq の画面は、hc attach の代わりに、Rex.app で開く場所としてこれを出す。hc の terminal では nil
	Rex *rex.Place `json:"rex,omitempty"`
}

// StatusAt は status が変わった時刻。hc get で読んでいない・status が無いときはゼロ値
func (t Terminal) StatusAt() time.Time {
	if t.StatusMS <= 0 || t.Status == "" {
		return time.Time{}
	}
	return time.UnixMilli(t.StatusMS)
}

// Live は terminal のプログラムが動いているかを返す
func (t Terminal) Live() bool { return t.State == StateLive }

// Org は terminal の org。Rex のタブでは Rex のセッションの名前、hc の terminal ではラベル org（hc get で読んだときだけ入る）
func (t Terminal) Org() string {
	if t.Rex != nil {
		return t.Rex.Session
	}
	return t.Labels["org"]
}

// Label は表示に使う名前。name が無ければ address
func (t Terminal) Label() string {
	if t.Name != "" {
		return t.Name
	}
	return t.Address
}

// UnmarshalJSON は status を、hc ls の文字列と hc get の {"state": …} の両方から読む
func (t *Terminal) UnmarshalJSON(b []byte) error {
	type plain Terminal
	var aux struct {
		plain
		Status json.RawMessage `json:"status"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	*t = Terminal(aux.plain)
	t.Status = ""
	s := bytes.TrimSpace(aux.Status)
	switch {
	case len(s) == 0 || string(s) == "null":
	case s[0] == '"':
		if err := json.Unmarshal(s, &t.Status); err != nil {
			return fmt.Errorf("status: %w", err)
		}
	case s[0] == '{':
		var o struct {
			State string `json:"state"`
		}
		if err := json.Unmarshal(s, &o); err != nil {
			return fmt.Errorf("status: %w", err)
		}
		t.Status = o.State
	default:
		return fmt.Errorf("status の形が分からない: %s", s)
	}
	return nil
}

// ListOptions は hc ls の絞り込み
type ListOptions struct {
	All    bool              // 終わった terminal も出す（--all）
	Labels map[string]string // すべてのラベルを持つものだけ（--label k=v）
}

// Client は hc を読む。テストでは Fake を使う
type Client interface {
	List(ctx context.Context, opt ListOptions) ([]Terminal, error)
	Get(ctx context.Context, terminal string) (Terminal, error)
}

// ScreenReader は terminal の画面を読む（hc read）。CLI と Fake が持つ
type ScreenReader interface {
	Read(ctx context.Context, terminal string) (string, error)
}

// CLI は hc コマンドを呼ぶ Client
type CLI struct {
	Path    string        // 既定は PATH の hc
	Timeout time.Duration // 1 回の呼び出しの時間切れ。既定は 5 秒
	// Run は hc を引数 args で呼んで標準出力を返す。nil なら exec する（テストで差し替える）
	Run func(ctx context.Context, args []string) ([]byte, error)
}

// List は hc ls --json を呼ぶ
func (c CLI) List(ctx context.Context, opt ListOptions) ([]Terminal, error) {
	args := []string{"ls", "--json"}
	if opt.All {
		args = append(args, "--all")
	}
	keys := make([]string, 0, len(opt.Labels))
	for k := range opt.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "--label", k+"="+opt.Labels[k])
	}
	b, err := c.run(ctx, args)
	if err != nil {
		return nil, err
	}
	return ParseList(b)
}

// Get は hc get --json を呼ぶ
func (c CLI) Get(ctx context.Context, terminal string) (Terminal, error) {
	if terminal == "" || strings.HasPrefix(terminal, "-") {
		return Terminal{}, fmt.Errorf("terminal %q は使えない", terminal)
	}
	b, err := c.run(ctx, []string{"get", "--json", terminal})
	if err != nil {
		return Terminal{}, err
	}
	return ParseGet(b)
}

// Read は hc read --json を呼び、画面の文字を返す
func (c CLI) Read(ctx context.Context, terminal string) (string, error) {
	if terminal == "" || strings.HasPrefix(terminal, "-") {
		return "", fmt.Errorf("terminal %q は使えない", terminal)
	}
	b, err := c.run(ctx, []string{"read", "--json", terminal})
	if err != nil {
		return "", err
	}
	return ParseRead(b)
}

func (c CLI) run(ctx context.Context, args []string) ([]byte, error) {
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if c.Run != nil {
		return c.Run(ctx, args)
	}
	path := c.Path
	if path == "" {
		path = "hc"
	}
	cmd := exec.CommandContext(ctx, path, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return nil, fmt.Errorf("hc %s: %w", args[0], err)
		}
		return nil, fmt.Errorf("hc %s: %w: %s", args[0], err, msg)
	}
	return out, nil
}

// ParseList は hc ls --json の出力（{"terminals": […]}）を読む
func ParseList(b []byte) ([]Terminal, error) {
	var v struct {
		Terminals *[]Terminal `json:"terminals"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, fmt.Errorf("hc ls の出力を読めない: %w", err)
	}
	if v.Terminals == nil {
		return nil, errors.New("hc ls の出力に terminals が無い")
	}
	return *v.Terminals, nil
}

// ParseGet は hc get --json の出力を読む
func ParseGet(b []byte) (Terminal, error) {
	var t Terminal
	if err := json.Unmarshal(b, &t); err != nil {
		return Terminal{}, fmt.Errorf("hc get の出力を読めない: %w", err)
	}
	if t.Address == "" {
		return Terminal{}, errors.New("hc get の出力に address が無い")
	}
	return t, nil
}

// ParseRead は hc read --json の出力（{"text": …}）を読む
func ParseRead(b []byte) (string, error) {
	var v struct {
		Text *string `json:"text"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return "", fmt.Errorf("hc read の出力を読めない: %w", err)
	}
	if v.Text == nil {
		return "", errors.New("hc read の出力に text が無い")
	}
	return *v.Text, nil
}
