package app

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"utsuri/internal/domain"
)

// Use the same SQLite records that collection sync edits. The vault stays
// in memory and no OAuth client is configured.
func (x *followFixture) signInFollow(t *testing.T) {
	t.Helper()
	x.d.Vault = &ratingVault{}
	signInRating(t, x.App)
}

func (x *followFixture) watchForFollow(t *testing.T, episode int) {
	t.Helper()
	followOK(t, x.EditSync(t.Context(), 5, []int{7}, 0, func(r *domain.SyncRecord) {
		r.Episodes[episode] = &domain.SyncedEpisode{SyncValue: domain.SyncValue{Value: 2}}
	}))
}

type unavailableFollowCatalog struct{ Catalog }

func (c unavailableFollowCatalog) SyncRecord(ctx context.Context, owner, subject int) (domain.SyncRecord, error) {
	if subject == 7 {
		return domain.SyncRecord{}, domain.E(domain.CodeUnavailable, "sync", nil)
	}
	return c.Catalog.SyncRecord(ctx, owner, subject)
}

func TestFollowStrategies(t *testing.T) {
	for _, tc := range []struct {
		mode domain.FollowStrategy
		auto bool
		want []int
	}{
		{domain.FollowNormal, false, []int{2}},
		{domain.FollowCollect, false, []int{1, 2}},
		{domain.FollowNotify, true, nil},
		{"", true, []int{2}},
		{"", false, nil},
	} {
		t.Run(string(tc.mode), func(t *testing.T) {
			ctx := t.Context()
			x := newFollowFixture(t)
			x.f.Strategy, x.f.Auto = tc.mode, tc.auto
			x.feed.items = append(x.feed.items, releaseFor(2, 0))
			followOK(t, x.SaveFollow(ctx, x.f))
			f := x.record(t)
			// Episode ID 2 is the first episode. Comparing the watched set
			// with the release number instead would skip the wrong episode.
			f.Episodes[0].ID, f.Episodes[1].ID = 2, 102
			followOK(t, x.db.SaveFollow(ctx, f))
			x.App = New(x.d)
			x.signInFollow(t)
			x.watchForFollow(t, 2)
			x.follows.wake = make(chan struct{}, 1)
			followOK(t, x.CheckFollow(ctx, 7))
			f = x.record(t)
			if f.Strategy != tc.mode || f.Auto != (len(tc.want) > 0) || !f.Episodes[0].RemoteWatched || f.Episodes[1].RemoteWatched {
				t.Fatal(f)
			}
			var want []string
			for _, n := range tc.want {
				want = append(want, releaseFor(n, 0).Magnet)
			}
			var got []string
			for _, r := range x.dl.requests {
				got = append(got, r.Magnet)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("got %v want %v", got, want)
			}
			if len(want) == 0 {
				var offers []float64
				for _, e := range x.follows.events {
					if e.Kind == domain.FollowOffers {
						offers = append(offers, e.Episode)
					}
				}
				if !slices.Equal(offers, []float64{1, 2}) {
					t.Fatal(offers)
				}
			} else if !x.FollowComplete(f) {
				t.Fatal("still polling handled episodes", f)
			}
		})
	}
}

func TestFollowAccountChange(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	x.f.Strategy = domain.FollowNormal
	x.signInFollow(t)
	x.watchForFollow(t, 1)
	followOK(t, x.SaveFollow(ctx, x.f))
	followOK(t, x.CheckFollow(ctx, 7))
	if len(x.dl.requests) != 0 {
		t.Fatal(x.dl.requests)
	}
	followOK(t, x.SignOut(ctx))
	followOK(t, x.CheckFollow(ctx, 7))
	if len(x.dl.requests) != 1 {
		t.Fatal(x.record(t))
	}
}

func TestFollowSyncPauseAndResume(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	x.f.Strategy = domain.FollowCollect
	x.feed.items = append(x.feed.items, releaseFor(2, 0))
	x.dl.list = []domain.Download{
		{Subject: 7, Hash: "one", Title: "Sky - 01", State: domain.DownloadRunning},
		{Subject: 7, Hash: "two", Title: "Sky - 02", State: domain.DownloadDone},
	}
	before := slices.Clone(x.dl.list)
	followOK(t, x.SaveFollow(ctx, x.f))
	followOK(t, x.SetCollection(ctx, x.f.Subject, domain.OnHold))
	followOK(t, x.CheckFollow(ctx, 7))
	f := x.record(t)
	if id, _ := x.nextFollow(ctx, x.now); id != 0 || x.feed.calls != 0 || !f.SyncPaused || f.Paused {
		t.Fatal(id, f)
	}
	followOK(t, x.SetFollowPaused(ctx, 7, true))
	followOK(t, x.SetCollection(ctx, x.f.Subject, domain.Doing))
	x.App = New(x.d)
	followOK(t, x.CheckFollow(ctx, 7))
	if x.feed.calls != 0 || !x.record(t).Paused {
		t.Fatal("manual pause lost")
	}
	followOK(t, x.SetFollowPaused(ctx, 7, false))
	followOK(t, x.CheckFollow(ctx, 7))
	f = x.record(t)
	if x.feed.calls != 1 || f.Rule != x.f.Rule || f.Root != x.f.Root || f.Strategy != x.f.Strategy || f.SyncPaused || len(x.dl.requests) != 0 || x.dl.list[0].State != before[0].State || x.dl.list[1].State != before[1].State {
		t.Fatal(f, x.dl.list)
	}
}

