package sqlite

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/parser"
)

func TestContinueAndCheckpoint(t *testing.T) {
	ctx := t.Context()
	s, r, sc := fixture(t)
	for _, n := range []string{"1", "2", "3", "4", "pending"} {
		put(t, r, n+".mkv", n)
	}
	scan(t, sc, r)
	cards, err := s.Series(ctx, domain.SeriesQuery{})
	check(t, err)
	id := cards[0].Series.ID
	eps, err := s.Episodes(ctx, id)
	check(t, err)
	if len(eps) != 4 || cards[0].Next.ID != eps[0].Episode.ID {
		t.Fatal(cards)
	}
	p, err := s.Pending(ctx)
	check(t, err)
	checkpoint(t, s, p[0].Asset.ID, nil, 12, false)
	e := eps[1]
	aid := e.Assets[0].Asset.ID
	c := checkpoint(t, s, aid, &e.Episode.ID, 10, false)
	items, err := s.Continue(ctx, 0)
	check(t, err)
	if len(items) != 2 || items[0].Series != nil || items[1].Resume != 20*time.Second || items[1].Episode.ID != e.Episode.ID {
		t.Fatal(items)
	}
	cards, err = s.Series(ctx, domain.SeriesQuery{Filter: domain.FilterWatching})
	check(t, err)
	if len(cards) != 1 {
		t.Fatal(cards)
	}
	_, err = s.db.ExecContext(ctx, "CREATE TRIGGER refuse BEFORE INSERT ON episode_watch BEGIN SELECT RAISE(ABORT,'refused'); END")
	check(t, err)
	c.Completed = true
	c.History.Played = 9 * time.Second
	c.Progress.Position = 5 * time.Second
	if err = s.SaveCheckpoint(ctx, c); err == nil {
		t.Fatal("expected failure")
	}
	_, err = s.db.ExecContext(ctx, "DROP TRIGGER refuse")
	check(t, err)
	progress, err := s.Progress(ctx, aid)
	check(t, err)
	if progress.Position != 20*time.Second || progress.Coverage[0].End != time.Second {
		t.Fatal(progress)
	}
	n, err := s.RecoverHistory(ctx)
	check(t, err)
	if n != 2 {
		t.Fatal(n)
	}
	history, err := s.History(ctx, 1, 1)
	check(t, err)
	if len(history) != 1 || history[0].History.Reason != domain.EndInterrupted || history[0].History.Played != time.Second || history[0].Series.ID != id {
		t.Fatal(history)
	}
	checkpoint(t, s, aid, &e.Episode.ID, 20, true)
	card, err := s.SeriesByID(ctx, id)
	check(t, err)
	if card.Watched != 1 || card.Next.ID != eps[2].Episode.ID {
		t.Fatal(card)
	}
	check(t, os.Remove(filepath.Join(r.Path, "3.mkv")))
	scan(t, sc, r)
	items, err = s.Continue(ctx, 1)
	check(t, err)
	if len(items) != 1 || items[0].Resume != 0 || items[0].Episode.ID != eps[3].Episode.ID {
		t.Fatal(items)
	}
	check(t, s.SetWatched(ctx, eps[3].Episode.ID, true, time.Unix(25, 0)))
	card, err = s.SeriesByID(ctx, id)
	check(t, err)
	if card.Next.ID != eps[0].Episode.ID {
		t.Fatal(card)
	}
	check(t, s.SetWatched(ctx, e.Episode.ID, false, time.Now()))
	progress, err = s.Progress(ctx, aid)
	check(t, err)
	if progress != nil {
		t.Fatal(progress)
	}
	check(t, s.ClearHistory(ctx))
	history, err = s.History(ctx, 0, 0)
	check(t, err)
	if len(history) != 0 {
		t.Fatal(history)
	}
}

