// Package herdr は端末多重化ツール herdr の CLI を呼び、タブを開く・移る・コマンドを打ち込む。
// TUI のコードから herdr の JSON の形を切り離し、テストで herdr の代わりを差し込めるようにする
package herdr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// Tab は herdr のタブ 1 つ（tab list・tab create の tab）
type Tab struct {
	TabID       string `json:"tab_id"`
	WorkspaceID string `json:"workspace_id"`
	Label       string `json:"label"`
	Number      int    `json:"number"`
	Focused     bool   `json:"focused"`
	PaneCount   int    `json:"pane_count"`
}

// Pane は herdr の pane 1 つ（pane list の pane）
type Pane struct {
	PaneID      string `json:"pane_id"`
	TabID       string `json:"tab_id"`
	WorkspaceID string `json:"workspace_id"`
}

// Process は pane の前面で動いているプロセス 1 つ
type Process struct {
	PID  int      `json:"pid"`
	Argv []string `json:"argv"`
}

// ProcessInfo は pane process-info の結果
type ProcessInfo struct {
	ShellPID   int       `json:"shell_pid"`
	Foreground []Process `json:"foreground_processes"`
}

// ShellIdle は、シェルそのものが前面にいる（プロンプトで入力を待っている）かを返す
func (p ProcessInfo) ShellIdle() bool {
	for _, f := range p.Foreground {
		if f.PID == p.ShellPID && p.ShellPID != 0 {
			return true
		}
	}
	return false
}

// Running は argv がそのまま一致するプロセスが前面で動いているかを返す
func (p ProcessInfo) Running(argv []string) bool {
	for _, f := range p.Foreground {
		if slices.Equal(f.Argv, argv) {
			return true
		}
	}
	return false
}

// Created は tab create が返したタブと、その最初の pane
type Created struct {
	TabID  string
	PaneID string
}

// CreateTab は tab create の引数
type CreateTab struct {
	Workspace string
	Cwd       string // 空なら --cwd を付けない（herdr はフォーカスのある pane の cwd を使う）
	Label     string
	Focus     bool
}

// CLI は herdr コマンドを呼ぶ
type CLI struct {
	Path    string        // 既定は PATH の herdr
	Timeout time.Duration // 1 回の呼び出しの時間切れ。既定は 5 秒
	// Run は herdr を引数 args で呼んで標準出力を返す。nil なら exec する（テストで差し替える）
	Run func(ctx context.Context, args []string) ([]byte, error)
}

// Tabs は workspace のタブを読む（herdr tab list）
func (c CLI) Tabs(ctx context.Context, workspace string) ([]Tab, error) {
	if err := checkID("workspace", workspace); err != nil {
		return nil, err
	}
	b, err := c.run(ctx, []string{"tab", "list", "--workspace", workspace})
	if err != nil {
		return nil, err
	}
	return ParseTabs(b)
}

// FocusTab はタブへ移る（herdr tab focus）
func (c CLI) FocusTab(ctx context.Context, tabID string) error {
	if err := checkID("tab", tabID); err != nil {
		return err
	}
	_, err := c.run(ctx, []string{"tab", "focus", tabID})
	return err
}

// CreateTab はタブを作る（herdr tab create）
func (c CLI) CreateTab(ctx context.Context, t CreateTab) (Created, error) {
	if err := checkID("workspace", t.Workspace); err != nil {
		return Created{}, err
	}
	args := []string{"tab", "create", "--workspace", t.Workspace}
	if t.Cwd != "" {
		args = append(args, "--cwd", t.Cwd)
	}
	args = append(args, "--label", t.Label)
	if t.Focus {
		args = append(args, "--focus")
	} else {
		args = append(args, "--no-focus")
	}
	b, err := c.run(ctx, args)
	if err != nil {
		return Created{}, err
	}
	return ParseCreated(b)
}

