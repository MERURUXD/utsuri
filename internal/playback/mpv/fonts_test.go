package mpv

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"golang.org/x/image/font/gofont/goregular"
)

func TestStageFonts(t *testing.T) {
	video := filepath.Join(t.TempDir(), "clip.mkv")
	if err := os.WriteFile(video, nil, 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(video)
	for _, name := range []string{"foo.txt", ".hidden.ttf", "字体,1.TTF", "other.otf"} {
		if err := os.WriteFile(filepath.Join(dir, name), goregular.TTF, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.ttc"), make([]byte, 1024), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other.otf", filepath.Join(dir, "link.ttf")); err != nil && runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "large.ttf")
	if err := os.WriteFile(path, goregular.TTF, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, 33<<20); err != nil {
		t.Fatal(err)
	}
	dest := stageFonts(t.Context(), video)
	if dest == "" || dest == dir {
		t.Fatal(dest)
	}
	defer os.RemoveAll(dest)
	entries, err := os.ReadDir(dest)
	if err != nil || len(entries) != 2 {
		t.Fatal(entries, err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dest, e.Name()))
		if err != nil || !e.Type().IsRegular() || !bytes.Equal(data, goregular.TTF) {
			t.Fatal(e, err)
		}
	}
}
