package sqlite

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/parser"
	"utsuri/internal/watch"
)

type probeFunc func(context.Context, string) (domain.MediaInfo, error)

func (f probeFunc) Probe(ctx context.Context, path string) (domain.MediaInfo, error) {
	return f(ctx, path)
}

func TestWalkAndProbe(t *testing.T) {
	ctx := t.Context()
	s, r, sc := fixture(t)
	for _, name := range []string{".hidden/a.mkv", "._a.mkv", ".hidden.mkv", "a.mp4.part", "a.avi.!qB", "a.ts.crdownload", "a.mkv.aria2", "a.mkv", "x.txt"} {
		put(t, r, name, "ignore")
	}
	put(t, r, "zero.mp4", "")
	check(t, os.Symlink(r.Path, filepath.Join(r.Path, "loop")))
	put(t, r, "poster.jpg", "root")
	cover := put(t, r, "Show/Poster.WEBP", "image")
	exts := strings.Fields("MKV mp4 m4v avi mov webm ts m2ts flv wmv rmvb ogm")
	for i, ext := range exts {
		put(t, r, fmt.Sprintf("Show/Season 01/%d.%s", i+1, ext), ext)
	}
	parse := sc.Parse
	var folders int
	sc.Parse = func(names, dirs []string) []parser.Result {
		folders++
		if len(names) != len(exts) {
			t.Fatal(names)
		}
		if !slices.Equal(dirs, []string{"Show", "Season 01"}) {
			t.Errorf("dirs %v", dirs)
		}
		return parse(names, dirs)
	}
	var missing atomic.Int32
	sc.Prober = probeFunc(func(context.Context, string) (domain.MediaInfo, error) {
		missing.Add(1)
		return domain.MediaInfo{}, domain.E(domain.CodeBackendUnavailable, "missing", nil)
	})
	report, err := sc.Scan(ctx, r.ID, nil)
	check(t, err)
	if report.Processed != len(exts) || len(report.Problems) != 1 || missing.Load() != 1 || domain.CodeOf(report.Problems[0].Err) != domain.CodeBackendUnavailable {
		t.Fatal(report)
	}
	var calls atomic.Int32
	sc.Prober = probeFunc(func(context.Context, string) (domain.MediaInfo, error) {
		calls.Add(1)
		return domain.MediaInfo{Height: 1080}, nil
	})

	scan(t, sc, r)
	scan(t, sc, r)
	if folders != 3 {
		t.Fatal(folders)
	}
	if int(calls.Load()) != len(exts) {
		t.Fatal(calls.Load())
	}
	cards, err := s.Series(ctx, domain.SeriesQuery{})
	check(t, err)
	if len(cards) != 1 || cards[0].Episodes != 12 || cards[0].Series.CoverPath != cover {
		t.Fatal(cards)
	}
	a := asset(t, s, filepath.Join(r.Path, "Show/Season 01/1.MKV"))
	if a.Asset.Info.Height != 1080 || a.Asset.Info.ProbedAt == nil {
		t.Fatal(a)
	}
}

func TestOfflineAndMove(t *testing.T) {
	ctx := t.Context()
	s, r, sc := fixture(t)
	path := put(t, r, "1.mkv", "one")
	put(t, r, "poster.jpg", "ignore")
	scan(t, sc, r)
	a := asset(t, s, path)
	id := a.Asset.ID
	eps, err := s.EpisodesOfAsset(ctx, id)
	check(t, err)
	card, err := s.SeriesByID(ctx, eps[0].SeriesID)
	check(t, err)
	if card.Series.CoverPath != "" {
		t.Fatal(card)
	}
	checkpoint(t, s, id, &eps[0].ID, 10, false)
	other := put(t, r, "99.mkv", "one")
	scan(t, sc, r)
	if b := asset(t, s, other); b.Asset.ID != id || len(b.Sources) != 2 {
		t.Fatal(b)
	}
	check(t, os.Remove(path))
	newPath := filepath.Join(r.Path, "3.mkv")
	check(t, os.Rename(other, newPath))
	scan(t, sc, r)
	b := asset(t, s, newPath)
	if b.Asset.ID != id || b.Path != newPath || b.Progress.Position != 20*time.Second || b.Asset.OriginalName != "1.mkv" {
		t.Fatal(b)
	}
	linked, err := s.EpisodesOfAsset(ctx, id)
	check(t, err)
	if len(linked) != 1 || linked[0].ID != eps[0].ID {
		t.Fatal(linked)
	}
	put(t, r, "3.mkv", "replacement")
	scan(t, sc, r)
	if asset(t, s, newPath).Asset.ID == id {
		t.Fatal("replacement reused asset")
	}
	old, err := s.AssetByID(ctx, id)
	check(t, err)
	if old.Path != "" || old.Progress == nil {
		t.Fatal(old)
	}
	check(t, os.Remove(newPath))
	if !scan(t, sc, r).Offline || asset(t, s, newPath).Path != "" {
		t.Fatal("empty root")
	}
	put(t, r, "3.mkv", "replacement")
	scan(t, sc, r)
	if asset(t, s, newPath).Path == "" {
		t.Fatal("not restored")
	}
	check(t, os.RemoveAll(r.Path))
	report, err := sc.Scan(ctx, r.ID, nil)
	check(t, err)
	if !report.Offline || asset(t, s, newPath).Path != "" {
		t.Fatal(report)
	}
}

