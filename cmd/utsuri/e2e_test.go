//go:build mpv

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/testmedia"
)

func TestCLIPlayback(t *testing.T) {
	if os.Getenv("UTSURI_TEST_CHILD") == "1" {
		os.Exit(run([]string{"play", "--null", "--episode", os.Getenv("UTSURI_TEST_EP"), "--speed", "3", "--no-next"}, os.Stdin, os.Stdout, os.Stderr, os.Getenv))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	dir := t.TempDir()
	db := filepath.Join(t.TempDir(), "library.db")
	var file string
	for i := 1; i <= 2; i++ {
		var err error
		file, err = testmedia.Clip(ctx, dir, i, 32*time.Second)
		if err != nil {
			t.Fatal(err)
		}
	}
	invoke(t, db, 0, "scan", dir)
	cards := readJSON[[]domain.SeriesCard](t, db, "library", "list")
	if len(cards) != 1 || cards[0].Episodes != 2 || cards[0].Next == nil {
		t.Fatalf("cards: %+v", cards)
	}
	history := func() []domain.HistoryItem { return readJSON[[]domain.HistoryItem](t, db, "history") }
	next := func() domain.ContinueItem {
		items := readJSON[[]domain.ContinueItem](t, db, "continue", "--list")
		if len(items) != 1 || items[0].Episode == nil {
			t.Fatalf("continue: %+v", items)
		}
		return items[0]
	}
	stop := func(ep domain.EpisodeID, sig os.Signal) domain.WatchHistory {
		t.Helper()
		child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCLIPlayback$")
		child.Env = append(os.Environ(), "UTSURI_TEST_CHILD=1", "UTSURI_DB="+db, fmt.Sprintf("UTSURI_TEST_EP=%d", ep))
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if child.ProcessState == nil {
				child.Process.Kill()
				child.Wait()
			}
		}()
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		deadline := time.After(12 * time.Second)
		for {
			select {
			case <-deadline:
				t.Fatal("no durable checkpoint")
			case <-tick.C:
				h := history()
				if len(h) == 0 || h[0].History.EpisodeID == nil || *h[0].History.EpisodeID != ep || h[0].History.EndPos < 10*time.Second {
					continue
				}
				if h[0].History.Reason != "" {
					t.Fatal("read command recovered live history", h)
				}
				if err := child.Process.Signal(sig); err != nil {
					t.Fatal(err)
				}
				err := child.Wait()
				if (err == nil) != (sig == os.Interrupt) {
					t.Fatalf("signal %v: %v", sig, err)
				}
				return history()[0].History
			}
		}
	}
	first := cards[0].Next.ID
	saved := stop(first, os.Interrupt)
	if saved.Reason != domain.EndStopped || next().Resume != saved.EndPos {
		t.Fatal(saved)
	}
	invoke(t, db, 0, "continue", "--null", "--no-next", "--speed", "3")
	h := history()
	if len(h) != 2 || h[0].History.StartPos != saved.EndPos || h[0].History.Reason != domain.EndEOF {
		t.Fatal(h)
	}
	second := next().Episode.ID
	cards = readJSON[[]domain.SeriesCard](t, db, "library", "list")
	if cards[0].Watched != 1 || second == first || cards[0].Next == nil || cards[0].Next.ID != second {
		t.Fatal(cards)
	}
	crash := stop(second, os.Kill)
	if crash.Reason != "" || crash.EndPos < 10*time.Second || next().Resume != crash.EndPos {
		t.Fatal(crash)
	}
	moved := filepath.Join(dir, "moved.mkv")
	if err := os.Rename(file, moved); err != nil {
		t.Fatal(err)
	}
	invoke(t, db, 0, "scan", dir)
	if v := next(); v.Asset.Path != moved || v.Resume != crash.EndPos || v.Asset.Asset.ID != crash.AssetID {
		t.Fatal(v)
	}
	invoke(t, db, 0, "continue", "--no-next", "--null", "--speed=4")
	h = history()
	if len(h) != 4 || h[1].History.Reason != domain.EndInterrupted || h[0].History.StartPos != crash.EndPos {
		t.Fatal(h)
	}
	invoke(t, db, 1, "play", "--null", filepath.Join(dir, "absent.mkv"))
}

func TestDoctorAndInspect(t *testing.T) {
	db := filepath.Join(t.TempDir(), "doctor.db")
	path, err := testmedia.Clip(t.Context(), t.TempDir(), 1, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath("ffprobe"); err == nil {
		v := readJSON[app.Inspection](t, db, "inspect", path)
		if v.Info.Duration <= 0 || len(v.Parsed.Episodes) != 1 {
			t.Fatal(v)
		}
		if _, err = os.Stat(db); !os.IsNotExist(err) {
			t.Fatal("inspect accessed the catalog")
		}
	} else {
		t.Log("ffprobe unavailable")
	}
	report := readJSON[map[string]string](t, db, "doctor", "--lang=en")
	if report["test"] != "Passed" || report["integrity"] != "ok" || report["API"] == "" {
		t.Fatal(report)
	}
	t.Setenv("PATH", t.TempDir())
	report = readJSON[map[string]string](t, db, "doctor", "--lang=en")
	if !strings.HasPrefix(report["test"], "Skipped") || report["ffmpeg"] != "Unavailable" {
		t.Fatal(report)
	}
}
