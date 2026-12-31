//go:build mpv && !windows

package mpv

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/font/gofont/goregular"
	"utsuri/internal/playback"
)

func TestFileLocalFonts(t *testing.T) {
	ctx := t.Context()
	path, ass := clip(t)
	other, _ := clip(t)
	tmp := filepath.Join(t.TempDir(), "fonts, pause=no")
	must(t, os.Mkdir(tmp, 0700))
	t.Setenv("TMPDIR", tmp)
	must(t, os.WriteFile(filepath.Join(filepath.Dir(path), "test.ttf"), goregular.TTF, 0600))
	loaded := make(chan string, 1)
	b, err := Open(Options{Video: VideoNull, Audio: AudioNull, LogFunc: func(msg string) {
		if strings.Contains(msg, "Loading font file") {
			select {
			case loaded <- msg:
			default:
			}
		}
	}})
	must(t, err)
	defer b.Close()
	must(t, b.with(ctx, func() error { return b.check(b.a.log(b.h, "v"), "logging") }))
	open := func(g playback.Generation, file string) string {
		must(t, b.Open(ctx, playback.OpenRequest{Generation: g, Path: file, Paused: true}))
		wait(t, b, g, playback.EventLoaded)
		var dir string
		must(t, b.with(ctx, func() error {
			dir = b.str("sub-fonts-dir")
			if b.str("pause") != "yes" {
				t.Error("pause changed")
			}
			return nil
		}))
		return dir
	}
	dir := open(1, path)
	if filepath.Dir(dir) != tmp {
		t.Fatal(dir)
	}
	must(t, b.AddSubtitle(ctx, ass, "test", "en", true))
	select {
	case msg := <-loaded:
		if !strings.Contains(msg, dir) {
			t.Fatal(msg)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("subtitle renderer did not load the staged font")
	}
	if next := open(2, other); strings.Contains(next, "utsuri-fonts-") {
		t.Fatal(next)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	bad := filepath.Join(filepath.Dir(path), "bad.mkv")
	must(t, os.WriteFile(bad, []byte("invalid media"), 0600))
	must(t, b.Open(ctx, playback.OpenRequest{Generation: 3, Path: bad}))
	wait(t, b, 3, playback.EventEnded)
	empty := func() {
		entries, err := os.ReadDir(tmp)
		must(t, err)
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "utsuri-fonts-") {
				t.Fatal(e.Name())
			}
		}
	}
	empty()
	for g := playback.Generation(4); g < 10; g++ {
		must(t, b.Open(ctx, playback.OpenRequest{Generation: g, Path: path, Paused: true}))
	}
	dir = open(10, path)
	must(t, b.Close())
	empty()
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}
