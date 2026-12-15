package queue

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func newSweeper(s *Store, to string) *Sweeper {
	return &Sweeper{Store: s, To: to, Policy: AnnouncePolicy{Every: 5 * time.Minute, Max: 3}}
}

func sweep(t *testing.T, w *Sweeper) []string {
	t.Helper()
	got, err := w.Sweep()
	if err != nil {
		t.Fatal(err)
	}
	return ids(got)
}

func deliveryState(t *testing.T, s *Store, id string) string {
	t.Helper()
	it, _, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if it.Delivery == nil {
		return ""
	}
	return it.Delivery.State
}

// 起動した時点で pending のものは、待たずに知らせる。知らせたものは、間隔が空くまで知らせ直さない。
// 子が from の項目も、待ち受けの前から pending のまま残っていれば、最初の見回りで org の司令塔に知らせる
func TestSweepAnnouncesPendingOnce(t *testing.T) {
	s, now := newRexStore(t)
	a := answeredItem(t, s, "acme")
	b := answeredItem(t, s, "acme")
	child := answeredItem(t, s, "acme-agent-docs")
	in := decisionInput()
	in.From = "acme"
	open, _ := s.Add(in) // 回答の無い項目

	w := newSweeper(s, "acme")
	want := []string{a.ID, b.ID, child.ID}
	slices.Sort(want)
	if got := sweep(t, w); !slices.Equal(got, want) {
		t.Fatalf("1 回目 = %v, want %v", got, want)
	}
	for _, id := range want {
		if st := deliveryState(t, s, id); st != DeliveryAnnounced {
			t.Fatalf("%s の届け = %q", id, st)
		}
	}
	if st := deliveryState(t, s, open.ID); st != "" {
		t.Fatalf("回答の無い項目の届け = %q", st)
	}
	*now = now.Add(4 * time.Minute)
	if got := sweep(t, w); len(got) != 0 {
		t.Fatalf("4 分後に知らせ直した: %v", got)
	}
}

// 読まれないまま間隔が空いたら知らせ直し、上限まで知らせても読まれなければ undelivered にする。
// 子が from の項目にも、同じ間隔と回数を当てる
func TestSweepReannouncesThenGivesUp(t *testing.T) {
	for _, from := range []string{"acme", "acme-agent-docs"} {
		t.Run(from, func(t *testing.T) {
			s, now := newRexStore(t)
			a := answeredItem(t, s, from)
			w := newSweeper(s, "acme")
			for i := range 3 {
				if got := sweep(t, w); !slices.Equal(got, []string{a.ID}) {
					t.Fatalf("%d 回目の知らせ = %v", i+1, got)
				}
				*now = now.Add(5 * time.Minute)
			}
			if got := sweep(t, w); len(got) != 0 {
				t.Fatalf("4 回目を知らせた: %v", got)
			}
			it, _, _ := s.Get(a.ID)
			if it.Delivery.State != DeliveryUndelivered || it.Delivery.Attempts != 3 || it.Delivery.Error != UnreadError {
				t.Fatalf("delivery = %+v", it.Delivery)
			}
			*now = now.Add(time.Hour)
			if got := sweep(t, w); len(got) != 0 {
				t.Fatalf("あきらめた項目を知らせた: %v", got)
			}
		})
	}
}

// org と違う名前の待ち受けは、その名前が from の項目だけを知らせる
func TestSweepOtherNameAnnouncesOnlyItsOwn(t *testing.T) {
	s, _ := newRexStore(t)
	answeredItem(t, s, "acme")
	lead := answeredItem(t, s, "acme-lead")
	if got := sweep(t, newSweeper(s, "acme-lead")); !slices.Equal(got, []string{lead.ID}) {
		t.Fatalf("got = %v", got)
	}
}