func TestCancellationAndConflict(t *testing.T) {
	s, r, sc := fixture(t)
	p := put(t, r, "1.mkv", "old")
	scan(t, sc, r)
	check(t, os.Remove(p))
	newPath := put(t, r, "2.mkv", "new")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := sc.Scan(ctx, r.ID, func(p library.Progress) {
		if p.Processed == 1 {
			_, err := sc.Scan(ctx, r.ID, nil)
			if domain.CodeOf(err) != domain.CodeConflict {
				t.Error(err)
			}
			cancel()
		}
	})
	if domain.CodeOf(err) != domain.CodeCanceled || asset(t, s, p).Path == "" || asset(t, s, newPath).Path == "" {
		t.Fatal(err)
	}
	scan(t, sc, r)
	if asset(t, s, p).Path != "" {
		t.Fatal("missing not reconciled")
	}
}

func TestChangingFile(t *testing.T) {
	s, r, sc := fixture(t)
	bad := put(t, r, "1.mkv", "bad")
	ok := put(t, r, "2.mp4", "ok")
	sc.Prober = probeFunc(func(_ context.Context, path string) (domain.MediaInfo, error) {
		if path == bad {
			if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
				t.Error(err)
			}
		}
		return domain.MediaInfo{}, nil
	})
	report, err := sc.Scan(t.Context(), r.ID, nil)
	check(t, err)
	if len(report.Problems) != 1 || asset(t, s, ok).Path == "" {
		t.Fatal(report)
	}
	if _, err = s.AssetByPath(t.Context(), bad); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatal(err)
	}
}

func TestKindsAndAmbiguity(t *testing.T) {
	s, r, sc := fixture(t)
	ctx := t.Context()
	for _, title := range []string{"Same", "Sa-me"} {
		_, err := s.CreateSeries(ctx, title, domain.SeriesTV)
		check(t, err)
	}
	sc.Parse = byName(func(name string, _ []string) parser.Result {
		p := parser.Result{Title: "Show", Confidence: 1, Kind: domain.EpisodeSpecial}
		switch name {
		case "movie.mkv":
			p.Kind = domain.EpisodeMovie
			p.Title = "Film"
		case "multi.mkv":
			season := 2
			p.Season = &season
			p.Kind = domain.EpisodeRegular
			p.Episodes = []float64{1, 2}
			p.Absolute = []float64{13, 14}
		case "amb.mkv":
			p.Title = "Same"
			p.Episodes = []float64{1}
		case "low.mkv":
			p.Confidence = 0.59
		case "unknown.mkv":
			p.Kind = domain.EpisodeRegular
		}
		return p
	})
	for _, name := range []string{"movie.mkv", "[A] Bonus.mkv", "[B] Bonus.mkv", "multi.mkv", "amb.mkv", "low.mkv", "unknown.mkv"} {
		put(t, r, name, name)
	}
	scan(t, sc, r)
	pending, err := s.Pending(ctx)
	check(t, err)
	if len(pending) != 3 {
		t.Fatal(pending)
	}
	cards, err := s.Series(ctx, domain.SeriesQuery{Text: "film"})
	check(t, err)
	if len(cards) != 1 || cards[0].Series.Kind != domain.SeriesMovie || *cards[0].Next.Number != 1 {
		t.Fatal(cards)
	}
	cards, err = s.Series(ctx, domain.SeriesQuery{Text: "show"})
	check(t, err)
	eps, err := s.Episodes(ctx, cards[0].Series.ID)
	check(t, err)
	if len(eps) != 3 || *eps[0].Season.Number != 2 || *eps[1].Episode.Absolute != 14 || eps[2].Season != nil || eps[2].Episode.Number != nil || eps[2].Episode.Title != "Bonus" || len(eps[2].Assets) != 2 {
		t.Fatal(eps)
	}
	check(t, os.Rename(filepath.Join(r.Path, "low.mkv"), filepath.Join(r.Path, "Bonus.mkv")))
	scan(t, sc, r)
	pending, err = s.Pending(ctx)
	check(t, err)
	if len(pending) != 2 {
		t.Fatal(pending)
	}
}

