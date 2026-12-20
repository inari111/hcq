package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/deliver"
	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/overview"
	"github.com/inari111/hcq/internal/plan"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
)

// Mac アプリの Swift のテストは、testdata/api の golden を読んで API の応答の形を確かめる
var update = flag.Bool("update", false, "testdata/api の golden を書き直す")

// 機械の時差に左右されないよう、time.Local は使わない
var goldenNow = time.Date(2026, 11, 12, 9, 0, 0, 0, time.FixedZone("JST", 9*3600))

// goldenCase は API への要求 1 件と、書き出す golden のファイル
type goldenCase struct {
	file   string
	method string
	path   string
	body   string
	noAuth bool
	// fix は、時計を固定できない欄を goldenNow の文字列に置き換える
	fix func(body map[string]any)
}

// 時計を固定できない欄。いずれも production のコードが time.Now を直接呼ぶ
func fixItemsNow(b map[string]any) { b["now"] = goldenNow.Format(time.RFC3339) } // server.go の listItems

func fixSnooze(b map[string]any) { b["snooze_until"] = goldenNow.Format(time.RFC3339) } // server.go の snooze

// 依頼の POST は、overview.Source.Requests が request.Open で開く Store（time.Now）で書く
func fixRequestTimes(b map[string]any) {
	now := goldenNow.Format(time.RFC3339)
	b["updated_at"] = now
	if d, ok := b["delivery"].(map[string]any); ok {
		d["at"] = now
	}
	if notes, ok := b["notes"].([]any); ok {
		for _, n := range notes {
			n.(map[string]any)["at"] = now
		}
	}
}

// goldenScene は、golden を取る場面を作る。ids は場面の項目と依頼の id
type goldenScene struct {
	srv  *Server
	ids  map[string]string
	root string
}

