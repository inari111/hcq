package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
)

// setReqEnv は acme（queue と requests）と inari111（requests だけ）を作り、hc を偽物にする
func setReqEnv(t *testing.T, f *hc.Fake) string {
	t.Helper()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "acme", "queue"), 0o700)
	os.MkdirAll(filepath.Join(root, "acme", "requests"), 0o700)
	os.MkdirAll(filepath.Join(root, "inari111", "requests"), 0o700)
	setEnv(t, root)
	orig := hcClient
	hcClient = f
	t.Cleanup(func() { hcClient = orig })
	return root
}

func TestReqAddSetDoneLs(t *testing.T) {
	f := &hc.Fake{}
	setReqEnv(t, f)
	id := strings.TrimSpace(capture(t, func() error {
		return cmdReq([]string{"add", "--org", "acme", "--title", "記事 API の移行", "--summary", "表を移す"})
	}))
	if _, err := os.Stat(filepath.Join(os.Getenv("HCQ_ROOT"), "acme", "requests", id+".json")); err != nil {
		t.Fatalf("id = %q: %v", id, err)
	}
	f.Terminals = []hc.Terminal{
		{Address: "t6h", Name: "acme-migrate", State: "live", Status: "working", Labels: map[string]string{"org": "acme", request.LabelKey: id}},
		{Address: "t6j", Name: "acme-forgot", State: "live", Status: "done", Labels: map[string]string{"org": "acme"}},
		{Address: "t6k", Name: "acme-typo", State: "live", Status: "working", Labels: map[string]string{"org": "acme", request.LabelKey: "20990101-0000-01"}},
	}

	out := capture(t, func() error { return cmdReq([]string{"ls", "--org", "acme"}) })
	for _, want := range []string{id + "  作業中", "記事 API の移行", "    子 acme-migrate  working\n", "依頼に紐づかない子: acme-forgot  done\n",
		"依頼に紐づかない子: acme-typo  working（hcq.req=20990101-0000-01 の依頼が無い）\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("ls に %q が無い:\n%s", want, out)
		}
	}

	q, err := (&where{org: "acme"}).store()
	if err != nil {
		t.Fatal(err)
	}
	it, err := q.Add(queue.AddInput{Type: "review", Priority: "P2", Area: "blog", Title: "計画を見てほしい"})
	if err != nil {
		t.Fatal(err)
	}
	capture(t, func() error { return cmdReq([]string{"link", id, it.ID, "--org", "acme"}) })
	out = capture(t, func() error {
		return cmdReq([]string{"set", id, "--org", "acme", "--state", "waiting", "--note", "判断を待っている"})
	})
	if out != id+"  waiting  記事 API の移行\n" {
		t.Fatalf("set: %q", out)
	}
	capture(t, func() error { return cmdReq([]string{"done", id, "--org", "acme", "--note", "受け入れた"}) })
	if out := capture(t, func() error { return cmdReq([]string{"ls", "--org", "acme"}) }); strings.Contains(out, id) {
		t.Fatalf("done が既定の ls に出た:\n%s", out)
	}

	out = capture(t, func() error { return cmdReq([]string{"ls", "--org", "acme", "--all", "--json"}) })
	var got struct {
		Requests []struct {
			ID, State, View string
			Notes           []struct{ Text string }
		}
		Unlinked []struct{ Name string }
		HCError  string `json:"hc_error"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(got.Requests) != 1 || got.Requests[0].State != "done" || got.Requests[0].View != "done" ||
		len(got.Requests[0].Notes) != 2 || got.Requests[0].Notes[1].Text != "受け入れた" {
		t.Fatalf("json = %+v", got)
	}
	// 済んだ依頼の子は「紐づかない子」に出さない
	if len(got.Unlinked) != 2 || got.Unlinked[0].Name != "acme-forgot" || got.Unlinked[1].Name != "acme-typo" || got.HCError != "" {
		t.Fatalf("unlinked = %+v hc_error = %q", got.Unlinked, got.HCError)
	}
}

func TestReqLsWithoutHC(t *testing.T) {
	setReqEnv(t, &hc.Fake{Err: errors.New("exec: \"hc\": executable file not found")})
	capture(t, func() error { return cmdReq([]string{"add", "--org", "inari111", "--title", "hcq の改善"}) })
	out := capture(t, func() error { return cmdReq([]string{"ls", "--org", "inari111"}) })
	if !strings.Contains(out, "hcq の改善") || !strings.Contains(out, "子: （hc から読めない）") || !strings.Contains(out, "hc から読めない: exec") {
		t.Fatalf("ls:\n%s", out)
	}
	out = capture(t, func() error { return cmdReq([]string{"ls", "--org", "inari111", "--json"}) })
	if !strings.Contains(out, `"hc_error": "exec`) || !strings.Contains(out, `"children": []`) {
		t.Fatalf("json:\n%s", out)
	}
}

