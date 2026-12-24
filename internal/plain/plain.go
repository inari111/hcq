// Package plain は、エージェントが書いた文を、画面・端末・司令塔に届く文に出せる形に直す。
// 端末の制御文字、表示の順を入れ替える文字、表示されないタグ文字が残ると、ユーザーの見ている文と、実際に届く文・コピーされる文が食い違う
package plain

import (
	"fmt"
	"strings"
)

// hidden は、文に残すと見た目と中身が食い違う文字かを返す。改行とタブは含めない。
// U+200D（幅の無い接合子）は絵文字をつなぐのに使うので、含めない。
// タグ文字を含めるので、タグ文字で作る旗の絵文字（イングランドなど）も使えない
func hidden(r rune) bool {
	switch {
	case r == '\n' || r == '\t':
		return false
	case r < 0x20 || (r >= 0x7f && r < 0xa0): // C0、DEL、C1
		return true
	case (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069): // 表示の順を入れ替える
		return true
	case r >= 0xe0000 && r <= 0xe007f: // タグ文字。表示されないまま文を運べる
		return true
	}
	return false
}

// Strip は制御文字、表示の順を入れ替える文字、タグ文字を落とす。改行とタブは残す
func Strip(s string) string {
	return strings.Map(func(r rune) rune {
		if hidden(r) {
			return -1
		}
		return r
	}, s)
}

// breaks は、端末や読み手によって改行として扱われる文字を \n に揃える
var breaks = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n")

// Block は、複数行の文（要約・本文など）を出せる形にする。改行は \n に揃える
func Block(s string) string { return Strip(breaks.Replace(s)) }

var spaces = strings.NewReplacer("\n", " ", "\t", " ")

// Line は、1 行で出す文（見出しなど）を出せる形にする。改行とタブは空白にする
func Line(s string) string { return spaces.Replace(Block(s)) }

// Cut は s を n 字で切り、切ったときだけ tail を付ける
func Cut(s string, n int, tail string) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + tail
}

// Indent は、空でない行の頭に prefix を付ける
func Indent(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = prefix + l
		}
	}
	return strings.Join(lines, "\n")
}

// CheckLine は、1 行で書く欄（name）に、改行・タブ・制御文字が入っていればエラーを返す
func CheckLine(name, s string) error {
	return check(name, s, "改行・タブ・制御文字を除いて 1 行で書く", func(r rune) bool {
		return hidden(r) || strings.ContainsRune("\n\t\u2028\u2029", r)
	})
}

// CheckBlock は、複数行で書く欄（name）に、制御文字が入っていればエラーを返す。改行（CRLF も）とタブは通す
func CheckBlock(name, s string) error {
	return check(name, s, "改行とタブのほかの制御文字を除く", func(r rune) bool { return hidden(r) && r != '\r' })
}

func check(name, s, how string, bad func(rune) bool) error {
	for _, r := range s {
		if bad(r) {
			return fmt.Errorf("%sに使えない文字 %U が入っている。%s", name, r, how)
		}
	}
	return nil
}