func newGoldenScene(t *testing.T) *goldenScene {
	t.Helper()
	// 一時ディレクトリは 1 つにまとめ、golden では 1 つの接頭辞（<ROOT>）に置き換える
	root := t.TempDir()
	hcqRoot, src := filepath.Join(root, "commander"), filepath.Join(root, "src")
	for _, d := range []string{"acme/queue", "acme/requests", "beta/queue"} {
		if err := os.MkdirAll(filepath.Join(hcqRoot, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	clk := goldenNow
	now := func() time.Time { return clk }
	at := func(hour, min int) { clk = time.Date(2026, 11, 12, hour, min, 0, 0, goldenNow.Location()) }

	reg := &queue.Registry{Root: hcqRoot, Now: now}
	snd, fake := &recSender{}, &hc.Fake{}
	s, err := New(&deliver.Service{Queues: reg, Sender: snd}, 8765, "")
	if err != nil {
		t.Fatal(err)
	}
	s.WithSource(&overview.Source{Queues: reg, Plans: &plan.Scanner{Src: src, Root: hcqRoot}, HC: fake, Sender: snd, Now: now})
	markRex(t, s, "beta")
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	acme, err := reg.Store("acme")
	must(err)
	beta, err := reg.Store("beta")
	must(err)
	add := func(st *queue.Store, in queue.AddInput) queue.Item {
		t.Helper()
		it, err := st.Add(in)
		must(err)
		return it
	}
	answer := func(org, id string, a queue.Answer) queue.Item {
		t.Helper()
		it, err := s.svc.Answer(ctx, org, id, a)
		must(err)
		return it
	}

	// decision P1（open）。選択肢・brain の予測・証跡・リンク・AI の返事（changed 付き）を持つ
	evidence := filepath.Join(root, "shot.png")
	must(os.WriteFile(evidence, []byte("png"), 0o600))
	at(8, 0)
	decision := add(acme, queue.AddInput{
		Type: "decision", Priority: "P1", Area: "blog", From: "acme-lead", Title: "記事 API の移行方式",
		Summary: "旧 API を残すか決める", Body: "## 背景\n\n旧 API の利用者が残っている。\n",
		Options:         []queue.Option{{Key: "A", Label: "段階的に移す", Recommended: true}, {Key: "B", Label: "一度に切り替える"}},
		BrainPrediction: &queue.BrainPrediction{Choice: "A", Why: "過去の移行は段階的に進めた"},
		EvidenceFiles:   []string{evidence},
		Links:           []string{"https://example.com/acme/blog/pull/1"},
	})
	at(8, 10)
	_, err = acme.AgentReply(decision.ID, queue.ReplyInput{Message: "利用者の数を足した", From: "acme-lead", Summary: new("旧 API の利用者は 3 社")})
	must(err)

	// 届けの状態が undelivered・delivered・no-target の回答済みの項目（hc で動く org）
	at(8, 20)
	undelivered := add(acme, queue.AddInput{Type: "review", Priority: "P2", Area: "infra", From: "acme-lead", Title: "インフラの変更を確認"})
	delivered := add(acme, queue.AddInput{Type: "fyi", Priority: "P3", Area: "docs", From: "acme-lead", Title: "README を直した"})
	noTarget := add(acme, queue.AddInput{Type: "fyi", Priority: "P3", Area: "docs", Title: "届け先の無い知らせ"})
	at(8, 25)
	snd.err = errors.New("hc send が exit 9 で終わった: blocked")
	answer("acme", undelivered.ID, queue.Answer{Action: "approve", Via: "web"})
	snd.err = nil
	answer("acme", delivered.ID, queue.Answer{Action: "ack", Via: "web"})
	answer("acme", noTarget.ID, queue.Answer{Action: "ack", Via: "web"})
	_, err = acme.Close(delivered.ID) // 司令塔が処理した（完了の列に出す）
	must(err)

	// POST の相手にする open の項目と、後回しにした項目
	at(8, 30)
	forSnooze := add(acme, queue.AddInput{Type: "user-action", Priority: "P2", Area: "ops", From: "acme-lead", Title: "証明書を更新する", Copy: "make renew-cert"})
	forReply := add(acme, queue.AddInput{Type: "idea", Priority: "P2", Area: "ux", From: "acme-lead", Title: "検索の候補を出す"})
	forBrain := add(acme, queue.AddInput{Type: "fyi", Priority: "P3", Area: "ux", From: "acme-lead", Title: "色を変えた"})
	snoozed := add(acme, queue.AddInput{Type: "idea", Priority: "P3", Area: "blog", From: "acme-lead", Title: "古いタグを整理する"})
	_, err = acme.Snooze(snoozed.ID, goldenNow.Add(2*time.Hour))
	must(err)

	// Rex で動く org。司令塔が未読（unread）と、知らせる前（queued）。unread は 2 回知らせたので、既定の一覧にも出る
	at(8, 40)
	betaOpen := add(beta, queue.AddInput{Type: "blocked", Priority: "P2", Area: "api", From: "beta-lead", Title: "API の鍵が要る"})
	unread := add(beta, queue.AddInput{Type: "fyi", Priority: "P2", Area: "api", From: "beta-worker", Title: "ログを足した"})
	queued := add(beta, queue.AddInput{Type: "decision", Priority: "P2", Area: "api", From: "beta-worker", Title: "ログの形式",
		Options: []queue.Option{{Key: "A", Label: "JSON"}, {Key: "B", Label: "テキスト"}}})
	answer("beta", unread.ID, queue.Answer{Action: "ack", Via: "web"})
	at(8, 41)
	_, step, err := beta.Announce(unread.ID, "beta-worker", queue.DefaultAnnouncePolicy())
	must(err)
	if step != queue.StepAnnounce {
		t.Fatalf("1 回目の step = %v", step)
	}
	at(8, 46)
	_, step, err = beta.Announce(unread.ID, "beta-worker", queue.DefaultAnnouncePolicy())
	must(err)
	if step != queue.StepAnnounce {
		t.Fatalf("2 回目の step = %v", step)
	}
	at(8, 59)
	answer("beta", queued.ID, queue.Answer{Action: "choose", Choice: "A", Via: "web"})

	// プラン: 進行中のもの・終わったもの・登録したが消えたもの
	writePlan := func(dir, name, doc string) string {
		p := filepath.Join(src, "acme", "blog", "plans", dir, name)
		must(os.MkdirAll(filepath.Dir(p), 0o700))
		must(os.WriteFile(p, []byte(doc), 0o600))
		return p
	}
	planMove := writePlan("20261115-move", "move.md", "# 記事 API の移行\n\n状態: 実装中\n\n## TODO\n\n- [x] 段階 1\n- [ ] 段階 2 両方に書く\n")
	writePlan("20261101-done", "done.md", "# 古い設定の整理\n\n## TODO\n\n- [x] 設定を消す\n")
	must(os.WriteFile(filepath.Join(hcqRoot, "acme", "plans"), []byte(filepath.Join(src, "acme", "gone", "plans", "x", "gone.md")+"\n"), 0o600))

	// 依頼: 子のある作業中の依頼と、閉じたが知らせが未配達の依頼
	at(8, 45)
	reqs, err := s.src.Requests("acme")
	must(err)
	reqs.Now = now
	working, err := reqs.Add(request.AddInput{Title: "記事 API の移行", Summary: "旧 API を新しい API に移す", Plan: planMove})
	must(err)
	_, err = reqs.LinkItem(working.ID, decision.ID)
	must(err)
	at(8, 46)
	_, err = reqs.Set(working.ID, request.SetInput{Note: "段階 1 が終わった"})
	must(err)
	at(8, 50)
	old, err := reqs.Add(request.AddInput{Title: "古い設定の整理"})
	must(err)
	at(8, 55)
	snd.err = errors.New("hc send が exit 3 で終わった: not_found")
	_, err = reqs.Close(ctx, snd, old.ID, "web")
	must(err)
	snd.err = nil
	fake.Terminals = []hc.Terminal{
		{Address: "t1", Name: "acme-migrate", State: "live", Status: "working", Labels: map[string]string{"org": "acme", request.LabelKey: working.ID}},
		{Address: "t2", Name: "acme-forgot", State: "live", Status: "done", Labels: map[string]string{"org": "acme"}, Title: "付け忘れ"},
	}
	snd.sent = nil
	clk = goldenNow
	return &goldenScene{srv: s, root: root, ids: map[string]string{
		"decision": decision.ID, "undelivered": undelivered.ID, "snooze": forSnooze.ID, "reply": forReply.ID, "brain": forBrain.ID,
		"working": working.ID, "old": old.ID, "betaOpen": betaOpen.ID,
	}}
}

// cases は golden を取る要求を、送る順に返す。GET を先に全部取るのは、POST で記録が変わると、後の GET の中身が変わるため
func (g *goldenScene) cases() []goldenCase {
	item := func(id, op string) string { return "/api/orgs/acme/items/" + id + op }
	return []goldenCase{
		{file: "items.json", method: "GET", path: "/api/items", fix: fixItemsNow},
		{file: "items_all.json", method: "GET", path: "/api/items?all=1", fix: fixItemsNow},
		{file: "items_org.json", method: "GET", path: "/api/items?org=acme", fix: fixItemsNow},
		{file: "item_detail.json", method: "GET", path: item(g.ids["decision"], "")},
		// decision は primary_action が空なので、空でない詳細（user-action の done）も取る
		{file: "item_detail_action.json", method: "GET", path: item(g.ids["snooze"], "")},
		{file: "requests.json", method: "GET", path: "/api/requests"},
		{file: "plans.json", method: "GET", path: "/api/plans?all=1"},
		{file: "board.json", method: "GET", path: "/api/board"},
		{file: "error_403_token.json", method: "GET", path: "/api/items", noAuth: true},
		{file: "error_404_queue.json", method: "GET", path: "/api/items?org=" + url.QueryEscape("nope")},
		{file: "answer.json", method: "POST", path: item(g.ids["decision"], "/answer"), body: `{"action":"choose","choice":"A","comment":"段階的に進める"}`},
		{file: "error_409_answered.json", method: "POST", path: item(g.ids["decision"], "/answer"), body: `{"action":"choose","choice":"B"}`},
		{file: "reply.json", method: "POST", path: item(g.ids["reply"], "/reply"), body: `{"comment":"候補は 5 件まで"}`},
		{file: "snooze.json", method: "POST", path: item(g.ids["snooze"], "/snooze"), body: `{"minutes":90}`, fix: fixSnooze},
		{file: "brain.json", method: "POST", path: item(g.ids["brain"], "/brain")},
		{file: "redeliver_item.json", method: "POST", path: item(g.ids["undelivered"], "/redeliver")},
		{file: "request_close.json", method: "POST", path: "/api/orgs/acme/requests/" + g.ids["working"] + "/close", fix: fixRequestTimes},
		{file: "request_redeliver.json", method: "POST", path: "/api/orgs/acme/requests/" + g.ids["old"] + "/redeliver", fix: fixRequestTimes},
	}
}

// normalize は応答の JSON から、実行ごとに変わる値を除く。一時ディレクトリは <ROOT> に置き換える
func (g *goldenScene) normalize(v any) any {
	prefixes := []string{g.root}
	if real, err := filepath.EvalSymlinks(g.root); err == nil && real != g.root {
		prefixes = append(prefixes, real)
	}
	// 長い方から置き換える（/private/var が /var を含むため）
	slices.SortFunc(prefixes, func(a, b string) int { return len(b) - len(a) })
	var walk func(any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case string:
			for _, p := range prefixes {
				x = strings.ReplaceAll(x, p, "<ROOT>")
			}
			return x
		case []any:
			for i := range x {
				x[i] = walk(x[i])
			}
		case map[string]any:
			for k := range x {
				x[k] = walk(x[k])
			}
		}
		return v
	}
	return walk(v)
}

func decodeJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

// golden は応答を、golden のファイルの形（status・content_type・body）にする
func (g *goldenScene) golden(t *testing.T, c goldenCase) map[string]any {
	t.Helper()
	hdr := map[string]string{}
	if !c.noAuth {
		hdr["X-Hcq-Token"] = g.srv.Token()
	}
	if c.method == "POST" {
		hdr["Origin"] = "http://127.0.0.1:8765"
	}
	w := do(g.srv, c.method, c.path, c.body, hdr)
	ct := w.Header().Get("Content-Type")
	var body any = w.Body.String()
	if strings.HasPrefix(ct, "application/json") {
		v, err := decodeJSON(w.Body.Bytes())
		if err != nil {
			t.Fatalf("%s: %v: %s", c.file, err, w.Body)
		}
		if m, ok := v.(map[string]any); ok && c.fix != nil {
			c.fix(m)
		}
		body = v
	}
	return map[string]any{"status": json.Number(fmt.Sprint(w.Code)), "content_type": ct, "body": g.normalize(body)}
}

func join(path, k string) string {
	if path == "" {
		return k
	}
	return path + "." + k
}

// diffPaths は、2 つの JSON の値が違う場所を、body.items[2].delivery.state のような道筋で返す
func diffPaths(path string, want, got any, out *[]string) {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			*out = append(*out, path+"（型が違う）")
			return
		}
		keys := map[string]bool{}
		for k := range w {
			keys[k] = true
		}
		for k := range g {
			keys[k] = true
		}
		for _, k := range slices.Sorted(func(yield func(string) bool) {
			for k := range keys {
				if !yield(k) {
					return
				}
			}
		}) {
			wv, wok := w[k]
			gv, gok := g[k]
			switch {
			case !wok:
				*out = append(*out, join(path, k)+"（golden に無い）")
			case !gok:
				*out = append(*out, join(path, k)+"（応答に無い）")
			default:
				diffPaths(join(path, k), wv, gv, out)
			}
		}
	case []any:
		g, ok := got.([]any)
		if !ok {
			*out = append(*out, path+"（型が違う）")
			return
		}
		if len(w) != len(g) {
			*out = append(*out, fmt.Sprintf("%s（件数: golden %d, 応答 %d）", path, len(w), len(g)))
		}
		for i := 0; i < min(len(w), len(g)); i++ {
			diffPaths(fmt.Sprintf("%s[%d]", path, i), w[i], g[i], out)
		}
	default:
		if !reflect.DeepEqual(want, got) {
			*out = append(*out, fmt.Sprintf("%s: golden %v, 応答 %v", path, want, got))
		}
	}
}

