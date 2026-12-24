package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestWriteReady(t *testing.T) {
	var buf bytes.Buffer
	if err := writeReady(&buf, 52341, "0123456789abcdef0123456789abcdef", "/q"); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.HasSuffix(out, "\n") || strings.Count(out, "\n") != 1 {
		t.Fatalf("1 行で終わっていない: %q", out)
	}
	var got struct {
		Event    string `json:"event"`
		Protocol int    `json:"protocol"`
		Port     int    `json:"port"`
		Token    string `json:"token"`
		Queue    string `json:"queue"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.Event != "hcq.ready" || got.Protocol != 1 || got.Port != 52341 ||
		got.Token != "0123456789abcdef0123456789abcdef" || got.Queue != "/q" {
		t.Errorf("got = %+v", got)
	}
}

func TestStopOnEOF(t *testing.T) {
	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go stopOnEOF(pr, cancel)
	pw.Write([]byte("ignored"))
	select {
	case <-ctx.Done():
		t.Fatal("EOF の前に止まった")
	case <-time.After(50 * time.Millisecond):
	}
	pw.Close()
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("EOF で止まらない")
	}
}

func TestServeApp(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "acme", "queue"), 0o700)
	setEnv(t, root)

	inR, inW, _ := os.Pipe()
	outR, outW, _ := os.Pipe()
	errR, errW, _ := os.Pipe()
	oldIn, oldOut, oldErr := os.Stdin, os.Stdout, os.Stderr
	os.Stdin, os.Stdout, os.Stderr = inR, outW, errW
	defer func() { os.Stdin, os.Stdout, os.Stderr = oldIn, oldOut, oldErr }()

	done := make(chan error, 1)
	go func() { done <- run([]string{"serve", "--app"}) }()

	br := bufio.NewReader(outR)
	line, err := br.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	var ready struct {
		Event string `json:"event"`
		Port  int    `json:"port"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(line), &ready); err != nil || ready.Event != "hcq.ready" {
		t.Fatalf("ready の行ではない: %q err=%v", line, err)
	}

	req, _ := http.NewRequest("GET", "http://127.0.0.1:"+strconv.Itoa(ready.Port)+"/api/items", nil)
	req.Header.Set("X-Hcq-Token", ready.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Errorf("status = %d", resp.StatusCode)
	}

	inW.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("run = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("標準入力を閉じても止まらない")
	}
	outW.Close()
	errW.Close()
	rest, _ := io.ReadAll(br)
	if len(rest) != 0 {
		t.Errorf("標準出力に ready 以外がある: %q", rest)
	}
	errOut, _ := io.ReadAll(errR)
	if !strings.Contains(string(errOut), "hcq: http://127.0.0.1:") {
		t.Errorf("標準エラーに人が読む行が無い: %q", errOut)
	}
	if strings.Contains(string(errOut), ready.Token) {
		t.Errorf("標準エラーに token が出ている: %q", errOut)
	}
}