// 待っているあいだに付いた回答と、知らせたあとに付いた新しいコメントを拾う
func TestSweepPicksUpChanges(t *testing.T) {
	s, now := newRexStore(t)
	in := decisionInput()
	in.From = "acme"
	it, _ := s.Add(in)
	w := newSweeper(s, "acme")
	if got := sweep(t, w); len(got) != 0 {
		t.Fatalf("回答の前 = %v", got)
	}
	if _, err := s.Reply(it.ID, "差分を見せて", "tui"); err != nil {
		t.Fatal(err)
	}
	if got := sweep(t, w); !slices.Equal(got, []string{it.ID}) {
		t.Fatalf("コメントのあと = %v", got)
	}
	// 司令塔が読んで返事をした
	if _, err := s.MarkRead(it.ID, "acme"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AgentReply(it.ID, ReplyInput{Message: "貼った"}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(10 * time.Minute)
	if got := sweep(t, w); len(got) != 0 {
		t.Fatalf("読まれた項目を知らせた: %v", got)
	}
	// 新しいコメントは、前の知らせから間隔が空いていなくても、すぐ知らせる
	if _, err := s.Reply(it.ID, "もう 1 つ", "tui"); err != nil {
		t.Fatal(err)
	}
	got, err := w.Sweep()
	if err != nil || len(got) != 1 || got[0].Delivery.Attempts != 1 {
		t.Fatalf("2 つ目のコメント = %+v err = %v", got, err)
	}
	// 配達の文を作るので、やり取りを付けて返す
	if th := got[0].Thread; len(th) != 3 || th[2].Text != "もう 1 つ" {
		t.Fatalf("thread = %+v", th)
	}
}

// コメントの書き込みは item.json、thread.jsonl の順。そのあいだに見回っても、次の見回りで知らせる
func TestSweepRetriesItemSeenBetweenWrites(t *testing.T) {
	s, _ := newRexStore(t)
	in := decisionInput()
	in.From = "acme"
	it, _ := s.Add(in)
	if _, err := s.Reply(it.ID, "差分を見せて", "tui"); err != nil {
		t.Fatal(err)
	}
	thread := filepath.Join(s.Dir, it.ID, threadFile)
	parked := thread + ".parked"
	if err := os.Rename(thread, parked); err != nil {
		t.Fatal(err)
	}
	w := newSweeper(s, "acme")
	if got := sweep(t, w); len(got) != 0 {
		t.Fatalf("やり取りを書く前に知らせた: %v", got)
	}
	if err := os.Rename(parked, thread); err != nil {
		t.Fatal(err)
	}
	if got := sweep(t, w); !slices.Equal(got, []string{it.ID}) {
		t.Fatalf("やり取りを書いたあと = %v", got)
	}
}

// 読めない項目が 1 件あっても、ほかの項目は知らせる
func TestSweepSkipsBrokenItem(t *testing.T) {
	s, _ := newRexStore(t)
	broken := answeredItem(t, s, "acme")
	ok := answeredItem(t, s, "acme")
	if err := os.WriteFile(filepath.Join(s.Dir, broken.ID, "item.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := sweep(t, newSweeper(s, "acme")); !slices.Equal(got, []string{ok.ID}) {
		t.Fatalf("got = %v", got)
	}
}

// 書き換わっていない項目は読み直さない。ただし、SweepRefresh ごとに全部を読み直す
func TestSweepRereadsOnlyChangedItems(t *testing.T) {
	s, now := newRexStore(t)
	it := answeredItem(t, s, "acme")
	if _, err := s.MarkRead(it.ID, "acme"); err != nil {
		t.Fatal(err)
	}
	w := newSweeper(s, "acme")
	w.Policy.Every = 30 * time.Second
	if got := sweep(t, w); len(got) != 0 {
		t.Fatalf("読まれた項目を知らせた: %v", got)
	}

	// 更新時刻と大きさを変えずに、届けの状態だけを書き換える（見回りが気づけない書き換え）
	path := filepath.Join(s.Dir, it.ID, "item.json")
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	old, repl := `"state": "delivered"`, `"state": "announced"`
	if strings.Count(string(b), old) != 1 {
		t.Fatalf("item.json に %s が 1 つではない: %s", old, b)
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(strings.Replace(string(b), old, repl, 1)); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}

	*now = now.Add(30 * time.Second)
	if got := sweep(t, w); len(got) != 0 {
		t.Fatalf("書き換わっていないと見た項目を読み直した: %v", got)
	}
	*now = now.Add(SweepRefresh - 30*time.Second)
	if got := sweep(t, w); !slices.Equal(got, []string{it.ID}) {
		t.Fatalf("SweepRefresh がたっても読み直さなかった: %v", got)
	}
}
