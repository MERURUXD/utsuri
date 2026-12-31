package app

import (
	"testing"
	"time"

	"utsuri/internal/domain"
)

func TestFollowReopensMissingOwnership(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	x.dl.list = []domain.Download{{Subject: 7, Title: "Sky - 01", State: domain.DownloadRunning, Hash: "active"}}
	followOK(t, x.SaveFollow(ctx, x.f))
	followOK(t, x.SkipFollowEpisode(ctx, 7, 2, true))
	followOK(t, x.CheckFollow(ctx, 7))
	if !x.FollowComplete(x.record(t)) || len(x.dl.requests) != 0 {
		t.Fatal(x.record(t))
	}
	x.App = New(x.d)
	x.dl.list = nil
	x.now = x.now.Add(48 * time.Hour)
	if id, wait := x.nextFollow(ctx, x.now); id != 7 || wait != 0 {
		t.Fatalf("missing episode never rechecked: %d, %s", id, wait)
	}
	followOK(t, x.CheckFollow(ctx, 7))
	if len(x.dl.requests) != 1 || x.record(t).Episodes[1].State != domain.FollowSkipped {
		t.Fatal(x.record(t))
	}
}

func TestFollowUnlinkedTitleIsNotOwnership(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	addShow(t, x.App, "Sky", [2]int{1, 1})
	followOK(t, x.SaveFollow(ctx, x.f))
	followOK(t, x.CheckFollow(ctx, 7))
	if len(x.dl.requests) != 1 {
		t.Fatalf("unlinked title masked a gap: %+v", x.record(t))
	}
}

func TestFollowRevisionNoticeSurvivesRestart(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	followOK(t, x.SaveFollow(ctx, x.f))
	followOK(t, x.CheckFollow(ctx, 7))
	offers := func(items ...domain.TorrentRelease) int {
		t.Helper()
		x.follows.wake = make(chan struct{}, 1)
		x.follows.events = nil
		x.feed.items = items
		followOK(t, x.CheckFollow(ctx, 7))
		n := 0
		for _, e := range x.follows.events {
			if e.Kind == domain.FollowOffers {
				n++
			}
		}
		return n
	}
	v2 := releaseFor(1, 2)
	if offers(v2, v2) != 1 || offers() != 0 {
		t.Fatal("first correction")
	}
	x.App = New(x.d)
	v2.Hash = "another-mirror"
	if offers(v2) != 0 || offers(releaseFor(1, 3)) != 1 || len(x.dl.requests) != 1 {
		t.Fatal("repeated correction or automatic replacement", x.record(t))
	}
}

func TestFollowOfflineRootIsNotAGap(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	sid := addShow(t, x.App, "Local", [2]int{1, 1})
	followOK(t, x.LinkSubject(ctx, sid, 7))
	eps, err := x.Episodes(ctx, sid)
	followOK(t, err)
	src := eps[0].Assets[0].Sources[0]
	followOK(t, x.SaveFollow(ctx, x.f))
	followOK(t, x.db.FinishScan(ctx, x.root.ID, false, nil))
	followOK(t, x.CheckFollow(ctx, 7))
	if len(x.dl.requests) != 0 || x.record(t).Episodes[0].State != domain.FollowOwned {
		t.Fatal(x.record(t))
	}
	followOK(t, x.db.FinishScan(ctx, x.root.ID, true, []domain.MediaSource{src}))
	followOK(t, x.CheckFollow(ctx, 7))
	if len(x.dl.requests) != 1 {
		t.Fatal(x.record(t))
	}
}

func TestFollowFailedTaskAllowsAlternative(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	followOK(t, x.SaveFollow(ctx, x.f))
	followOK(t, x.CheckFollow(ctx, 7))
	x.dl.list[0].State = domain.DownloadFailed
	followOK(t, x.CheckFollow(ctx, 7))
	if len(x.dl.requests) != 1 || x.record(t).Episodes[0].State != domain.FollowWaiting {
		t.Fatal(x.record(t))
	}
	x.feed.items = append(x.feed.items, releaseFor(1, 2))
	followOK(t, x.CheckFollow(ctx, 7))
	if len(x.dl.requests) != 2 || x.record(t).Episodes[0].Version != 2 {
		t.Fatal(x.record(t))
	}
}

func TestFollowPendingRetryKeepsReceipt(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	followOK(t, x.SaveFollow(ctx, x.f))
	followOK(t, x.CheckFollow(ctx, 7))
	d := &x.dl.list[0]
	d.State, d.Code, d.RetryAt = domain.DownloadFailed, domain.CodeTimeout, x.now.Add(time.Minute)
	x.feed.items = append(x.feed.items, releaseFor(1, 2))
	for _, now := range []time.Time{x.now, d.RetryAt.Add(time.Minute)} {
		x.now = now // A due retry may still be waiting for a free slot.
		followOK(t, x.CheckFollow(ctx, 7))
		e := x.record(t).Episodes[0]
		if len(x.dl.requests) != 1 || e.State != domain.FollowTaken || e.Hash != d.Hash {
			t.Fatalf("replaced pending retry at %v: %+v", now, e)
		}
	}
	d.RetryAt = time.Time{} // The manager has exhausted its retries.
	followOK(t, x.CheckFollow(ctx, 7))
	if len(x.dl.requests) != 2 || x.record(t).Episodes[0].Version != 2 {
		t.Fatal(x.record(t))
	}
}

func TestFollowSeedingFailureKeepsReceipt(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	x.f.Strategy = domain.FollowCollect
	followOK(t, x.SaveFollow(ctx, x.f))
	followOK(t, x.CheckFollow(ctx, 7))
	x.dl.list[0].State = domain.DownloadFailed
	x.dl.list[0].DoneAt = x.now
	x.feed.items = append(x.feed.items, releaseFor(1, 2))
	followOK(t, x.CheckFollow(ctx, 7))
	if len(x.dl.requests) != 1 || x.record(t).Episodes[0].Hash != releaseFor(1, 0).Hash {
		t.Fatal(x.record(t))
	}
}
