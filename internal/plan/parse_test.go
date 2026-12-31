package plan

import (
	"os"
	"strings"
	"testing"
)

func TestParseTODO(t *testing.T) {
	md := strings.Join([]string{
		"# 記事 API の移行",
		"",
		"作成日: 2026-11-15",
		"状態: 計画のみ（未実装）",
		"",
		"## 概要",
		"",
		"- [ ] 概要の中のチェックボックスは読まない",
		"",
		"## TODO",
		"",
		"- [x] 段階 1: 新しい表を作る",
		"- [X] 段階 2: 両方に書く",
		"  - [ ] 字下げした子の行は読まない",
		"- [ ] 段階 3: 読む先を移す",
		"* [ ] 「*」の行は読まない",
		"-[ ] 空白の無い行は読まない",
		"",
		"### 段階の補足",
		"",
		"- [ ] H3 の下もまだ TODO 節",
		"",
		"## 次の節",
		"",
		"- [ ] 節の外は読まない",
		"状態: 完了（H2 の後の状態は見ない）",
	}, "\n")
	d := Parse([]byte(md))
	if d.Title != "記事 API の移行" || d.State != "計画のみ（未実装）" || !d.HasTODO {
		t.Fatalf("doc = %+v", d)
	}
	want := []Todo{
		{"段階 1: 新しい表を作る", true},
		{"段階 2: 両方に書く", true},
		{"段階 3: 読む先を移す", false},
		{"H3 の下もまだ TODO 節", false},
	}
	if len(d.Todos) != len(want) {
		t.Fatalf("todos = %+v", d.Todos)
	}
	for i := range want {
		if d.Todos[i] != want[i] {
			t.Errorf("todo %d = %+v, want %+v", i, d.Todos[i], want[i])
		}
	}
	if done, total := d.Progress(); done != 2 || total != 4 {
		t.Errorf("progress = %d/%d", done, total)
	}
	if n, ok := d.Next(); !ok || n.Text != "段階 3: 読む先を移す" {
		t.Errorf("next = %+v %v", n, ok)
	}
	if d.Finished() || d.TooMany() {
		t.Errorf("finished = %v tooMany = %v", d.Finished(), d.TooMany())
	}
}

func TestParseNumberedHeadingAndCRLF(t *testing.T) {
	d := Parse([]byte("# 計画\r\n\r\n## 8. TODO\r\n\r\n- [ ] 変更 1\r\n- [x] 変更 2\r\n"))
	if !d.HasTODO || len(d.Todos) != 2 || d.Todos[0].Text != "変更 1" || !d.Todos[1].Done {
		t.Fatalf("doc = %+v", d)
	}
	for _, h := range []string{"## TODO メモ", "### TODO", "## todo", "## 8.TODO の書き方"} {
		if Parse([]byte(h + "\n- [ ] x\n")).HasTODO {
			t.Errorf("%q を TODO 節として読んだ", h)
		}
	}
}

func TestParseSkipsCodeBlocks(t *testing.T) {
	md := strings.Join([]string{
		"# 設計",
		"",
		"```markdown",
		"## TODO",
		"",
		"- [ ] 例の行",
		"```",
		"",
		"~~~~",
		"```",
		"## TODO",
		"- [ ] ~~~~ の中の ``` では閉じない",
		"~~~~",
		"",
		"説明の中の ```` ``` ```` は閉じない",
		"",
		"> ```sh",
		"> ## TODO",
		"> ```",
	}, "\n")
	d := Parse([]byte(md))
	if d.HasTODO || len(d.Todos) != 0 {
		t.Fatalf("doc = %+v", d)
	}
	// フェンスが閉じた後の TODO 節は読む
	d = Parse([]byte(md + "\n\n## TODO\n\n- [ ] 本物\n"))
	if !d.HasTODO || len(d.Todos) != 1 || d.Todos[0].Text != "本物" {
		t.Fatalf("doc = %+v", d)
	}
}

func TestParseInlineCodeIsNotFence(t *testing.T) {
	const todo = "\n\n## TODO\n\n- [ ] 本物\n"
	cases := []struct {
		name string
		md   string
		want bool // 後ろの TODO 節を読むか
	}{
		{"行頭のインラインコードは始まりではない", "``` a ``` の説明" + todo, true},
		{"後ろの ` が 1 つでも始まりではない", "```a`b" + todo, true},
		{"字下げした行頭のインラインコードも始まりではない", "  ```` ``` ```` の説明" + todo, true},
		{"言語名つきのフェンスは始まり", "```go" + todo, false},
		{"~ のフェンスは後ろに ` があっても始まり", "~~~ a ``` b" + todo, false},
		{"~ のフェンスは後ろに ~ があっても始まり", "~~~ a ~~~" + todo, false},
		{"コードブロックの中のインラインコードでは閉じない", "```\n``` a ```" + todo, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := Parse([]byte(c.md))
			if d.HasTODO != c.want || (len(d.Todos) == 1) != c.want {
				t.Errorf("%q: doc = %+v, want TODO = %v", c.md, d, c.want)
			}
		})
	}
}

func TestParseTooManyAndFinished(t *testing.T) {
	var b strings.Builder
	b.WriteString("## TODO\n")
	for range 11 {
		b.WriteString("- [x] 行\n")
	}
	d := Parse([]byte(b.String()))
	if !d.TooMany() || !d.Finished() {
		t.Fatalf("tooMany = %v finished = %v", d.TooMany(), d.Finished())
	}
	cases := []struct {
		md   string
		want bool
	}{
		{"状態: 完了\n", true},
		{"状態：見送り（別の案にした）\n", true},
		{"状態: 実装中\n## TODO\n- [x] a\n- [ ] b\n", false},
		{"## TODO\n", false}, // 行が無い TODO 節は終わっていない
		{"# 見出しだけ\n", false},
	}
	for _, c := range cases {
		if got := Parse([]byte(c.md)).Finished(); got != c.want {
			t.Errorf("%q: finished = %v", c.md, got)
		}
	}
}

// この設計書そのものを読む。済みの数は実装が進むと変わるので、行数と中身だけを確かめる
func TestParseDesignDoc(t *testing.T) {
	b, err := os.ReadFile("../../plans/20261115-hcq-improve/design.md")
	if err != nil {
		t.Skip(err)
	}
	d := Parse(b)
	if !d.HasTODO || len(d.Todos) != 6 {
		t.Fatalf("todos = %+v", d.Todos)
	}
	for i, td := range d.Todos {
		if !strings.HasPrefix(td.Text, "変更 ") {
			t.Errorf("todo %d = %q（3.2 の例のブロックを拾った？）", i, td.Text)
		}
	}
	if d.State == "" {
		t.Errorf("state = %q", d.State)
	}
	if d.Title != "hcq の改善 4 件の設計（打ち返し・プランの TODO・進行中・画面）" {
		t.Errorf("title = %q", d.Title)
	}
}
