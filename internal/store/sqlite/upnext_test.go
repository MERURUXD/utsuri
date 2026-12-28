package sqlite

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/parser"
)

func TestUpNextOrder(t *testing.T) {
	ctx := t.Context()
	s := openDB(t, filepath.Join(t.TempDir(), "test.db"))
	sc := &library.Scanner{Store: s, Parse: byName(func(name string, dirs []string) parser.Result {
		title, n, ok := strings.Cut(strings.TrimSuffix(name, filepath.Ext(name)), "-")
		if !ok {
			return parser.Result{}
		}
		number, _ := strconv.ParseFloat(strings.TrimSuffix(n, "v2"), 64)
		return parser.Result{Title: title, Confidence: parser.MinConfidence, Episodes: []float64{number}}
	})}
	root := func(names ...string) domain.LibraryRoot {
		r, err := s.AddRoot(ctx, t.TempDir(), time.Now())
		check(t, err)
		for _, n := range names {
			put(t, r, n+".mkv", n)
		}
		scan(t, sc, r)
		return r
	}
	home := root("half-1", "earlier-1", "earlier-2", "new-1", "new-2", "newer-1", "newer-2", "version-1", "version-2", "version-2v2", "lost-1", "lost-2", "fresh-1", "done-1", "clip")
	disk := root("away-1", "away-2", "both-1")
	arrive := func(name string, at int64) {
		t.Helper()
		_, err := s.db.ExecContext(ctx, "UPDATE assets SET created_at=? WHERE original_name=?", time.Unix(at, 0).UnixMilli(), name+".mkv")
		check(t, err)
	}
	ids := func(name string) (domain.AssetID, *domain.EpisodeID) {
		t.Helper()
		var a domain.AssetID
		var e domain.EpisodeID
		check(t, s.db.QueryRowContext(ctx, "SELECT a.id, l.episode_id FROM assets a JOIN episode_assets l ON l.asset_id=a.id WHERE a.original_name=?", name+".mkv").Scan(&a, &e))
		return a, &e
	}
	for _, n := range []string{"half-1", "earlier-1", "earlier-2", "new-1", "newer-1", "version-1", "version-2", "lost-1", "lost-2", "fresh-1", "done-1", "away-1", "away-2", "both-1"} {
		arrive(n, 10)
	}
	arrive("new-2", 1000)
	arrive("newer-2", 2000)
	arrive("version-2v2", 3000)
	for i, n := range []string{"half-1", "earlier-1", "new-1", "newer-1", "version-1", "lost-1", "done-1", "away-1"} {
		a, e := ids(n)
		checkpoint(t, s, a, e, int64(100+i), n != "half-1")
	}
	check(t, os.Remove(filepath.Join(home.Path, "lost-1.mkv")))
	check(t, os.Remove(filepath.Join(home.Path, "lost-2.mkv")))
	scan(t, sc, home)
	check(t, os.RemoveAll(disk.Path))
	_, err := sc.Scan(ctx, disk.ID, nil) // which reports the disk
	check(t, err)

	names := func(items []domain.ContinueItem) (out []string) {
		for _, v := range items {
			out = append(out, v.Series.Title+"-"+strconv.FormatFloat(*v.Episode.Number, 'f', -1, 64))
		}
		return out
	}
	items, err := s.UpNext(ctx, 0)
	check(t, err)
	// Files deleted for good are not waited for, and another version of an
	// episode is nothing new.
	want := []string{"version-2", "earlier-2", "half-1", "newer-2", "new-2", "away-2"}
	if got := names(items); !slices.Equal(got, want) {
		t.Fatalf("up next %q, want %q", got, want)
	}
	for i, v := range items {
		if v.New() != (i == 3 || i == 4) || v.Away() != (i == 5) {
			t.Errorf("%s: new %v, away %v", want[i], v.New(), v.Away())
		}
	}
	if got := items[3].Arrived; !got.Equal(time.Unix(2000, 0)) {
		t.Error("arrived", got)
	}
	items, err = s.UpNext(ctx, 2)
	check(t, err)
	if len(items) != 2 {
		t.Error("limit", len(items))
	}
	// Continue stays by the last watching and leaves out what cannot be played.
	items, err = s.Continue(ctx, 0)
	check(t, err)
	if got := names(items); !slices.Equal(got, []string{"version-2", "newer-2", "new-2", "earlier-2", "half-1"}) {
		t.Errorf("continue %q", got)
	}
}
