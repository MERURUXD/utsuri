package sqlite

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/parser"
)

func TestMessyLibrary(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"), Options{Key: parser.MatchKey})
	check(t, err)
	defer s.Close()
	r, err := s.AddRoot(ctx, t.TempDir(), time.Now())
	check(t, err)
	sc := &library.Scanner{Store: s, Parse: parser.ParseFolder}
	const loose = "[Group] Moon Lake 10 [1080p].mkv"
	const fansub = "[Hikari] Silver Sky - 03 [1080p].mkv"
	for _, path := range []string{
		"Silver Sky/" + fansub, "Silver Sky/Silver Sky S01E03.mkv",
		"Silver Sky/[Hikari] Silver Sky - 04 [720p].mkv", "Silver Sky/Specials/01.mkv",
		"Orbit (1998)/Orbit (1998) - 01.mkv", "Orbit (2024)/Orbit (2024) - 01.mkv",
		"IMG_1234.mov", "Summer picnic.mp4", loose,
	} {
		put(t, r, path, filepath.Base(path))
	}
	put(t, r, "Silver Sky/Z-backup/"+fansub, fansub)
	verify := func(want, unknown []string) {
		t.Helper()
		cards, err := s.Series(ctx, domain.SeriesQuery{})
		check(t, err)
		var got []string
		for _, card := range cards {
			eps, err := s.Episodes(ctx, card.Series.ID)
			check(t, err)
			if len(eps) == 0 || len(eps) != card.Episodes {
				t.Fatal(card)
			}
			for _, v := range eps {
				e := v.Episode
				season := "-"
				if v.Season != nil {
					season = fmt.Sprint(*v.Season.Number)
				}
				sources := 0
				for _, a := range v.Assets {
					if a.Asset.Match != domain.MatchAuto {
						t.Fatal(a)
					}
					sources += len(a.Sources)
				}
				got = append(got, fmt.Sprintf("%s/%d S%s %s %g (%d versions, %d sources)", card.Series.Title, card.Series.Year, season, e.Kind, *e.Number, len(v.Assets), sources))
			}
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("episodes %v, want %v", got, want)
		}
		pending, err := s.Pending(ctx)
		check(t, err)
		var names []string
		for _, a := range pending {
			names = append(names, a.Asset.OriginalName)
		}
		slices.Sort(names)
		slices.Sort(unknown)
		if !slices.Equal(names, unknown) {
			t.Fatalf("pending %v, want %v", names, unknown)
		}
	}
	want := []string{
		"Silver Sky/0 S1 regular 3 (2 versions, 3 sources)",
		"Silver Sky/0 S- regular 4 (1 versions, 1 sources)",
		"Silver Sky/0 S- special 1 (1 versions, 1 sources)",
		"Orbit/1998 S- regular 1 (1 versions, 1 sources)",
		"Orbit/2024 S- regular 1 (1 versions, 1 sources)",
	}
	personal := []string{"IMG_1234.mov", "Summer picnic.mp4"}
	scan(t, sc, r)
	verify(want, append(personal, loose))
	path := filepath.Join(r.Path, loose)
	before := asset(t, s, path)
	put(t, r, "[Group] Moon Lake 11 [1080p].mkv", "new sibling")
	scan(t, sc, r)
	verify(append(want, "Moon Lake/0 S- regular 10 (1 versions, 1 sources)", "Moon Lake/0 S- regular 11 (1 versions, 1 sources)"), personal)
	after := asset(t, s, path)
	if after.Asset.ID != before.Asset.ID || after.Asset.Match != domain.MatchAuto || after.Asset.Confidence < parser.MinConfidence {
		t.Fatal(after)
	}
}

func TestRootValidation(t *testing.T) {
	ctx := t.Context()
	s, r, sc := fixture(t)
	file := put(t, r, "file.txt", "data")
	for path, code := range map[string]domain.Code{file: domain.CodeInvalidArgument, filepath.Join(r.Path, "missing"): domain.CodeNotFound} {
		if _, err := s.AddRoot(ctx, path, time.Now()); domain.CodeOf(err) != code {
			t.Fatal(path, err)
		}
	}
	check(t, os.RemoveAll(r.Path))
	report, err := sc.Scan(ctx, r.ID, nil)
	check(t, err)
	again, err := s.AddRoot(ctx, r.Path, time.Now())
	check(t, err)
	roots, err := s.Roots(ctx)
	check(t, err)
	if !report.Offline || again.Online || again.ID != r.ID || len(roots) != 1 || !again.AddedAt.Equal(r.AddedAt) {
		t.Fatal(again, roots)
	}
}

