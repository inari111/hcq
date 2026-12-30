package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/inari111/hcq/internal/web"
)

func cmdServe(args []string) error {
	fs, w := newFlags("serve")
	port := fs.Int("port", 0, "ポート（0 なら空いているポート）")
	noOpen := fs.Bool("no-open", false, "ブラウザを開かない")
	app := fs.Bool("app", false, "Mac アプリから起動する（ブラウザを開かず、標準出力に ready の JSON を 1 行出し、標準入力が閉じたら止まる）")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	svc, org, err := w.viewer()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// EOF で止めるときも、signal の登録は残す。stop を呼ぶと登録が外れ、配達の完了待ち中の SIGTERM でプロセスが落ちて pending が残る
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	src, err := viewSource(svc.Queues)
	if err != nil {
		return err
	}
	err = web.ListenAndServe(ctx, svc, src, *port, org, func(s *web.Server) {
		where := svc.Queues.Root
		if svc.Queues.Dir != "" {
			where = svc.Queues.Dir
		}
		if *app {
			// 標準出力は親プロセスが読む ready の 1 行だけにする
			if err := writeReady(os.Stdout, s.Port(), s.Token(), where); err != nil {
				fmt.Fprintln(os.Stderr, "hcq: ready を書けない:", err)
				cancel()
				return
			}
			// 標準エラーは親プロセスが画面に出すので、token を含む URL は出さない
			fmt.Fprintf(os.Stderr, "hcq: http://127.0.0.1:%d で開いています（キュー: %s）\n", s.Port(), where)
			go stopOnEOF(os.Stdin, cancel)
			return
		}
		fmt.Printf("hcq: %s で開いています（キュー: %s）\n", s.URL(), where)
		if !*noOpen {
			if err := exec.Command("open", s.URL()).Start(); err != nil {
				fmt.Fprintln(os.Stderr, "hcq: ブラウザを開けない（上の URL を開く）:", err)
			}
		}
	})
	// --app のときは、main が標準エラーに書いて非ゼロで終える
	if errors.Is(err, web.ErrShutdownTimeout) && !*app {
		return nil
	}
	return err
}

// writeReady は、親プロセスが待ち受け先を知るための JSON を 1 行書く
func writeReady(w io.Writer, port int, token, queue string) error {
	return json.NewEncoder(w).Encode(struct {
		Event    string `json:"event"`
		Protocol int    `json:"protocol"`
		Port     int    `json:"port"`
		Token    string `json:"token"`
		Queue    string `json:"queue"`
	}{"hcq.ready", 1, port, token, queue})
}

// stopOnEOF は r を EOF かエラーまで読み捨て、親プロセスが終わったことを cancel で知らせる
func stopOnEOF(r io.Reader, cancel context.CancelFunc) {
	io.Copy(io.Discard, r)
	cancel()
}