func TestSharedAndVersions(t *testing.T) {
	ctx := t.Context()
	s, r, sc := fixture(t)
	sc.Parse = byName(func(n string, _ []string) parser.Result {
		p := parser.Result{Title: "A", Confidence: 1, Episodes: []float64{1, 2}, Release: domain.Release{Resolution: "720p"}}
		switch n {
		case "2.mkv":
			p.Release.Resolution = "1080p"
		case "3.mkv":
			p.Release.Resolution = "1080p"
			p.Release.Version = 2
		case "4.mkv":
			p.Kind = domain.EpisodeOpening
			p.Episodes = []float64{1}
		}
		return p
	})
	for _, n := range []string{"1.mkv", "2.mkv", "3.mkv", "4.mkv"} {
		put(t, r, n, n)
	}
	scan(t, sc, r)
	cards, err := s.Series(ctx, domain.SeriesQuery{})
	check(t, err)
	eps, err := s.Episodes(ctx, cards[0].Series.ID)
	check(t, err)
	if len(eps) != 3 || cards[0].Episodes != 2 || eps[0].Assets[0].Asset.OriginalName != "3.mkv" || !eps[2].Episode.Kind.Extra() {
		t.Fatal(eps)
	}
	a := eps[0].Assets[2].Asset.ID
	first, second := eps[0].Episode.ID, eps[1].Episode.ID
	checkpoint(t, s, a, &first, 10, false)
	check(t, s.SetWatched(ctx, first, true, time.Unix(11, 0)))
	p, err := s.Progress(ctx, a)
	check(t, err)
	if p.Completed {
		t.Fatal("shared progress completed")
	}
	v, err := s.EpisodeByID(ctx, first)
	check(t, err)
	if v.Assets[0].Asset.ID != a {
		t.Fatal(v)
	}
	check(t, s.SetWatched(ctx, second, true, time.Unix(12, 0)))
	p, err = s.Progress(ctx, a)
	check(t, err)
	if !p.Completed {
		t.Fatal(p)
	}
	card, err := s.SeriesByID(ctx, cards[0].Series.ID)
	check(t, err)
	if card.Next != nil || card.Watched != 2 {
		t.Fatal(card)
	}
	check(t, s.SetWatched(ctx, first, false, time.Now()))
	p, err = s.Progress(ctx, a)
	check(t, err)
	if p == nil {
		t.Fatal("shared progress cleared")
	}
	check(t, os.Remove(filepath.Join(r.Path, "1.mkv")))
	scan(t, sc, r)
	v, err = s.EpisodeByID(ctx, first)
	check(t, err)
	if v.Assets[2].Asset.ID != a {
		t.Fatal(v)
	}
}

func TestCorrections(t *testing.T) {
	ctx := t.Context()
	s, r, sc := fixture(t)
	sc.Parse = byName(func(name string, _ []string) parser.Result {
		n := 1
		return parser.Result{Title: name[:1], Confidence: 1, Season: &n, Episodes: []float64{float64(name[1] - '0')}}
	})
	for _, n := range []string{"A1", "B1", "B2", "C1"} {
		put(t, r, n+".mkv", n)
	}
	scan(t, sc, r)
	cards, err := s.Series(ctx, domain.SeriesQuery{})
	check(t, err)
	a, b, c := cards[0], cards[1], cards[2]
	src, err := s.EpisodeByID(ctx, b.Next.ID)
	check(t, err)
	for i := range 2 {
		checkpoint(t, s, src.Assets[0].Asset.ID, &src.Episode.ID, int64(i+1), true)
	}
	for _, x := range []domain.ExternalID{
		{Entity: domain.EntitySeries, EntityID: int64(a.Series.ID), Provider: "p", Value: "winner"},
		{Entity: domain.EntitySeries, EntityID: int64(b.Series.ID), Provider: "p", Value: "loser"},
		{Entity: domain.EntityEpisode, EntityID: int64(src.Episode.ID), Provider: "e", Value: "kept"},
		{Entity: domain.EntitySeason, EntityID: int64(src.Season.ID), Provider: "season", Value: "kept"},
	} {
		check(t, s.SetExternalID(ctx, x))
	}
	check(t, s.RenameSeries(ctx, a.Series.ID, "New %_ Title"))
	check(t, s.MergeSeries(ctx, a.Series.ID, b.Series.ID))
	cv, err := s.EpisodeByID(ctx, c.Next.ID)
	check(t, err)
	aid := cv.Assets[0].Asset.ID
	check(t, s.AssignAsset(ctx, aid, []domain.EpisodeID{a.Next.ID}))
	if _, err = s.SeriesByID(ctx, c.Series.ID); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatal(err)
	}
	put(t, r, "A3.mkv", "A3")
	put(t, r, "B4.mkv", "B4")
	check(t, os.Rename(filepath.Join(r.Path, "C1.mkv"), filepath.Join(r.Path, "D1.mkv")))
	scan(t, sc, r)
	cards, err = s.Series(ctx, domain.SeriesQuery{})
	check(t, err)
	if len(cards) != 1 || cards[0].Episodes != 4 || cards[0].Series.Origin != domain.OriginManual || !slices.Contains(cards[0].Series.Aliases, "A") || !slices.Contains(cards[0].Series.Aliases, "B") {
		t.Fatal(cards)
	}
	v, err := s.EpisodeByID(ctx, a.Next.ID)
	check(t, err)
	if len(v.Assets) != 3 || !v.Watch.Watched || v.Watch.Count != 2 {
		t.Fatal(v)
	}
	moved, err := s.AssetByID(ctx, aid)
	check(t, err)
	if moved.Asset.Match != domain.MatchManual {
		t.Fatal(moved)
	}
	for k, id := range map[domain.EntityKind]int64{domain.EntitySeries: int64(a.Series.ID), domain.EntityEpisode: int64(a.Next.ID), domain.EntitySeason: int64(v.Season.ID)} {
		ids, err := s.ExternalIDs(ctx, k, id)
		check(t, err)
		if len(ids) != 1 || ids[0].Value == "loser" {
			t.Fatal(ids)
		}
	}
	history, err := s.History(ctx, 0, 0)
	check(t, err)
	if len(history) != 2 || history[0].Episode.ID != a.Next.ID {
		t.Fatal(history)
	}
	_, err = s.db.Exec("UPDATE series SET original_title='Original Name'")
	check(t, err)
	for text, n := range map[string]int{"%_": 1, "B": 1, "original-name": 1, "%x": 0, "new%_title": 1} {
		list, err := s.Series(ctx, domain.SeriesQuery{Text: text})
		check(t, err)
		if len(list) != n {
			t.Fatal(text, list)
		}
	}
}

