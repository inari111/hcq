// Package plan はプランの md を走査し、## TODO 節の進み具合を読む
package plan

import (
	"regexp"
	"strings"
)

// TooManyTodos を超える行数の TODO 節には「TODO が多い」と出す
const TooManyTodos = 10

// Todo は ## TODO 節のチェックボックス 1 行
type Todo struct {
	Text string `json:"text"`
	Done bool   `json:"done"`
}

// Doc は md から読んだもの
type Doc struct {
	Title   string `json:"title,omitempty"` // 最初の H1
	State   string `json:"state,omitempty"` // 冒頭の「状態:」の値
	HasTODO bool   `json:"has_todo"`
	Todos   []Todo `json:"todos,omitempty"`
}

var (
	todoHeading = regexp.MustCompile(`^##\s+(?:\d+\.\s*)?TODO\s*$`)
	todoLine    = regexp.MustCompile(`^- \[([ xX])\]\s+(.*)$`)
	stateLine   = regexp.MustCompile(`^状態\s*[:：]\s*(.*)$`)
)

// Parse は md から H1・「状態:」・## TODO 節のチェックボックスを読む
//
//   - 見出しは「## TODO」か「## 8. TODO」。節は次の H1 か H2 で終わる
//   - 読むのは行頭が「- [ ]」か「- [x]」の行だけ。字下げした行は読まない
//   - コードブロック（行頭の ``` か ~~~ で囲んだ部分）の中は読まない
//   - 「状態:」は最初の H2 より前の行だけを見る
func Parse(b []byte) Doc {
	var d Doc
	var fence string // 開いているフェンス（``` など）。空なら外
	inTODO, seenH2 := false, false
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimRight(line, "\r")
		if f := fenceOf(line); f != "" {
			switch {
			case fence == "":
				fence = f
			case f[0] == fence[0] && len(f) >= len(fence) && strings.TrimSpace(strings.TrimLeft(line, " ")[len(f):]) == "":
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "# "):
			if d.Title == "" {
				d.Title = strings.TrimSpace(line[2:])
			}
			inTODO = false
			continue
		case strings.HasPrefix(line, "## "):
			seenH2 = true
			inTODO = todoHeading.MatchString(line)
			if inTODO {
				d.HasTODO = true
			}
			continue
		}
		if !seenH2 && d.State == "" {
			if m := stateLine.FindStringSubmatch(line); m != nil {
				d.State = strings.TrimSpace(m[1])
			}
		}
		if inTODO {
			if m := todoLine.FindStringSubmatch(line); m != nil {
				d.Todos = append(d.Todos, Todo{Text: strings.TrimSpace(m[2]), Done: m[1] != " "})
			}
		}
	}
	return d
}

// fenceOf は行がフェンスなら、その記号の並び（``` や ~~~~）を返す。字下げは 3 桁まで。
// ` の並びの後ろに ` がもう 1 つでもある行は、CommonMark と同じくインラインコードとみなす
func fenceOf(line string) string {
	t := strings.TrimLeft(line, " ")
	if len(line)-len(t) > 3 || len(t) < 3 {
		return ""
	}
	c := t[0]
	if c != '`' && c != '~' {
		return ""
	}
	n := 0
	for n < len(t) && t[n] == c {
		n++
	}
	if n < 3 {
		return ""
	}
	// 「``` a ``` の説明」のような行をフェンスと読むと、後ろの TODO 節がコードブロックの中とみなされる
	if c == '`' && strings.Contains(t[n:], "`") {
		return ""
	}
	return t[:n]
}

// Progress は済んだ TODO の数と全体の数を返す
func (d Doc) Progress() (done, total int) {
	for _, t := range d.Todos {
		if t.Done {
			done++
		}
	}
	return done, len(d.Todos)
}

// Next は最初の済んでいない TODO を返す
func (d Doc) Next() (Todo, bool) {
	for _, t := range d.Todos {
		if !t.Done {
			return t, true
		}
	}
	return Todo{}, false
}

// TooMany は TODO が TooManyTodos 行を超えているかを返す
func (d Doc) TooMany() bool { return len(d.Todos) > TooManyTodos }

// Finished は終わったプランかを返す。TODO が全部済んでいるか、「状態:」が完了・見送り
func (d Doc) Finished() bool {
	if strings.HasPrefix(d.State, "完了") || strings.HasPrefix(d.State, "見送り") {
		return true
	}
	done, total := d.Progress()
	return d.HasTODO && total > 0 && done == total
}
