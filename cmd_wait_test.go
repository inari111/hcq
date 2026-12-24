package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/rex"
)

// テストのバイナリを、hcq そのものや、待ち受けの親の代役として起動し直すための環境変数
const (
	roleEnv    = "HCQ_TEST_ROLE"
	roleHcq    = "hcq"    // hcq として動く（引数は os.Args のまま）
	roleParent = "parent" // hcq wait を子として起動し、子の pid を出して、止められるまで動き続ける
)

func TestMain(m *testing.M) {
	switch os.Getenv(roleEnv) {
	case roleHcq:
		main()
		os.Exit(0)
	case roleParent:
		child := exec.Command(os.Args[0], "wait")
		child.Env = append(os.Environ(), roleEnv+"="+roleHcq)
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(child.Process.Pid)
		time.Sleep(time.Hour)
		os.Exit(0)
	}
	// テストでは本物の rex を呼ばない。この画面の REX_SERVER は、普段使っている Rex のサーバーを指しているため
	rexClient = &rex.Fake{}
	os.Exit(m.Run())
}

// setRexEnv は、Rex で動く org（acme。キューと依頼の記録がある）を作り、hc を呼べないようにする
func setRexEnv(t *testing.T) string {
	t.Helper()
	root := setReqEnv(t, &hc.Fake{})
	if err := os.WriteFile(filepath.Join(root, "acme", "rex"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// Rex で動く org では hc send を呼ばない。呼ぶ経路が残っていたら、本物の hc ではなく、起動の失敗になるようにする
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HCQ_FROM", "")
	// テストを Claude Code から実行しても、hcq answer をユーザーの回答として扱わせる
	t.Setenv("CLAUDECODE", "")
	return root
}

// answered は、acme の司令塔が出した項目に、ユーザーが回答したところまで進める
func answered(t *testing.T) (*queue.Store, queue.Item) {
	t.Helper()
	st, err := (&where{org: "acme"}).store()
	if err != nil {
		t.Fatal(err)
	}
	it, err := st.Add(queue.AddInput{
		Type: "decision", Priority: "P1", Area: "blog", From: "acme", Title: "published_at を移すか",
		Options: []queue.Option{{Key: "A", Label: "そのまま"}, {Key: "B", Label: "移す"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	out := capture(t, func() error {
		return cmdAnswer([]string{it.ID, "--org", "acme", "--action", "choose", "--choice", "A"})
	})
	if !strings.Contains(out, "配達: pending。司令塔には、待ち受け（hcq wait）が知らせる") {
		t.Fatalf("answer: %q", out)
	}
	return st, it
}

func delivery(t *testing.T, st *queue.Store, id string) queue.Delivery {
	t.Helper()
	it, _, err := st.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if it.Delivery == nil {
		t.Fatalf("%s に届けの記録が無い", id)
	}
	return *it.Delivery
}

// captureStderr は fn が標準エラーに書いたものと、fn のエラーを返す
func captureStderr(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stderr
	os.Stderr = w
	done := make(chan []byte)
	go func() {
		b, _ := io.ReadAll(r)
		done <- b
	}()
	ferr := fn()
	w.Close()
	os.Stderr = orig
	return string(<-done), ferr
}

// 知らせるものがあれば、1 件 1 行を stderr に出して、司令塔を起こす終了コードで終わる。
// 司令塔が hcq get で読むと、届いたことになる
func TestWaitAnnouncesThenGetMarksRead(t *testing.T) {
	setRexEnv(t)
	st, it := answered(t)
	t.Setenv("HCQ_ORG", "acme")
	t.Setenv("HCQ_FROM", "acme")

	out, err := captureStderr(t, func() error { return cmdWait(nil) })
	if code, ok := errors.AsType[exitStatus](err); !ok || code != 2 {
		t.Fatalf("err = %v（終了コード 2 で終わるはず）", err)
	}
	if want := "hcq " + it.ID + " に回答: choose A（そのまま）。"; !strings.HasPrefix(out, want) || strings.Count(out, "\n") != 1 {
		t.Fatalf("stderr = %q", out)
	}
	if d := delivery(t, st, it.ID); d.State != queue.DeliveryAnnounced || d.Attempts != 1 {
		t.Fatalf("知らせたあと: %+v", d)
	}

	// 司令塔ではない読み手（HCQ_FROM が無い・別の名前）が読んでも、届いたことにしない
	for _, from := range []string{"", "acme-lead"} {
		t.Setenv("HCQ_FROM", from)
		capture(t, func() error { return cmdGet([]string{it.ID}) })
		if d := delivery(t, st, it.ID); d.State != queue.DeliveryAnnounced {
			t.Fatalf("HCQ_FROM=%q の hcq get のあと: %+v", from, d)
		}
	}
	t.Setenv("HCQ_FROM", "acme")
	if out := capture(t, func() error { return cmdGet([]string{it.ID}) }); !strings.Contains(out, "回答: choose A") {
		t.Fatalf("get: %s", out)
	}
	if d := delivery(t, st, it.ID); d.State != queue.DeliveryDelivered {
		t.Fatalf("司令塔の hcq get のあと: %+v", d)
	}
}

// 印の無い org では、hcq get は届けの状態を変えない（今までどおり）
func TestGetLeavesDeliveryWithoutMarker(t *testing.T) {
	root := setRexEnv(t)
	st, it := answered(t)
	if err := os.Rename(filepath.Join(root, "acme", "rex"), filepath.Join(root, "acme", "rex.parked")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HCQ_FROM", "acme")
	capture(t, func() error { return cmdGet([]string{it.ID, "--org", "acme"}) })
	plain, err := (&where{org: "acme"}).store()
	if err != nil || plain.Rex {
		t.Fatalf("Rex = %v err = %v", plain.Rex, err)
	}
	if d := delivery(t, st, it.ID); d.State != queue.DeliveryPending {
		t.Fatalf("delivery = %+v", d)
	}
}

// 印の無い org の hcq answer は、待ち受けのことを出さない（今までどおり hc send の結果を出す）
func TestAnswerOutputWithoutMarker(t *testing.T) {
	root := setRexEnv(t)
	if err := os.Rename(filepath.Join(root, "acme", "rex"), filepath.Join(root, "acme", "rex.parked")); err != nil {
		t.Fatal(err)
	}
	st, err := (&where{org: "acme"}).store()
	if err != nil {
		t.Fatal(err)
	}
	it, err := st.Add(queue.AddInput{Type: "review", Priority: "P2", Area: "blog", From: "acme", Title: "差分を見る"})
	if err != nil {
		t.Fatal(err)
	}
	// setRexEnv が PATH を空のフォルダにしているので、hc send は起動に失敗して undelivered になる
	out := capture(t, func() error { return cmdAnswer([]string{it.ID, "--org", "acme", "--action", "approve"}) })
	if !strings.Contains(out, "配達: undelivered") || strings.Contains(out, "待ち受け") {
		t.Fatalf("answer: %q", out)
	}
}

// 子が自分の名前を from にして足した項目も、Rex で動く org では、待ち受けが司令塔に知らせる。
// 知らせの行には元の from を書き、司令塔（HCQ_FROM は org と同じ名前）が hcq get で読むと、届いたことになる
func TestChildItemAnnouncedToCommander(t *testing.T) {
	setRexEnv(t)
	st, err := (&where{org: "acme"}).store()
	if err != nil {
		t.Fatal(err)
	}
	it, err := st.Add(queue.AddInput{Type: "review", Priority: "P2", Area: "blog", From: "acme-agent-docs", Title: "差分を見る"})
	if err != nil {
		t.Fatal(err)
	}
	out := capture(t, func() error { return cmdAnswer([]string{it.ID, "--org", "acme", "--action", "approve"}) })
	if !strings.Contains(out, "配達: pending。司令塔には、待ち受け（hcq wait）が知らせる") {
		t.Fatalf("answer: %q", out)
	}

	t.Setenv("HCQ_ORG", "acme")
	t.Setenv("HCQ_FROM", "acme")
	got, err := captureStderr(t, func() error { return cmdWait(nil) })
	if code, ok := errors.AsType[exitStatus](err); !ok || code != 2 {
		t.Fatalf("err = %v（終了コード 2 で終わるはず）", err)
	}
	if want := "hcq " + it.ID + "（from: acme-agent-docs）に回答: approve。"; !strings.HasPrefix(got, want) || strings.Count(got, "\n") != 1 {
		t.Fatalf("stderr = %q", got)
	}
	capture(t, func() error { return cmdGet([]string{it.ID}) })
	if d := delivery(t, st, it.ID); d.State != queue.DeliveryDelivered {
		t.Fatalf("司令塔の hcq get のあと: %+v", d)
	}
}

func TestWaitCommandErrors(t *testing.T) {
	setRexEnv(t)
	t.Setenv("HCQ_ORG", "acme")
	if err := cmdWait(nil); err == nil || !strings.Contains(err.Error(), "HCQ_FROM") {
		t.Errorf("HCQ_FROM が無いとき: err = %v", err)
	}
	t.Setenv("HCQ_FROM", "acme")
	for _, v := range []string{"abc", "0s", "-1m", "30"} {
		t.Setenv("HCQ_REANNOUNCE_EVERY", v)
		if err := cmdWait(nil); err == nil || !strings.Contains(err.Error(), "HCQ_REANNOUNCE_EVERY") {
			t.Errorf("HCQ_REANNOUNCE_EVERY=%q: err = %v", v, err)
		}
	}
	t.Setenv("HCQ_REANNOUNCE_EVERY", "")
	if err := cmdWait([]string{"extra"}); err == nil {
		t.Error("位置引数が通った")
	}
	if err := cmdWait([]string{"--org", "nope"}); !errors.Is(err, queue.ErrNoQueue) {
		t.Errorf("無い org: err = %v", err)
	}
}

// 届かなかった項目は、hcq redeliver で、待ち受けがもう一度知らせるように戻す。hc send は呼ばない
func TestRedeliverRequeuesInRexOrg(t *testing.T) {
	setRexEnv(t)
	st, it := answered(t)
	giveUp := queue.AnnouncePolicy{Max: 1}
	for range 2 {
		if _, _, err := st.Announce(it.ID, "acme", giveUp); err != nil {
			t.Fatal(err)
		}
	}
	if d := delivery(t, st, it.ID); d.State != queue.DeliveryUndelivered {
		t.Fatalf("あきらめたあと: %+v", d)
	}
	if out := capture(t, func() error { return cmdRedeliver([]string{it.ID, "--org", "acme"}) }); !strings.HasPrefix(out, "pending 待ち受け") {
		t.Fatalf("redeliver <id>: %q", out)
	}
	if d := delivery(t, st, it.ID); d.State != queue.DeliveryPending || d.Attempts != 0 || d.Error != "" {
		t.Fatalf("戻したあと: %+v", d)
	}
	for range 2 {
		st.Announce(it.ID, "acme", giveUp)
	}
	if out := capture(t, func() error { return cmdRedeliver([]string{"--org", "acme"}) }); !strings.Contains(out, "戻したもの: 1 件") {
		t.Fatalf("redeliver: %q", out)
	}
}

// 依頼を閉じた知らせは、hcq req ack で読んだことにする
func TestReqAckInRexOrg(t *testing.T) {
	setRexEnv(t)
	id := strings.TrimSpace(capture(t, func() error { return cmdReq([]string{"add", "--org", "acme", "--title", "記事 API の移行"}) }))
	st, _, _, err := (&where{org: "acme"}).requests()
	if err != nil || !st.Rex {
		t.Fatalf("Rex = %v err = %v", st.Rex, err)
	}
	if err := cmdReq([]string{"ack", id, "--org", "acme"}); err == nil {
		t.Fatal("閉じていない依頼の ack が通った")
	}
	if _, err := st.Close(context.Background(), reqSender, id, "web"); err != nil {
		t.Fatal(err)
	}
	ls := func(args ...string) string {
		return capture(t, func() error { return cmdReq(append([]string{"ls", "--org", "acme"}, args...)) })
	}
	if out := ls("--all"); !strings.Contains(out, id+"  完了") || !strings.Contains(out, "待ち受けがまだ司令塔に知らせていない") {
		t.Fatalf("知らせる前の ls --all:\n%s", out)
	}
	// 司令塔が読むまでの数秒のあいだは、閉じた依頼を既定の一覧に残さない
	if out := ls(); strings.Contains(out, id) {
		t.Fatalf("知らせる前の依頼が既定の ls に出た:\n%s", out)
	}

	t.Setenv("HCQ_ORG", "acme")
	t.Setenv("HCQ_FROM", "acme")
	out, err := captureStderr(t, func() error { return cmdWait(nil) })
	if code, ok := errors.AsType[exitStatus](err); !ok || code != 2 {
		t.Fatalf("err = %v", err)
	}
	if !strings.HasPrefix(out, "hcq 依頼 "+id+"（記事 API の移行）をユーザーが閉じた") || !strings.Contains(out, "hcq req ack "+id+" --org acme") {
		t.Fatalf("stderr = %q", out)
	}
	if out := ls("--all"); !strings.Contains(out, "司令塔がまだ片付けていない（知らせ 1 回）") {
		t.Fatalf("知らせたあとの ls --all:\n%s", out)
	}
	if out := capture(t, func() error { return cmdReq([]string{"ack", id}) }); !strings.Contains(out, id+"  delivered") {
		t.Fatalf("ack: %q", out)
	}
	if out := ls("--all"); strings.Contains(out, "片付けていない") || strings.Contains(out, "知らせていない") {
		t.Fatalf("読まれたあとの ls --all:\n%s", out)
	}
}

// 待ち受けを起動した Claude Code が強制終了されても、待ち受けは残らない。
// 残ると、ロックを持ち続けて、起動し直した司令塔の待ち受けが何もせずに終わる
func TestWaitExitsWhenParentIsKilled(t *testing.T) {
	root := setRexEnv(t)
	parent := exec.Command(os.Args[0])
	parent.Env = append(os.Environ(), roleEnv+"="+roleParent,
		"HCQ_ROOT="+root, "HCQ_ORG=acme", "HCQ_FROM=acme", "HCQ_WAIT_POLL=20ms")
	stdout, err := parent.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		parent.Process.Kill()
		t.Fatalf("待ち受けの pid を読めない: %v", err)
	}
	child, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		parent.Process.Kill()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		parent.Process.Kill()
		syscall.Kill(child, syscall.SIGKILL)
	})

	lock := (&queue.Registry{Root: root}).WaitLock("acme")
	held := func() bool {
		unlock, ok, err := queue.TryLock(lock)
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			unlock()
		}
		return !ok
	}
	eventually(t, "待ち受けがロックを取る", held)

	// SIGKILL は、終わる側が何も片付けられない。Claude Code が hook のプロセスを止める間もなく終わった場合に当たる
	if err := parent.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	parent.Wait()

	eventually(t, "待ち受けがロックを外す", func() bool { return !held() })
	eventually(t, "待ち受けのプロセスが終わる", func() bool {
		return errors.Is(syscall.Kill(child, 0), syscall.ESRCH)
	})
}

// eventually は、cond が true になるまで 10 秒まで待つ
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("10 秒待っても、ならなかった: %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