func TestReqLsEmptyJSON(t *testing.T) {
	setReqEnv(t, &hc.Fake{})
	out := capture(t, func() error { return cmdReq([]string{"ls", "--org", "acme", "--json"}) })
	if !strings.Contains(out, `"requests": []`) || !strings.Contains(out, `"unlinked": []`) {
		t.Fatalf("json:\n%s", out)
	}
}

func TestReqLink(t *testing.T) {
	setReqEnv(t, &hc.Fake{})
	id := strings.TrimSpace(capture(t, func() error { return cmdReq([]string{"add", "--org", "acme", "--title", "記事 API の移行"}) }))
	st, err := (&where{org: "acme"}).store()
	if err != nil {
		t.Fatal(err)
	}
	it, err := st.Add(queue.AddInput{Type: "review", Priority: "P2", Area: "blog", Title: "計画を見てほしい"})
	if err != nil {
		t.Fatal(err)
	}
	out := capture(t, func() error { return cmdReq([]string{"link", id, it.ID, "--org", "acme"}) })
	if out != id+" に紐づけた（項目 1 件）\n" {
		t.Fatalf("link: %q", out)
	}
	out = capture(t, func() error { return cmdReq([]string{"ls", "--org", "acme"}) })
	if !strings.Contains(out, id+"  あなたの番") || !strings.Contains(out, "判断待ち 1 件") {
		t.Fatalf("ls:\n%s", out)
	}
	// 回答すると判断待ちから外れる
	if _, err := st.Answer(it.ID, queue.Answer{Action: "approve", Via: "cli"}); err != nil {
		t.Fatal(err)
	}
	if out := capture(t, func() error { return cmdReq([]string{"ls", "--org", "acme"}) }); strings.Contains(out, "判断待ち") {
		t.Fatalf("ls:\n%s", out)
	}
	// item.json には何も足さない
	b, _ := os.ReadFile(filepath.Join(st.Dir, it.ID, "item.json"))
	if strings.Contains(string(b), id) {
		t.Fatalf("item.json に依頼の id が入った:\n%s", b)
	}

	if err := cmdReq([]string{"link", id, "20261115-0000-nope-01", "--org", "acme"}); err == nil {
		t.Error("無い項目を紐づけた")
	}
	if err := cmdReq([]string{"link", id, it.ID, "--org", "inari111"}); err == nil {
		t.Error("キューの無い org で紐づけた")
	}
}

// waiting にできるのは、ユーザーがキューから判断を送れる項目（紐づいた未回答の項目）があるときだけ
func TestReqSetWaitingNeedsUnansweredItem(t *testing.T) {
	setReqEnv(t, &hc.Fake{})
	id := strings.TrimSpace(capture(t, func() error { return cmdReq([]string{"add", "--org", "acme", "--title", "記事 API の移行"}) }))
	waiting := func() error { return cmdReq([]string{"set", id, "--org", "acme", "--state", "waiting"}) }
	rs, reg, _, err := (&where{org: "acme"}).requests()
	if err != nil {
		t.Fatal(err)
	}
	st, err := reg.Store("acme")
	if err != nil {
		t.Fatal(err)
	}

	err = waiting()
	if err == nil || !strings.Contains(err.Error(), "hcq add --org acme") || !strings.Contains(err.Error(), "hcq req link "+id) {
		t.Fatalf("項目が無いのに waiting にできた / 案内が無い: err = %v", err)
	}
	if r, _ := rs.Get(id); r.State != request.StateWorking {
		t.Fatalf("断ったのに状態が変わった: %s", r.State)
	}

	it, err := st.Add(queue.AddInput{Type: "review", Priority: "P2", Area: "blog", Title: "計画を見てほしい"})
	if err != nil {
		t.Fatal(err)
	}
	capture(t, func() error { return cmdReq([]string{"link", id, it.ID, "--org", "acme"}) })
	if out := capture(t, waiting); out != id+"  waiting  記事 API の移行\n" {
		t.Fatalf("未回答の項目を紐づけても waiting にできない: %q", out)
	}

	// 回答済みの項目には判断を送れないので、それだけでは waiting にできない
	if _, err := st.Answer(it.ID, queue.Answer{Action: "approve", Via: "cli"}); err != nil {
		t.Fatal(err)
	}
	if err := waiting(); err == nil {
		t.Fatal("回答済みの項目だけで waiting にできた")
	}
}

