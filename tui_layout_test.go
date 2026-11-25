package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTUILayoutFlagValidates(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "acme", "queue"), 0o700)
	setEnv(t, root)
	err := cmdTUI([]string{"--layout", "half"})
	if err == nil || !strings.Contains(err.Error(), "auto / wide / column") {
		t.Fatalf("--layout half の err = %v", err)
	}
}
