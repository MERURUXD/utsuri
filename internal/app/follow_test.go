package app

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"utsuri/internal/bangumi"
	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/parser"
	"utsuri/internal/store/sqlite"
)

type followFeed struct {
	fakeReleases
	items  []domain.TorrentRelease
	names  []string
	calls  int
	before func(context.Context)
}

func (r *followFeed) Find(ctx context.Context, id int, names []string) ([]domain.TorrentRelease, error) {
	r.calls++
	r.names = names
	if r.before != nil {
		r.before(ctx)
	}
	return slices.Clone(r.items), r.err
}

type followDownloads struct {
	Downloader
	mu       sync.Mutex
	requests []domain.DownloadRequest
	list     []domain.Download
	add      func(domain.Download) error
}

func (d *followDownloads) List() []domain.Download {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.list)
}
func (d *followDownloads) Add(ctx context.Context, r domain.DownloadRequest) (domain.Download, error) {
	d.mu.Lock()
	d.requests = append(d.requests, r)
	d.mu.Unlock()
	v := domain.Download{Title: r.Title, Subject: r.Subject, Hash: strings.TrimPrefix(r.Magnet, "magnet:?xt=urn:btih:")}
	if d.add != nil {
		if err := d.add(v); err != nil {
			return domain.Download{}, err
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.list = append(d.list, v)
	return v, nil
}

type followFixture struct {
	*App
	db      *sqlite.Store
	feed    *followFeed
	dl      *followDownloads
	f       domain.Follow
	root    domain.LibraryRoot
	offline bool
	now     time.Time
}

func followOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func releaseFor(n, v int) domain.TorrentRelease {
	hash := fmt.Sprintf("%040x", 100*n+v)
	version := ""
	if v > 0 {
		version = fmt.Sprintf("v%d", v)
	}
	return domain.TorrentRelease{Title: fmt.Sprintf("[Team] Sky - %02d%s [1080p]", n, version), Group: "Team", Hash: hash, Magnet: "magnet:?xt=urn:btih:" + hash, Published: time.Date(1999, 12, 31, 0, 0, 0, 0, time.UTC)}
}

func newFollowFixture(t *testing.T) *followFixture {
	t.Helper()
	db, err := sqlite.Open(t.Context(), ":memory:", sqlite.Options{Key: parser.MatchKey})
	followOK(t, err)
	t.Cleanup(func() { followOK(t, db.Close()) })
	x := &followFixture{db: db, dl: &followDownloads{}, feed: &followFeed{items: []domain.TorrentRelease{releaseFor(1, 0)}}, now: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)}
	bg := &bangumi.Client{HTTP: &http.Client{Transport: subjectHTTP(func(r *http.Request) (int, string) {
		if x.offline {
			return 404, ""
		}
		if r.URL.Path == "/v0/episodes" {
			return 200, `{"data":[{"id":1,"type":0,"ep":1,"sort":1,"airdate":"1999-12-30"},{"id":2,"type":0,"ep":2,"sort":2,"airdate":"1999-12-31"}]}`
		}
		return 200, `{"name":"Sora","name_cn":"Sky","eps":2,"infobox":[{"key":"别名","value":"Blue"}]}`
	})}}
	x.App = New(Deps{Catalog: db, Follows: db, Bangumi: bg, Releases: x.feed, Downloads: x.dl, Clock: func() time.Time { return x.now }})
	x.root, err = x.AddRoot(t.Context(), t.TempDir())
	followOK(t, err)
	x.f = domain.Follow{Subject: domain.Subject{ID: 7, Title: "Sky"}, Rule: domain.FollowRule{Group: "Team"}, Root: x.root.Path, Auto: true}
	return x
}

func (x *followFixture) record(t *testing.T) domain.Follow {
	t.Helper()
	all, err := x.Follows(t.Context())
	followOK(t, err)
	if len(all) != 1 {
		t.Fatal(all)
	}
	return all[0]
}

func TestFollowSaveAndLookup(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	for _, change := range []func(*domain.Follow){
		func(f *domain.Follow) { f.Subject.ID = 0 }, func(f *domain.Follow) { f.Rule.Group = "  " },
		func(f *domain.Follow) { f.Rule.From = -2 }, func(f *domain.Follow) { f.Root = "relative" },
		func(f *domain.Follow) { f.Root += "outside" },
	} {
		f := x.f
		change(&f)
		if err := x.SaveFollow(ctx, f); domain.CodeOf(err) != domain.CodeInvalidArgument {
			t.Fatal(f, err)
		}
	}
	options, err := x.FollowOptions(ctx, x.f.Subject)
	followOK(t, err)
	if len(options.Groups) != 1 || options.Groups[0].Name != "Team" {
		t.Fatal(options)
	}
	x.offline = true
	followOK(t, x.SaveFollow(ctx, x.f))
	old := x.record(t)
	if !old.CreatedAt.Equal(x.now) || !old.RefreshedAt.IsZero() {
		t.Fatal(old)
	}
	x.offline = false
	followOK(t, x.CheckFollow(ctx, 7))
	f := x.record(t)
	if len(f.Episodes) != 2 || f.Episodes[0].State != domain.FollowTaken || !slices.Equal(x.feed.names, []string{"Sky", "Sora", "Blue"}) {
		t.Fatal(f, x.feed.names)
	}
	if len(x.dl.requests) != 1 || x.dl.requests[0].Folder != filepath.Join(x.root.Path, "Sky") || x.dl.requests[0].Subject != 7 {
		t.Fatal(x.dl.requests)
	}
	x.now = x.now.Add(30 * 24 * time.Hour)
	x.offline = true
	x.feed.err = domain.E(domain.CodeUnavailable, "feed", nil)
	if err := x.CheckFollow(ctx, 7); domain.CodeOf(err) != domain.CodeUnavailable {
		t.Fatal(err)
	}
	failed := x.record(t)
	if failed.Code != domain.CodeUnavailable || !failed.TriedAt.Equal(x.now) || !failed.CheckedAt.Equal(f.CheckedAt) {
		t.Fatal(failed)
	}
	x.feed.err = nil
	x.feed.items = append(x.feed.items, releaseFor(2, 0))
	x.dl.list = nil
	x.App = New(x.d)
	followOK(t, x.CheckFollow(ctx, 7))
	f = x.record(t)
	if f.Code != "" || !f.CheckedAt.Equal(x.now) || len(x.dl.requests) != 2 || x.dl.requests[1].Title != releaseFor(2, 0).Title {
		t.Fatal(f, x.dl.requests)
	}
	followOK(t, x.SetFollowPaused(ctx, 7, true))
	x.f.Auto = false
	x.f.Subject.Title = "ignored"
	x.f.Rule.Group = "Other"
	x.f.Root = filepath.Join(x.root.Path, "nested")
	followOK(t, x.SaveFollow(ctx, x.f))
	f = x.record(t)
	if f.Auto || !f.Paused || f.Subject.Title != "Sky" || !f.CreatedAt.Equal(old.CreatedAt) || f.Root != x.f.Root || f.Rule != x.f.Rule || f.Episodes[0].Hash != releaseFor(1, 0).Hash {
		t.Fatal(f)
	}
	followOK(t, x.DeleteFollow(ctx, 7))
	if len(x.dl.list) != 1 {
		t.Fatal(x.dl.list)
	}
}

func TestFollowOwnership(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	var files []library.File
	for i, row := range []struct {
		title       string
		season      int
		number, abs float64
	}{
		{"Sky", 1, 1, 0}, {"Sky", 2, 2, 0}, {"Sky", 2, 15, 15}, {"Local", 2, 4, 0}, {"Local", 1, 5, 0},
	} {
		name := fmt.Sprintf("%d.mkv", i)
		p := parser.Result{Title: row.title, Season: &row.season, Kind: domain.EpisodeRegular, Episodes: []float64{row.number}, Confidence: 1}
		if row.abs > 0 {
			p.Absolute = []float64{row.abs}
		}
		files = append(files, library.File{Source: domain.MediaSource{RelPath: name, Size: 10, ModTime: x.now}, Hash: name, Parsed: p})
	}
	followOK(t, x.db.SaveFiles(ctx, x.root.ID, files))
	cards, err := x.Series(ctx, domain.SeriesQuery{})
	followOK(t, err)
	for _, c := range cards {
		// Both local series are explicitly linked to the followed season.
		_, err = x.SaveMetadata(ctx, domain.Metadata{Subject: domain.Subject{ID: 7, Title: c.Series.Title}, Season: 2, SeriesID: c.Series.ID, Origin: domain.OriginManual, CheckedAt: x.now}, "", nil)
		followOK(t, err)
	}
	f := x.f
	f.Subject.Title = "Sky 第二季"
	for i := 1; i <= 10; i++ {
		f.Episodes = append(f.Episodes, domain.FollowEpisode{Number: float64(i), Sort: float64(12 + i), State: domain.FollowWaiting})
	}
	followOK(t, x.markOwned(ctx, &f, []domain.Download{
		{Subject: 7, Title: "Sky S02E06"}, {Subject: 7, Files: []string{"07.mkv", "Sky S02E08.ass", "Sky S01E09.mkv"}},
		{Subject: 8, Title: "Sky S02E10"}, {Subject: 7, Title: "Sky S01E01"}, {Subject: 7, Title: "Sky 5"},
	}))
	for i, e := range f.Episodes {
		if (e.State == domain.FollowOwned) != slices.Contains([]int{2, 3, 4, 6, 7}, i+1) {
			t.Errorf("episode %d: %s", i+1, e.State)
		}
	}
}

func TestFollowUnplugged(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	followOK(t, x.SaveFollow(ctx, x.f))
	followOK(t, os.Remove(x.f.Root))
	if err := x.CheckFollow(ctx, 7); domain.CodeOf(err) != domain.CodeUnavailable {
		t.Fatal(err)
	}
	if _, err := os.Stat(x.f.Root); !os.IsNotExist(err) || len(x.dl.requests) != 0 || x.record(t).Code != domain.CodeUnavailable {
		t.Fatal(err, x.dl.requests)
	}
	followOK(t, os.Mkdir(x.f.Root, 0700))
	followOK(t, x.RemoveRoot(ctx, x.root.ID))
	if err := x.CheckFollow(ctx, 7); err == nil || len(x.dl.requests) != 0 {
		t.Fatal(err, x.dl.requests)
	}
}

func TestFollowConcurrentChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := newFollowFixture(t)
		ctx := t.Context()
		followOK(t, x.SaveFollow(ctx, x.f))
		gate := make(chan struct{})
		x.feed.before = func(context.Context) { <-gate }
		done := make(chan error, 2)
		for range 2 {
			go func() { done <- x.CheckFollow(ctx, 7) }()
		}
		synctest.Wait()
		close(gate)
		followOK(t, <-done)
		followOK(t, <-done)
		if x.feed.calls != 1 || len(x.dl.requests) != 1 {
			t.Fatal(x.feed.calls, x.dl.requests)
		}
	})
}

