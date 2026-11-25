package queue

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// acme は queue と requests、inari111 は requests だけ、review はどちらも無い
func newRequestsRegistry(t *testing.T) *Registry {
	t.Helper()
	r := newTestRegistry(t, "acme")
	for _, o := range []string{"acme", "inari111"} {
		if err := os.MkdirAll(filepath.Join(r.Root, o, "requests"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func TestRegistryOrgsIncludeRequests(t *testing.T) {
	r := newRequestsRegistry(t)
	if orgs, err := r.Orgs(); err != nil || strings.Join(orgs, ",") != "acme,inari111" {
		t.Fatalf("orgs = %v err = %v", orgs, err)
	}
	if orgs, err := r.QueueOrgs(); err != nil || strings.Join(orgs, ",") != "acme" {
		t.Fatalf("queue orgs = %v err = %v", orgs, err)
	}
	if !r.HasQueue("acme") || r.HasQueue("inari111") || r.HasQueue("../acme") {
		t.Error("HasQueue")
	}
}

func TestRegistryListSkipsOrgsWithoutQueue(t *testing.T) {
	r := newRequestsRegistry(t)
	h, _ := r.Store("acme")
	if _, err := h.Add(decisionInput()); err != nil {
		t.Fatal(err)
	}
	all, err := r.List("", Filter{})
	if err != nil || len(all) != 1 {
		t.Fatalf("all = %+v err = %v", all, err)
	}
	// requests だけの org は、項目が無いものとして扱う
	if items, err := r.List("inari111", Filter{}); err != nil || len(items) != 0 {
		t.Fatalf("inari111 = %+v err = %v", items, err)
	}
	// キューを扱うコマンドは、今までどおり queue を要する。一覧に出すのはキューがある org だけ
	_, err = r.Store("inari111")
	if !errors.Is(err, ErrNoQueue) || !strings.Contains(err.Error(), "キューがある org: acme）") {
		t.Fatalf("err = %v", err)
	}
	if _, err := r.List("review", Filter{}); !errors.Is(err, ErrNoQueue) {
		t.Fatalf("どちらも無い org で err = %v", err)
	}
}

func TestRegistryRequestsDir(t *testing.T) {
	r := newRequestsRegistry(t)
	if d, err := r.RequestsDir("inari111"); err != nil || d != filepath.Join(r.Root, "inari111", "requests") {
		t.Fatalf("dir = %q err = %v", d, err)
	}
	for _, org := range []string{"", "review", "nope", "../acme"} {
		_, err := r.RequestsDir(org)
		if !errors.Is(err, ErrNoRequests) || !strings.Contains(err.Error(), "requests がある org: acme, inari111") {
			t.Errorf("org %q: err = %v", org, err)
		}
	}
	if _, err := os.Stat(filepath.Join(r.Root, "review", "requests")); err == nil {
		t.Error("requests を作った")
	}
	d := &Registry{Dir: t.TempDir()}
	if _, err := d.RequestsDir("acme"); err == nil {
		t.Error("--dir で requests を扱った")
	}
}