func checkpoint(t *testing.T, s *Store, id domain.AssetID, eid *domain.EpisodeID, at int64, completed bool) watch.Checkpoint {
	t.Helper()
	ctx := t.Context()
	now := time.Unix(at, 0)
	h := domain.WatchHistory{AssetID: id, EpisodeID: eid, StartedAt: now.Add(-time.Second)}
	var err error
	h.ID, err = s.StartHistory(ctx, h)
	check(t, err)
	h.Played = time.Second
	h.EndPos = time.Second
	c := watch.Checkpoint{At: now, History: h, Progress: domain.PlaybackProgress{AssetID: id, Position: 20 * time.Second, Duration: time.Minute, Completed: completed, Coverage: []domain.Span{{End: time.Second}}}}
	if completed {
		c.Completed = true
		c.History.EndedAt = &now
		c.History.Reason = domain.EndEOF
	}
	check(t, s.SaveCheckpoint(ctx, c))
	return c
}

func TestIncompleteWalk(t *testing.T) {
	s, r, sc := fixture(t)
	gone := put(t, r, "z/1.mkv", "one")
	scan(t, sc, r)
	put(t, r, "2.mkv", "two")
	// The parent has been listed, but the child can no longer be read.
	report, err := sc.Scan(t.Context(), r.ID, func(p library.Progress) {
		if p.Discovered == 1 && p.Processed == 0 {
			check(t, os.Rename(filepath.Join(r.Path, "z"), filepath.Join(r.Path, ".hidden")))
		}
	})
	check(t, err)
	if len(report.Problems) == 0 || report.Offline || asset(t, s, gone).Path == "" {
		t.Fatal(report)
	}
}

func TestScanAcrossHandles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared.db")
	a, b := openDB(t, path), openDB(t, path)
	root, err := a.AddRoot(t.Context(), t.TempDir(), time.Now())
	check(t, err)
	_, _, release, err := a.BeginScan(t.Context(), root.ID)
	check(t, err)
	defer release()
	if _, _, other, err := b.BeginScan(t.Context(), root.ID); domain.CodeOf(err) != domain.CodeConflict {
		if other != nil {
			other()
		}
		t.Fatal(err)
	}
}

func TestWorkerCancellation(t *testing.T) {
	s, r, sc := fixture(t)
	old := put(t, r, "1.mkv", "old")
	scan(t, sc, r)
	check(t, os.Remove(old))
	for i := 2; i < 10; i++ {
		put(t, r, fmt.Sprintf("%d.mkv", i), fmt.Sprint(i))
	}
	sc.Options.Workers = 2
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var started, finished atomic.Int32
	sc.Prober = probeFunc(func(ctx context.Context, path string) (domain.MediaInfo, error) {
		switch started.Add(1) {
		case 1:
			return domain.MediaInfo{}, nil
		case 3:
			cancel()
		}
		<-ctx.Done()
		finished.Add(1)
		return domain.MediaInfo{}, ctx.Err()
	})
	_, err := sc.Scan(ctx, r.ID, nil)
	if domain.CodeOf(err) != domain.CodeCanceled || started.Load() != 3 || finished.Load() != 2 || asset(t, s, old).Path == "" {
		t.Fatal(err, started.Load(), finished.Load())
	}
}