func TestFollowSyncChangesDuringFetch(t *testing.T) {
	for _, phase := range []string{"lookup", "torrent", "watched", "accepted"} {
		t.Run(phase, func(t *testing.T) {
			x := newFollowFixture(t)
			ctx := t.Context()
			x.signInFollow(t)
			x.feed.items[0].Torrent = "https://example.invalid/file"
			x.feed.items = append(x.feed.items, releaseFor(2, 0))
			x.feed.before = func(context.Context) {
				if phase == "lookup" {
					followOK(t, x.SetCollection(ctx, x.f.Subject, domain.Dropped))
				}
			}
			x.d.Releases = followTorrent{x.feed, func() {
				switch phase {
				case "torrent":
					followOK(t, x.SetCollection(ctx, x.f.Subject, domain.Dropped))
				case "watched":
					x.watchForFollow(t, 1)
				}
			}}
			x.dl.add = func(domain.Download) error {
				if phase == "accepted" {
					followOK(t, x.SetCollection(ctx, x.f.Subject, domain.Dropped))
				}
				return nil
			}
			followOK(t, x.SaveFollow(ctx, x.f))
			followOK(t, x.CheckFollow(ctx, 7))
			f := x.record(t)
			switch phase {
			case "accepted":
				if len(x.dl.requests) != 1 || f.Episodes[0].State != domain.FollowTaken {
					t.Fatal(f, x.dl.requests)
				}
			case "watched":
				if len(x.dl.requests) != 1 || f.Episodes[1].State != domain.FollowTaken || f.Episodes[0].Hash != "" {
					t.Fatal(f, x.dl.requests)
				}
			default:
				if len(x.dl.requests) != 0 || f.Code != "" {
					t.Fatal(f, x.dl.requests)
				}
			}
		})
	}
}

func TestFollowCollectReopensReceipt(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	followOK(t, x.SaveFollow(ctx, x.f))
	followOK(t, x.CheckFollow(ctx, 7))
	x.dl.list = nil
	x.signInFollow(t)
	x.watchForFollow(t, 1)
	followOK(t, x.CheckFollow(ctx, 7))
	if len(x.dl.requests) != 1 {
		t.Fatal("normal follow forgot receipt")
	}
	x.f.Strategy = domain.FollowCollect
	followOK(t, x.SaveFollow(ctx, x.f))
	followOK(t, x.CheckFollow(ctx, 7))
	followOK(t, x.CheckFollow(ctx, 7))
	if len(x.dl.requests) != 2 {
		t.Fatal(x.dl.requests)
	}
}

func TestFollowSyncReadFailure(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	x.f.Strategy = "unknown"
	if err := x.SaveFollow(ctx, x.f); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatal(err)
	}
	x.f.Strategy = domain.FollowNormal
	followOK(t, x.SaveFollow(ctx, x.f))
	x.Catalog = unavailableFollowCatalog{x.Catalog}
	if err := x.CheckFollow(ctx, 7); domain.CodeOf(err) != domain.CodeUnavailable || x.feed.calls != 0 || len(x.dl.requests) != 0 {
		t.Fatal(err)
	}
}

func TestFollowAmbiguousSyncID(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	followOK(t, x.SaveFollow(ctx, x.f))
	f := x.record(t)
	f.Episodes[1].ID = f.Episodes[0].ID
	followOK(t, x.db.SaveFollow(ctx, f))
	x.signInFollow(t)
	x.watchForFollow(t, 1)
	followOK(t, x.CheckFollow(ctx, 7))
	if len(x.dl.requests) != 1 {
		t.Fatal("ambiguous remote ID suppressed a release")
	}
}

func TestFollowStrategyEditSurvivesRestart(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	x.f.Strategy = domain.FollowNotify
	followOK(t, x.SaveFollow(ctx, x.f))
	followOK(t, x.CheckFollow(ctx, 7))
	x.f.Strategy = domain.FollowCollect
	followOK(t, x.SaveFollow(ctx, x.f))
	x.App = New(x.d)
	if id, wait := x.nextFollow(ctx, x.now); id != 7 || wait != 0 {
		t.Fatalf("lost check after edit: %d %s", id, wait)
	}
	followOK(t, x.CheckFollow(ctx, 7))
	if id, _ := x.nextFollow(ctx, x.now); id != 0 || len(x.dl.requests) != 1 {
		t.Fatal(id, x.dl.requests)
	}
}

