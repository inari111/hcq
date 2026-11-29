package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

var ctrlK = tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl}

func TestCtrlJKMovePanes(t *testing.T) {
	// 区画は上からエージェント → 進行中 → キュー。ctrl+j で下（次）、ctrl+k で上（前）へ移り、端では反対の端に回る
	d := dashSetup(t, 90, 50)
	for _, c := range []struct {
		key  tea.KeyPressMsg
		want pane
	}{
		{ctrlJ, paneAgents}, // キュー → エージェント（回る）
		{ctrlJ, paneRequests},
		{ctrlJ, paneQueue},
		{ctrlK, paneRequests},
		{ctrlK, paneAgents},
		{ctrlK, paneQueue}, // エージェント → キュー（回る）
	} {
		d.m = step(t, d.m, c.key)
		if d.m.focus != c.want {
			t.Fatalf("%s の後の区画が %s（%s のはず）", c.key, paneName(d.m.focus), paneName(c.want))
		}
		if v := d.m.plain(); !strings.Contains(v, "┌ 詳細 · "+paneName(c.want)) {
			t.Fatalf("%s の後に %s の詳細が出ない:\n%s", c.key, paneName(c.want), v)
		}
	}
}

func TestCtrlJIsNotEnter(t *testing.T) {
	// 1 列で Enter は詳細を広げ、区画は移らない。ctrl+j は区画を移り、広げた詳細は閉じる
	d := dashSetup(t, 90, 50)
	d.key(t, "enter")
	if !d.m.detailOpen() || d.m.focus != paneQueue {
		t.Fatalf("Enter で詳細が広がらないか区画が移った: open %v focus %s", d.m.detailOpen(), paneName(d.m.focus))
	}
	d.m = step(t, d.m, ctrlJ)
	if d.m.detailOpen() || d.m.focus != paneAgents {
		t.Fatalf("広げた詳細で ctrl+j を押しても区画が移らない: open %v focus %s", d.m.detailOpen(), paneName(d.m.focus))
	}
}

func TestCtrlJInInputIsNewline(t *testing.T) {
	// 入力欄では ctrl+j は改行のまま。区画は移らない
	d := dashSetup(t, 90, 50)
	d.key(t, "c")
	if d.m.mode != modeDraft {
		t.Fatalf("c で入力欄が開かない: mode %d", d.m.mode)
	}
	d.key(t, "1 行目")
	d.m = step(t, d.m, ctrlJ)
	d.m = step(t, d.m, ctrlK)
	d.key(t, "2 行目")
	if got := d.m.input.String(); got != "1 行目\n2 行目" || d.m.focus != paneQueue || d.m.mode != modeDraft {
		t.Fatalf("入力欄の ctrl+j / ctrl+k: input %q focus %s mode %d", got, paneName(d.m.focus), d.m.mode)
	}
}

func TestKeyGuideShowsCtrlJK(t *testing.T) {
	// ヘッダーとキー一覧は表から作るので、ctrl+j / ctrl+k を案内し、v / V も残っていると書く
	d := dashSetup(t, 90, 50)
	if v := d.m.plain(); !strings.Contains(v, "ctrl+j/k 区画") {
		t.Errorf("ヘッダーに ctrl+j/k の案内が無い:\n%s", strings.Join(strings.Split(v, "\n")[:2], "\n"))
	}
	for _, want := range []string{"ctrl+j / ctrl+k  区画を移る", "v / V でも動く"} {
		if !strings.Contains(helpText, want) {
			t.Errorf("キー一覧に %q が無い", want)
		}
	}
}

func TestKeymapHasNoConflicts(t *testing.T) {
	// 表のキーは区画のキーより先に引くので、同じ表の中で重なると後ろの操作が、回答のキーと重なると回答が効かなくなる
	for name, rows := range map[string][]keyRow{"normalKeys": normalKeys, "openKeys": openKeys} {
		seen := map[string]bool{}
		for _, r := range rows {
			for _, b := range r.binds {
				for _, k := range b.keys {
					if seen[k] {
						t.Errorf("%s で %s が 2 つの操作に割り当たっている", name, k)
					}
					seen[k] = true
					if answerKey(k) {
						t.Errorf("%s の %s が回答のキーとぶつかる", name, k)
					}
				}
			}
		}
	}
}
