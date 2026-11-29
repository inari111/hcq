package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// action は、ふだんの画面でどの区画でも効く操作。区画だけのキー（回答など）と入力欄のキーは、それぞれの update で受ける
type action int

const (
	actDown action = iota
	actUp
	actScrollDown
	actScrollUp
	actHalfDown
	actHalfUp
	actNextPane
	actPrevPane
	actToggleLayout
	actOpen
	actClose
	actPrevOrg
	actNextOrg
	actToggleAll
	actHelp
	actQuit

	// 1 列で詳細を広げているときだけ
	actLineDown
	actLineUp
	actTop
	actBottom
	actNextItem
	actPrevItem
)

// binding は 1 つの操作と、それを起こすキー。keys は tea.KeyPressMsg.String() の値で、
// keys[0] をキー一覧と画面の案内に出し、残りは同じ操作の別のキーとして「でも動く」に出す
type binding struct {
	act  action
	keys []string
}

// keyRow はキー一覧の 1 行。次 / 前のように対になる操作は 1 行にまとめる
type keyRow struct {
	binds []binding
	help  string
}

// normalKeys は、ふだんの画面でどの区画でも効くキー。区画のキーより先に引く。キー一覧の「どの区画でも」はこの表から作る
var normalKeys = []keyRow{
	{[]binding{{actDown, []string{"j", "down"}}, {actUp, []string{"k", "up"}}}, "次 / 前（選んでいる区画の中で）"},
	{[]binding{{actScrollDown, []string{"J"}}, {actScrollUp, []string{"K"}}}, "詳細を 5 行下 / 上へ"},
	{[]binding{{actHalfDown, []string{"ctrl+d", "pgdown"}}, {actHalfUp, []string{"ctrl+u", "pgup"}}}, "詳細を半画面下 / 上へ"},
	// 区画は上から並ぶので、ctrl+j で下（次）、ctrl+k で上（前）へ。v / V は前からのキーとして残す。
	// ctrl+j は端末から LF（0x0A）で届き、Enter（CR、0x0D）とは別のキーになる
	{[]binding{{actNextPane, []string{"ctrl+j", "v"}}, {actPrevPane, []string{"ctrl+k", "V"}}}, "区画を移る（エージェント → 進行中 → キュー。--plans で開いたときはプランも）。狭い画面ではタブを移る"},
	{[]binding{{actToggleLayout, []string{"L"}}}, "ダッシュボード（一覧と詳細の 2 列）と 1 列を切り替える"},
	{[]binding{{actOpen, []string{"enter"}}}, "1 列のとき、一番下の詳細を列いっぱいに広げる"},
	{[]binding{{actClose, []string{"esc"}}}, "1 列のとき、広げた詳細を閉じて、ふだんの画面に戻る"},
	{[]binding{{actPrevOrg, []string{"[", "left"}}, {actNextOrg, []string{"]", "right"}}}, "表示する org を切り替える（all → org1 → org2 …）"},
	{[]binding{{actToggleAll, []string{"tab"}}}, "回答済み・後回し・完了した依頼・終わった terminal（--plans のときは終わったプランも）を表示"},
	{[]binding{{actHelp, []string{"?"}}}, "この一覧"},
	{[]binding{{actQuit, []string{"q", "ctrl+c"}}}, "終わる"},
}

// openKeys は、1 列で詳細を列いっぱいに広げているときに normalKeys より先に引くキー。キー一覧の「広げた詳細」はこの表から作る
var openKeys = []keyRow{
	{[]binding{{actLineDown, []string{"j", "down"}}, {actLineUp, []string{"k", "up"}}}, "詳細を 1 行下 / 上へ"},
	{[]binding{{actTop, []string{"g", "home"}}, {actBottom, []string{"G", "end"}}}, "詳細の先頭 / 末尾へ"},
	{[]binding{{actNextItem, []string{"n"}}, {actPrevItem, []string{"p"}}}, "次 / 前の項目の詳細へ（詳細は先頭から出る）"},
}

