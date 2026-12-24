package web

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/deliver"
	"github.com/inari111/hcq/internal/overview"
	"github.com/inari111/hcq/internal/queue"
)

// 画面（app.js）の振る舞いは、headless Chrome で開いて確かめる。Chrome が無い環境では飛ばす。
// Chrome とは --remote-debugging-pipe でやり取りする。WebSocket を使わないので、標準ライブラリだけで済む

// findChrome は Chrome のパスを返す。HCQ_TEST_CHROME があればそれを使う。見つからなければ空
func findChrome() string {
	if p := os.Getenv("HCQ_TEST_CHROME"); p != "" {
		return p
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	if p := "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"; isFile(p) {
		return p
	}
	return ""
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// browser は、headless Chrome の 1 つのタブ
type browser struct {
	t       *testing.T
	in      *os.File // Chrome が読む口（Chrome の fd 3）
	out     *os.File // Chrome が書く口（Chrome の fd 4）
	r       *bufio.Reader
	id      int
	session string
}

func startBrowser(t *testing.T) *browser {
	t.Helper()
	if testing.Short() {
		t.Skip("-short では Chrome を起動しない")
	}
	chrome := findChrome()
	if chrome == "" {
		t.Skip("Chrome が無い（HCQ_TEST_CHROME でパスを指定できる）")
	}
	// t.TempDir は、Chrome の子プロセスが書いている途中だと消せずにテストが落ちるので、自分で作って消す
	dir, err := os.MkdirTemp("", "hcq-chrome-")
	if err != nil {
		t.Fatal(err)
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(chrome, "--headless=new", "--remote-debugging-pipe", "--user-data-dir="+dir,
		"--no-first-run", "--no-default-browser-check", "--window-size=1000,700", "about:blank")
	cmd.ExtraFiles = []*os.File{inR, outW}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	inR.Close()
	outW.Close()
	t.Cleanup(func() {
		inW.Close()
		cmd.Process.Kill()
		cmd.Wait()
		outR.Close()
		os.RemoveAll(dir)
	})
	b := &browser{t: t, in: inW, out: outR, r: bufio.NewReader(outR)}
	var target struct{ TargetID string }
	b.call("Target.createTarget", map[string]any{"url": "about:blank"}, &target)
	var attached struct{ SessionID string }
	b.call("Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &attached)
	b.session = attached.SessionID
	return b
}

// call は DevTools の命令を 1 つ送り、結果を out に読む。途中に届く知らせ（id の無いもの）は読み捨てる
func (b *browser) call(method string, params any, out any) {
	b.t.Helper()
	b.id++
	msg := map[string]any{"id": b.id, "method": method, "params": params}
	if b.session != "" {
		msg["sessionId"] = b.session
	}
	data, _ := json.Marshal(msg)
	if _, err := b.in.Write(append(data, 0)); err != nil {
		b.t.Fatalf("%s: %v", method, err)
	}
	b.out.SetReadDeadline(time.Now().Add(20 * time.Second))
	for {
		line, err := b.r.ReadBytes(0)
		if err != nil {
			b.t.Fatalf("%s: %v", method, err)
		}
		var resp struct {
			ID     int
			Result json.RawMessage
			Error  *struct{ Message string }
		}
		if err := json.Unmarshal(line[:len(line)-1], &resp); err != nil {
			b.t.Fatalf("%s: %v", method, err)
		}
		if resp.ID != b.id {
			continue
		}
		if resp.Error != nil {
			b.t.Fatalf("%s: %s", method, resp.Error.Message)
		}
		if out != nil {
			if err := json.Unmarshal(resp.Result, out); err != nil {
				b.t.Fatalf("%s: %v", method, err)
			}
		}
		return
	}
}

// eval はページで式を評価し、値を v に読む。Promise なら待つ
func (b *browser) eval(expr string, v any) {
	b.t.Helper()
	var res struct {
		Result           struct{ Value json.RawMessage }
		ExceptionDetails *struct {
			Text      string
			Exception struct{ Description string }
		}
	}
	b.call("Runtime.evaluate", map[string]any{"expression": expr, "awaitPromise": true, "returnByValue": true}, &res)
	if e := res.ExceptionDetails; e != nil {
		b.t.Fatalf("%s: %s %s", expr, e.Text, e.Exception.Description)
	}
	if v != nil {
		if err := json.Unmarshal(res.Result.Value, v); err != nil {
			b.t.Fatalf("%s: %v（値 %s）", expr, err, res.Result.Value)
		}
	}
}

func (b *browser) num(expr string) float64 {
	b.t.Helper()
	var n float64
	b.eval(expr, &n)
	return n
}

// open は url を開き、cond が true になるまで待つ
func (b *browser) open(url, cond string) {
	b.t.Helper()
	b.call("Page.navigate", map[string]any{"url": url}, nil)
	b.wait("document.readyState === 'complete' && typeof state === 'object' && (" + cond + ")")
}

// wait は cond が true になるまで待つ
func (b *browser) wait(cond string) {
	b.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; {
		var ok bool
		b.eval(cond, &ok)
		if ok {
			return
		}
		if time.Now().After(deadline) {
			b.t.Fatalf("%s にならない", cond)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// checkSelVisible は、一覧で選んでいる行が、一覧の見えるところにあるかを確かめる。位置の端数で 1px までずれる
func (b *browser) checkSelVisible(what string) {
	b.t.Helper()
	var pos struct{ Top, Bottom, ListTop, ListBottom float64 }
	b.eval("(() => { const r = document.querySelector('#list .sel').getBoundingClientRect(), l = document.querySelector('#list').getBoundingClientRect(); "+
		"return { Top: r.top, Bottom: r.bottom, ListTop: l.top, ListBottom: l.bottom } })()", &pos)
	if pos.Top < pos.ListTop-1 || pos.Bottom > pos.ListBottom+1 {
		b.t.Errorf("%s行（%v〜%v）が、一覧の見えるところ（%v〜%v）に無い", what, pos.Top, pos.Bottom, pos.ListTop, pos.ListBottom)
	}
}

// serveForBrowser は root のキューを出すサーバーを 127.0.0.1 で動かし、画面の URL を返す
func serveForBrowser(t *testing.T, root string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	reg := &queue.Registry{Root: root}
	s, err := New(&deliver.Service{Queues: reg, Sender: &nopSender{}}, ln.Addr().(*net.TCPAddr).Port, "")
	if err != nil {
		t.Fatal(err)
	}
	s.WithSource(&overview.Source{Queues: reg})
	srv := &http.Server{Handler: s}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return s.URL()
}

// 一覧をスクロールしたあと、一定の間隔の読み直し（キューは 3 秒、ボードは 10 秒ごと）で、選んだ行のところへ戻さない。
// 新しい項目は、同じ優先度の中で下に並ぶ。戻されると、下のほうにある新しい項目をスクロールしても見られない
func TestListKeepsScrollOnReload(t *testing.T) {
	b := startBrowser(t)
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "myorg", "queue"), 0o700)
	st, err := (&queue.Registry{Root: root}).Store("myorg")
	if err != nil {
		t.Fatal(err)
	}
	const n = 30 // 一覧が画面からはみ出す数
	for i := range n {
		if _, err := st.Add(queue.AddInput{Type: "fyi", Priority: "P2", Area: "blog", Title: "項目 " + strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	// 回答済みの項目は、「回答済み・後回しも表示」にしたときだけ、優先度が高いので一覧の上に入る
	const answered = 8
	for i := range answered {
		it, err := st.Add(queue.AddInput{Type: "fyi", Priority: "P1", Area: "done", Title: "回答済み " + strconv.Itoa(i)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Answer(it.ID, queue.Answer{Action: "ack"}); err != nil {
			t.Fatal(err)
		}
	}
	url := serveForBrowser(t, root)

	for _, tc := range []struct {
		view   string
		rows   string // 一覧の行
		reload string // 一定の間隔で呼ぶ読み直し
		last   string // 一覧の最後の行を選ぶ
	}{
		{"queue", "#list .row", "loadList()", "select(keyOf(state.items.at(-1)))"},
		{"board", "#list .col-your-turn .card", "loadBoard()", "selectCard(boardColumn('your-turn').at(-1).key)"},
	} {
		t.Run(tc.view, func(t *testing.T) {
			b.t = t
			b.open(url+"&view="+tc.view, fmt.Sprintf("document.querySelectorAll(%q).length === %d && !!document.querySelector('#list .sel')", tc.rows, n))
			// マウスのホイールと同じく、選んだ行は変えずに一番下までスクロールする
			top := b.num("(() => { const l = document.querySelector('#list'); l.scrollTop = l.scrollHeight; return l.scrollTop })()")
			if top == 0 {
				t.Fatal("一覧が画面からはみ出していないので、スクロールを確かめられない")
			}
			if got := b.num("(async () => { await " + tc.reload + "; return document.querySelector('#list').scrollTop })()"); got != top {
				t.Errorf("読み直したあとの scrollTop = %v, want %v（選んだ行のところへ戻された）", got, top)
			}
			// 選び直したときは、選んだ行が見えるところまで動かす（j / k で動いたとき）
			b.eval("document.querySelector('#list').scrollTop = 0; "+tc.last, nil)
			b.checkSelVisible("選び直した最後の")
		})
	}

	// 一覧の中身を変える切り替えでは、選んだ行が見えるところまで動かす。選んだものは変わらなくても、上に行が入ると下へずれる
	t.Run("queue の回答済みも表示", func(t *testing.T) {
		b.t = t
		b.open(url+"&view=queue", fmt.Sprintf("document.querySelectorAll('#list .row').length === %d && !!document.querySelector('#list .sel')", n))
		b.eval("select(keyOf(state.items.at(-1)))", nil)
		b.eval("document.querySelector('#show-all').click()", nil)
		b.wait(fmt.Sprintf("document.querySelectorAll('#list .row').length === %d", n+answered))
		b.checkSelVisible("回答済みも表示にしたあと、選んでいる")
	})
}

func TestQueueOrgOrder(t *testing.T) {
	b := startBrowser(t)
	root := t.TempDir()
	for i, org := range []string{"alpha", "beta", "alpha"} {
		os.MkdirAll(filepath.Join(root, org, "queue"), 0o700)
		st, err := (&queue.Registry{Root: root}).Store(org)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Add(queue.AddInput{Type: "fyi", Priority: fmt.Sprintf("P%d", i+1), Area: "blog", Title: "item" + strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	b.open(serveForBrowser(t, root), "document.querySelectorAll('.queue-org').length === 2 && state.detail?.title === 'item0'")
	b.eval("document.dispatchEvent(new KeyboardEvent('keydown', {key:'j'}))", nil)
	b.wait("state.detail?.title === 'item2' && $('.queue-org span').textContent === '2'")
	b.eval("$('.queue-tools button:last-child').click()", nil)
	b.wait("!$('.queue-org') && document.querySelectorAll('.row .title')[1].textContent === 'item1' && $('.row.sel .title').textContent === 'item2'")
	b.eval("$('.queue-tools button').click(); move(-1)", nil)
	b.wait("state.detail?.title === 'item0'")
	b.eval("answer('ack')", nil)
	b.wait("state.items.length === 2 && state.detail?.title === 'item2'")
}

func TestBoardDoneDrop(t *testing.T) {
	b := startBrowser(t)
	b.open(serveForBrowser(t, t.TempDir())+"&view=board", "state.board.loaded && !!$('.col-done')")
	b.eval(`
		state.board.cards = [{key:"example", kind:"request", org:"alpha", column:"working",
			title:"sample", request:{title:"sample", org:"alpha", state:"open"}}];
		renderBoard();
		window.confirm = message => { window.promptText = message; return false; };
		const dragOptions = {dataTransfer:new DataTransfer(), cancelable:true};
		$('.card').dispatchEvent(new DragEvent('dragstart', dragOptions));
		$('.col-done').dispatchEvent(new DragEvent('dragover', dragOptions));
	`, nil)
	b.wait("!!$('.board.dragging .col-done.drop')")
	b.eval("$('.col-done').dispatchEvent(new DragEvent('drop', dragOptions))", nil)
	b.wait("!!window.promptText?.includes('sample') && !$('.col-done.drop') && !state.board.drag")
}
