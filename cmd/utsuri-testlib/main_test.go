package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRefuseNonemptyFolder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".keep")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), []string{dir}, io.Discard); err == nil || !strings.Contains(err.Error(), "非空") {
		t.Fatalf("expected nonempty folder error, got %v", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatalf("folder changed: %v, %v", files, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "original" {
		t.Fatalf("existing file changed: %q, %v", data, err)
	}
}