func TestSeasonTolerance(t *testing.T) {
	for _, tc := range []struct {
		name               string
		kind               domain.EpisodeKind
		later, firstSeason bool
		want               int
	}{
		{"plain first", domain.EpisodeRegular, false, false, 1},
		{"season first", domain.EpisodeRegular, false, true, 1},
		{"second season", domain.EpisodeRegular, true, false, 3},
		{"second season reverse", domain.EpisodeRegular, true, true, 3},
		{"special", domain.EpisodeSpecial, false, false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, r, sc := fixture(t)
			ctx := t.Context()
			sc.Parse = byName(func(name string, _ []string) parser.Result {
				p := parser.Result{Title: "Sky", Episodes: []float64{3}, Kind: tc.kind, Confidence: 1}
				if name == "0.mkv" {
					n := 2
					p.Season = &n
				} else if (name == "1.mkv") == tc.firstSeason {
					n := 1
					p.Season = &n
				}
				return p
			})
			if tc.later {
				put(t, r, "0.mkv", "zero")
			}
			put(t, r, "1.mkv", "one")
			put(t, r, "2.mkv", "two")
			scan(t, sc, r)
			cards, err := s.Series(ctx, domain.SeriesQuery{})
			check(t, err)
			if len(cards) != 1 || cards[0].Episodes != tc.want {
				t.Fatal(cards)
			}
			if tc.want == 1 {
				e := cards[0].Next
				if (e.SeasonID != nil) != tc.firstSeason {
					t.Fatal(e)
				}
				var season *int
				if !tc.firstSeason {
					n := 1
					season = &n
				}
				id, err := s.EnsureEpisode(ctx, domain.Episode{SeriesID: e.SeriesID, Kind: e.Kind, Number: e.Number}, season)
				check(t, err)
				if id == e.ID {
					t.Fatal("manual slots collapsed")
				}
			}
		})
	}
}

func TestRemakeCandidates(t *testing.T) {
	ctx := t.Context()
	s, r, sc := fixture(t)
	years := map[string]int{"1.mkv": 1990, "2.mkv": 2020, "3.mkv": 1990, "4.mkv": 0}
	sc.Parse = byName(func(name string, _ []string) parser.Result {
		return parser.Result{Title: "Blue", Year: years[name], Confidence: 1, Episodes: []float64{float64(name[0] - '0')}}
	})
	for name := range years {
		put(t, r, name, name)
	}
	scan(t, sc, r)
	cards, err := s.Series(ctx, domain.SeriesQuery{Sort: domain.SortYear})
	check(t, err)
	if len(cards) != 2 || cards[0].Series.Year != 2020 || cards[0].Episodes != 1 || cards[1].Series.Year != 1990 || cards[1].Episodes != 2 {
		t.Fatal(cards)
	}
	pending, err := s.Pending(ctx)
	check(t, err)
	if len(pending) != 1 || pending[0].Asset.OriginalName != "4.mkv" {
		t.Fatal(pending)
	}
	unknown, err := s.CreateSeries(ctx, "Blue", domain.SeriesTV)
	check(t, err)
	years["5.mkv"] = 2020
	years["6.mkv"] = 2025
	put(t, r, "5.mkv", "five")
	put(t, r, "6.mkv", "six")
	scan(t, sc, r)
	card, err := s.SeriesByID(ctx, unknown)
	check(t, err)
	if card.Series.Year != 0 || card.Episodes != 1 || *card.Next.Number != 6 {
		t.Fatal(card)
	}
	exact, err := s.SeriesByID(ctx, cards[0].Series.ID)
	check(t, err)
	if exact.Episodes != 2 {
		t.Fatal(exact)
	}
}