func TestFollowDuringLookup(t *testing.T) {
	for _, op := range []string{"delete", "replace", "pause", "edit", "skip", "cancel"} {
		t.Run(op, func(t *testing.T) {
			x := newFollowFixture(t)
			ctx := t.Context()
			followOK(t, x.SaveFollow(ctx, x.f))
			entered, gate := make(chan struct{}), make(chan struct{})
			x.feed.before = func(context.Context) { close(entered); <-gate }
			work, cancel := context.WithCancel(ctx)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- x.CheckFollow(work, 7) }()
			<-entered
			switch op {
			case "delete", "replace":
				followOK(t, x.DeleteFollow(ctx, 7))
				if op == "replace" {
					followOK(t, x.SaveFollow(ctx, x.f))
				}
			case "pause":
				followOK(t, x.SetFollowPaused(ctx, 7, true))
			case "edit":
				x.f.Rule.Group = "Else"
				followOK(t, x.SaveFollow(ctx, x.f))
			case "skip":
				followOK(t, x.SkipFollowEpisode(ctx, 7, 1, true))
			case "cancel":
				cancel()
			}
			close(gate)
			err := <-done
			if op != "cancel" {
				followOK(t, err)
			}
			if len(x.dl.requests) != 0 {
				t.Fatal(x.dl.requests)
			}
			if op == "delete" {
				all, err := x.Follows(ctx)
				followOK(t, err)
				if len(all) != 0 {
					t.Fatal(all)
				}
				return
			}
			f := x.record(t)
			if f.Code != "" || !f.TriedAt.IsZero() || op == "pause" && !f.Paused || f.Rule != x.f.Rule || op == "skip" && f.Episodes[0].State != domain.FollowSkipped {
				t.Fatal(f)
			}
		})
	}
}

