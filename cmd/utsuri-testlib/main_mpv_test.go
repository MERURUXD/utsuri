//go:build mpv

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreateLibrary(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "it's new")
	var out strings.Builder
	if err := run(t.Context(), []string{dir}, &out); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"media", "offline"} {
		path := filepath.Join(dir, root)
		if entries, err := os.ReadDir(path); err != nil || len(entries) == 0 || !strings.Contains(out.String(), path) {
			t.Fatalf("missing root %s: %s, %v", path, out.String(), err)
		}
	}
	want := fmt.Sprintf("go run ./cmd/utsuri-desktop -data '%s/it'\\''s new/data'\n", base)
	if !strings.HasSuffix(out.String(), want) {
		t.Fatalf("expected command %q in %q", want, out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "data")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("desktop data should be untouched: %v", err)
	}
}
