package sqlite

import (
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/parser"
)

func TestMetadataMigrationFromTwo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	check(t, err)
	for _, name := range []string{"0001_init.sql", "0002_danmaku.sql"} {
		script, err := migrations.ReadFile("migrations/" + name)
		check(t, err)
		_, err = db.Exec(string(script))
		check(t, err)
	}
	_, err = db.Exec(`INSERT INTO series(id,title,match_key,created_at,updated_at) VALUES(5,'Sky','sky',0,0); PRAGMA user_version=2`)
	check(t, err)
	check(t, db.Close())
	s := openDB(t, path)
	ctx := t.Context()
	m, err := s.Metadata(ctx, 5)
	check(t, err)
	if m.SeriesID != 0 {
		t.Fatal(m)
	}
	m = domain.Metadata{SeriesID: 5, Subject: domain.Subject{ID: 2, Title: "空"}, Origin: domain.OriginAuto, CheckedAt: time.Unix(10, 0)}
	_, err = s.SaveMetadata(ctx, m, "", nil)
	check(t, err)
	card, err := s.SeriesByID(ctx, 5)
	check(t, err)
	if card.Series.Title != "空" || !slices.Contains(card.Series.Aliases, "Sky") {
		t.Fatal(card)
	}
	_, err = s.db.Exec("DELETE FROM series WHERE id=5")
	check(t, err)
	ids, err := s.SeriesOfSubjects(ctx, []int{2})
	check(t, err)
	if len(ids) != 0 {
		t.Fatal(ids)
	}
}

func TestMetadataRescanAndRelink(t *testing.T) {
	s, r, scanner := fixture(t)
	scanner.Parse = parser.ParseFolder
	ctx := t.Context()
	put(t, r, "Silver Sky/Silver Sky - 01.mkv", "first")
	scan(t, scanner, r)
	series := func() domain.Series {
		cards, err := s.Series(ctx, domain.SeriesQuery{})
		check(t, err)
		if len(cards) != 1 {
			t.Fatalf("duplicate or missing series: %+v", cards)
		}
		return cards[0].Series
	}
	before := series()
	m := domain.Metadata{SeriesID: before.ID, Origin: domain.OriginAuto, CheckedAt: time.Now(), Subject: domain.Subject{ID: 2, Title: "银空", Original: "銀空", AirDate: "2024-01-02", Kind: domain.SeriesMovie}, Episodes: []domain.SubjectEpisode{{Title: "First"}}}
	_, err := s.SaveMetadata(ctx, m, "cache", nil)
	check(t, err)
	put(t, r, "Silver Sky/Silver Sky - 02.mkv", "second")
	scan(t, scanner, r)
	v := series()
	if v.ID != before.ID || v.Title != "银空" || v.Origin != domain.OriginAuto || v.Year != 2024 || v.OriginalTitle != "銀空" || v.CoverPath != "cache" || v.Kind != before.Kind || !slices.Contains(v.Aliases, before.Title) {
		t.Fatal(v)
	}
	eps, err := s.Episodes(ctx, v.ID)
	check(t, err)
	if len(eps) != 2 || eps[0].Episode.Title == "First" {
		t.Fatal(eps)
	}
	_, err = s.db.Exec("UPDATE series SET cover_path='local',year=1990")
	check(t, err)
	m.Subject = domain.Subject{ID: 3, Title: "新名"}
	m.Origin = domain.OriginManual
	_, err = s.SaveMetadata(ctx, m, "cache2", nil)
	check(t, err)
	v = series()
	if v.Title != "新名" || v.AirDate != "" || v.OriginalTitle != "" || v.Year != 1990 || v.CoverPath != "local" {
		t.Fatal(v)
	}
	_, err = s.SaveMetadata(ctx, domain.Metadata{SeriesID: v.ID, Origin: domain.OriginManual}, "", nil)
	check(t, err)
	v = series()
	if v.Title != before.Title || !slices.Equal(v.Aliases, before.Aliases) || v.Year != 1990 || v.CoverPath != "local" {
		t.Fatal(v)
	}
}