func TestFollowDownloadFailures(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	x.feed.items = append(x.feed.items, releaseFor(2, 0))
	followOK(t, x.SaveFollow(ctx, x.f))
	x.dl.add = func(v domain.Download) error {
		if v.Hash == releaseFor(1, 0).Hash {
			return domain.E(domain.CodeUnavailable, "add", nil)
		}
		x.dl.list = append(x.dl.list, v)
		return domain.E(domain.CodeConflict, "already present", nil)
	}
	if err := x.CheckFollow(ctx, 7); domain.CodeOf(err) != domain.CodeUnavailable {
		t.Fatal(err)
	}
	f := x.record(t)
	if f.Code != domain.CodeUnavailable || !f.CheckedAt.Equal(x.now) || f.Episodes[0].State != domain.FollowWaiting || f.Episodes[1].State != domain.FollowTaken {
		t.Fatal(f)
	}
	x.dl.add = nil
	followOK(t, x.CheckFollow(ctx, 7))
	f = x.record(t)
	if f.Code != "" || f.Episodes[0].State != domain.FollowTaken || len(x.dl.requests) != 3 {
		t.Fatal(f, x.dl.requests)
	}
}

type failingFollows struct {
	FollowStore
	failReceipt bool
	failRead    atomic.Bool
	reads       atomic.Int32
}

