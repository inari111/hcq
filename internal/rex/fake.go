package rex

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"
	"time"
)

// Fake はテスト用の Client。Sessions を rex の代わりに返し、呼ばれた順を残す（CallList で読む）
//
// Err を入れると、全部の呼び出しがそのエラーを返す（サーバーが止まっている・rex が無いときの代わり）。
// StatusErr は、block ごとに program_status だけを失敗させる。無いセッションと無い block には、rex と同じく「not found」のエラーを返す
type Fake struct {
	Sessions  []FakeSession
	Err       error
	StatusErr map[string]error

	mu    sync.Mutex
	calls []string // "ls" / "window ls <セッション>" / "status <セッション> <block>" / "capture <セッション> <block>"
}

// FakeSession は作り物のセッション 1 つ
type FakeSession struct {
	Name string
	Tabs []FakeTab
}

// FakeTab は作り物のタブ 1 つ
type FakeTab struct {
	Name  string
	Panes []FakePane
}

// FakePane は作り物のペイン 1 つ
type FakePane struct {
	Block   string
	Creator string   // 空ならターミナル
	Records []Record // program_status が返す記録
	Screen  string   // capture が返す画面
}

// ClaudeTab は、Claude Code が 1 つ動いているタブ（ペイン 1 つ）を作る
func ClaudeTab(name, block, state string, at time.Time) FakeTab {
	return FakeTab{Name: name, Panes: []FakePane{{Block: block, Records: []Record{{App: AppClaude, State: state, UpdatedAt: at}}}}}
}

// ShellTab は、Claude Code が動いていないタブ（ペイン 1 つ）を作る
func ShellTab(name, block string) FakeTab {
	return FakeTab{Name: name, Panes: []FakePane{{Block: block}}}
}

// CallList は、呼ばれた順の記録を写して返す
func (f *Fake) CallList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *Fake) record(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
}

func (f *Fake) session(name string) (FakeSession, error) {
	for _, s := range f.Sessions {
		if s.Name == name {
			return s, nil
		}
	}
	return FakeSession{}, fmt.Errorf("Error: session target %q not found", name)
}

func (f *Fake) pane(session, block string) (FakePane, error) {
	s, err := f.session(session)
	if err != nil {
		return FakePane{}, err
	}
	for _, t := range s.Tabs {
		for _, p := range t.Panes {
			if p.Block == block {
				return p, nil
			}
		}
	}
	return FakePane{}, fmt.Errorf("Error: block target %q not found", block)
}

func (f *Fake) List(context.Context) ([]Session, error) {
	f.record("ls")
	if f.Err != nil {
		return nil, f.Err
	}
	out := []Session{}
	for _, s := range f.Sessions {
		out = append(out, Session{ID: "session:" + s.Name, Label: s.Name})
	}
	return out, nil
}

func (f *Fake) Windows(_ context.Context, session string) ([]Window, error) {
	f.record("window ls " + session)
	if f.Err != nil {
		return nil, f.Err
	}
	s, err := f.session(session)
	if err != nil {
		return nil, err
	}
	var out []Window
	for _, t := range s.Tabs {
		w := Window{ID: "window:" + t.Name, Label: t.Name}
		for _, p := range t.Panes {
			w.Blocks = append(w.Blocks, Block{ID: p.Block, Creator: cmp.Or(p.Creator, terminalCreator)})
		}
		if len(w.Blocks) > 0 {
			w.Focused = w.Blocks[0].ID
		}
		out = append(out, w)
	}
	return out, nil
}

func (f *Fake) Status(_ context.Context, session, block string) ([]Record, error) {
	f.record("status " + session + " " + block)
	if f.Err != nil {
		return nil, f.Err
	}
	if err := f.StatusErr[block]; err != nil {
		return nil, err
	}
	p, err := f.pane(session, block)
	if err != nil {
		return nil, err
	}
	return slices.Clone(p.Records), nil
}

func (f *Fake) Capture(_ context.Context, session, block string) (string, error) {
	f.record("capture " + session + " " + block)
	if f.Err != nil {
		return "", f.Err
	}
	p, err := f.pane(session, block)
	if err != nil {
		return "", err
	}
	return p.Screen, nil
}
