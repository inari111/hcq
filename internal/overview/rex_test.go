package overview

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
)

// markRex は org を Rex で動く org にする（<Root>/<org>/rex を置く）
func markRex(t *testing.T, s *Source, org string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.Queues.Root, org, "rex"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Rex で動く org では、依頼を閉じても hc send で送らない。知らせ直しても読まれない依頼は、既定の一覧に残す
func TestCloseRequestInRexOrgWaitsForCommander(t *testing.T) {
	s, _, snd := newSource(t)
	markRex(t, s, "inari111")
	now := at("12:00")
	s.Now = func() time.Time { return now }
	r := mustAdd(t, s, "inari111", "hcq の改善")
	ctx := context.Background()
	requests := func() *request.Store {
		t.Helper()
		st, err := s.Requests("inari111")
		if err != nil || !st.Rex {
			t.Fatalf("Rex = %v err = %v", st.Rex, err)
		}
		st.Now = s.Now
		return st
	}
	listed := func() []RequestView {
		t.Helper()
		b, err := s.LoadRequests(ctx, "inari111", false)
		if err != nil {
			t.Fatal(err)
		}
		return b.Requests
	}

	got, err := s.CloseRequest(ctx, "inari111", r.ID, "web")
	if err != nil || got.State != request.StateDone || got.Delivery.State != request.DeliveryPending {
		t.Fatalf("close = %+v err = %v", got, err)
	}
	if len(snd.sent) != 0 {
		t.Fatalf("hc send を呼んだ: %q", snd.sent)
	}
	// 司令塔が読むまでの数秒のあいだは、閉じた依頼を一覧に残さない
	if rs := listed(); len(rs) != 0 {
		t.Fatalf("知らせる前の依頼が一覧に残った: %+v", rs)
	}
	policy := queue.AnnouncePolicy{Every: 5 * time.Minute, Max: 3}
	if _, step, err := requests().Announce(r.ID, "inari111", policy); err != nil || step != queue.StepAnnounce {
		t.Fatalf("announce: step = %v err = %v", step, err)
	}
	if rs := listed(); len(rs) != 0 {
		t.Fatalf("1 回知らせた依頼が一覧に残った: %+v", rs)
	}

	// 知らせ直しても読まれない依頼は、読まれていない印を付けて一覧に出す
	now = now.Add(5 * time.Minute)
	if _, step, err := requests().Announce(r.ID, "inari111", policy); err != nil || step != queue.StepAnnounce {
		t.Fatalf("announce: step = %v err = %v", step, err)
	}
	rs := listed()
	if len(rs) != 1 || rs[0].Notice != queue.NoticeUnread {
		t.Fatalf("知らせ直したあとの依頼: %+v", rs)
	}
	i := slices.IndexFunc(rs[0].Timeline, func(e Event) bool { return e.Kind == EventNotified })
	if i < 0 || !rs[0].Timeline[i].Warn || !strings.Contains(rs[0].Timeline[i].Text, "まだ片付けていない") {
		t.Fatalf("timeline = %+v", rs[0].Timeline)
	}

	// 司令塔が読んだ印を付けたら、既定の一覧から外す
	if _, err := requests().Ack(r.ID); err != nil {
		t.Fatal(err)
	}
	if rs := listed(); len(rs) != 0 {
		t.Fatalf("読まれた依頼が既定の一覧に残った: %+v", rs)
	}
}