func TestFollowSyncFailureDoesNotBlockOthers(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	followOK(t, x.SaveFollow(ctx, x.f))
	x.f.Subject.ID = 8
	followOK(t, x.SaveFollow(ctx, x.f))
	x.Catalog = unavailableFollowCatalog{x.Catalog}
	if id, wait := x.nextFollow(ctx, x.now); id != 8 || wait != 0 {
		t.Fatal(id, wait)
	}
}

func TestFollowSyncEpisodeEvidence(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		value                   int
		missing, conflict, skip bool
	}{
		{"watched", 2, false, false, true},
		{"missing", 2, true, false, false},
		{"conflict", 2, false, true, false},
		{"wish", 1, false, false, false},
		{"dropped episode", 3, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newFollowFixture(t)
			ctx := t.Context()
			x.signInFollow(t)
			followOK(t, x.SaveFollow(ctx, x.f))
			followOK(t, x.EditSync(ctx, 5, []int{7}, 0, func(r *domain.SyncRecord) {
				r.Missing = tc.missing
				v := domain.SyncValue{Value: tc.value, Dirty: true}
				if tc.conflict {
					other := 0
					v.Conflict = &other
				}
				r.Episodes[1] = &domain.SyncedEpisode{SyncValue: v}
			}))
			followOK(t, x.CheckFollow(ctx, 7))
			if (len(x.dl.requests) == 0) != tc.skip || x.record(t).Episodes[0].RemoteWatched != tc.skip {
				t.Fatal(x.record(t), x.dl.requests)
			}
		})
	}
}

func TestWakeFollowsAfterOfflineEdit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := newFollowFixture(t)
		x.d.Clock = time.Now
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		followOK(t, x.SaveFollow(ctx, x.f))
		followOK(t, x.SetCollection(ctx, x.f.Subject, domain.Dropped))
		x.wakeFollows() // before the runner starts
		done := make(chan struct{})
		go func() { defer close(done); x.RunFollows(ctx, nil) }()
		defer func() { cancel(); <-done }()
		synctest.Wait()
		if x.feed.calls != 0 || !x.record(t).SyncPaused {
			t.Fatal("offline drop ignored")
		}
		followOK(t, x.SetCollection(ctx, x.f.Subject, domain.Doing))
		x.wakeFollows()
		x.wakeFollows()
		synctest.Wait()
		if x.feed.calls != 1 || len(x.dl.requests) != 1 || x.record(t).SyncPaused {
			t.Fatal(x.feed.calls, x.dl.requests)
		}
	})
}

func TestFollowAccountReadError(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	followOK(t, x.SaveFollow(ctx, x.f))
	x.d.Vault = &ratingVault{data: []byte("invalid")}
	if err := x.CheckFollow(ctx, 7); domain.CodeOf(err) != domain.CodeInvalidState {
		t.Fatal(err)
	}
	if _, err := x.Follows(ctx); domain.CodeOf(err) != domain.CodeInvalidState {
		t.Fatal(err)
	}
	if id, wait := x.nextFollow(ctx, x.now); id != 0 || wait <= 0 || x.feed.calls != 0 {
		t.Fatal(id, wait, x.feed.calls)
	}
}

type switchingFollowCatalog struct {
	Catalog
	afterRead func()
}

func (c switchingFollowCatalog) SyncRecord(ctx context.Context, owner, subject int) (domain.SyncRecord, error) {
	r, err := c.Catalog.SyncRecord(ctx, owner, subject)
	c.afterRead()
	return r, err
}

func TestFollowOwnerChangesDuringRead(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	x.signInFollow(t)
	followOK(t, x.SaveFollow(ctx, x.f))
	followOK(t, x.EditSync(ctx, 0, []int{7}, 0, func(r *domain.SyncRecord) { r.Status.Value = int(domain.OnHold) }))
	x.Catalog = switchingFollowCatalog{x.db, func() {
		// Neither lock may span the database call.
		if !x.account.vault.TryLock() {
			t.Fatal("vault locked during sync read")
		}
		x.account.vault.Unlock()
		if !x.follows.mu.TryLock() {
			t.Fatal("follow locked during sync read")
		}
		x.follows.mu.Unlock()
		followOK(t, x.SignOut(ctx))
		x.wakeFollows()
	}}
	if err := x.CheckFollow(ctx, 7); domain.CodeOf(err) != domain.CodeCanceled || x.feed.calls != 0 {
		t.Fatal(err, x.feed.calls)
	}
	x.Catalog = x.db
	if !x.record(t).SyncPaused {
		t.Fatal("did not switch back to the local collection")
	}
}