func TestMetadataManualAndMerge(t *testing.T) {
	ctx := t.Context()
	s := openDB(t, ":memory:")
	create := func(name string) domain.SeriesID {
		id, err := s.CreateSeries(ctx, name, domain.SeriesUnknown)
		check(t, err)
		_, err = s.db.Exec("UPDATE series SET origin='auto' WHERE id=?", id)
		check(t, err)
		return id
	}
	into, from := create("Target"), create("Source")
	save := func(id domain.SeriesID, sub int, origin domain.Origin) bool {
		m := domain.Metadata{SeriesID: id, Origin: origin, CheckedAt: time.Now()}
		if sub != 0 {
			m.Subject = domain.Subject{ID: sub, Title: "译名", Original: "Original", Kind: domain.SeriesOVA, AirDate: "2026-01-01"}
		}
		ok, err := s.SaveMetadata(ctx, m, "download", nil)
		check(t, err)
		return ok
	}
	save(into, 0, domain.OriginAuto)
	save(from, 1, domain.OriginManual)
	if save(from, 2, domain.OriginAuto) {
		t.Fatal("manual replaced")
	}
	check(t, s.MergeSeries(ctx, into, from))
	card, err := s.SeriesByID(ctx, into)
	check(t, err)
	v := card.Series
	if v.Kind != domain.SeriesOVA || v.Year != 2026 || v.CoverPath != "download" || !slices.Contains(v.Aliases, "Source") || slices.Contains(v.Aliases, "Original") {
		t.Fatal(v)
	}
	other := create("Other")
	save(other, 3, domain.OriginAuto)
	check(t, s.MergeSeries(ctx, into, other))
	ids, err := s.SeriesOfSubjects(ctx, []int{1, 2, 3})
	check(t, err)
	if len(ids) != 1 || ids[1] != into {
		t.Fatal(ids)
	}
	save(into, 0, domain.OriginManual)
	card, err = s.SeriesByID(ctx, into)
	check(t, err)
	v = card.Series
	if v.Title != "Target" || v.Year != 0 || v.OriginalTitle != "" || v.Kind != domain.SeriesUnknown || v.CoverPath != "" {
		t.Fatal(v)
	}
	if save(into, 3, domain.OriginAuto) {
		t.Fatal("manual rejection replaced")
	}
	for _, name := range []string{"My title", "译名"} {
		id := create("File")
		save(id, 1, domain.OriginAuto)
		check(t, s.RenameSeries(ctx, id, name))
		save(id, 0, domain.OriginManual)
		card, err = s.SeriesByID(ctx, id)
		check(t, err)
		if card.Series.Title != name || card.Series.Origin != domain.OriginManual {
			t.Fatal(card)
		}
	}
}

func TestMetadataKeepsLocalPoster(t *testing.T) {
	s, r, scanner := fixture(t)
	put(t, r, "Show/1.mkv", "video")
	path := put(t, r, "Show/poster.jpg", "poster")
	scan(t, scanner, r)
	ctx := t.Context()
	cards, err := s.Series(ctx, domain.SeriesQuery{})
	check(t, err)
	id := cards[0].Series.ID
	for _, subject := range []int{1, 2, 0} {
		_, err = s.SaveMetadata(ctx, domain.Metadata{SeriesID: id, Subject: domain.Subject{ID: subject}, Origin: domain.OriginManual}, "cache", nil)
		check(t, err)
		card, err := s.SeriesByID(ctx, id)
		check(t, err)
		if card.Series.CoverPath != path {
			t.Fatal(card)
		}
	}
}

func TestLatePosterReplacesDownload(t *testing.T) {
	s, r, scanner := fixture(t)
	put(t, r, "Show/1.mkv", "video")
	scan(t, scanner, r)
	ctx := t.Context()
	cards, err := s.Series(ctx, domain.SeriesQuery{})
	check(t, err)
	id := cards[0].Series.ID
	_, err = s.SaveMetadata(ctx, domain.Metadata{SeriesID: id, Subject: domain.Subject{ID: 1}, Origin: domain.OriginAuto}, "cache", nil)
	check(t, err)
	path := put(t, r, "Show/poster.jpg", "poster")
	put(t, r, "Show/2.mkv", "another")
	scan(t, scanner, r)
	_, err = s.SaveMetadata(ctx, domain.Metadata{SeriesID: id, Origin: domain.OriginManual}, "", nil)
	check(t, err)
	card, err := s.SeriesByID(ctx, id)
	check(t, err)
	if card.Series.CoverPath != path {
		t.Fatal(card.Series.CoverPath)
	}
}