func (s *failingFollows) LoadFollows(ctx context.Context) ([]domain.Follow, error) {
	s.reads.Add(1)
	if s.failRead.Load() {
		return nil, domain.E(domain.CodeInternal, "load", nil)
	}
	return s.FollowStore.LoadFollows(ctx)
}

func (s *failingFollows) SaveFollow(ctx context.Context, f domain.Follow) error {
	if s.failReceipt && f.Episodes[0].State == domain.FollowTaken {
		s.failReceipt = false
		return domain.E(domain.CodeInternal, "save", nil)
	}
	return s.FollowStore.SaveFollow(ctx, f)
}

func TestFollowRecoverReceipt(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	x.d.Follows = &failingFollows{FollowStore: x.db, failReceipt: true}
	followOK(t, x.SaveFollow(ctx, x.f))
	if err := x.CheckFollow(ctx, 7); domain.CodeOf(err) != domain.CodeInternal {
		t.Fatal(err)
	}
	x.App = New(x.d)
	x.dl.list[0].Title = ""
	followOK(t, x.CheckFollow(ctx, 7))
	if len(x.dl.requests) != 1 || x.record(t).Episodes[0].Hash != releaseFor(1, 0).Hash {
		t.Fatal(x.dl.requests, x.record(t))
	}
}

