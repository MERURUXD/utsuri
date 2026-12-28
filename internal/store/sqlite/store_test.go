package sqlite

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/parser"
)

var _ app.Catalog = (*Store)(nil)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func key(s string) string {
	return strings.NewReplacer(" ", "", "-", "", "!", "").Replace(strings.ToLower(s))
}

func openDB(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(t.Context(), path, Options{Key: key})
	check(t, err)
	t.Cleanup(func() { check(t, s.Close()) })
	return s
}

func byName(parse func(string, []string) parser.Result) func([]string, []string) []parser.Result {
	return func(names, dirs []string) []parser.Result {
		results := make([]parser.Result, len(names))
		for i, name := range names {
			results[i] = parse(name, dirs)
		}
		return results
	}
}

func fixture(t *testing.T) (*Store, domain.LibraryRoot, *library.Scanner) {
	t.Helper()
	s := openDB(t, filepath.Join(t.TempDir(), "test #?.db"))
	r, err := s.AddRoot(t.Context(), t.TempDir(), time.Now())
	check(t, err)
	return s, r, &library.Scanner{Store: s, Parse: byName(func(name string, dirs []string) parser.Result {
		n, _ := strconv.Atoi(strings.TrimSuffix(name, filepath.Ext(name)))
		if n == 0 {
			return parser.Result{}
		}
		return parser.Result{Title: "Show!", Confidence: parser.MinConfidence, Episodes: []float64{float64(n)}}
	})}
}

func put(t *testing.T, r domain.LibraryRoot, name, content string) string {
	t.Helper()
	p := filepath.Join(r.Path, name)
	check(t, os.MkdirAll(filepath.Dir(p), 0700))
	check(t, os.WriteFile(p, []byte(content), 0600))
	return p
}

func scan(t *testing.T, s *library.Scanner, r domain.LibraryRoot) library.Report {
	t.Helper()
	report, err := s.Scan(t.Context(), r.ID, nil)
	check(t, err)
	if len(report.Problems) > 0 {
		t.Fatalf("%d problems: %v", len(report.Problems), report.Problems[0])
	}
	return report
}

func asset(t *testing.T, s *Store, path string) domain.AssetView {
	t.Helper()
	a, err := s.AssetByPath(t.Context(), path)
	check(t, err)
	return a
}

func TestLargeScan(t *testing.T) {
	s, r, sc := fixture(t)
	for i := 1; i <= 3000; i++ {
		put(t, r, fmt.Sprintf("%d.mkv", i), strconv.Itoa(i))
	}
	if report := scan(t, sc, r); report.Processed != 3000 {
		t.Fatal(report)
	}
	cards, err := s.Series(t.Context(), domain.SeriesQuery{})
	check(t, err)
	if len(cards) != 1 || cards[0].Playable != 3000 {
		t.Fatal(cards)
	}
}

func TestOpen(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "db")
	db, err := sql.Open("sqlite", path)
	check(t, err)
	_, err = db.Exec("CREATE TABLE sentinel(v); INSERT INTO sentinel VALUES(123)")
	check(t, err)
	check(t, db.Close())
	s := openDB(t, path)
	files, err := filepath.Glob(path + ".*.bak")
	check(t, err)
	if len(files) != 1 {
		t.Fatal(files)
	}
	backup, err := sql.Open("sqlite", files[0])
	check(t, err)
	defer backup.Close()
	var v int
	check(t, backup.QueryRow("SELECT v FROM sentinel").Scan(&v))
	if v != 123 {
		t.Fatal(v)
	}
	check(t, backup.QueryRow("PRAGMA user_version").Scan(&v))
	if v != 0 {
		t.Fatal(v)
	}
	var conns []*sql.Conn
	for range 4 {
		c, err := s.db.Conn(ctx)
		check(t, err)
		conns = append(conns, c)
		check(t, c.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&v))
		if v != 1 {
			t.Fatal(v)
		}
		var mode string
		check(t, c.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode))
		if mode != "wal" {
			t.Fatal(mode)
		}
	}
	for _, c := range conns {
		check(t, c.Close())
	}
	check(t, s.Close())
	check(t, s.Close())
	s = openDB(t, path)
	check(t, s.db.QueryRow("PRAGMA user_version").Scan(&v))
	if all, err := migrations.ReadDir("migrations"); err != nil || v != len(all) {
		t.Fatal(v, err)
	}
	_, err = s.db.Exec("PRAGMA user_version=999")
	check(t, err)
	_, err = Open(ctx, path, Options{Key: key})
	if domain.CodeOf(err) != domain.CodeUnsupported {
		t.Fatal(err)
	}
}

func TestConcurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	a, b := openDB(t, path), openDB(t, path)
	ctx := t.Context()
	var wg sync.WaitGroup
	for _, s := range []*Store{a, b} {
		wg.Go(func() {
			for i := range 8 {
				if _, err := s.CreateSeries(ctx, strconv.Itoa(i), domain.SeriesTV); err != nil {
					t.Error(err)
					return
				}
			}
		})
		wg.Go(func() {
			for range 8 {
				if _, err := s.Series(ctx, domain.SeriesQuery{}); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
	list, err := a.Series(ctx, domain.SeriesQuery{})
	check(t, err)
	if len(list) != 16 {
		t.Fatal(list)
	}
}

func TestConcurrentOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new.db")
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 2 {
		wg.Go(func() {
			<-start
			db, err := Open(t.Context(), path, Options{Key: key})
			if err != nil {
				t.Error(err)
				return
			}
			defer db.Close()
			if _, err = db.Roots(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()
}

func TestMigrationRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	check(t, err)
	defer db.Close()
	_, err = db.Exec("CREATE TABLE episodes(id INTEGER PRIMARY KEY)")
	check(t, err)
	if s, err := Open(t.Context(), path, Options{Key: key}); err == nil {
		s.Close()
		t.Fatal("expected conflicting migration to fail")
	}
	var n int
	check(t, db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name IN ('series','library_roots')").Scan(&n))
	if n != 0 {
		t.Fatal("partial migration")
	}
	check(t, db.QueryRow("PRAGMA user_version").Scan(&n))
	if n != 0 {
		t.Fatal(n)
	}
}

// Links from before there were several services belong to dandanplay.
func TestUpgradeKeepsDanmakuLinks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v8.db")
	db, err := sql.Open("sqlite", path)
	check(t, err)
	all, err := migrations.ReadDir("migrations")
	check(t, err)
	for _, f := range all[:8] {
		script, err := migrations.ReadFile("migrations/" + f.Name())
		check(t, err)
		_, err = db.Exec(string(script))
		check(t, err)
	}
	_, err = db.Exec(`INSERT INTO assets(id,size,hash,original_name,created_at) VALUES(7,1,'h','a.mkv',0);
		INSERT INTO danmaku_links(asset_id,episode_id,title,shift,origin) VALUES(7,5,'番 1',1000,'manual'); PRAGMA user_version=8`)
	check(t, err)
	check(t, db.Close())
	want := domain.DanmakuLink{AssetID: 7, Service: domain.Dandanplay, EpisodeID: 5, Title: "番 1", Shift: time.Second, Origin: domain.OriginManual}
	if l, err := openDB(t, path).DanmakuLink(t.Context(), 7); err != nil || l != want {
		t.Fatal(l, err)
	}
}

func TestUpgradeKeepsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v1.db")
	db, err := sql.Open("sqlite", path)
	check(t, err)
	script, err := migrations.ReadFile("migrations/0001_init.sql")
	check(t, err)
	_, err = db.Exec(string(script) + `; INSERT INTO assets(id,size,hash,original_name,created_at) VALUES(7,1,'h','a.mkv',0);
		INSERT INTO asset_prefs(asset_id,audio_lang) VALUES(7,'ja'); PRAGMA user_version=1`)
	check(t, err)
	check(t, db.Close())
	s := openDB(t, path)
	ctx := t.Context()
	prefs, err := s.Prefs(ctx, 7)
	check(t, err)
	if prefs.AudioLang != "ja" {
		t.Fatal(prefs)
	}
	if l, err := s.DanmakuLink(ctx, 7); err != nil || l != (domain.DanmakuLink{}) {
		t.Fatal(l, err)
	}
	want := domain.DanmakuLink{AssetID: 7, Service: domain.Bilibili, EpisodeID: 1 << 40, Title: "番 1", Shift: -1500 * time.Millisecond, Origin: domain.OriginManual}
	check(t, s.SaveDanmakuLink(ctx, want))
	auto := want
	auto.Service, auto.EpisodeID, auto.Origin = domain.Dandanplay, 1, domain.OriginAuto
	check(t, s.SaveDanmakuLink(ctx, auto))
	if l, err := s.DanmakuLink(ctx, 7); err != nil || l != want {
		t.Fatal(l, err)
	}
	check(t, s.DeleteDanmakuLink(ctx, 7))
	check(t, s.SaveDanmakuLink(ctx, auto))
	if l, err := s.DanmakuLink(ctx, 7); err != nil || l != auto {
		t.Fatal(l, err)
	}
	if s.SaveDanmakuLink(ctx, domain.DanmakuLink{AssetID: 99, EpisodeID: 1}) == nil {
		t.Fatal("linked a missing asset")
	}
}
