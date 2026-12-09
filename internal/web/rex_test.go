package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
)

// markRex は org を Rex で動く org にする（<Root>/<org>/rex を置く）
func markRex(t *testing.T, s *Server, org string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.svc.Queues.Root, org, "rex"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

type itemsResp struct {
	Items       []queue.Item `json:"items"`
	WaitStopped []string     `json:"wait_stopped"`
}

func listItems(t *testing.T, s *Server, query string) itemsResp {
	t.Helper()
	w := do(s, "GET", "/api/items"+query, "", map[string]string{"X-Hcq-Token": s.Token()})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d body = %s", w.Code, w.Body)
	}
	var got itemsResp
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

// 待ち受けが動いていない org を、一覧の応答に入れる。画面は、これを見出しの下に出す
func TestItemsReportWaitStopped(t *testing.T) {
	s, _, _ := setup(t)
	if got := listItems(t, s, ""); got.WaitStopped == nil || len(got.WaitStopped) != 0 {
		t.Fatalf("印の無い org だけのとき: %#v（空の配列で返す）", got.WaitStopped)
	}
	markRex(t, s, "acme")
	if got := listItems(t, s, ""); !slices.Equal(got.WaitStopped, []string{"acme"}) {
		t.Fatalf("wait_stopped = %v", got.WaitStopped)
	}
	if got := listItems(t, s, "?org=inari111"); len(got.WaitStopped) != 0 {
		t.Fatalf("org を inari111 に絞ったとき: %v", got.WaitStopped)
	}
	unlock, ok, err := queue.TryLock(s.svc.Queues.WaitLock("acme"))
	if err != nil || !ok {
		t.Fatalf("ok = %v err = %v", ok, err)
	}
	defer unlock()
	if got := listItems(t, s, ""); len(got.WaitStopped) != 0 {
		t.Fatalf("待ち受けが動いているとき: %v", got.WaitStopped)
	}
}

// Rex で動く org では、回答を hc send で送らない。知らせ直しても読まれない項目は、既定の一覧に区分を付けて戻す
func TestAnswerInRexOrgWaitsForCommander(t *testing.T) {
	s, it, ns := setup(t)
	markRex(t, s, "acme")
	hdr := map[string]string{"X-Hcq-Token": s.Token(), "Origin": "http://127.0.0.1:8765"}
	w := do(s, "POST", "/api/orgs/acme/items/"+it.ID+"/answer", `{"action":"choose","choice":"B"}`, hdr)
	var got queue.Item
	json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusOK || got.Delivery == nil || got.Delivery.State != queue.DeliveryPending || ns.sent != 0 {
		t.Fatalf("code = %d delivery = %+v sent = %d", w.Code, got.Delivery, ns.sent)
	}
	// setup の項目は届け先が lead。org（acme）と違うので、知らせる待ち受けが無い項目として一覧に残る
	items := listItems(t, s, "?org=acme").Items
	if len(items) != 1 || items[0].Notice != queue.NoticeUnwatched {
		t.Fatalf("items = %+v", items)
	}

	st, _ := s.svc.Queues.Store("acme")
	mine, err := st.Add(queue.AddInput{Type: "review", Priority: "P2", Area: "blog", From: "acme", Title: "司令塔が出した項目"})
	if err != nil {
		t.Fatal(err)
	}
	if w := do(s, "POST", "/api/orgs/acme/items/"+mine.ID+"/answer", `{"action":"approve"}`, hdr); w.Code != http.StatusOK {
		t.Fatalf("code = %d body = %s", w.Code, w.Body)
	}
	ids := func() []string {
		var out []string
		for _, it := range listItems(t, s, "?org=acme").Items {
			out = append(out, it.ID)
		}
		return out
	}
	if got := ids(); slices.Contains(got, mine.ID) {
		t.Fatalf("回答した項目が、知らせる前から既定の一覧に残った: %v", got)
	}
	again := queue.AnnouncePolicy{Max: 3}
	for range 2 {
		if _, _, err := st.Announce(mine.ID, "acme", again); err != nil {
			t.Fatal(err)
		}
	}
	items = listItems(t, s, "?org=acme").Items
	i := slices.IndexFunc(items, func(it queue.Item) bool { return it.ID == mine.ID })
	if i < 0 || items[i].Notice != queue.NoticeUnread || items[i].Delivery.Attempts != 2 {
		t.Fatalf("知らせ直したあとの一覧: %+v", items)
	}
	// 届かなかった項目は、送り直しで、待ち受けがもう一度知らせるように戻す
	for range 2 {
		st.Announce(mine.ID, "acme", again)
	}
	w = do(s, "POST", "/api/orgs/acme/items/"+mine.ID+"/redeliver", "", hdr)
	json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusOK || got.Delivery.State != queue.DeliveryPending || ns.sent != 0 {
		t.Fatalf("redeliver: code = %d delivery = %+v sent = %d", w.Code, got.Delivery, ns.sent)
	}
}

// Rex で動く org では、依頼を閉じても hc send で送らない
func TestCloseRequestInRexOrg(t *testing.T) {
	s, _, snd, m := setupProgress(t)
	markRex(t, s, "acme")
	r := addRequest(t, s, "acme", "記事 API の移行", "")
	w := do(s, "POST", "/api/orgs/acme/requests/"+r.ID+"/close", "", headers(m))
	var got request.Request
	json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusOK || got.Delivery == nil || got.Delivery.State != request.DeliveryPending || len(snd.sent) != 0 {
		t.Fatalf("code = %d delivery = %+v sent = %v", w.Code, got.Delivery, snd.sent)
	}
}
