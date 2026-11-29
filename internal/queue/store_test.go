package queue

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s := NewStore(filepath.Join(t.TempDir(), "queue"))
	now := time.Date(2026, 11, 10, 9, 32, 0, 0, time.Local)
	s.Now = func() time.Time { return now }
	return s
}

func decisionInput() AddInput {
	return AddInput{
		Type: "decision", Priority: "P1", Area: "blog", From: "acme-lead-blog",
		Title: "published_at を移すか", Body: "本文",
		Options: []Option{{Key: "A", Label: "そのまま", Recommended: true}, {Key: "B", Label: "移す"}},
	}
}

func TestAddAssignsSequentialIDs(t *testing.T) {
	s := newTestStore(t)
	a, err := s.Add(decisionInput())
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Add(decisionInput())
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != "20261110-0932-blog-01" || b.ID != "20261110-0932-blog-02" {
		t.Fatalf("ids = %s, %s", a.ID, b.ID)
	}
	got, body, err := s.Get(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusOpen || body != "本文" {
		t.Fatalf("got %+v body %q", got, body)
	}
}

func TestAddFlattensTitle(t *testing.T) {
	s := newTestStore(t)
	in := decisionInput()
	in.Title = "1 行目\n2 行目\r\n3 行目\n"
	in.Summary = "要約 1\n要約 2"
	it, err := s.Add(in)
	if err != nil {
		t.Fatal(err)
	}
	got, _, _ := s.Get(it.ID)
	if got.Title != "1 行目 2 行目 3 行目" || got.Summary != "要約 1\n要約 2" {
		t.Fatalf("title = %q summary = %q", got.Title, got.Summary)
	}
	in.Title = "\n\n"
	if _, err := s.Add(in); err == nil {
		t.Fatal("改行だけの title が通った")
	}
}

func TestAddValidates(t *testing.T) {
	s := newTestStore(t)
	cases := map[string]func(*AddInput){
		"種類":    func(in *AddInput) { in.Type = "x" },
		"優先度":   func(in *AddInput) { in.Priority = "P9" },
		"area":  func(in *AddInput) { in.Area = "../x" },
		"title": func(in *AddInput) { in.Title = " " },
		"選択肢":   func(in *AddInput) { in.Options = in.Options[:1] },
		"キー重複":  func(in *AddInput) { in.Options[1].Key = "A" },
	}
	for name, mod := range cases {
		in := decisionInput()
		in.Options = append([]Option(nil), in.Options...)
		mod(&in)
		if _, err := s.Add(in); err == nil {
			t.Errorf("%s: エラーにならない", name)
		}
	}
}

func TestAddCopiesEvidence(t *testing.T) {
	s := newTestStore(t)
	src := t.TempDir()
	p1 := filepath.Join(src, "shot.png")
	p2 := filepath.Join(t.TempDir(), "shot.png")
	os.WriteFile(p1, []byte("1"), 0o600)
	os.WriteFile(p2, []byte("2"), 0o600)
	in := decisionInput()
	in.EvidenceFiles = []string{p1, p2}
	it, err := s.Add(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(it.Evidence, ",") != "shot.png,shot-2.png" {
		t.Fatalf("evidence = %v", it.Evidence)
	}
	p, err := s.EvidencePath(it, "shot-2.png")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "2" {
		t.Fatalf("content = %q", b)
	}
	if _, err := s.EvidencePath(it, "../item.json"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("登録されていない名前を受け付けた: %v", err)
	}
}

func TestListOrdersByPriorityThenAge(t *testing.T) {
	s := newTestStore(t)
	base := s.Now()
	add := func(p string, minutes int) Item {
		s.Now = func() time.Time { return base.Add(time.Duration(minutes) * time.Minute) }
		in := decisionInput()
		in.Priority = p
		it, err := s.Add(in)
		if err != nil {
			t.Fatal(err)
		}
		return it
	}
	p2old := add("P2", 0)
	p1new := add("P1", 5)
	p2new := add("P2", 3)
	p0 := add("P0", 9)
	s.Now = func() time.Time { return base.Add(10 * time.Minute) }
	items, err := s.List(Filter{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items {
		got = append(got, it.ID)
	}
	want := []string{p0.ID, p1new.ID, p2old.ID, p2new.ID}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestListHidesAnsweredAndSnoozed(t *testing.T) {
	s := newTestStore(t)
	a, _ := s.Add(decisionInput())
	b, _ := s.Add(decisionInput())
	c, _ := s.Add(decisionInput())
	if _, err := s.Answer(a.ID, Answer{Action: "choose", Choice: "A"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Snooze(b.ID, s.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	items, _ := s.List(Filter{})
	if len(items) != 1 || items[0].ID != c.ID {
		t.Fatalf("items = %v", items)
	}
	all, _ := s.List(Filter{All: true})
	if len(all) != 3 {
		t.Fatalf("all = %d", len(all))
	}
	answered, _ := s.List(Filter{Status: StatusAnswered, From: "acme-lead-blog"})
	if len(answered) != 1 || answered[0].ID != a.ID {
		t.Fatalf("answered = %v", answered)
	}
}

func TestAnswerValidates(t *testing.T) {
	s := newTestStore(t)
	it, _ := s.Add(decisionInput())
	for _, a := range []Answer{
		{Action: "approve"},
		{Action: "choose", Choice: "Z"},
		{Action: "reject"},
	} {
		if _, err := s.Answer(it.ID, a); err == nil {
			t.Errorf("%+v がエラーにならない", a)
		}
	}
	got, _, _ := s.Get(it.ID)
	if got.Status != StatusOpen {
		t.Fatalf("status = %s", got.Status)
	}
}

func TestAnswerOnlyOnceUnderConcurrency(t *testing.T) {
	s := newTestStore(t)
	it, _ := s.Add(decisionInput())
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, already := 0, 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Answer(it.ID, Answer{Action: "choose", Choice: "A"})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, ErrAlreadyAnswered):
				already++
			default:
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if ok != 1 || already != 19 {
		t.Fatalf("ok=%d already=%d", ok, already)
	}
	b, err := os.ReadFile(filepath.Join(s.Dir, "decisions.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 1 {
		t.Fatalf("decisions = %d 行", len(lines))
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatal(err)
	}
	if rec["recommended"] != "A" {
		t.Fatalf("rec = %v", rec)
	}
}

func TestDeliveryStateAndClose(t *testing.T) {
	s := newTestStore(t)
	it, _ := s.Add(decisionInput())
	if _, err := s.Close(it.ID); err == nil {
		t.Fatal("未回答を close できた")
	}
	got, _ := s.Answer(it.ID, Answer{Action: "choose", Choice: "B"})
	if got.Delivery.State != DeliveryPending {
		t.Fatalf("delivery = %+v", got.Delivery)
	}
	got, _ = s.SetDelivery(it.ID, got.Delivery.At, errors.New("exit 9"))
	if got.Delivery.State != DeliveryUndelivered || got.Delivery.Attempts != 1 {
		t.Fatalf("delivery = %+v", got.Delivery)
	}
	got, _ = s.SetDelivery(it.ID, got.Delivery.At, nil)
	if got.Delivery.State != DeliveryDelivered || got.Delivery.Attempts != 2 || got.Delivery.Error != "" {
		t.Fatalf("delivery = %+v", got.Delivery)
	}
	got, err := s.Close(it.ID)
	if err != nil || got.Status != StatusClosed {
		t.Fatalf("close: %v %s", err, got.Status)
	}
}

func TestNoTargetWhenFromEmpty(t *testing.T) {
	s := newTestStore(t)
	in := decisionInput()
	in.From = ""
	it, _ := s.Add(in)
	got, _ := s.Answer(it.ID, Answer{Action: "choose", Choice: "A"})
	if got.Delivery.State != DeliveryNoTarget {
		t.Fatalf("delivery = %+v", got.Delivery)
	}
}

func TestRejectsUnsafeIDs(t *testing.T) {
	s := newTestStore(t)
	for _, id := range []string{"../x", "a/b", ".hidden", ""} {
		if _, _, err := s.Get(id); err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("%q: err = %v", id, err)
		}
	}
}

func TestListSkipsHalfWrittenItems(t *testing.T) {
	s := newTestStore(t)
	s.Add(decisionInput())
	os.Mkdir(filepath.Join(s.Dir, "20261110-0932-blog-99"), 0o700)
	items, err := s.List(Filter{All: true})
	if err != nil || len(items) != 1 {
		t.Fatalf("items=%d err=%v", len(items), err)
	}
}

// rename に失敗しても一時ファイルを残さない。残ると、キューのディレクトリに .tmp-* が溜まる
func TestWriteFileAtomicRemovesTempOnRenameFailure(t *testing.T) {
	dir := t.TempDir()
	// 置き換え先を中身のあるディレクトリにして、rename を失敗させる
	target := filepath.Join(dir, "item.json")
	if err := os.MkdirAll(filepath.Join(target, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(target, []byte("{}")); err == nil {
		t.Fatal("rename が通った")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("一時ファイルが残った: %v", entries)
	}
}