func TestReqErrors(t *testing.T) {
	root := setReqEnv(t, &hc.Fake{})
	os.MkdirAll(filepath.Join(root, "blog", "queue"), 0o700) // queue だけで requests が無い
	cases := [][]string{
		{"add", "--title", "x"},
		{"add", "--org", "blog", "--title", "x"},
		{"add", "--org", "acme"},
		{"set", "20261115-0000-01", "--org", "acme", "--state", "done"},
		{"set", "../x", "--org", "acme", "--state", "done"},
		{"ls", "--org", "../acme"},
		{"nope"},
	}
	for _, args := range cases {
		if err := cmdReq(args); err == nil {
			t.Errorf("%v が通った", args)
		}
	}
	if err := cmdReq([]string{"add", "--org", "blog", "--title", "x"}); !errors.Is(err, queue.ErrNoRequests) ||
		!strings.Contains(err.Error(), "requests がある org: acme, inari111") {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "blog", "requests")); err == nil {
		t.Error("requests を作った")
	}
	t.Setenv("HCQ_DIR", t.TempDir())
	if err := cmdReq([]string{"ls", "--org", "acme"}); err == nil || !strings.Contains(err.Error(), "--dir") {
		t.Errorf("HCQ_DIR で err = %v", err)
	}
}

// requests だけの org もプランの org の一覧に載る
func TestPlanAcceptsRequestsOnlyOrg(t *testing.T) {
	setReqEnv(t, &hc.Fake{})
	t.Setenv("HCQ_SRC", t.TempDir())
	if err := cmdPlan([]string{"ls", "--org", "inari111"}); err != nil {
		t.Fatal(err)
	}
}

type fakeReqSender struct {
	err  error
	sent []string
}

func (f *fakeReqSender) Send(_ context.Context, to, msg string) error {
	f.sent = append(f.sent, to+": "+msg)
	return f.err
}

// 閉じたことを知らせられなかった依頼は、既定の ls に印つきで出て、req redeliver で送り直せる
func TestReqRedeliver(t *testing.T) {
	setReqEnv(t, &hc.Fake{})
	snd := &fakeReqSender{err: errors.New("hc send が exit 3 で終わった: not_found")}
	orig := reqSender
	reqSender = snd
	t.Cleanup(func() { reqSender = orig })

	id := strings.TrimSpace(capture(t, func() error { return cmdReq([]string{"add", "--org", "acme", "--title", "記事 API の移行"}) }))
	st, _, _, err := (&where{org: "acme"}).requests()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Close(context.Background(), snd, id, "web"); err != nil {
		t.Fatal(err)
	}
	out := capture(t, func() error { return cmdReq([]string{"ls", "--org", "acme"}) })
	if !strings.Contains(out, id+"  完了") || !strings.Contains(out, "閉じたことを司令塔に知らせられていない: hc send が exit 3") {
		t.Fatalf("ls:\n%s", out)
	}
	if out := capture(t, func() error { return cmdReq([]string{"redeliver", "--org", "acme"}) }); out != "届いていないもの: 1 件\n" {
		t.Fatalf("redeliver（まだ送れない）: %q", out)
	}
	snd.err = nil
	if out := capture(t, func() error { return cmdReq([]string{"redeliver", id, "--org", "acme"}) }); out != "delivered \n" {
		t.Fatalf("redeliver <id>: %q", out)
	}
	if out := capture(t, func() error { return cmdReq([]string{"ls", "--org", "acme"}) }); strings.Contains(out, id) {
		t.Fatalf("届いた後も既定の ls に出た:\n%s", out)
	}
	if len(snd.sent) != 3 || !strings.HasPrefix(snd.sent[2], "acme: hcq 依頼 "+id) {
		t.Fatalf("sent = %q", snd.sent)
	}
	// 閉じていない依頼は送り直しの対象ではない
	other := strings.TrimSpace(capture(t, func() error { return cmdReq([]string{"add", "--org", "acme", "--title", "別の依頼"}) }))
	if err := cmdReq([]string{"redeliver", other, "--org", "acme"}); err == nil {
		t.Fatal("閉じていない依頼の送り直しが通った")
	}
}
