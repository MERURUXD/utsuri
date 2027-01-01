package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBundledProbePrecedesShell(t *testing.T) {
	contents := filepath.Join(t.TempDir(), "Utsuri.app", "Contents")
	exe := filepath.Join(contents, "MacOS", "Utsuri")
	path := filepath.Join(contents, "Resources", "playback", "ffprobe")
	next := filepath.Join(contents, "MacOS", "ffprobe")
	for _, name := range []string{next, path} {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte("test"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", filepath.Dir(next))
	if got := findTool(exe, "ffprobe"); got != path {
		t.Fatalf("using %q instead of the packaged ffprobe", got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := findTool(exe, "ffprobe"); got != next {
		t.Fatalf("missing fallback: %q", got)
	}
}
