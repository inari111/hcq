package tui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/inari111/hcq/internal/request"
)

// プランの区画は既定では出さない（古いプランが出てしまうため）。--plans のときだけ出す

func TestPlansHiddenByDefault(t *testing.T) {
	for _, c := range []struct {
		layout string
		w, h   int
		want   layoutKind
	}{{LayoutWide, 120, 40, layoutWide}, {LayoutColumn, 90, 50, layoutColumn}, {LayoutAuto, 80, 24, layoutTabs}} {
		d := dashSetup(t, c.w, c.h)
		d.m.layout = c.layout
		if d.m.layoutKind() != c.want {
			t.Fatalf("%dx%d: 並べ方 %v", c.w, c.h, d.m.layoutKind())
		}
		v := d.m.plain()
		checkSize(t, v, c.w, c.h)
		// 区画・タブ・ヘッダーの件数のどれにも出ない
		if strings.Contains(v, "プラン") || strings.Contains(v, "記事 API の移行  [#--]") {
			t.Errorf("%s %dx%d: プランが出ている:\n%s", c.layout, c.w, c.h, v)
		}
		// v で回ってもプランの区画には来ない
		seen := map[pane]bool{}
		for range 6 {
			d.key(t, "v")
			seen[d.m.focus] = true
		}
		if seen[panePlans] || len(seen) != 3 {
			t.Errorf("%s %dx%d: v で回る区画 = %v", c.layout, c.w, c.h, seen)
		}
		// プランの区画に高さを配らない
		if parts := d.m.stackParts(c.w, c.h, paneQueue, true); parts[panePlans] != nil {
			t.Errorf("%s %dx%d: プランに高さを配った", c.layout, c.w, c.h)
		}
	}
}

func TestPlansNotScannedByDefault(t *testing.T) {
	d := dashSetup(t, 120, 40)
	if d.m.loadPlans() != nil {
		t.Error("プランの区画を出さないのに走査しようとした")
	}
	if _, cmd := d.m.Update(plansTickMsg{}); cmd != nil {
		t.Error("プランの区画を出さないのに 30 秒ごとの走査を続けた")
	}
	if len(d.m.plans) != 0 || d.m.plansOK {
		t.Errorf("プランを読んでいる: %d 件", len(d.m.plans))
	}
	// 依頼に付いたプランは、進み具合を出さずにパスだけ出す（走査していないので）
	rs, _ := d.src.Requests("acme")
	plan := filepath.Join(t.TempDir(), "20261115-move", "move.md")
	if _, err := rs.Set(d.reqs["記事 API の移行"], request.SetInput{Plan: plan}); err != nil {
		t.Fatal(err)
	}
	d.reload(t)
	d.selectRequest(t, "記事 API の移行")
	v := d.m.plain()
	if !strings.Contains(v, "20261115-move/move.md") || strings.Contains(v, "プランの区画に無い") || strings.Contains(v, "[#--]") {
		t.Errorf("依頼のプランの行:\n%s", v)
	}
}

func TestPlansFlagShowsPane(t *testing.T) {
	d := dashSetupPlans(t, 90, 50)
	d.m.layout = LayoutColumn
	v := d.m.plain()
	for _, want := range []string{"┌ プラン 1", "進行中 3 · プラン 1", "記事 API の移行  [#--] 1/3"} {
		if !strings.Contains(v, want) {
			t.Errorf("--plans の画面に %q が無い:\n%s", want, v)
		}
	}
	if d.m.loadPlans() == nil {
		t.Error("--plans なのに走査しない")
	}
	if _, cmd := d.m.Update(plansTickMsg{}); cmd == nil {
		t.Error("--plans なのに 30 秒ごとの走査を止めた")
	}
}