// Panes は workspace の pane を読む（herdr pane list）
func (c CLI) Panes(ctx context.Context, workspace string) ([]Pane, error) {
	if err := checkID("workspace", workspace); err != nil {
		return nil, err
	}
	b, err := c.run(ctx, []string{"pane", "list", "--workspace", workspace})
	if err != nil {
		return nil, err
	}
	return ParsePanes(b)
}

// ProcessInfo は pane の前面のプロセスを読む（herdr pane process-info）
func (c CLI) ProcessInfo(ctx context.Context, paneID string) (ProcessInfo, error) {
	if err := checkID("pane", paneID); err != nil {
		return ProcessInfo{}, err
	}
	b, err := c.run(ctx, []string{"pane", "process-info", "--pane", paneID})
	if err != nil {
		return ProcessInfo{}, err
	}
	return ParseProcessInfo(b)
}

// RunInPane は pane のシェルに line を打ち込んで Enter を押す（herdr pane run）。実行の終わりは待たない
func (c CLI) RunInPane(ctx context.Context, paneID, line string) error {
	if err := checkID("pane", paneID); err != nil {
		return err
	}
	_, err := c.run(ctx, []string{"pane", "run", paneID, line})
	return err
}

// OpenRequest は Open の引数
type OpenRequest struct {
	Workspace string   // タブを探し、作る workspace
	Label     string   // タブの名前。完全に一致するタブがあればそこへ移る
	Cwd       string   // 新しいタブの作業ディレクトリ。空なら herdr に任せる
	Line      string   // 新しいタブのシェルに打ち込む行
	Argv      []string // Line が前面で動かすプロセスの argv。既にあるタブで動いているかを見分ける
}

// Opened は Open の結果
type Opened struct {
	TabID    string
	Existing bool // 同じ名前のタブが既にあり、そこへ移った
	Typed    bool // Line を打ち込んだ（新しいタブ、または既にあるタブで打ち込み直した）
	Busy     bool // 既にあるタブの前面で別のプログラムが動いていたので、打ち込まなかった
}

// Open は Label のタブを開く。
//   - 同じ名前のタブが無ければ、作って移り、Line を打ち込む
//   - あれば、そこへ移る。中で Argv が動いていなければ、シェルが入力を待っている pane が 1 つだけのときに Line を打ち込み直す。
//     前面で別のプログラムが動いているときは打ち込まない（その入力欄に文字が入ってしまうため）
func (c CLI) Open(ctx context.Context, r OpenRequest) (Opened, error) {
	tabs, err := c.Tabs(ctx, r.Workspace)
	if err != nil {
		return Opened{}, err
	}
	for _, t := range tabs {
		if t.Label != r.Label {
			continue
		}
		if err := c.FocusTab(ctx, t.TabID); err != nil {
			return Opened{}, err
		}
		o := Opened{TabID: t.TabID, Existing: true}
		typed, busy, err := c.retype(ctx, r, t.TabID)
		if err != nil {
			return o, fmt.Errorf("%s のタブへ移ったが、中を確かめられない: %w", r.Label, err)
		}
		o.Typed, o.Busy = typed, busy
		return o, nil
	}
	cr, err := c.CreateTab(ctx, CreateTab{Workspace: r.Workspace, Cwd: r.Cwd, Label: r.Label, Focus: true})
	if err != nil {
		return Opened{}, err
	}
	o := Opened{TabID: cr.TabID}
	if err := c.RunInPane(ctx, cr.PaneID, r.Line); err != nil {
		return o, fmt.Errorf("%s のタブを作ったが、打ち込めない: %w", r.Label, err)
	}
	o.Typed = true
	return o, nil
}

