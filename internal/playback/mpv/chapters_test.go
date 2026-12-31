//go:build mpv && !windows

package mpv

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"utsuri/internal/playback"
)

func TestChapters(t *testing.T) {
	ctx := t.Context()
	path, _ := clip(t)
	meta := filepath.Join(filepath.Dir(path), "chapters.txt")
	out := filepath.Join(filepath.Dir(path), "chapters.mkv")
	must(t, os.WriteFile(meta, []byte(`;FFMETADATA1
[CHAPTER]
TIMEBASE=1/1000
START=0
END=800
title=序
[CHAPTER]
TIMEBASE=1/1000
START=800
END=2000
title=Part B
`), 0600))
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		ffmpeg = "/opt/homebrew/bin/ffmpeg"
	}
	if msg, err := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-v", "error", "-i", path, "-i", meta, "-map_chapters", "1", "-c", "copy", out).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", msg, err)
	}
	b := newEngine(t)
	t.Log(b.info.Version)
	must(t, b.Open(ctx, playback.OpenRequest{Path: out, Generation: 1, Paused: true}))
	wait(t, b, 1, playback.EventLoaded)
	chapters, err := b.Chapters(ctx)
	must(t, err)
	if !slices.Equal(chapters, []playback.Chapter{{Title: "序"}, {Title: "Part B", Start: 800 * time.Millisecond}}) {
		t.Fatal(chapters)
	}
	must(t, b.Seek(ctx, chapters[1].Start, playback.SeekExact))
	if pos := wait(t, b, 1, playback.EventSeeked).Position; pos.Round(time.Millisecond) != chapters[1].Start {
		t.Fatal(pos)
	}
	must(t, b.Open(ctx, playback.OpenRequest{Path: path, Generation: 2, Paused: true}))
	wait(t, b, 2, playback.EventLoaded)
	chapters, err = b.Chapters(ctx)
	must(t, err)
	if len(chapters) != 0 {
		t.Fatal(chapters)
	}
}
