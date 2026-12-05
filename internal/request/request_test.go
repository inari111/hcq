package request

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/hc"
)

var t0 = time.Date(2026, 11, 15, 18, 50, 0, 0, time.Local)

func newStore(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "acme", "requests")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir, "acme")
	if err != nil {
		t.Fatal(err)
	}
	now := t0
	s.Now = func() time.Time { return now }
	return s, &now
}

func TestOpenNeedsDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "requests")
	if _, err := Open(dir, "acme"); err == nil || !strings.Contains(err.Error(), "このディレクトリを作る") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("requests を作った")
	}
}

func TestAddGetList(t *testing.T) {
	s, now := newStore(t)
	a, err := s.Add(AddInput{Title: "記事 API の移行\n（blog）", Summary: "表を移す", Plan: "/abs/plans/x/x.md"})
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != "20261115-1850-01" || a.Org != "acme" || a.Title != "記事 API の移行 （blog）" || a.State != StateWorking ||
		!a.CreatedAt.Equal(t0) || a.Plan != "/abs/plans/x/x.md" {
		t.Fatalf("add = %+v", a)
	}
	// 同じ分の 2 件目は連番を進める。1 件目を上書きしない
	b, err := s.Add(AddInput{Title: "ログイン不具合の調査"})
	if err != nil || b.ID != "20261115-1850-02" {
		t.Fatalf("2 件目 = %+v err = %v", b, err)
	}
	if got, err := s.Get(a.ID); err != nil || got.Title != a.Title || got.Summary != "表を移す" {
		t.Fatalf("get = %+v err = %v", got, err)
	}
	*now = t0.Add(time.Minute)
	if _, err := s.Set(b.ID, SetInput{State: StateDone}); err != nil {
		t.Fatal(err)
	}
	// ロックと一時ファイルが並んでいても読まない
	os.WriteFile(filepath.Join(s.Dir, ".tmp-123"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(s.Dir, "notes.json"), []byte("x"), 0o600)

	ls, err := s.List(false)
	if err != nil || len(ls) != 1 || ls[0].ID != a.ID {
		t.Fatalf("ls = %+v err = %v", ls, err)
	}
	ls, err = s.List(true)
	if err != nil || len(ls) != 2 || ls[1].ID != b.ID {
		t.Fatalf("ls --all = %+v err = %v", ls, err)
	}
	if _, err := s.Add(AddInput{Title: " \n "}); err == nil {
		t.Error("空の title が通った")
	}
}

func TestPlanIsMadeAbsolute(t *testing.T) {
	s, _ := newStore(t)
	t.Chdir(t.TempDir())
	r, err := s.Add(AddInput{Title: "x", Plan: "plans/a/a.md"})
	if err != nil || !filepath.IsAbs(r.Plan) || !strings.HasSuffix(r.Plan, "/plans/a/a.md") {
		t.Fatalf("plan = %q err = %v", r.Plan, err)
	}
}

func TestSet(t *testing.T) {
	s, now := newStore(t)
	r, _ := s.Add(AddInput{Title: "記事 API の移行"})
	*now = t0.Add(10 * time.Minute)
	got, err := s.Set(r.ID, SetInput{State: StateWaiting, Note: "判断を待っている"})
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateWaiting || len(got.Notes) != 1 || got.Notes[0].Text != "判断を待っている" ||
		!got.Notes[0].At.Equal(*now) || !got.UpdatedAt.Equal(*now) || !got.CreatedAt.Equal(t0) {
		t.Fatalf("set = %+v", got)
	}
	got, err = s.Set(r.ID, SetInput{Note: "追加の指示", Title: "記事 API の移行（段階 2）", Summary: "段階 2 へ"})
	if err != nil || got.State != StateWaiting || len(got.Notes) != 2 || got.Title != "記事 API の移行（段階 2）" || got.Summary != "段階 2 へ" {
		t.Fatalf("set = %+v err = %v", got, err)
	}
	if again, _ := s.Get(r.ID); len(again.Notes) != 2 {
		t.Fatalf("書き戻していない: %+v", again)
	}

	cases := []struct {
		id string
		in SetInput
	}{
		{r.ID, SetInput{}},
		{r.ID, SetInput{State: "finished"}},
		{"../x", SetInput{State: StateDone}},
		{"20261115-0000-01", SetInput{State: StateDone}},
	}
	for _, c := range cases {
		if _, err := s.Set(c.id, c.in); err == nil {
			t.Errorf("%s %+v が通った", c.id, c.in)
		}
	}
	if _, err := s.Set("20261115-0000-01", SetInput{State: StateDone}); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestLinkItem(t *testing.T) {
	s, _ := newStore(t)
	r, _ := s.Add(AddInput{Title: "x"})
	for _, item := range []string{"20261115-1851-blog-01", "20261115-1851-blog-01", "20261115-1852-blog-01"} {
		if _, err := s.LinkItem(r.ID, item); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := s.Get(r.ID)
	if strings.Join(got.Items, ",") != "20261115-1851-blog-01,20261115-1852-blog-01" {
		t.Fatalf("items = %v", got.Items)
	}
	if _, err := s.LinkItem("20261115-0000-01", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestView(t *testing.T) {
	r := Request{State: StateWorking, UpdatedAt: t0}
	live := []hc.Terminal{{Address: "t1", State: "live"}}
	gone := []hc.Terminal{{Address: "t1", State: "finished"}}
	late := t0.Add(StaleAfter)
	cases := []struct {
		name string
		r    Request
		in   ViewInput
		want string
	}{
		{"作業中", r, ViewInput{Children: live, HCOK: true, Now: late}, StateWorking},
		{"子が終わって 2 時間", r, ViewInput{Children: gone, HCOK: true, Now: late}, ViewStale},
		{"子なしで 2 時間", r, ViewInput{HCOK: true, Now: late}, ViewStale},
		{"子なしでも 2 時間たっていない", r, ViewInput{HCOK: true, Now: late.Add(-time.Second)}, StateWorking},
		{"hc から読めない", r, ViewInput{Now: late}, StateWorking},
		{"あなたの番が先", r, ViewInput{HCOK: true, UserTurn: 1, Now: late}, ViewYourTurn},
		{"waiting は要確認にしない", Request{State: StateWaiting, UpdatedAt: t0}, ViewInput{HCOK: true, Unanswered: 1, Now: late}, StateWaiting},
		{"waiting でもあなたの番", Request{State: StateWaiting}, ViewInput{UserTurn: 2, Unanswered: 2}, ViewYourTurn},
		{"waiting で未回答の項目が無い", Request{State: StateWaiting}, ViewInput{HCOK: true, Now: late}, ViewNoUnanswered},
		{"done はそのまま", Request{State: StateDone}, ViewInput{UserTurn: 1}, StateDone},
	}
	for _, c := range cases {
		if got := View(c.r, c.in); got != c.want {
			t.Errorf("%s: view = %s, want %s", c.name, got, c.want)
		}
	}
	if ViewLabel(ViewStale) != "要確認" || ViewLabel(ViewYourTurn) != "あなたの番" || ViewLabel(StateWorking) != "作業中" ||
		ViewLabel(ViewNoUnanswered) != "未回答なし" {
		t.Error("ViewLabel")
	}
}

func TestLoadChildren(t *testing.T) {
	label := func(kv ...string) map[string]string {
		m := map[string]string{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	f := &hc.Fake{Terminals: []hc.Terminal{
		{Address: "t1", Name: "acme-migrate", State: "live", Status: "working", Labels: label("org", "acme", LabelKey, "r1"), Title: "記事 API の移行"},
		{Address: "t2", Name: "acme-survey", State: "finished", Labels: label("org", "acme", LabelKey, "r1"), Title: "調査（終わった子）"},
		{Address: "t3", Name: "acme-forgot", State: "live", Status: "done", Labels: label("org", "acme"), Title: "ラベルを付け忘れた子"},
		{Address: "t4", Name: "acme-old", State: "live", Labels: label("org", "acme", LabelKey, "r0")}, // 済んだ依頼の子
		{Address: "t5", Name: "blog-x", State: "live", Labels: label("org", "blog")},
	}}
	reqs := []Request{
		{ID: "r1", State: StateWorking},
		{ID: "r2", State: StateWaiting},
		{ID: "r0", State: StateDone},
	}
	c := LoadChildren(context.Background(), f, "acme", reqs)
	if !c.OK() {
		t.Fatal(c.Err)
	}
	// 生きている子だけ hc get で title を読む。終わった子には読まない
	if got := c.ByRequest["r1"]; len(got) != 2 || got[0].Address != "t1" || got[0].Title != "記事 API の移行" ||
		got[1].Address != "t2" || got[1].Title != "" {
		t.Errorf("r1 = %+v", got)
	}
	if got, ok := c.ByRequest["r2"]; !ok || len(got) != 0 {
		t.Errorf("r2 = %+v %v", got, ok)
	}
	if _, ok := c.ByRequest["r0"]; ok {
		t.Error("済んだ依頼の子を読んだ")
	}
	if len(c.Unlinked) != 1 || c.Unlinked[0].Address != "t3" || c.Unlinked[0].Title != "ラベルを付け忘れた子" {
		t.Errorf("unlinked = %+v", c.Unlinked)
	}
	// 依頼ごとに 1 回（生きている子 t1 は get で title を読む）、org で 1 回、見つからなかった子（t3・t4）だけ get
	if strings.Join(f.Calls, ",") != "ls --all,get t1,ls --all,ls,get t3,get t4" {
		t.Errorf("calls = %v", f.Calls)
	}

	f.Err = errors.New("hc: not found")
	c = LoadChildren(context.Background(), f, "acme", reqs)
	if c.OK() || c.Err.Error() != "hc: not found" {
		t.Errorf("err = %v", c.Err)
	}
}

// 依頼の id は org ごとの連番なので、同じ分に別の org で作ると同じ id になる。別の org の子を混ぜない
func TestLoadChildrenSameIDInTwoOrgs(t *testing.T) {
	f := &hc.Fake{Terminals: []hc.Terminal{
		{Address: "t1", Name: "acme-migrate", State: "live", Labels: map[string]string{"org": "acme", LabelKey: "20261115-1850-01"}},
		{Address: "t2", Name: "blog-fix", State: "live", Labels: map[string]string{"org": "blog", LabelKey: "20261115-1850-01"}},
		{Address: "t3", Name: "blog-forgot", State: "live", Labels: map[string]string{"org": "blog"}},
	}}
	reqs := []Request{{ID: "20261115-1850-01", State: StateWorking}}

	acme := LoadChildren(context.Background(), f, "acme", reqs)
	if got := acme.ByRequest["20261115-1850-01"]; len(got) != 1 || got[0].Address != "t1" {
		t.Fatalf("acme の子 = %+v", got)
	}
	if len(acme.Unlinked) != 0 {
		t.Fatalf("acme の紐づかない子 = %+v", acme.Unlinked)
	}

	blog := LoadChildren(context.Background(), f, "blog", reqs)
	if got := blog.ByRequest["20261115-1850-01"]; len(got) != 1 || got[0].Address != "t2" {
		t.Fatalf("blog の子 = %+v", got)
	}
	// 同じ id の別 org の依頼に当たったことにせず、ラベルの無い子だけを紐づかない子にする
	if len(blog.Unlinked) != 1 || blog.Unlinked[0].Address != "t3" {
		t.Fatalf("blog の紐づかない子 = %+v", blog.Unlinked)
	}
}

// hc get に失敗しても、title が空になるだけで子の一覧は出す
func TestLoadChildrenTitleGetFails(t *testing.T) {
	f := &hc.Fake{
		Terminals: []hc.Terminal{
			{Address: "t1", Name: "acme-a", State: "live", Labels: map[string]string{"org": "acme", LabelKey: "r1"}, Title: "題 a"},
			{Address: "t2", Name: "acme-b", State: "live", Labels: map[string]string{"org": "acme", LabelKey: "r1"}, Title: "題 b"},
		},
		GetErr: map[string]error{"t1": errors.New("hc get: t1 が無い")},
	}
	c := LoadChildren(context.Background(), f, "acme", []Request{{ID: "r1", State: StateWorking}})
	if !c.OK() {
		t.Fatal(c.Err)
	}
	got := c.ByRequest["r1"]
	if len(got) != 2 || got[0].Title != "" || got[1].Title != "題 b" {
		t.Fatalf("children = %+v", got)
	}
}

// hcq.req の値がその org のどの依頼にも当たらない子（id の打ち間違いなど）も、紐づかない子に出す。
// 出さないと、どの依頼の子にも紐づかない子にも出ず、司令塔が付け間違いに気づけない
func TestLoadChildrenUnknownRequestLabel(t *testing.T) {
	f := &hc.Fake{Terminals: []hc.Terminal{
		{Address: "t1", Name: "acme-typo", State: "live", Labels: map[string]string{"org": "acme", LabelKey: "r9"}},
		{Address: "t2", Name: "acme-old", State: "live", Labels: map[string]string{"org": "acme", LabelKey: "r0"}},
	}}
	reqs := []Request{{ID: "r1", State: StateWorking}, {ID: "r0", State: StateDone}}
	c := LoadChildren(context.Background(), f, "acme", reqs)
	if len(c.Unlinked) != 1 || c.Unlinked[0].Address != "t1" {
		t.Fatalf("unlinked = %+v", c.Unlinked)
	}
}
