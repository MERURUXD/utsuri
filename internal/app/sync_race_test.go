package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"utsuri/internal/domain"
)

// Another process replaces the saved login just after the owner lookup.
type switchingSyncVault struct {
	ratingVault
	next []byte
}

func (v *switchingSyncVault) Get(key string) ([]byte, error) {
	data, err := v.ratingVault.Get(key)
	if v.next != nil {
		v.data, v.next = v.next, nil
	}
	return data, err
}

func allowSyncCancellation(t *testing.T, err error) {
	t.Helper()
	if err != nil && !errors.Is(err, context.Canceled) && domain.CodeOf(err) != domain.CodeCanceled {
		t.Fatal(err)
	}
}

func TestSyncRaceVaultSwitch(t *testing.T) {
	ctx := t.Context()
	var wrongAccount []string
	s := collectionServer{t: t}
	a := ratingApp(t, func(r *http.Request) (int, string) {
		if r.Header.Get("Authorization") != "Bearer dummy" {
			wrongAccount = append(wrongAccount, r.Method+" "+r.URL.Path)
			// Let a mistaken write succeed to catch an incorrect acknowledgement too.
			if r.Method == http.MethodGet {
				return 404, ""
			}
			return 204, ""
		}
		return s.serve(r)
	})
	v := &switchingSyncVault{}
	a.d.Vault = v
	signInRating(t, a)
	followOK(t, a.SetCollection(ctx, domain.Subject{ID: 9}, domain.Wish))
	bob, err := json.Marshal(credentials{Account: domain.Account{ID: 6, Name: "bob"},
		Access: "other", Refresh: "other", Expires: a.d.Clock().Add(72 * time.Hour)})
	followOK(t, err)
	v.next = bob
	allowSyncCancellation(t, a.SyncRatings(ctx))
	if v.next != nil {
		t.Fatal("sync never read the vault")
	}
	if len(wrongAccount) != 0 {
		t.Errorf("used Bob's token for Alice's queue: %v", wrongAccount)
	}
	r, err := a.SyncRecord(ctx, 5, 9)
	followOK(t, err)
	if s.status == 0 && (!r.Status.Dirty || r.Status.Value != int(domain.Wish)) {
		t.Fatalf("Alice's edit disappeared without her POST: %+v", r.Status)
	}
	signInRating(t, a)
	followOK(t, a.SyncRatings(ctx))
	if !slices.Equal(s.writes, []string{"POST 1"}) {
		t.Fatalf("expected exactly one write as Alice, got %v", s.writes)
	}
}

func TestSyncRaceRecollectAfterDeletion(t *testing.T) {
	for _, name := range []string{"keep local", "manual recollection"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			s := collectionServer{t: t, status: int(domain.Doing), state: []int{0}}
			a := ratingApp(t, s.serve)
			signInRating(t, a)
			followOK(t, a.SyncCollections(ctx))
			sub := domain.Subject{ID: 9, Title: "Sky"}
			if name == "keep local" {
				followOK(t, a.SetCollection(ctx, sub, domain.Wish))
			}
			s.status = 0
			// Confirm the deletion with two inventories and a single lookup.
			followOK(t, a.SyncCollections(ctx))
			followOK(t, a.SyncCollections(ctx))
			if len(s.writes) != 0 {
				t.Fatalf("recreated before consent: %v", s.writes)
			}
			conflicts, err := a.SyncConflicts(ctx)
			followOK(t, err)
			if name == "keep local" {
				want := SyncConflict{Account: 5, Subject: 9, Local: int(domain.Wish), Remote: 0}
				if !slices.Equal(conflicts, []SyncConflict{want}) {
					t.Fatalf("deletion conflict: %+v", conflicts)
				}
				followOK(t, a.ResolveSyncConflict(ctx, conflicts[0], true))
			} else {
				r, err := a.SyncRecord(ctx, 5, 9)
				followOK(t, err)
				if len(conflicts) != 0 || r.Status.Value != 0 || r.Pending() {
					t.Fatalf("expected clean deletion: %+v, conflicts %v", r.Status, conflicts)
				}
				followOK(t, a.SetCollection(ctx, sub, domain.Wish))
			}
			followOK(t, a.SyncRatings(ctx))
			followOK(t, a.SyncCollections(ctx))
			r, err := a.SyncRecord(ctx, 5, 9)
			followOK(t, err)
			if !slices.Equal(s.writes, []string{"POST 1"}) || !s.private || r.Pending() || r.Missing || r.Status.Value != int(domain.Wish) {
				t.Fatalf("recollection: writes %v, private %t, record %+v", s.writes, s.private, r)
			}
		})
	}
}

func TestSyncRaceUndoDuringEpisodeRead(t *testing.T) {
	ctx := t.Context()
	s := collectionServer{t: t, status: int(domain.Doing), state: []int{0}}
	a := ratingApp(t, s.serve)
	signInRating(t, a)
	ep := syncShow(t, a, 1)[0].Episode.ID
	followOK(t, a.SyncCollections(ctx))
	followOK(t, a.SetWatched(ctx, ep, true))
	undone := false
	a.d.OAuth.Transport = subjectHTTP(func(r *http.Request) (int, string) {
		if !undone && r.Method == http.MethodGet && r.URL.Path == "/v0/users/-/collections/9/episodes" {
			undone = true
			followOK(t, a.SetWatched(ctx, ep, false))
		}
		return s.serve(r)
	})
	followOK(t, a.SyncCollections(ctx))
	if !undone {
		t.Fatal("did not reach the episode read")
	}
	// A compensating unwatch on the next pass cannot undo a timeline event.
	followOK(t, a.SyncCollections(ctx))
	got, err := a.EpisodeByID(ctx, ep)
	followOK(t, err)
	if got.Watch.Watched || s.state[0] != 0 || s.status != int(domain.Doing) ||
		slices.Contains(s.writes, "episodes [11] 2") || slices.Contains(s.writes, "PATCH 2") {
		t.Fatalf("undo lost: local watched %t, remote %v, status %d, writes %v", got.Watch.Watched, s.state, s.status, s.writes)
	}
}

