package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// helpText はキー一覧（? で出す）。どの区画でも効くキーと広げた詳細のキーは、keymap.go の表から作る
var helpText = keySection("キー操作（どの区画でも）", normalKeys) + "\n" +
	keySection("広げた詳細（1 列で Enter の後）", openKeys) + "\n" +
	paneHelp

// keySection はキー一覧の 1 節。1 行に、主なキーと説明と、別のキー（「でも動く」）を並べる
func keySection(title string, rows []keyRow) string {
	var b strings.Builder
	b.WriteString(title + "\n")
	for _, r := range rows {
		var main, alt []string
		for _, bd := range r.binds {
			main = append(main, keyLabel(bd.keys[0]))
			for _, k := range bd.keys[1:] {
				alt = append(alt, keyLabel(k))
			}
		}
		label := strings.Join(main, " / ")
		line := "  " + label + strings.Repeat(" ", max(2, 11-ansi.StringWidth(label))) + r.help
		if len(alt) > 0 {
			line += "（" + strings.Join(alt, " / ") + " でも動く）"
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// paneHelp は区画ごとのキーと入力欄のキー。これらは区画の update が項目の状態を見て受ける
const paneHelp = `キュー（回答のキーはキューの区画でだけ効く）
  1〜9       選択肢を選んで回答（decision）
  a          承認・実行した・既読
  r          差し戻す（理由を書いて Enter）
  m          コメントを AI に返す（項目は開いたまま。下書きがあればそれを返す）
  c          コメントを下書きする（次の回答に付く）。macOS の音声入力もここで使う
  s          1 時間後回し
  y          コマンド・文案をクリップボードへ
  b          brain に覚えさせる印を切り替える
  o          証跡を macOS の既定のアプリで開く
  l          リンクを開く
  d          届いていない回答を送り直す

エージェント（hc の terminal と、Rex で動く org のタブを親子の木で。10 秒ごとに読み直す）
  t          選んだ terminal に入る（hc attach。ctrl+\ で hcq に戻る）。Rex のタブでは、Rex.app で開く場所を出す
  o          選んだ terminal を herdr の新しいタブで開く（同じ名前のタブがあればそこへ移る。ctrl+\ で抜けるとタブも閉じる）。Rex のタブでは t と同じ
  .          素のシェル（エージェントでない terminal）を出す / 隠す
  tab        終わった terminal も出す / 隠す（入れないが、詳細と画面の末尾は読める）
  y          hc attach のコマンドをクリップボードへ。Rex のタブでは、画面を読む rex capture のコマンド

進行中
  x          依頼を閉じる（もう一度 x で確定。司令塔に知らせる）
  d          閉じたことを知らせられなかった依頼を送り直す
  y          子への hc attach のコマンドをクリップボードへ。Rex で動く org の子では、画面を読む rex capture のコマンド

プラン（hcq tui --plans で開いたときだけ出る区画）
  o          md を macOS の既定のアプリで開く
  y          md のパスをクリップボードへ

入力欄（c / r / m）
  Enter              下書きにする（r と m では送る）
  ctrl+j / alt+Enter 改行（alt+Enter は Option を Meta にした端末で使える）
  ← → ↑ ↓            カーソルを動かす
  ctrl+u             入力を消す
  Esc                閉じる（入力中の文は下書きに残る）

何かキーを押すと閉じる`
