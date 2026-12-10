package overview

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/request"
	"github.com/inari111/hcq/internal/rex"
)

// 単位 4 で org を 1 つずつ Rex に移すあいだは、印のある org と無い org が混ざる。
// 子は org ごとに正しい側（hc か Rex）から出て、片方が読めなくても、もう片方の子は消えない
func TestLoadRequestsMixedOrgs(t *testing.T) {
	s, f, _ := newSource(t)
	markRex(t, s, "inari111")
	ctx := context.Background()
	ra := mustAdd(t, s, "acme", "記事 API の移行")
	ri := mustAdd(t, s, "inari111", "hcq の改善")
	st, err := s.Requests("inari111")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.LinkChild(ri.ID, "inari111-unit3", "block:u3"); err != nil {
		t.Fatal(err)
	}
	f.Terminals = []hc.Terminal{
		{Address: "t1", Name: "acme-migrate", State: "live", Status: "working", Labels: map[string]string{"org": "acme", request.LabelKey: ra.ID}},
	}
	at := time.Now()
	rf := &rex.Fake{Sessions: []rex.FakeSession{{Name: "inari111", Tabs: []rex.FakeTab{
		rex.ClaudeTab("inari111-commander", "block:c", "idle", at),
		rex.ClaudeTab("inari111-unit3", "block:u3", "working", at),
		rex.ClaudeTab("inari111-forgot", "block:f", "done", at),
	}}}}
	s.Rex = &rex.Reader{Client: rf}

	load := func() (acme, inari RequestView, b Board) {
		t.Helper()
		b, err := s.LoadRequests(ctx, "", false)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range b.Requests {
			switch v.Org {
			case "acme":
				acme = v
			case "inari111":
				inari = v
			}
		}
		return acme, inari, b
	}

	acme, inari, b := load()
	if acme.ChildrenFrom != ChildrenFromHC || len(acme.Children) != 1 || acme.Children[0].Address != "t1" || acme.ChildrenError != "" {
		t.Errorf("hc で動く org の子 = %+v", acme)
	}
	if inari.ChildrenFrom != ChildrenFromRex || len(inari.Children) != 1 || !inari.Children[0].Live() || inari.Children[0].Status != "working" ||
		inari.Children[0].Rex == nil || inari.ChildrenError != "" || inari.ChildrenSource() != "Rex" {
		t.Errorf("Rex で動く org の子 = %+v", inari)
	}
	// 司令塔（inari111-commander）は、紐づかない子に出ない
	if len(b.Unlinked) != 1 || b.Unlinked[0].Name != "inari111-forgot" || b.Unlinked[0].Org() != "inari111" || b.HCError != "" || b.RexError != "" {
		t.Errorf("紐づかない子 = %+v、hc_error %q、rex_error %q", b.Unlinked, b.HCError, b.RexError)
	}
	// hc では、Rex で動く org の子を探さない（org=inari111 のラベルで hc ls を呼ばない）
	if slices.ContainsFunc(f.Calls, func(c string) bool { return strings.Contains(c, "inari111") }) {
		t.Errorf("Rex で動く org のことを hc に聞いた: %v", f.Calls)
	}

	// hc が読めなくても、Rex で動く org の子は消えない
	f.Err = errors.New("hc が見つからない")
	acme, inari, b = load()
	if len(acme.Children) != 0 || acme.ChildrenError != "hc から読めない: hc が見つからない" || b.HCError != "hc が見つからない" {
		t.Errorf("hc が読めないときの hc で動く org = %+v、hc_error %q", acme, b.HCError)
	}
	if len(inari.Children) != 1 || inari.ChildrenError != "" || b.RexError != "" || len(b.Unlinked) != 1 {
		t.Errorf("hc が読めないときの Rex で動く org = %+v、紐づかない子 %+v", inari, b.Unlinked)
	}
	f.Err = nil

	// Rex が読めなくても、hc で動く org の子は消えない
	rf.Err = errors.New("サーバーにつながらない")
	acme, inari, b = load()
	if len(acme.Children) != 1 || acme.ChildrenError != "" || b.HCError != "" {
		t.Errorf("Rex が読めないときの hc で動く org = %+v", acme)
	}
	if len(inari.Children) != 0 || inari.ChildrenError != "Rex から読めない: サーバーにつながらない" || b.RexError != "サーバーにつながらない" {
		t.Errorf("Rex が読めないときの Rex で動く org = %+v、rex_error %q", inari, b.RexError)
	}
	// 読めないときは「要確認」を付けない（子が終わったとは限らない）
	if inari.View == request.ViewStale {
		t.Errorf("Rex が読めないのに要確認にした")
	}
}

// 全部の org に印があるときは、hc を 1 回も呼ばない。Rex のセッションがまだ無い org は「子なし」（読めないにしない）
func TestLoadRequestsAllRexCallsNoHC(t *testing.T) {
	s, f, _ := newSource(t)
	markRex(t, s, "acme")
	markRex(t, s, "inari111")
	mustAdd(t, s, "acme", "a")
	mustAdd(t, s, "inari111", "b")
	rf := &rex.Fake{}
	s.Rex = &rex.Reader{Client: rf}
	b, err := s.LoadRequests(context.Background(), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Calls) != 0 {
		t.Fatalf("hc を呼んだ: %v", f.Calls)
	}
	// rex ls は 2 つの org で 1 回。セッションが無いので、ほかは呼ばない
	if calls := rf.CallList(); !slices.Equal(calls, []string{"ls"}) {
		t.Fatalf("rex の呼び出し = %v", calls)
	}
	if len(b.Requests) != 2 || b.RexError != "" {
		t.Fatalf("%+v", b)
	}
	for _, v := range b.Requests {
		if v.ChildrenFrom != ChildrenFromRex || v.ChildrenError != "" || len(v.Children) != 0 {
			t.Errorf("%s の子 = %+v", v.Org, v)
		}
	}

	// Rex を読む口が無いときは、子なしにせず「Rex から読めない」
	s.Rex = nil
	if b, err = s.LoadRequests(context.Background(), "acme", false); err != nil || b.Requests[0].ChildrenError == "" || b.RexError == "" {
		t.Fatalf("口が無いとき = %+v, %v", b, err)
	}
}