func TestFailedFileIsolated(t *testing.T) {
	s, r, sc := fixture(t)
	_, err := s.db.Exec("CREATE TRIGGER bad_file BEFORE INSERT ON sources WHEN new.rel_path='1.mkv' BEGIN SELECT raise(ABORT,'bad file'); END")
	check(t, err)
	put(t, r, "1.mkv", "bad")
	put(t, r, "2.mkv", "good")
	report, err := sc.Scan(t.Context(), r.ID, nil)
	check(t, err)
	cards, err := s.Series(t.Context(), domain.SeriesQuery{})
	check(t, err)
	if len(report.Problems) != 1 || len(cards) != 1 || cards[0].Episodes != 1 || *cards[0].Next.Number != 2 {
		t.Fatal(report, cards)
	}
}

func TestLateCoverAndNullSeason(t *testing.T) {
	s, r, sc := fixture(t)
	put(t, r, "Show/1.mkv", "one")
	parse := sc.Parse
	sc.Parse = byName(func(name string, dirs []string) parser.Result {
		p := parse([]string{name}, dirs)[0]
		if name == "1.mkv" {
			n := 1
			p.Season = &n
		}
		return p
	})
	scan(t, sc, r)
	cover := put(t, r, "Show/folder.jpeg", "image")
	scan(t, sc, r)
	cards, err := s.Series(t.Context(), domain.SeriesQuery{})
	check(t, err)
	if len(cards) != 1 || cards[0].Series.CoverPath != cover {
		t.Fatal(cards)
	}
	put(t, r, "Show/2.mkv", "two")
	scan(t, sc, r)
	eps, err := s.Episodes(t.Context(), cards[0].Series.ID)
	check(t, err)
	if len(eps) != 2 || eps[0].Season == nil || eps[1].Season != nil {
		t.Fatal(eps)
	}
}

// A folder that cannot be read says nothing about files elsewhere.
func TestMoveBesideUnreadableFolder(t *testing.T) {
	s, r, sc := fixture(t)
	old := put(t, r, "a/1.mkv", "one")
	hidden := put(t, r, "z/2.mkv", "two")
	scan(t, sc, r)
	moved := filepath.Join(r.Path, "b", "1.mkv")
	check(t, os.MkdirAll(filepath.Dir(moved), 0700))
	check(t, os.Rename(old, moved))
	check(t, os.Chmod(filepath.Dir(hidden), 0))
	defer os.Chmod(filepath.Dir(hidden), 0700)
	report := func() library.Report { v, err := sc.Scan(t.Context(), r.ID, nil); check(t, err); return v }()
	if len(report.Problems) != 1 || asset(t, s, moved).Path != moved {
		t.Fatal(report, asset(t, s, moved))
	}
	if asset(t, s, hidden).Path != hidden {
		t.Fatal("a file in the unreadable folder was given up")
	}
}

func TestFailedReplacement(t *testing.T) {
	s, r, sc := fixture(t)
	path := put(t, r, "1.mkv", "original")
	scan(t, sc, r)
	id := asset(t, s, path).Asset.ID
	put(t, r, "1.mkv", "replacement being written")
	check(t, os.Chmod(path, 0))
	defer os.Chmod(path, 0600)
	if v, err := sc.Scan(t.Context(), r.ID, nil); err != nil || len(v.Problems) != 1 {
		t.Fatal(v, err)
	}
	if v, err := s.AssetByID(t.Context(), id); err != nil || v.Path != "" {
		t.Fatal("the old asset still plays the new file", v, err)
	}
}

func TestOverlappingRoots(t *testing.T) {
	s, r, _ := fixture(t)
	ctx := t.Context()
	child := filepath.Join(r.Path, "child")
	check(t, os.Mkdir(child, 0700))
	link := filepath.Join(t.TempDir(), "link")
	check(t, os.Symlink(r.Path, link))
	for _, path := range []string{child, filepath.Dir(r.Path), filepath.Join(link, "child")} {
		if _, err := s.AddRoot(ctx, path, time.Now()); domain.CodeOf(err) != domain.CodeConflict {
			t.Fatal(path, err)
		}
	}
	if v, err := s.AddRoot(ctx, link, time.Now()); err != nil || v.ID != r.ID {
		t.Fatal(v, err)
	}
	check(t, s.RemoveRoot(ctx, r.ID))
	if v, err := s.AddRoot(ctx, r.Path, time.Now()); err != nil || v.ID == r.ID {
		t.Fatal("root ID reused", v, err)
	}
}
