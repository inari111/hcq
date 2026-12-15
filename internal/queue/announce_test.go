package queue

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// newRexStore は、Rex で動く org（acme）のキューと、時刻を進めるためのポインタを返す
func newRexStore(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	s := NewStore(filepath.Join(t.TempDir(), "acme", "queue"))
	s.Org, s.Rex = "acme", true
	now := announceT0
	s.Now = func() time.Time { return now }
	return s, &now
}

func answeredItem(t *testing.T, s *Store, from string) Item {
	t.Helper()
	in := decisionInput()
	in.From = from
	it, err := s.Add(in)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Answer(it.ID, Answer{Action: "choose", Choice: "A"})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestRegistryRexMarker(t *testing.T) {
	r := newTestRegistry(t, "acme", "beta")
	if err := os.WriteFile(filepath.Join(r.Root, "acme", "rex"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// 印がフォルダのときは、印として扱わない（空のファイルを置く決まり）
	if err := os.Mkdir(filepath.Join(r.Root, "beta", "rex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if !r.Rex("acme") {
		t.Error("印のある org を Rex で動く org として扱っていない")
	}
	for _, org := range []string{"beta", "nope", "", "../acme"} {
		if r.Rex(org) {
			t.Errorf("org %q を Rex で動く org として扱った", org)
		}
	}
	st, err := r.Store("acme")
	if err != nil || !st.Rex {
		t.Fatalf("印のある org の Store: Rex = %v err = %v", st.Rex, err)
	}
	if st, _ := r.Store("beta"); st.Rex {
		t.Error("印の無い org の Store が Rex になった")
	}
	// --dir には org のフォルダが無いので、印を置けない。hc で動く org として扱う
	dir := &Registry{Dir: filepath.Join(r.Root, "acme", "queue")}
	if dir.Rex("acme") {
		t.Error("--dir のキューを Rex で動く org として扱った")
	}
	if st, _ := dir.Store(""); st.Rex {
		t.Error("--dir の Store が Rex になった")
	}
}

func TestTryLockIsExclusive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wait.lock")
	unlock, ok, err := TryLock(path)
	if err != nil || !ok {
		t.Fatalf("1 つ目: ok = %v err = %v", ok, err)
	}
	if _, ok, err := TryLock(path); err != nil || ok {
		t.Fatalf("持たれているロックを取れた: ok = %v err = %v", ok, err)
	}
	unlock()
	unlock2, ok, err := TryLock(path)
	if err != nil || !ok {
		t.Fatalf("外したあと: ok = %v err = %v", ok, err)
	}
	unlock2()
}

// 画面は、Rex で動く org のロックを取れるかで、待ち受けが動いているかを見分ける
func TestWaitStopped(t *testing.T) {
	r := newTestRegistry(t, "acme", "beta", "gamma")
	for _, org := range []string{"acme", "beta"} {
		if err := os.WriteFile(filepath.Join(r.Root, org, "rex"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := r.WaitStopped(""); !slices.Equal(got, []string{"acme", "beta"}) {
		t.Fatalf("どの待ち受けも動いていないとき: %v（gamma は hc で動くので出さない）", got)
	}
	unlock, ok, err := TryLock(r.WaitLock("acme"))
	if err != nil || !ok {
		t.Fatalf("ok = %v err = %v", ok, err)
	}
	defer unlock()
	if got := r.WaitStopped(""); !slices.Equal(got, []string{"beta"}) {
		t.Fatalf("acme の待ち受けが動いているとき: %v", got)
	}
	if got := r.WaitStopped("acme"); len(got) != 0 {
		t.Fatalf("org を acme に絞ったとき: %v", got)
	}
	if got := r.WaitStopped("gamma"); len(got) != 0 {
		t.Fatalf("hc で動く org に絞ったとき: %v", got)
	}
	// 画面が見るたびに、ロックを持ったままにしない
	if got := r.WaitStopped("beta"); !slices.Equal(got, []string{"beta"}) {
		t.Fatalf("2 回目: %v", got)
	}
}

// Rex で動く org では、pending が何分続いても undelivered に直さない。
// 待つ形では、司令塔が長いターンの途中なら、知らせられないまま何十分も続くため
func TestRexStoreKeepsOldPending(t *testing.T) {
	s, now := newRexStore(t)
	it := answeredItem(t, s, "acme")
	*now = announceT0.Add(time.Hour)
	got, _, err := s.Get(it.ID)
	if err != nil || got.Delivery.State != DeliveryPending || got.Notice != NoticeQueued {
		t.Fatalf("delivery = %+v notice = %q err = %v", got.Delivery, got.Notice, err)
	}
}

// 印を外した org（Rex から hc に戻した org）では、announced のまま残った項目を、送り直せる undelivered として読む
func TestAnnouncedReadsAsUndeliveredWithoutMarker(t *testing.T) {
	s, _ := newRexStore(t)
	it := answeredItem(t, s, "acme")
	if _, step, err := s.Announce(it.ID, "acme", DefaultAnnouncePolicy()); err != nil || step != StepAnnounce {
		t.Fatalf("step = %v err = %v", step, err)
	}
	s.Rex = false
	got, _, err := s.Get(it.ID)
	if err != nil || got.Delivery.State != DeliveryUndelivered || got.Delivery.Error != UnreadError || got.Notice != NoticeUndelivered {
		t.Fatalf("delivery = %+v notice = %q err = %v", got.Delivery, got.Notice, err)
	}
}

// 知らせ → 5 分おきに知らせ直し → 3 回で undelivered、の順に進む
func TestAnnounceFollowsPolicy(t *testing.T) {
	s, now := newRexStore(t)
	it := answeredItem(t, s, "acme")
	p := AnnouncePolicy{Every: 5 * time.Minute, Max: 3}
	steps := []struct {
		after        time.Duration // 回答からの時間
		wantStep     Step
		wantState    string
		wantAttempts int
	}{
		{0, StepAnnounce, DeliveryAnnounced, 1},
		{time.Minute, StepWait, DeliveryAnnounced, 1},
		{5 * time.Minute, StepAnnounce, DeliveryAnnounced, 2},
		{9 * time.Minute, StepWait, DeliveryAnnounced, 2},
		{10 * time.Minute, StepAnnounce, DeliveryAnnounced, 3},
		{14 * time.Minute, StepWait, DeliveryAnnounced, 3},
		{15 * time.Minute, StepGiveUp, DeliveryUndelivered, 3},
		{time.Hour, StepWait, DeliveryUndelivered, 3},
	}
	for _, st := range steps {
		*now = announceT0.Add(st.after)
		got, step, err := s.Announce(it.ID, "acme", p)
		if err != nil || step != st.wantStep || got.Delivery.State != st.wantState || got.Delivery.Attempts != st.wantAttempts {
			t.Fatalf("%v 後: step = %v delivery = %+v err = %v", st.after, step, got.Delivery, err)
		}
		saved, _, _ := s.Get(it.ID)
		if saved.Delivery.State != st.wantState || saved.Delivery.Attempts != st.wantAttempts {
			t.Fatalf("%v 後: 記録 = %+v", st.after, saved.Delivery)
		}
	}
	if got, _, _ := s.Get(it.ID); got.Notice != NoticeUndelivered || got.Delivery.Error != UnreadError {
		t.Fatalf("最後: delivery = %+v notice = %q", got.Delivery, got.Notice)
	}
}

// 待ち受けは、自分の名前宛てのものと、org と同じ名前なら org のどの項目も知らせる。閉じた項目は知らせない
func TestAnnounceSkips(t *testing.T) {
	s, _ := newRexStore(t)
	p := DefaultAnnouncePolicy()

	other := answeredItem(t, s, "acme-lead")
	got, step, err := s.Announce(other.ID, "acme-other", p)
	if err != nil || step != StepWait || got.Delivery.State != DeliveryPending {
		t.Fatalf("org でも届け先でもない名前: step = %v delivery = %+v err = %v", step, got.Delivery, err)
	}
	if got.Notice != NoticeQueued {
		t.Errorf("届け先が org と違う項目の区分 = %q", got.Notice)
	}

	closed := answeredItem(t, s, "acme")
	if _, err := s.Close(closed.ID); err != nil {
		t.Fatal(err)
	}
	if _, step, err := s.Announce(closed.ID, "acme", p); err != nil || step != StepWait {
		t.Fatalf("閉じた項目: step = %v err = %v", step, err)
	}

	open, err := s.Add(decisionInput())
	if err != nil {
		t.Fatal(err)
	}
	if _, step, err := s.Announce(open.ID, "acme-lead-blog", p); err != nil || step != StepWait {
		t.Fatalf("回答もコメントも無い項目: step = %v err = %v", step, err)
	}
}

// Rex で動く org では、子が自分の名前を from にして足した項目も、org の司令塔に知らせる。
// 子は回答より先に終わっていることが多く、司令塔が受け取らないと、回答がだれにも届かない
func TestAnnounceChildItemToCommander(t *testing.T) {
	s, _ := newRexStore(t)
	child := answeredItem(t, s, "acme-agent-docs")
	got, step, err := s.Announce(child.ID, "acme", DefaultAnnouncePolicy())
	if err != nil || step != StepAnnounce || got.Delivery.State != DeliveryAnnounced || got.Delivery.Attempts != 1 || got.Notice != NoticeUnread {
		t.Fatalf("step = %v delivery = %+v notice = %q err = %v", step, got.Delivery, got.Notice, err)
	}
}

// 知らせたあとに新しいコメントが付いたら、新しいコメントを 1 回目として知らせる。
// 前の知らせの回数を引き継ぐと、新しいコメントを知らせる回数が減る
func TestAnnounceNewCommentStartsOver(t *testing.T) {
	s, now := newRexStore(t)
	in := decisionInput()
	in.From = "acme"
	it, err := s.Add(in)
	if err != nil {
		t.Fatal(err)
	}
	p := AnnouncePolicy{Every: 5 * time.Minute, Max: 3}
	if _, err := s.Reply(it.ID, "1 つ目", "tui"); err != nil {
		t.Fatal(err)
	}
	if _, step, _ := s.Announce(it.ID, "acme", p); step != StepAnnounce {
		t.Fatalf("1 つ目: step = %v", step)
	}
	*now = announceT0.Add(5 * time.Minute)
	if _, step, _ := s.Announce(it.ID, "acme", p); step != StepAnnounce {
		t.Fatalf("1 つ目の知らせ直し: step = %v", step)
	}
	// AI が返事をして、ユーザーがもう一度コメントを返す
	if _, err := s.AgentReply(it.ID, ReplyInput{Message: "直した"}); err != nil {
		t.Fatal(err)
	}
	*now = announceT0.Add(6 * time.Minute)
	if _, err := s.Reply(it.ID, "2 つ目", "tui"); err != nil {
		t.Fatal(err)
	}
	got, step, err := s.Announce(it.ID, "acme", p)
	if err != nil || step != StepAnnounce || got.Delivery.Attempts != 1 {
		t.Fatalf("2 つ目: step = %v delivery = %+v err = %v", step, got.Delivery, err)
	}
	if n := len(got.Thread); n != 3 || got.Thread[n-1].Text != "2 つ目" {
		t.Fatalf("知らせる文を作るためのやり取りが、読み直したものになっていない: %+v", got.Thread)
	}
}

// 司令塔が読んだことにするのは、読んだ側の名前が項目の from と同じときだけ。
// 待ち受けが知らせる条件と揃えて、知らせたのに読んだことにできない項目を作らない
func TestMarkRead(t *testing.T) {
	s, now := newRexStore(t)
	p := DefaultAnnouncePolicy()

	pending := answeredItem(t, s, "acme")
	*now = announceT0.Add(time.Minute)
	got, err := s.MarkRead(pending.ID, "acme")
	if err != nil || got.Delivery.State != DeliveryDelivered || !got.Delivery.At.Equal(*now) {
		t.Fatalf("知らせより先に読んだ: delivery = %+v err = %v", got.Delivery, err)
	}
	if _, step, _ := s.Announce(pending.ID, "acme", p); step != StepWait {
		t.Fatalf("読まれた項目を知らせた: step = %v", step)
	}

	announced := answeredItem(t, s, "acme")
	s.Announce(announced.ID, "acme", p)
	if got, err := s.MarkRead(announced.ID, "acme"); err != nil || got.Delivery.State != DeliveryDelivered || got.Delivery.Attempts != 1 || got.Notice != "" {
		t.Fatalf("知らせのあとに読んだ: delivery = %+v notice = %q err = %v", got.Delivery, got.Notice, err)
	}

	for _, reader := range []string{"", "acme-lead", "someone"} {
		it := answeredItem(t, s, "acme")
		got, err := s.MarkRead(it.ID, reader)
		if err != nil || got.Delivery.State != DeliveryPending {
			t.Fatalf("reader %q: delivery = %+v err = %v", reader, got.Delivery, err)
		}
	}

	// 子が from の項目は、知らせを受けた司令塔（org と同じ名前）が読んだら届いたことにする。子が読んでも同じ
	for _, reader := range []string{"acme", "acme-agent-docs"} {
		child := answeredItem(t, s, "acme-agent-docs")
		s.Announce(child.ID, "acme", p)
		if got, err := s.MarkRead(child.ID, reader); err != nil || got.Delivery.State != DeliveryDelivered || got.Notice != "" {
			t.Fatalf("子が from の項目を %q が読んだ: delivery = %+v notice = %q err = %v", reader, got.Delivery, got.Notice, err)
		}
	}

	// hc で動く org では、届け先（from）に hc send で届けるので、org と同じ名前が読んでも届いたことにしない
	hc, _ := newRexStore(t)
	hc.Rex = false
	lead := answeredItem(t, hc, "acme-lead")
	if got, err := hc.MarkRead(lead.ID, "acme"); err != nil || got.Delivery.State != DeliveryPending {
		t.Fatalf("hc: delivery = %+v err = %v", got.Delivery, err)
	}

	if _, err := s.MarkRead("20261208-1000-nope-01", "acme"); err == nil {
		t.Fatal("無い項目でエラーにならない")
	}
}

func TestRequeue(t *testing.T) {
	s, now := newRexStore(t)
	p := AnnouncePolicy{Every: time.Minute, Max: 1}
	it := answeredItem(t, s, "acme")
	s.Announce(it.ID, "acme", p)
	if got, _ := s.Requeue(it.ID); got.Delivery.State != DeliveryAnnounced {
		t.Fatalf("announced の項目を待ち受けに戻した: %+v", got.Delivery)
	}
	*now = announceT0.Add(time.Minute)
	if _, step, _ := s.Announce(it.ID, "acme", p); step != StepGiveUp {
		t.Fatalf("step = %v", step)
	}
	*now = announceT0.Add(time.Hour)
	got, err := s.Requeue(it.ID)
	if err != nil || got.Delivery.State != DeliveryPending || got.Delivery.Attempts != 0 || got.Notice != NoticeQueued {
		t.Fatalf("delivery = %+v notice = %q err = %v", got.Delivery, got.Notice, err)
	}
	if got, step, _ := s.Announce(it.ID, "acme", p); step != StepAnnounce || got.Delivery.Attempts != 1 {
		t.Fatalf("戻したあとの知らせ: step = %v delivery = %+v", step, got.Delivery)
	}
}

// 画面に出す区分は読むたびに作る。item.json に書くと、印を外したあとも古い区分が残る
func TestNoticeIsNotStored(t *testing.T) {
	s, _ := newRexStore(t)
	it := answeredItem(t, s, "acme")
	if got, _, _ := s.Announce(it.ID, "acme", DefaultAnnouncePolicy()); got.Notice != NoticeUnread {
		t.Fatalf("notice = %q", got.Notice)
	}
	b, err := os.ReadFile(filepath.Join(s.Dir, it.ID, "item.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("notice")) {
		t.Fatalf("item.json に区分が書かれている:\n%s", b)
	}
}

// 画面の一覧（Filter.Stuck）は、Rex で動く org の回答済みの項目のうち、届けが進んでいないと分かったものを残す。
// 回答が届かなかったことは、回答した何分もあとに決まる。そのときに項目が一覧から消えたままだと、気づけない
func TestListKeepsStuckAnswersInRexOrg(t *testing.T) {
	s, now := newRexStore(t)
	it := answeredItem(t, s, "acme")
	p := AnnouncePolicy{Every: 5 * time.Minute, Max: 3}
	screen := Filter{Stuck: true}
	list := func(f Filter) []string {
		t.Helper()
		items, err := s.List(f)
		if err != nil {
			t.Fatal(err)
		}
		return ids(items)
	}
	// 司令塔が読むまでの数秒のあいだは、回答済みの項目を一覧に戻さない
	if got := list(screen); len(got) != 0 {
		t.Fatalf("知らせる前 = %v", got)
	}
	s.Announce(it.ID, "acme", p)
	if got := list(screen); len(got) != 0 {
		t.Fatalf("1 回知らせたあと = %v", got)
	}
	*now = now.Add(5 * time.Minute)
	s.Announce(it.ID, "acme", p)
	if got := list(screen); !slices.Equal(got, []string{it.ID}) {
		t.Fatalf("知らせ直したあと = %v", got)
	}
	// hcq ls（司令塔が使う）の既定の一覧は、今までどおり未回答だけ
	if got := list(Filter{}); len(got) != 0 {
		t.Fatalf("Stuck を付けない一覧 = %v", got)
	}
	for range 2 {
		*now = now.Add(5 * time.Minute)
		s.Announce(it.ID, "acme", p)
	}
	if got, _, _ := s.Get(it.ID); got.Delivery.State != DeliveryUndelivered {
		t.Fatalf("delivery = %+v", got.Delivery)
	}
	if got := list(screen); !slices.Equal(got, []string{it.ID}) {
		t.Fatalf("届かなかったあと = %v", got)
	}
	if _, err := s.MarkRead(it.ID, "acme"); err != nil {
		t.Fatal(err)
	}
	if got := list(screen); len(got) != 0 {
		t.Fatalf("読まれたあと = %v", got)
	}

	// 印の無い org では、届かなかった回答済みの項目を既定の一覧に残さない（今までどおり）
	plain := newTestStore(t)
	in := decisionInput()
	in.From = "acme"
	added, _ := plain.Add(in)
	if _, err := plain.Answer(added.ID, Answer{Action: "choose", Choice: "A"}); err != nil {
		t.Fatal(err)
	}
	if _, err := plain.SetDelivery(added.ID, plain.Now(), errors.New("not_found")); err != nil {
		t.Fatal(err)
	}
	if items, _ := plain.List(screen); len(items) != 0 {
		t.Fatalf("印の無い org で、回答済みの項目を残した: %v", ids(items))
	}
}

// 待ち受けが動いていないと、回答は知らせる前（pending）のまま残る。5 分たったら、既定の一覧に戻す
func TestListKeepsLongPendingAnswerInRexOrg(t *testing.T) {
	s, now := newRexStore(t)
	it := answeredItem(t, s, "acme")
	screen := Filter{Stuck: true}
	*now = now.Add(StuckAfter - time.Second)
	if items, _ := s.List(screen); len(items) != 0 {
		t.Fatalf("回答した直後の項目が一覧に残った: %v", ids(items))
	}
	*now = now.Add(time.Second)
	items, err := s.List(screen)
	if err != nil || !slices.Equal(ids(items), []string{it.ID}) || items[0].Notice != NoticeQueued {
		t.Fatalf("items = %+v err = %v", items, err)
	}
}

// 回答・コメントを書いた関数が返す項目にも、書いたあとの区分を付ける（画面と CLI が、返った項目から文を作る）
func TestAnswerAndReplyReturnCurrentNotice(t *testing.T) {
	s, _ := newRexStore(t)
	if it := answeredItem(t, s, "acme"); it.Notice != NoticeQueued {
		t.Errorf("司令塔宛ての回答 = %q", it.Notice)
	}
	if it := answeredItem(t, s, "acme-lead"); it.Notice != NoticeQueued {
		t.Errorf("届け先が org と違う回答 = %q", it.Notice)
	}
	in := decisionInput()
	in.From = "acme"
	open, _ := s.Add(in)
	if it, err := s.Reply(open.ID, "差分を見せて", "tui"); err != nil || it.Notice != NoticeQueued {
		t.Errorf("コメント = %q err = %v", it.Notice, err)
	}
	// 印の無い org では、送っている途中の pending に区分を付けない
	plain := newTestStore(t)
	added, _ := plain.Add(in)
	if it, err := plain.Answer(added.ID, Answer{Action: "choose", Choice: "A"}); err != nil || it.Notice != "" {
		t.Errorf("印の無い org の回答 = %q err = %v", it.Notice, err)
	}
}
