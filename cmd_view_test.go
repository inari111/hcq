package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/inari111/hcq/internal/queue"
)

// requests だけの org を --org に指定しても、tui / serve は始められる
func TestViewerAcceptsRequestsOnlyOrg(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "acme", "queue"), 0o700)
	os.MkdirAll(filepath.Join(root, "inari111", "requests"), 0o700)
	os.MkdirAll(filepath.Join(root, "review"), 0o700)
	setEnv(t, root)
	for _, org := range []string{"", "acme", "inari111"} {
		if _, got, err := (&where{org: org}).viewer(); err != nil || got != org {
			t.Errorf("org %q: got = %q err = %v", org, got, err)
		}
	}
	for _, org := range []string{"review", "nope", "../acme"} {
		if _, _, err := (&where{org: org}).viewer(); !errors.Is(err, queue.ErrNoQueue) {
			t.Errorf("org %q: err = %v", org, err)
		}
	}
}

func TestViewSource(t *testing.T) {
	root := t.TempDir()
	setEnv(t, root)
	t.Setenv("HCQ_SRC", "/src")
	svc, _, err := (&where{}).viewer()
	if err != nil {
		t.Fatal(err)
	}
	src, err := viewSource(svc.Queues)
	if err != nil {
		t.Fatal(err)
	}
	if src.Plans == nil || src.Plans.Src != "/src" || src.Plans.Root != root || src.HC == nil || src.Sender == nil || src.Queues != svc.Queues {
		t.Fatalf("src = %+v", src)
	}
	// --dir のときはプランを出さない
	svc, _, _ = (&where{dir: t.TempDir()}).viewer()
	if src, _ := viewSource(svc.Queues); src.Plans != nil {
		t.Fatalf("--dir で plans = %+v", src.Plans)
	}
}
