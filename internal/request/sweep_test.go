package request

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/queue"
)

func sweepIDs(t *testing.T, w *Sweeper) []string {
	t.Helper()
	got, err := w.Sweep()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range got {
		ids = append(ids, r.ID)
	}
	return ids
}

// 閉じた依頼を知らせ、読まれなければ間隔を置いて知らせ直し、上限であきらめる
func TestSweepAnnouncesClosedRequests(t *testing.T) {
	s, now := newRexStore(t)
	f := &fakeSender{}
	a := closed(t, s, f)
	if _, err := s.Add(AddInput{Title: "閉じていない依頼"}); err != nil {
		t.Fatal(err)
	}
	w := &Sweeper{Store: s, To: "acme", Policy: queue.AnnouncePolicy{Every: 5 * time.Minute, Max: 2}}
	if got := sweepIDs(t, w); !slices.Equal(got, []string{a.ID}) {
		t.Fatalf("1 回目 = %v", got)
	}
	if got := sweepIDs(t, w); len(got) != 0 {
		t.Fatalf("続けて知らせた: %v", got)
	}
	// 待っているあいだに閉じた依頼を拾う
	b := closed(t, s, f)
	if got := sweepIDs(t, w); !slices.Equal(got, []string{b.ID}) {
		t.Fatalf("あとから閉じた依頼 = %v", got)
	}
	if _, err := s.Ack(b.ID); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(5 * time.Minute)
	if got := sweepIDs(t, w); !slices.Equal(got, []string{a.ID}) {
		t.Fatalf("5 分後 = %v（読まれた %s は知らせない）", got, b.ID)
	}
	*now = now.Add(5 * time.Minute)
	if got := sweepIDs(t, w); len(got) != 0 {
		t.Fatalf("上限のあとに知らせた: %v", got)
	}
	if got, _ := s.Get(a.ID); !got.Undelivered() {
		t.Fatalf("delivery = %+v", got.Delivery)
	}
	if len(f.sent) != 0 {
		t.Fatalf("hc send を呼んだ: %q", f.sent)
	}
}

// 宛先が違う待ち受けは知らせない。読めない記録があっても、ほかの依頼は知らせる
func TestSweepSkipsOtherTargetsAndBrokenRecords(t *testing.T) {
	s, _ := newRexStore(t)
	r := closed(t, s, &fakeSender{})
	policy := queue.DefaultAnnouncePolicy()
	for _, to := range []string{"", "acme-lead"} {
		if got := sweepIDs(t, &Sweeper{Store: s, To: to, Policy: policy}); len(got) != 0 {
			t.Fatalf("宛先 %q の待ち受けが知らせた: %v", to, got)
		}
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "20261115-0000-01.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := sweepIDs(t, &Sweeper{Store: s, To: "acme", Policy: policy}); !slices.Equal(got, []string{r.ID}) {
		t.Fatalf("got = %v", got)
	}
}