func TestGolden(t *testing.T) {
	g := newGoldenScene(t)
	dir := filepath.Join("testdata", "api")
	if *update {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range g.cases() {
		got := g.golden(t, c)
		file := filepath.Join(dir, c.file)
		if *update {
			// <ROOT> を \u003c に直さず、そのまま書く
			var buf bytes.Buffer
			enc := json.NewEncoder(&buf)
			enc.SetEscapeHTML(false)
			enc.SetIndent("", "  ")
			if err := enc.Encode(got); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, buf.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		b, err := os.ReadFile(file)
		if err != nil {
			t.Errorf("%s: %v（go test ./internal/web -run TestGolden -update で作る）", c.file, err)
			continue
		}
		want, err := decodeJSON(b)
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		// 比べる前に、応答を golden と同じ経路（JSON の文字列）にそろえる
		gb, _ := json.Marshal(got)
		gotv, _ := decodeJSON(gb)
		var diffs []string
		diffPaths("", want, gotv, &diffs)
		if len(diffs) > 0 {
			if len(diffs) > 20 {
				diffs = append(diffs[:20], fmt.Sprintf("…ほか %d 件", len(diffs)-20))
			}
			t.Errorf("%s %s %s が golden と違う:\n  %s", c.file, c.method, c.path, strings.Join(diffs, "\n  "))
		}
	}
}
