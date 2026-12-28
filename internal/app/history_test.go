package app_test

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/parser"
	"utsuri/internal/store/sqlite"
)

// Days of the user do not begin at midnight UTC.
var tokyo = time.FixedZone("JST", 9*3600)

func historyFixture(t *testing.T) (*app.App, func(day, hour int) domain.HistoryID) {
	t.Helper()
	ctx := t.Context()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "test.db"), sqlite.Options{Key: parser.MatchKey})
	check(t, err)
	t.Cleanup(func() { check(t, db.Close()) })
	a := app.New(app.Deps{Catalog: db, Store: db, Clock: func() time.Time { return time.Date(2026, 5, 31, 12, 0, 0, 0, tokyo) }})
	root, err := a.AddRoot(ctx, t.TempDir())
	check(t, err)
	check(t, db.SaveFiles(ctx, root.ID, []library.File{{Source: domain.MediaSource{RelPath: "a.mkv", Size: 1}, Hash: "a"}}))
	pending, err := a.Pending(ctx)
	check(t, err)
	return a, func(day, hour int) domain.HistoryID {
		t.Helper()
		at := time.Date(2026, 5, day, hour, 0, 0, 0, tokyo)
		id, err := db.StartHistory(ctx, domain.WatchHistory{AssetID: pending[0].Asset.ID, StartedAt: at, EndedAt: &at, Reason: domain.EndStopped})
		check(t, err)
		return id
	}
}

func startsOf(list []domain.Play) (out []string) {
	for _, v := range list {
		out = append(out, v.History.StartedAt.In(tokyo).Format("02-15"))
	}
	return out
}

func TestHistoryPartsAreWholeDays(t *testing.T) {
	a, add := historyFixture(t)
	for day := 1; day <= 4; day++ {
		for _, hour := range []int{1, 8, 23} { // both sides of midnight UTC
			add(day, hour)
		}
	}
	part, err := a.HistoryBefore(t.Context(), time.Time{}, 3)
	check(t, err)
	if got := fmt.Sprint(startsOf(part.Plays)); got != "[04-23 04-08 04-01]" || !part.Since.Equal(time.Date(2026, 5, 4, 0, 0, 0, 0, tokyo)) {
		t.Fatalf("a part that ends with a day: %s since %v", got, part.Since)
	}
	part, err = a.HistoryBefore(t.Context(), part.Since, 4)
	check(t, err)
	if got := fmt.Sprint(startsOf(part.Plays)); got != "[03-23 03-08 03-01 02-23 02-08 02-01]" || !part.Since.Equal(time.Date(2026, 5, 2, 0, 0, 0, 0, tokyo)) {
		t.Fatalf("a part that would end within a day: %s since %v", got, part.Since)
	}
	part, err = a.HistoryBefore(t.Context(), part.Since, 2)
	check(t, err)
	if got := fmt.Sprint(startsOf(part.Plays)); got != "[01-23 01-08 01-01]" || !part.Since.IsZero() {
		t.Fatalf("the last part: %s since %v", got, part.Since)
	}
}

// Counting rows would skip one for each deleted meanwhile, and repeat one for
// each added.
func TestHistoryReadsOnWhileItChanges(t *testing.T) {
	a, add := historyFixture(t)
	ids := map[int]domain.HistoryID{}
	for day := 1; day <= 9; day++ {
		ids[day] = add(day, 12)
	}
	first, err := a.HistoryBefore(t.Context(), time.Time{}, 3)
	check(t, err)
	add(10, 9)
	add(10, 10)
	_, err = a.DeleteHistory(t.Context(), []domain.HistoryID{ids[7], ids[8]})
	check(t, err)
	next, err := a.HistoryBefore(t.Context(), first.Since, 3)
	check(t, err)
	if got := fmt.Sprint(startsOf(first.Plays), startsOf(next.Plays)); got != "[09-12 08-12 07-12] [06-12 05-12 04-12]" {
		t.Fatal(got)
	}
	again, err := a.HistorySince(t.Context(), next.Since)
	check(t, err)
	if got := fmt.Sprint(startsOf(again.Plays)); got != "[10-10 10-09 09-12 06-12 05-12 04-12]" || !again.Since.Equal(next.Since) {
		t.Fatalf("read again: %s since %v", got, again.Since)
	}
	// Nothing is left below once it is deleted.
	_, err = a.DeleteHistory(t.Context(), []domain.HistoryID{ids[1], ids[2], ids[3]})
	check(t, err)
	again, err = a.HistorySince(t.Context(), next.Since)
	check(t, err)
	if len(again.Plays) != 6 || !again.Since.IsZero() {
		t.Fatalf("%d plays since %v", len(again.Plays), again.Since)
	}
}
