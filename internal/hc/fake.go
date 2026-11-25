package hc

import (
	"context"
	"fmt"
	"sync"
)

// Fake はテスト用の Client。Terminals を hc の代わりに返す
//
// List は State が finished のものを All のときだけ出し、Labels で絞る。
// Err を入れると、List と Get はそのエラーを返す
type Fake struct {
	Terminals []Terminal
	Err       error
	GetErr    map[string]error  // terminal ごとに Get だけを失敗させる
	Screens   map[string]string // Read が返す画面（address ごと）

	mu    sync.Mutex
	Calls []string // 呼ばれた順の記録（"ls" / "ls --all" / "get t1" / "read t1"）
}

func (f *Fake) record(s string) {
	f.mu.Lock()
	f.Calls = append(f.Calls, s)
	f.mu.Unlock()
}

func (f *Fake) List(_ context.Context, opt ListOptions) ([]Terminal, error) {
	call := "ls"
	if opt.All {
		call += " --all"
	}
	f.record(call)
	if f.Err != nil {
		return nil, f.Err
	}
	var out []Terminal
	for _, t := range f.Terminals {
		if !opt.All && t.State == "finished" {
			continue
		}
		ok := true
		for k, v := range opt.Labels {
			if t.Labels[k] != v {
				ok = false
			}
		}
		if ok {
			// hc ls は labels・title・status_ms を出さない
			t.Labels, t.Title, t.StatusMS = nil, "", 0
			out = append(out, t)
		}
	}
	return out, nil
}

func (f *Fake) Get(_ context.Context, terminal string) (Terminal, error) {
	f.record("get " + terminal)
	if f.Err != nil {
		return Terminal{}, f.Err
	}
	if err := f.GetErr[terminal]; err != nil {
		return Terminal{}, err
	}
	for _, t := range f.Terminals {
		if t.Address == terminal || t.Name == terminal {
			return t, nil
		}
	}
	return Terminal{}, fmt.Errorf("hc get: %s が無い", terminal)
}

func (f *Fake) Read(_ context.Context, terminal string) (string, error) {
	f.record("read " + terminal)
	if f.Err != nil {
		return "", f.Err
	}
	if s, ok := f.Screens[terminal]; ok {
		return s, nil
	}
	return "", fmt.Errorf("hc read: %s が無い", terminal)
}