func TestSyncRaceUndoBetweenEpisodeBatches(t *testing.T) {
	ctx := t.Context()
	s := collectionServer{t: t, status: int(domain.Doing), state: []int{2, 0}}
	a := ratingApp(t, s.serve)
	signInRating(t, a)
	eps := syncShow(t, a, 2)
	followOK(t, a.SyncCollections(ctx))
	followOK(t, a.SetWatched(ctx, eps[0].Episode.ID, false))
	followOK(t, a.SetWatched(ctx, eps[1].Episode.ID, true))

	// The first PATCH clears episode 11. Undo 12 before its batch starts.
	s.afterWrite = func() {
		s.afterWrite = nil
		if !slices.Equal(s.writes, []string{"episodes [11] 0"}) {
			t.Fatalf("unexpected first batch: %v", s.writes)
		}
		followOK(t, a.SetWatched(ctx, eps[1].Episode.ID, false))
	}
	followOK(t, a.SyncCollections(ctx))
	if s.afterWrite != nil {
		t.Fatal("first batch never ran")
	}
	// A later compensating PATCH must not hide a stale upload.
	followOK(t, a.SyncCollections(ctx))
	got, err := a.EpisodeByID(ctx, eps[1].Episode.ID)
	followOK(t, err)
	if got.Watch.Watched || !slices.Equal(s.state, []int{0, 0}) || !slices.Equal(s.writes, []string{"episodes [11] 0"}) {
		t.Fatalf("undo between batches lost: local watched %t, remote %v, writes %v", got.Watch.Watched, s.state, s.writes)
	}
}

func TestSyncRaceRelinkBeforeRetry(t *testing.T) {
	ctx := t.Context()
	s := collectionServer{t: t, state: []int{0}, broken: true}
	a := ratingApp(t, s.serve)
	signInRating(t, a)
	ep := syncShow(t, a, 1)[0].Episode
	followOK(t, a.SetWatched(ctx, ep.ID, true))
	if err := a.SyncRatings(ctx); domain.CodeOf(err) != domain.CodeUnavailable {
		t.Fatalf("expected offline queue, got %v", err)
	}
	r, err := a.SyncRecord(ctx, 5, 9)
	followOK(t, err)
	if !r.Status.Dirty || !r.Status.Auto || r.Episodes[11] == nil || !r.Episodes[11].Dirty {
		t.Fatalf("missing automatic edits before relink: %+v", r)
	}
	m := domain.Metadata{SeriesID: ep.SeriesID, Season: 1, Origin: domain.OriginManual,
		Subject:  domain.Subject{ID: 10, Title: "Other", Episodes: 1},
		Episodes: []domain.SubjectEpisode{regularEpisode(21, 1, "2020-01-01")}}
	saved, err := a.SaveMetadata(ctx, m, "", nil)
	followOK(t, err)
	if !saved {
		t.Fatal("manual correction was not applied")
	}
	s.broken = false
	for range 2 {
		if err := a.SyncRatings(ctx); err != nil && domain.CodeOf(err) != domain.CodeConflict {
			t.Fatal(err)
		}
	}
	if len(s.writes) != 0 {
		t.Fatalf("stale watch created a collection or changed progress after relink: %v", s.writes)
	}
}

func TestSyncRaceOptionsDuringLookup(t *testing.T) {
	for _, name := range []string{"disable", "make private"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			s := collectionServer{t: t}
			a := ratingApp(t, s.serve)
			signInRating(t, a)
			followOK(t, a.SetSyncOptions(ctx, domain.SyncOptions{Public: true}))
			followOK(t, a.SetCollection(ctx, domain.Subject{ID: 9}, domain.Wish))
			next := domain.SyncOptions{}
			if name == "disable" {
				next = domain.SyncOptions{Disabled: true, Public: true}
			}
			changed := false
			a.d.OAuth.Transport = subjectHTTP(func(r *http.Request) (int, string) {
				if !changed && r.Method == http.MethodGet && r.URL.Path == "/v0/users/alice/collections/9" {
					changed = true
					allowSyncCancellation(t, a.SetSyncOptions(ctx, next))
				}
				return s.serve(r)
			})
			allowSyncCancellation(t, a.SyncRatings(ctx))
			got, err := a.SyncOptions(ctx)
			followOK(t, err)
			if !changed || got != next {
				t.Fatalf("options change during GET: changed %t, got %+v, want %+v", changed, got, next)
			}
			if next.Disabled {
				followOK(t, a.SyncRatings(ctx))
				if len(s.writes) != 0 {
					t.Fatalf("wrote after disabling sync: %v", s.writes)
				}
				followOK(t, a.SetSyncOptions(ctx, domain.SyncOptions{}))
			}
			followOK(t, a.SyncRatings(ctx))
			if !s.private || !slices.Equal(s.writes, []string{"POST 1"}) {
				t.Fatalf("expected a single private creation, got %v, private %t", s.writes, s.private)
			}
		})
	}
}