func TestRescanProtectsExistingMatches(t *testing.T) {
	s, r, sc := fixture(t)
	ctx := t.Context()
	auto := put(t, r, "1.mkv", "auto")
	manual := put(t, r, "unknown.mkv", "pending")
	scan(t, sc, r)
	original := asset(t, s, auto)
	eps, err := s.EpisodesOfAsset(ctx, original.Asset.ID)
	check(t, err)
	if len(eps) != 1 {
		t.Fatal(eps)
	}
	// Simulate a correction after BeginScan took its snapshot.
	sc.Parse = func(names, dirs []string) []parser.Result {
		if len(names) != 2 {
			t.Fatal(names)
		}
		check(t, s.AssignAsset(ctx, asset(t, s, manual).Asset.ID, []domain.EpisodeID{eps[0].ID}))
		p := parser.Result{Title: "Different", Confidence: 1, Episodes: []float64{9}}
		return []parser.Result{p, p}
	}
	scan(t, sc, r)
	for path, want := range map[string]domain.MatchState{auto: domain.MatchAuto, manual: domain.MatchManual} {
		a := asset(t, s, path)
		linked, err := s.EpisodesOfAsset(ctx, a.Asset.ID)
		check(t, err)
		if a.Asset.Match != want || len(linked) != 1 || linked[0].ID != eps[0].ID {
			t.Fatal(a, linked)
		}
	}
	cards, err := s.Series(ctx, domain.SeriesQuery{})
	check(t, err)
	if len(cards) != 1 || cards[0].Episodes != 1 {
		t.Fatal(cards)
	}
}

func TestLaterSeasonYearIsNotARemake(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"), Options{Key: parser.MatchKey})
	check(t, err)
	defer s.Close()
	r, err := s.AddRoot(ctx, t.TempDir(), time.Now())
	check(t, err)
	for _, path := range []string{"Orbit (2019)/Orbit (2019) - 01.mkv", "Orbit S2 (2023)/Orbit S2 (2023) - 01.mkv"} {
		put(t, r, path, path)
	}
	_, err = (&library.Scanner{Store: s, Parse: parser.ParseFolder}).Scan(ctx, r.ID, nil)
	check(t, err)
	cards, err := s.Series(ctx, domain.SeriesQuery{})
	check(t, err)
	if len(cards) != 1 || cards[0].Series.Year != 2019 || cards[0].Episodes != 2 {
		t.Fatalf("%+v", cards)
	}
}

func TestUndatedSeriesAndRemake(t *testing.T) {
	ctx := t.Context()
	s, r, _ := fixture(t)
	for _, name := range []string{"Orbit - 01.mkv", "Orbit (1998) - 01.mkv", "Orbit (2024) - 01.mkv"} {
		put(t, r, name, name)
		_, err := (&library.Scanner{Store: s, Parse: parser.ParseFolder}).Scan(ctx, r.ID, nil)
		check(t, err)
	}
	cards, err := s.Series(ctx, domain.SeriesQuery{Sort: domain.SortYear})
	check(t, err)
	if len(cards) != 2 || cards[0].Series.Year != 2024 || cards[1].Series.Year != 1998 {
		t.Fatalf("%+v", cards)
	}
}

func TestMergeKeepsManualDetails(t *testing.T) {
	ctx := t.Context()
	s, r, sc := fixture(t)
	put(t, r, "1.mkv", "one")
	scan(t, sc, r)
	cards, err := s.Series(ctx, domain.SeriesQuery{})
	check(t, err)
	other, err := s.CreateSeries(ctx, "Other", domain.SeriesTV)
	check(t, err)
	one, absolute := 1.0, 13.0
	from, err := s.EnsureEpisode(ctx, domain.Episode{SeriesID: other, Number: &one, Absolute: &absolute, Title: "手写标题", AirDate: "2024-01-01", Origin: domain.OriginManual}, nil)
	check(t, err)
	into := cards[0].Next.ID
	check(t, s.SetWatched(ctx, from, true, time.Now()))
	check(t, s.SetWatched(ctx, into, true, time.Now()))
	check(t, s.MergeSeries(ctx, cards[0].Series.ID, other))
	v, err := s.EpisodeByID(ctx, into)
	check(t, err)
	e := v.Episode
	if e.Title != "手写标题" || e.AirDate != "2024-01-01" || e.Absolute == nil || *e.Absolute != 13 || e.Origin != domain.OriginManual || v.Watch.Count != 2 {
		t.Fatalf("%+v %+v", e, v.Watch)
	}
}