func TestManualAndPrefs(t *testing.T) {
	ctx := t.Context()
	s, r, sc := fixture(t)
	again, err := s.AddRoot(ctx, r.Path, time.Now())
	check(t, err)
	if again.ID != r.ID {
		t.Fatal(again)
	}
	p := put(t, r, "1.mkv", "one")
	scan(t, sc, r)
	id := asset(t, s, p).Asset.ID
	prefs, err := s.Prefs(ctx, id)
	check(t, err)
	if prefs != (domain.AssetPrefs{}) {
		t.Fatal(prefs)
	}
	prefs = domain.AssetPrefs{AssetID: id, AudioLang: "ja", SubtitleDelay: -300 * time.Millisecond, SubtitleOff: true}
	check(t, s.SavePrefs(ctx, prefs))
	got, err := s.Prefs(ctx, id)
	check(t, err)
	if got != prefs {
		t.Fatal(got)
	}
	series, err := s.CreateSeries(ctx, "Manual", domain.SeriesOVA)
	check(t, err)
	num := 12.5
	season := 2
	e := domain.Episode{Number: &num, SeriesID: series, Title: "Half"}
	eid, err := s.EnsureEpisode(ctx, e, &season)
	check(t, err)
	same, err := s.EnsureEpisode(ctx, e, &season)
	check(t, err)
	if eid != same {
		t.Fatal(same)
	}
	check(t, s.SetFavorite(ctx, series, true))
	if err = s.AssignAsset(ctx, id, []domain.EpisodeID{eid, 9999}); err == nil {
		t.Fatal("invalid assignment accepted")
	}
	if asset(t, s, p).Asset.Match != domain.MatchAuto {
		t.Fatal("assignment did not roll back")
	}
	check(t, s.AssignAsset(ctx, id, []domain.EpisodeID{eid}))
	cards, err := s.Series(ctx, domain.SeriesQuery{Filter: domain.FilterFavorite})
	check(t, err)
	if len(cards) != 1 || cards[0].Next.ID != eid || cards[0].Next.Origin != domain.OriginManual {
		t.Fatal(cards)
	}
	check(t, s.RemoveRoot(ctx, r.ID))
	if _, err = os.Stat(p); err != nil {
		t.Fatal(err)
	}
	a, err := s.AssetByID(ctx, id)
	check(t, err)
	if a.Path != "" || len(a.Sources) != 0 {
		t.Fatal(a)
	}
}

// History can be cleared, and the asset reassigned, while it is playing.
func TestCheckpointAfterEdits(t *testing.T) {
	s, r, sc := fixture(t)
	ctx := t.Context()
	for _, n := range []string{"1.mkv", "2.mkv"} {
		put(t, r, n, n)
	}
	scan(t, sc, r)
	cards, err := s.Series(ctx, domain.SeriesQuery{})
	check(t, err)
	eps, err := s.Episodes(ctx, cards[0].Series.ID)
	check(t, err)
	asset, a, b := eps[0].Assets[0].Asset.ID, eps[0].Episode.ID, eps[1].Episode.ID
	c := checkpoint(t, s, asset, &a, 10, false)
	check(t, s.ClearHistory(ctx))
	check(t, s.AssignAsset(ctx, asset, []domain.EpisodeID{b}))
	c.Completed = true
	c.Progress.Completed = true
	check(t, s.SaveCheckpoint(ctx, c))
	if v, err := s.EpisodeByID(ctx, b); err != nil || !v.Watch.Watched {
		t.Fatal(v, err)
	}
	if v, err := s.EpisodeByID(ctx, a); err == nil && v.Watch.Watched {
		t.Fatal("old assignment marked watched")
	}
	if h, err := s.History(ctx, 0, 0); err != nil || len(h) != 0 {
		t.Fatal("cleared history came back", h, err)
	}
}
