package queue

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestRegistry(t *testing.T, orgs ...string) *Registry {
	t.Helper()
	root := t.TempDir()
	for _, o := range orgs {
		if err := os.MkdirAll(filepath.Join(root, o, "queue"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// queue の無い司令塔のディレクトリは org として扱わない
	os.MkdirAll(filepath.Join(root, "review"), 0o700)
	now := time.Date(2026, 11, 12, 9, 0, 0, 0, time.Local)
	return &Registry{Root: root, Now: func() time.Time { return now }}
}

func TestRegistryOrgsOnlyWithQueue(t *testing.T) {
	r := newTestRegistry(t, "inari111", "acme")
	orgs, err := r.Orgs()
	if err != nil || strings.Join(orgs, ",") != "acme,inari111" {
		t.Fatalf("orgs = %v err = %v", orgs, err)
	}
}

func TestRegistryStoreNeedsOrg(t *testing.T) {
	r := newTestRegistry(t, "acme", "inari111")
	for _, org := range []string{"", "review", "nope", "../acme"} {
		_, err := r.Store(org)
		if !errors.Is(err, ErrNoQueue) || !strings.Contains(err.Error(), "キューがある org: acme, inari111") {
			t.Errorf("org %q: err = %v", org, err)
		}
	}
	s, err := r.Store("acme")
	if err != nil || s.Org != "acme" || s.Ref != "--org acme" {
		t.Fatalf("store = %+v err = %v", s, err)
	}
}

func TestRegistryListAllMergesOrgs(t *testing.T) {
	r := newTestRegistry(t, "acme", "inari111")
	h, _ := r.Store("acme")
	i, _ := r.Store("inari111")
	in := decisionInput()
	a, err := h.Add(in)
	if err != nil {
		t.Fatal(err)
	}
	in.Priority = "P0"
	b, err := i.Add(in)
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != b.ID {
		t.Fatalf("同じ時刻・area なら id が重なるはず: %s %s", a.ID, b.ID)
	}
	all, err := r.List("", Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Org != "inari111" || all[1].Org != "acme" {
		t.Fatalf("all = %+v", all)
	}
	only, err := r.List("acme", Filter{})
	if err != nil || len(only) != 1 || only[0].Org != "acme" {
		t.Fatalf("acme = %+v err = %v", only, err)
	}
	if _, err := r.List("nope", Filter{}); !errors.Is(err, ErrNoQueue) {
		t.Fatalf("err = %v", err)
	}
}

func TestRegistryDirMode(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "acme", "queue")
	r := &Registry{Dir: dir}
	if r.DirOrg() != "acme" {
		t.Fatalf("DirOrg = %s", r.DirOrg())
	}
	s, err := r.Store("")
	if err != nil || s.Dir != dir || s.Org != "acme" || s.Ref != "--dir "+dir {
		t.Fatalf("store = %+v err = %v", s, err)
	}
	if (&Registry{Dir: "/x/q", Org: "other"}).DirOrg() != "other" {
		t.Fatal("Org を指定したら DirOrg はそれを返す")
	}
}

func TestReadSetsOrgFromStore(t *testing.T) {
	// 以前の item.json には org が無い。読んだキューの org で埋める
	s := newTestStore(t)
	it, err := s.Add(decisionInput())
	if err != nil {
		t.Fatal(err)
	}
	s.Org = "acme"
	got, _, err := s.Get(it.ID)
	if err != nil || got.Org != "acme" {
		t.Fatalf("got %+v err %v", got, err)
	}
}

func TestShellQuote(t *testing.T) {
	cases := map[string]string{"/a/b": "/a/b", "/a b": "'/a b'", "it's": `'it'\''s'`}
	for in, want := range cases {
		if got := shellQuote(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}
