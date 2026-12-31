package app

import (
	"context"
	"slices"
	"testing"

	"utsuri/internal/domain"
)

// Each App gets its own stand-in for the currently signed-in account.
func (x *followFixture) syncFor(t *testing.T, state *followSyncState) {
	t.Helper()
	x.follows.readSync = func(_ context.Context, subject int) (followSyncState, error) {
		if subject != 7 {
			t.Fatalf("wrong subject %d", subject)
		}
		return *state, nil
	}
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
			x.syncFor(t, &followSyncState{Watched: map[int]bool{2: true}})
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
	state := followSyncState{Watched: map[int]bool{1: true}}
	x.syncFor(t, &state)
	followOK(t, x.SaveFollow(ctx, x.f))
	followOK(t, x.CheckFollow(ctx, 7))
	if len(x.dl.requests) != 0 {
		t.Fatal(x.dl.requests)
	}
	state = followSyncState{}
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
	state := followSyncState{Paused: true}
	x.syncFor(t, &state)
	followOK(t, x.CheckFollow(ctx, 7))
	f := x.record(t)
	if id, _ := x.nextFollow(ctx, x.now); id != 0 || x.feed.calls != 0 || !f.SyncPaused || f.Paused {
		t.Fatal(id, f)
	}
	followOK(t, x.SetFollowPaused(ctx, 7, true))
	state.Paused = false
	x.App = New(x.d)
	x.syncFor(t, &state)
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
			var state followSyncState
			x.syncFor(t, &state)
			x.feed.items[0].Torrent = "https://example.invalid/file"
			x.feed.items = append(x.feed.items, releaseFor(2, 0))
			x.feed.before = func(context.Context) {
				if phase == "lookup" {
					state.Paused = true
				}
			}
			x.d.Releases = followTorrent{x.feed, func() {
				switch phase {
				case "torrent":
					state.Paused = true
				case "watched":
					state.Watched = map[int]bool{1: true}
				}
			}}
			x.dl.add = func(domain.Download) error {
				if phase == "accepted" {
					state.Paused = true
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
	state := followSyncState{Watched: map[int]bool{1: true}}
	x.syncFor(t, &state)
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
	x.follows.readSync = func(context.Context, int) (followSyncState, error) {
		return followSyncState{}, domain.E(domain.CodeUnavailable, "sync", nil)
	}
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
	x.syncFor(t, &followSyncState{Watched: map[int]bool{1: true}})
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
	x.follows.readSync = func(_ context.Context, id int) (followSyncState, error) {
		if id == 7 {
			return followSyncState{}, domain.E(domain.CodeUnavailable, "sync", nil)
		}
		return followSyncState{}, nil
	}
	if id, wait := x.nextFollow(ctx, x.now); id != 8 || wait != 0 {
		t.Fatal(id, wait)
	}
}