func TestFollowManualChoices(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	x.f.Auto = false
	followOK(t, x.SaveFollow(ctx, x.f))
	followOK(t, x.CheckFollow(ctx, 7))
	f := x.record(t)
	if f.Episodes[0].State != domain.FollowOffered || len(x.dl.requests) != 0 {
		t.Fatal(f)
	}
	if err := x.TakeRelease(ctx, 7, 1, "unknown"); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatal(err)
	}
	followOK(t, x.TakeRelease(ctx, 7, 1, releaseFor(1, 0).Hash))
	f = x.record(t)
	corrected := releaseFor(1, 2)
	f.Episodes[0].Candidates = []domain.TorrentRelease{corrected}
	f.Unsure = []domain.TorrentRelease{{Title: "Unknown", Hash: "other", Magnet: "magnet:?xt=urn:btih:other"}}
	followOK(t, x.db.SaveFollow(ctx, f))
	followOK(t, x.TakeRelease(ctx, 7, 1, corrected.Hash))
	followOK(t, x.TakeRelease(ctx, 7, 0, "other"))
	f = x.record(t)
	e := f.Episodes[0]
	if len(x.dl.list) != 3 || x.dl.list[0].Hash != releaseFor(1, 0).Hash || e.State != domain.FollowTaken || e.Hash != corrected.Hash || e.Version != 2 || len(e.Candidates) != 0 || len(f.Unsure) != 0 {
		t.Fatal(f, x.dl.list)
	}
}

func TestRunFollows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := newFollowFixture(t)
		x.d.Clock = time.Now
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan struct{})
		var events []domain.FollowEventKind
		go func() {
			defer close(done)
			x.RunFollows(ctx, func(e domain.FollowEvent) {
				events = append(events, e.Kind)
				if e.Kind == domain.FollowDownloaded {
					if err := x.SetFollowPaused(ctx, e.Subject, true); err != nil {
						t.Error(err)
					}
				}
			})
		}()
		synctest.Wait()
		followOK(t, x.SaveFollow(ctx, x.f))
		synctest.Wait()
		if !slices.Contains(events, domain.FollowChanged) || !slices.Contains(events, domain.FollowDownloaded) || !x.record(t).Paused {
			t.Fatal(events, x.record(t))
		}
		<-time.After(11 * time.Minute)
		synctest.Wait()
		if x.feed.calls != 1 {
			t.Fatal(x.feed.calls)
		}
		cancel()
		<-done
	})
}

func TestRunFollowsStoreRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := newFollowFixture(t)
		x.d.Clock = time.Now
		store := &failingFollows{FollowStore: x.db}
		store.failRead.Store(true)
		x.d.Follows = store
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan struct{})
		go func() { defer close(done); x.RunFollows(ctx, nil) }()
		synctest.Wait()
		if store.reads.Load() != 1 {
			t.Fatal(store.reads.Load())
		}
		store.failRead.Store(false)
		<-time.After(11 * time.Minute)
		synctest.Wait()
		cancel()
		<-done
		if store.reads.Load() < 2 || store.reads.Load() > 4 {
			t.Fatal(store.reads.Load())
		}
	})
}

type followTorrent struct {
	*followFeed
	during func()
}

func (r followTorrent) Torrent(context.Context, string) ([]byte, error) {
	r.during()
	return []byte("torrent"), nil
}

func TestFollowDuringTorrentFetch(t *testing.T) {
	for _, op := range []string{"pause", "unplug"} {
		t.Run(op, func(t *testing.T) {
			x := newFollowFixture(t)
			ctx := t.Context()
			x.feed.items[0].Torrent = "https://example.invalid/file"
			x.d.Releases = followTorrent{x.feed, func() {
				if op == "pause" {
					followOK(t, x.SetFollowPaused(ctx, 7, true))
				} else {
					followOK(t, os.Remove(x.root.Path))
				}
			}}
			followOK(t, x.SaveFollow(ctx, x.f))
			err := x.CheckFollow(ctx, 7)
			if op == "pause" {
				followOK(t, err)
			} else if domain.CodeOf(err) != domain.CodeUnavailable {
				t.Fatal(err)
			}
			if len(x.dl.requests) != 0 {
				t.Fatal(x.dl.requests)
			}
		})
	}
}

func TestFollowOwnedOnCreateAndRuleEdit(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	x.dl.list = []domain.Download{{Subject: 7, Title: "Sky - 02"}}
	x.f.Rule.From = 2
	followOK(t, x.SaveFollow(ctx, x.f))
	f := x.record(t)
	if f.Episodes[0].State != domain.FollowEarly || f.Episodes[1].State != domain.FollowOwned {
		t.Fatal(f)
	}
	x.f.Rule.From = 1
	followOK(t, x.SaveFollow(ctx, x.f))
	followOK(t, x.CheckFollow(ctx, 7))
	if len(x.dl.requests) != 1 || x.dl.requests[0].Title != releaseFor(1, 0).Title {
		t.Fatal(x.dl.requests)
	}
}

func TestRunFollowsSpacingAndShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := newFollowFixture(t)
		x.d.Clock = time.Now
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		followOK(t, x.SaveFollow(ctx, x.f))
		x.f.Subject.ID = 8
		followOK(t, x.SaveFollow(ctx, x.f))
		started := make(chan time.Time, 2)
		finish := make(chan struct{})
		x.feed.before = func(ctx context.Context) {
			started <- time.Now()
			if x.feed.calls == 2 {
				<-ctx.Done()
				<-finish
			}
		}
		done := make(chan struct{})
		go func() { defer close(done); x.RunFollows(ctx, nil) }()
		first, second := <-started, <-started
		if gap := second.Sub(first); gap <= 0 || gap > time.Minute {
			t.Fatal(gap)
		}
		cancel()
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("runner left during lookup")
		default:
		}
		close(finish)
		<-done
		if len(x.dl.requests) != 1 {
			t.Fatal(x.dl.requests)
		}
	})
}

func TestFollowReceiptBeforeNextDownload(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	x.feed.items = append(x.feed.items, releaseFor(2, 0))
	followOK(t, x.SaveFollow(ctx, x.f))
	x.dl.add = func(v domain.Download) error {
		if len(x.dl.requests) == 2 {
			f := x.record(t)
			if !slices.ContainsFunc(f.Episodes, func(e domain.FollowEpisode) bool {
				return e.State == domain.FollowTaken && e.Hash == x.dl.list[0].Hash
			}) {
				t.Fatal(f)
			}
			followOK(t, x.DeleteFollow(ctx, 7))
		}
		return nil
	}
	followOK(t, x.CheckFollow(ctx, 7))
	all, err := x.Follows(ctx)
	followOK(t, err)
	if len(all) != 0 || len(x.dl.list) != 2 {
		t.Fatal(all, x.dl.list)
	}
}

func TestRunFollowsManualEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := newFollowFixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		x.f.Auto = false
		followOK(t, x.SaveFollow(ctx, x.f))
		done := make(chan struct{})
		events := make(chan domain.FollowEvent, 20)
		go func() { defer close(done); x.RunFollows(ctx, func(event domain.FollowEvent) { events <- event }) }()
		expect := func(kind domain.FollowEventKind) {
			t.Helper()
			synctest.Wait()
			select {
			case e := <-events:
				if e.Kind != kind || e.Subject != 7 || kind != domain.FollowChanged && e.Episode != 1 {
					t.Fatal(e)
				}
			default:
				t.Fatal("missing", kind)
			}
		}
		expect(domain.FollowChanged)
		expect(domain.FollowOffers)
		followOK(t, x.SetFollowPaused(ctx, 7, true))
		expect(domain.FollowChanged)
		followOK(t, x.TakeRelease(ctx, 7, 1, releaseFor(1, 0).Hash))
		expect(domain.FollowChanged)
		expect(domain.FollowDownloaded)
		followOK(t, x.SkipFollowEpisode(ctx, 7, 2, true))
		expect(domain.FollowChanged)
		followOK(t, x.SkipFollowEpisode(ctx, 7, 2, false))
		expect(domain.FollowChanged)
		followOK(t, x.SaveFollow(ctx, x.f))
		expect(domain.FollowChanged)
		followOK(t, x.DeleteFollow(ctx, 7))
		expect(domain.FollowChanged)
		cancel()
		<-done
	})
}

func TestFollowCannotEscapeLibrary(t *testing.T) {
	x := newFollowFixture(t)
	x.f.Root = filepath.Join(x.root.Path, "elsewhere")
	if err := os.Symlink(t.TempDir(), x.f.Root); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	if err := x.SaveFollow(t.Context(), x.f); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatal(err)
	}
}