// lookup は rows の中で key に割り当てた操作を返す
func lookup(rows []keyRow, key string) (action, bool) {
	for _, r := range rows {
		for _, b := range r.binds {
			for _, k := range b.keys {
				if k == key {
					return b.act, true
				}
			}
		}
	}
	return 0, false
}

// keyAction は、ふだんの画面で key が起こす操作を返す。広げた詳細では j / k が詳細を動かすので、openKeys を先に引く
func (m Model) keyAction(key string) (action, bool) {
	if m.detailOpen() {
		if a, ok := lookup(openKeys, key); ok {
			return a, true
		}
	}
	return lookup(normalKeys, key)
}

// do は操作を行う
func (m Model) do(a action) (tea.Model, tea.Cmd) {
	switch a {
	case actDown, actNextItem:
		return m.move(1)
	case actUp, actPrevItem:
		return m.move(-1)
	case actScrollDown:
		return m.scrollDetail(5), nil
	case actScrollUp:
		return m.scrollDetail(-5), nil
	case actHalfDown:
		return m.scrollDetail(m.halfPage()), nil
	case actHalfUp:
		return m.scrollDetail(-m.halfPage()), nil
	case actLineDown:
		return m.scrollDetail(1), nil
	case actLineUp:
		return m.scrollDetail(-1), nil
	case actTop:
		m.scroll = 0
	case actBottom:
		return m.scrollDetail(1 << 30), nil
	case actNextPane:
		return m.switchPane(1)
	case actPrevPane:
		return m.switchPane(-1)
	case actToggleLayout:
		return m.toggleLayout(), nil
	case actOpen:
		// 1 列では、選んでいる項目の詳細を列いっぱいに開く。下の区画で読んでいた位置から出す
		if m.columnList() {
			m.open = true
		}
	case actClose:
		// 詳細の位置は残す。下の区画と広げた画面で、読んでいたところを続けて読める
		m.open = false
	case actPrevOrg:
		return m.switchOrg(-1)
	case actNextOrg:
		return m.switchOrg(1)
	case actToggleAll:
		m.showAll = !m.showAll
		return m, m.reloadAll()
	case actHelp:
		m.help = true
	case actQuit:
		// 送っている途中で終わると、配達の結果を書けずに pending のまま残る
		if m.busy {
			m.status = "送っている途中。送り終わってから閉じる"
			return m, nil
		}
		return m, tea.Quit
	}
	return m, nil
}

// keyName は操作の主なキーを、画面に出す表記で返す。ヘッダーや見出しのキーの案内は、これで表から引く
func keyName(a action) string {
	for _, rows := range [][]keyRow{normalKeys, openKeys} {
		for _, r := range rows {
			for _, b := range r.binds {
				if b.act == a {
					return keyLabel(b.keys[0])
				}
			}
		}
	}
	return ""
}

// keyPair は対になる操作の主なキーを、ヘッダー用に詰めて返す（"[ ]"、"ctrl+j/k" など）。
// 両方が同じ修飾キーを持つときは、2 つ目の修飾キーを省く
func keyPair(a, b action) string {
	x, y := keyName(a), keyName(b)
	if i := strings.LastIndex(x, "+"); i > 0 && strings.HasPrefix(y, x[:i+1]) {
		return x + "/" + y[i+1:]
	}
	return x + " " + y
}

// keyBoth は対になる操作の主なキーを、見出し用に "J / K" の形で返す
func keyBoth(a, b action) string { return keyName(a) + " / " + keyName(b) }

// scrollHint は、詳細が収まらないときに位置に添える案内
func scrollHint() string { return keyBoth(actScrollDown, actScrollUp) + " で上下" }

// keyLabels は tea.KeyPressMsg.String() の値のうち、画面では別の表記にするもの
var keyLabels = map[string]string{
	"enter": "Enter", "esc": "Esc",
	"down": "↓", "up": "↑", "left": "←", "right": "→",
	"pgdown": "PgDn", "pgup": "PgUp", "home": "Home", "end": "End",
}

func keyLabel(k string) string {
	if l, ok := keyLabels[k]; ok {
		return l
	}
	return k
}
