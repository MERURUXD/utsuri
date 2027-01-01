//go:build mpv

package testmedia_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/parser"
	"utsuri/internal/probe"
	"utsuri/internal/store/sqlite"
	"utsuri/internal/subtitle"
	"utsuri/internal/testmedia"
)

func TestLibraryScan(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	lib, err := testmedia.NewLibrary(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(ctx, filepath.Join(dir, "library.db"), sqlite.Options{Key: parser.MatchKey})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	scanner := library.Scanner{Store: db, Parse: parser.ParseFolder, Prober: probe.NewFFprobe("")}
	scan := func(path string) (domain.RootID, library.Report) {
		t.Helper()
		root, err := db.AddRoot(ctx, path, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		report, err := scanner.Scan(ctx, root.ID, nil)
		if err != nil || report.Offline {
			t.Fatalf("scan %s: %+v, %v", path, report, err)
		}
		return root.ID, report
	}
	media, r := scan(lib.Media)
	if r.Processed != 11 || len(r.Problems) != 1 || r.Problems[0].Path != lib.Corrupt || domain.CodeOf(r.Problems[0].Err) != domain.CodeOpenFailed {
		t.Fatalf("expected only the corrupt file to fail probing: %+v", r)
	}
	disk, r := scan(lib.Offline)
	if r.Processed != 2 || len(r.Problems) != 0 {
		t.Fatalf("second root: %+v", r)
	}
	cards, err := db.Series(ctx, domain.SeriesQuery{})
	if err != nil {
		t.Fatal(err)
	}
	var rows []string
	var island []domain.EpisodeView
	for _, card := range cards {
		title := card.Series.Title
		episodes, err := db.Episodes(ctx, card.Series.ID)
		if err != nil {
			t.Fatal(err)
		}
		if title == "远方的岛" {
			island = episodes
		}
		for _, ep := range episodes {
			if ep.Season == nil || ep.Season.Number == nil || ep.Episode.Number == nil {
				t.Fatalf("%s missing season or episode: %+v", title, ep)
			}
			rows = append(rows, fmt.Sprintf("%s S%dE%g x%d", title, *ep.Season.Number, *ep.Episode.Number, len(ep.Assets)))
			var versions []string
			for _, a := range ep.Assets {
				if a.Path == "" || len(a.Sources) != 1 || a.Asset.Match != domain.MatchAuto {
					t.Fatalf("expected one available auto-matched source: %+v", a)
				}
				if title == "破损样本" {
					if a.Path != lib.Corrupt {
						t.Fatalf("wrong corrupt path: %s", a.Path)
					}
					continue
				}
				info := a.Asset.Info
				if info.Duration != 32*time.Second || info.VideoCodec == "" || info.AudioCodec == "" {
					t.Fatalf("%s: %+v", a.Path, info)
				}
				if title == "灯塔来信" {
					checkTracks(t, a.Path)
				}
				if title == "海雾与口琴" && *ep.Episode.Number == 1 {
					versions = append(versions, fmt.Sprintf("%s %dx%d", a.Asset.Release.Resolution, info.Width, info.Height))
				}
			}
			if len(versions) > 0 {
				slices.Sort(versions)
				if !slices.Equal(versions, []string{"1080p 1920x1080", "720p 1280x720"}) {
					t.Errorf("versions: %v", versions)
				}
			}
		}
	}
	want := []string{
		"星の旅 S1E1 x1", "星の旅 S1E2 x1", "星の旅 S1E3 x1", "星の旅 S2E1 x1", "星の旅 S2E2 x1",
		"海雾与口琴 S1E1 x2", "海雾与口琴 S1E2 x1",
		"灯塔来信 S1E1 x1", "灯塔来信 S1E2 x1",
		"破损样本 S1E1 x1", "远方的岛 S1E1 x1", "远方的岛 S1E2 x1",
	}
	slices.Sort(rows)
	slices.Sort(want)
	if len(cards) != 5 || !slices.Equal(rows, want) {
		t.Fatalf("%d series, got %v, want %v", len(cards), rows, want)
	}

	if err := os.Rename(lib.Offline, lib.Offline+"-unplugged"); err != nil {
		t.Fatal(err)
	}
	r, err = scanner.Scan(ctx, disk, nil)
	if err != nil || !r.Offline {
		t.Fatalf("unplugged scan: %+v, %v", r, err)
	}
	roots, err := db.Roots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	online := map[domain.RootID]bool{}
	for _, root := range roots {
		online[root.ID] = root.Online
	}
	if offline, ok := online[disk]; !ok || offline || !online[media] {
		t.Fatalf("roots after unplug: %+v", roots)
	}
	for _, before := range island {
		after, err := db.EpisodeByID(ctx, before.Episode.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(after.Assets) != 1 || after.Assets[0].Path != "" || after.Assets[0].Asset.ID != before.Assets[0].Asset.ID || len(after.Assets[0].Sources) != 1 || after.Assets[0].Sources[0].ID != before.Assets[0].Sources[0].ID {
			t.Fatalf("expected retained, unavailable episode: %+v", after)
		}
	}
}

func checkTracks(t *testing.T, path string) {
	t.Helper()
	// This series is also played at 3x in the watch history journey.
	rate, err := exec.CommandContext(t.Context(), "ffprobe", "-v", "error", "-select_streams", "v:0",
		"-show_entries", "stream=avg_frame_rate", "-of", "csv=p=0", path).CombinedOutput()
	if err != nil || strings.TrimSpace(string(rate)) != "24/1" {
		t.Fatalf("expected a 24 fps playback fixture, got %q (%v)", rate, err)
	}
	// The scanner stores only the first audio codec, not the selectable streams.
	out, err := exec.CommandContext(t.Context(), "ffprobe", "-v", "error", "-show_entries", "stream=codec_type:stream_tags=language", "-of", "csv=p=0", path).CombinedOutput()
	if err != nil {
		t.Fatalf("ffprobe: %v: %s", err, out)
	}
	if strings.TrimSpace(string(out)) != "video\naudio,jpn\naudio,eng\nsubtitle,eng" {
		t.Errorf("%s streams: %s", path, out)
	}
	tracks, err := subtitle.Discover(path)
	if err != nil || len(tracks) != 1 || tracks[0].Path != strings.TrimSuffix(path, ".mkv")+".ass" || tracks[0].Format != "ass" {
		t.Fatalf("%s external subtitles: %+v, %v", path, tracks, err)
	}
}