// retype は既にあるタブの中を見て、Argv が動いていなければ Line を打ち込み直す
func (c CLI) retype(ctx context.Context, r OpenRequest, tabID string) (typed, busy bool, err error) {
	panes, err := c.Panes(ctx, r.Workspace)
	if err != nil {
		return false, false, err
	}
	var mine []string
	for _, p := range panes {
		if p.TabID == tabID {
			mine = append(mine, p.PaneID)
		}
	}
	var idle string
	for _, id := range mine {
		info, err := c.ProcessInfo(ctx, id)
		if err != nil {
			return false, false, err
		}
		if info.Running(r.Argv) {
			return false, false, nil
		}
		if info.ShellIdle() {
			idle = id
		}
	}
	// pane が 2 つ以上あるタブは、どの pane に打ち込むべきか決まらないので打ち込まない
	if len(mine) != 1 || idle == "" {
		return false, true, nil
	}
	if err := c.RunInPane(ctx, idle, r.Line); err != nil {
		return false, false, err
	}
	return true, false, nil
}

func checkID(what, id string) error {
	if id == "" || strings.HasPrefix(id, "-") {
		return fmt.Errorf("%s %q は使えない", what, id)
	}
	return nil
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
		path = "herdr"
	}
	cmd := exec.CommandContext(ctx, path, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		name := "herdr " + strings.Join(args[:min(2, len(args))], " ")
		if msg := ErrorMessage(stderr.Bytes()); msg != "" {
			return nil, fmt.Errorf("%s: %s", name, msg)
		}
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return out, nil
}

// ErrorMessage は herdr が失敗したときに stderr に出す JSON（{"error":{"code":…,"message":…}}）から message を読む。
// JSON でなければ、stderr の文をそのまま返す
func ErrorMessage(stderr []byte) string {
	var v struct {
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(stderr, &v); err == nil && v.Error != nil && v.Error.Message != "" {
		return v.Error.Message
	}
	return strings.TrimSpace(string(stderr))
}

// ParseTabs は herdr tab list の出力（{"result":{"tabs":[…]}}）を読む
func ParseTabs(b []byte) ([]Tab, error) {
	var v struct {
		Result struct {
			Tabs *[]Tab `json:"tabs"`
		} `json:"result"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, fmt.Errorf("herdr tab list の出力を読めない: %w", err)
	}
	if v.Result.Tabs == nil {
		return nil, errors.New("herdr tab list の出力に tabs が無い")
	}
	return *v.Result.Tabs, nil
}

// ParsePanes は herdr pane list の出力（{"result":{"panes":[…]}}）を読む
func ParsePanes(b []byte) ([]Pane, error) {
	var v struct {
		Result struct {
			Panes *[]Pane `json:"panes"`
		} `json:"result"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, fmt.Errorf("herdr pane list の出力を読めない: %w", err)
	}
	if v.Result.Panes == nil {
		return nil, errors.New("herdr pane list の出力に panes が無い")
	}
	return *v.Result.Panes, nil
}

// ParseCreated は herdr tab create の出力（.result.tab と .result.root_pane）を読む
func ParseCreated(b []byte) (Created, error) {
	var v struct {
		Result struct {
			Tab struct {
				TabID string `json:"tab_id"`
			} `json:"tab"`
			RootPane struct {
				PaneID string `json:"pane_id"`
			} `json:"root_pane"`
		} `json:"result"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return Created{}, fmt.Errorf("herdr tab create の出力を読めない: %w", err)
	}
	if v.Result.Tab.TabID == "" || v.Result.RootPane.PaneID == "" {
		return Created{}, errors.New("herdr tab create の出力に tab_id か pane_id が無い")
	}
	return Created{TabID: v.Result.Tab.TabID, PaneID: v.Result.RootPane.PaneID}, nil
}

// ParseProcessInfo は herdr pane process-info の出力（.result.process_info）を読む
func ParseProcessInfo(b []byte) (ProcessInfo, error) {
	var v struct {
		Result struct {
			ProcessInfo *ProcessInfo `json:"process_info"`
		} `json:"result"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return ProcessInfo{}, fmt.Errorf("herdr pane process-info の出力を読めない: %w", err)
	}
	if v.Result.ProcessInfo == nil {
		return ProcessInfo{}, errors.New("herdr pane process-info の出力に process_info が無い")
	}
	return *v.Result.ProcessInfo, nil
}
