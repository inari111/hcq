package web

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/inari111/hcq/internal/queue"
)

func TestReply(t *testing.T) {
	s, it, ns := setup(t)
	hdr := map[string]string{"X-Hcq-Token": s.Token(), "Origin": "http://127.0.0.1:8765"}
	path := "/api/orgs/acme/items/" + it.ID

	// Origin が無いと断る
	if w := do(s, "POST", path+"/reply", `{"comment":"x"}`, map[string]string{"X-Hcq-Token": s.Token()}); w.Code != http.StatusForbidden {
		t.Fatalf("Origin なし code = %d", w.Code)
	}
	if w := do(s, "POST", path+"/reply", `{"comment":"  "}`, hdr); w.Code != http.StatusBadRequest {
		t.Fatalf("空のコメント code = %d", w.Code)
	}
	w := do(s, "POST", path+"/reply", `{"comment":"B の SQL は？\n2 行目"}`, hdr)
	if w.Code != http.StatusOK || ns.sent != 1 {
		t.Fatalf("code = %d sent = %d body = %s", w.Code, ns.sent, w.Body)
	}

	w = do(s, "GET", path, "", hdr)
	var got struct {
		queue.Item
		Body string `json:"body"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != "open" || got.Turn != "agent" || len(got.Thread) != 1 || got.Thread[0].Text != "B の SQL は？\n2 行目" || got.Thread[0].Via != "web" {
		t.Fatalf("GET = %+v", got.Item)
	}

	w = do(s, "GET", "/api/items?org=acme", "", hdr)
	var list struct {
		Items []queue.Item `json:"items"`
	}
	json.Unmarshal(w.Body.Bytes(), &list)
	if len(list.Items) != 1 || list.Items[0].Turn != "agent" {
		t.Fatalf("一覧 = %+v", list.Items)
	}

	// 回答した後は打ち返せない
	if w := do(s, "POST", path+"/answer", `{"action":"choose","choice":"A"}`, hdr); w.Code != http.StatusOK {
		t.Fatalf("answer code = %d", w.Code)
	}
	if w := do(s, "POST", path+"/reply", `{"comment":"x"}`, hdr); w.Code != http.StatusConflict {
		t.Fatalf("回答済みへの reply code = %d", w.Code)
	}
}

// AI が選択肢を差し替えた後に、差し替え前の詳細を見たまま押した回答は断る。
// 通すと、ユーザーが見ていない中身の選択肢が依頼元に届く
func TestAnswerRejectsWhenItemChangedSinceSeen(t *testing.T) {
	s, it, ns := setup(t)
	hdr := map[string]string{"X-Hcq-Token": s.Token(), "Origin": "http://127.0.0.1:8765"}
	path := "/api/orgs/acme/items/" + it.ID + "/answer"
	st, err := s.svc.Queues.Store("acme")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AgentReply(it.ID, queue.ReplyInput{Message: "直した", Options: []queue.Option{{Key: "A", Label: "移す"}, {Key: "B", Label: "保留"}}}); err != nil {
		t.Fatal(err)
	}

	w := do(s, "POST", path, `{"action":"choose","choice":"A","seen":0}`, hdr)
	if w.Code != http.StatusConflict || ns.sent != 0 {
		t.Fatalf("古い詳細からの回答 code = %d sent = %d body = %s", w.Code, ns.sent, w.Body)
	}
	if got, _, _ := st.Get(it.ID); got.Status != queue.StatusOpen {
		t.Fatalf("断った回答が書かれた: %+v", got.Answer)
	}

	w = do(s, "POST", path, `{"action":"choose","choice":"A","seen":1}`, hdr)
	if w.Code != http.StatusOK || ns.sent != 1 {
		t.Fatalf("今の詳細からの回答 code = %d sent = %d body = %s", w.Code, ns.sent, w.Body)
	}
}
