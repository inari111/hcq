package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/deliver"
	"github.com/inari111/hcq/internal/queue"
)

type nopSender struct{ sent int }

var fixed = time.Date(2026, 11, 12, 9, 0, 0, 0, time.Local)

func (n *nopSender) Send(context.Context, string, string) error { n.sent++; return nil }

func setup(t *testing.T) (*Server, queue.Item, *nopSender) {
	t.Helper()
	root := t.TempDir()
	for _, org := range []string{"acme", "inari111"} {
		os.MkdirAll(filepath.Join(root, org, "queue"), 0o700)
	}
	reg := &queue.Registry{Root: root}
	st, err := reg.Store("acme")
	if err != nil {
		t.Fatal(err)
	}
	other, _ := reg.Store("inari111")
	// 別の org に同じ id の項目を作る（id はキューの中でしか一意でない）
	other.Now = func() time.Time { return fixed }
	st.Now = func() time.Time { return fixed }
	if _, err := other.Add(queue.AddInput{Type: "fyi", Priority: "P3", Area: "blog", Title: "inari111 の項目", Summary: "1 行目\n2 行目"}); err != nil {
		t.Fatal(err)
	}
	ev := filepath.Join(t.TempDir(), "shot.png")
	os.WriteFile(ev, []byte("png"), 0o600)
	it, err := st.Add(queue.AddInput{
		Type: "decision", Priority: "P1", Area: "blog", From: "lead", Title: "t",
		Options:       []queue.Option{{Key: "A", Label: "a"}, {Key: "B", Label: "b"}},
		EvidenceFiles: []string{ev},
	})
	if err != nil {
		t.Fatal(err)
	}
	ns := &nopSender{}
	s, err := New(&deliver.Service{Queues: reg, Sender: ns}, 8765, "")
	if err != nil {
		t.Fatal(err)
	}
	return s, it, ns
}

func do(s *Server, method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:8765"+path, strings.NewReader(body))
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestRequiresToken(t *testing.T) {
	s, _, _ := setup(t)
	if w := do(s, "GET", "/api/items", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("code = %d", w.Code)
	}
	if w := do(s, "GET", "/", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("index code = %d", w.Code)
	}
	if w := do(s, "GET", "/?token="+s.Token(), "", nil); w.Code != http.StatusOK {
		t.Fatalf("index with token code = %d", w.Code)
	}
	w := do(s, "GET", "/api/items", "", map[string]string{"X-Hcq-Token": s.Token()})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"items"`) {
		t.Fatalf("code = %d body = %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), "script-src 'self'") {
		t.Fatal("CSP が無い")
	}
}

func TestRejectsForeignHost(t *testing.T) {
	s, _, _ := setup(t)
	r := httptest.NewRequest("GET", "http://evil.example:8765/api/items?token="+s.Token(), nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("code = %d", w.Code)
	}
}

func TestAnswerChecksOrigin(t *testing.T) {
	s, it, ns := setup(t)
	path := "/api/orgs/acme/items/" + it.ID + "/answer"
	body := `{"action":"choose","choice":"B"}`
	tok := map[string]string{"X-Hcq-Token": s.Token()}
	if w := do(s, "POST", path, body, tok); w.Code != http.StatusForbidden {
		t.Fatalf("Origin 無しで code = %d", w.Code)
	}
	tok["Origin"] = "http://evil.example"
	if w := do(s, "POST", path, body, tok); w.Code != http.StatusForbidden {
		t.Fatalf("別 Origin で code = %d", w.Code)
	}
	tok["Origin"] = "http://127.0.0.1:8765"
	w := do(s, "POST", path, body, tok)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d body = %s", w.Code, w.Body)
	}
	var got queue.Item
	json.Unmarshal(w.Body.Bytes(), &got)
	if got.Status != queue.StatusAnswered || got.Answer.Via != "web" || ns.sent != 1 {
		t.Fatalf("got %+v sent=%d", got, ns.sent)
	}
	if w := do(s, "POST", path, body, tok); w.Code != http.StatusConflict {
		t.Fatalf("二度目の回答で code = %d", w.Code)
	}
}

func TestEvidence(t *testing.T) {
	s, it, _ := setup(t)
	w := do(s, "GET", "/api/orgs/acme/items/"+it.ID+"/evidence/shot.png?token="+s.Token(), "", nil)
	if w.Code != http.StatusOK || w.Body.String() != "png" {
		t.Fatalf("code = %d", w.Code)
	}
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatal("証跡に sandbox が無い")
	}
	if w := do(s, "GET", "/api/orgs/acme/items/"+it.ID+"/evidence/body.md?token="+s.Token(), "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("登録外のファイルで code = %d", w.Code)
	}
}

func TestListByOrg(t *testing.T) {
	s, it, _ := setup(t)
	tok := map[string]string{"X-Hcq-Token": s.Token()}
	var res struct {
		Items []queue.Item `json:"items"`
		Orgs  []string     `json:"orgs"`
	}
	w := do(s, "GET", "/api/items", "", tok)
	json.Unmarshal(w.Body.Bytes(), &res)
	if w.Code != http.StatusOK || len(res.Items) != 2 || strings.Join(res.Orgs, ",") != "acme,inari111" {
		t.Fatalf("all: code = %d body = %s", w.Code, w.Body)
	}
	if res.Items[0].ID != res.Items[1].ID || res.Items[0].Org == res.Items[1].Org {
		t.Fatalf("同じ id の項目が org 付きで 2 つ出ていない: %+v", res.Items)
	}
	w = do(s, "GET", "/api/items?org=inari111", "", tok)
	res.Items = nil
	json.Unmarshal(w.Body.Bytes(), &res)
	if len(res.Items) != 1 || res.Items[0].Org != "inari111" || res.Items[0].Summary != "1 行目\n2 行目" {
		t.Fatalf("inari111: %s", w.Body)
	}
	if w := do(s, "GET", "/api/items?org=nope", "", tok); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "acme, inari111") {
		t.Fatalf("無い org: code = %d body = %s", w.Code, w.Body)
	}
	// 同じ id でも org で別の項目を引く
	w = do(s, "GET", "/api/orgs/inari111/items/"+it.ID, "", tok)
	var got queue.Item
	json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusOK || got.Title != "inari111 の項目" {
		t.Fatalf("code = %d body = %s", w.Code, w.Body)
	}
}

func TestURLCarriesOrg(t *testing.T) {
	s, err := New(&deliver.Service{Queues: &queue.Registry{Root: t.TempDir()}}, 8765, "acme")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(s.URL(), "&org=acme") {
		t.Fatalf("url = %s", s.URL())
	}
}

// blockingSender は release が閉じるまで送り終えない
type blockingSender struct{ started, release chan struct{} }

func (b *blockingSender) Send(context.Context, string, string) error {
	close(b.started)
	<-b.release
	return nil
}

// 止めるときは、送っている途中の回答の結果を書き終えてから戻る。
// 先に戻るとプロセスが終わり、配達が pending のまま残る
func TestServeWaitsForDeliveryOnShutdown(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "acme", "queue"), 0o700)
	reg := &queue.Registry{Root: root}
	st, _ := reg.Store("acme")
	it, err := st.Add(queue.AddInput{Type: "fyi", Priority: "P2", Area: "blog", From: "lead", Title: "t"})
	if err != nil {
		t.Fatal(err)
	}
	bs := &blockingSender{started: make(chan struct{}), release: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := make(chan *Server, 1)
	done := make(chan error, 1)
	go func() {
		done <- ListenAndServe(ctx, &deliver.Service{Queues: reg, Sender: bs}, nil, 0, "", func(s *Server) { ready <- s })
	}()
	s := <-ready
	base := "http://127.0.0.1:" + strconv.Itoa(s.port)
	go func() {
		req, _ := http.NewRequest("POST", base+"/api/orgs/acme/items/"+it.ID+"/answer", strings.NewReader(`{"action":"ack"}`))
		req.Header.Set("X-Hcq-Token", s.Token())
		req.Header.Set("Origin", base)
		if res, err := http.DefaultClient.Do(req); err == nil {
			res.Body.Close()
		}
	}()
	<-bs.started

	cancel()
	select {
	case <-done:
		t.Fatal("送っている途中で戻った")
	case <-time.After(200 * time.Millisecond):
	}
	close(bs.release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("送り終えても戻らない")
	}
	if got, _, _ := st.Get(it.ID); got.Delivery.State != queue.DeliveryDelivered {
		t.Fatalf("delivery = %+v", got.Delivery)
	}
}
