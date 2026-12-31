package app

import (
	"testing"

	"utsuri/internal/domain"
)

func TestSyncPolicyOptOutBeforeRetry(t *testing.T) {
	ctx := t.Context()
	s := collectionServer{t: t, state: []int{0}, broken: true}
	a := ratingApp(t, s.serve)
	signInRating(t, a)
	ep := syncShow(t, a, 1)[0].Episode.ID
	followOK(t, a.SetWatched(ctx, ep, true))
	if err := a.SyncRatings(ctx); domain.CodeOf(err) != domain.CodeUnavailable {
		t.Fatalf("expected offline lookup, got %v", err)
	}
	r, err := a.SyncRecord(ctx, 5, 9)
	followOK(t, err)
	if !r.Status.Auto || !r.Status.Dirty || r.Status.Sent != nil {
		t.Fatalf("expected an unsent automatic collection: %+v", r.Status)
	}

	followOK(t, a.SetSyncOptions(ctx, domain.SyncOptions{NoAutoCollect: true}))
	s.broken = false
	followOK(t, a.SyncRatings(ctx))
	followOK(t, a.SyncCollections(ctx))
	v, err := a.EpisodeByID(ctx, ep)
	followOK(t, err)
	if !v.Watch.Watched || len(s.writes) != 0 {
		t.Fatalf("opt-out must keep the local watch without creating a collection: watched=%t writes=%v", v.Watch.Watched, s.writes)
	}
}

func TestSyncPolicyMoveSubjectToAnotherSeason(t *testing.T) {
	ctx := t.Context()
	s := collectionServer{t: t, status: int(domain.Doing), state: []int{2}}
	a := ratingApp(t, s.serve)
	signInRating(t, a)
	ep := syncShow(t, a, 1)[0].Episode
	followOK(t, a.SyncCollections(ctx))
	watched := func() bool {
		t.Helper()
		v, err := a.EpisodeByID(ctx, ep.ID)
		followOK(t, err)
		return v.Watch.Watched
	}
	if !watched() {
		t.Fatal("missing initial remote watch")
	}

	// The old subject still belongs to the series, but no longer to this episode.
	m := domain.Metadata{
		SeriesID: ep.SeriesID, Season: 1, Origin: domain.OriginManual,
		Subject:  domain.Subject{ID: 10, Title: "Other", Episodes: 1},
		Episodes: []domain.SubjectEpisode{regularEpisode(21, 1, "2020-01-01")},
		More: []domain.SeasonSubject{{
			Season: 2, Origin: domain.OriginManual,
			Subject:  domain.Subject{ID: 9, Title: "Sky", Episodes: 1},
			Episodes: []domain.SubjectEpisode{regularEpisode(11, 1, "2021-01-01")},
		}},
	}
	saved, err := a.SaveMetadata(ctx, m, "", nil)
	followOK(t, err)
	targets, err := a.seriesTargets(ctx, ep.SeriesID)
	followOK(t, err)
	if !saved || targets[ep.ID].sub.ID != 10 || targets[ep.ID].id != 21 || watched() {
		t.Fatal("season correction did not move the local episode to subject 10")
	}
	followOK(t, a.Rate(ctx, 9, 9))
	if watched() {
		t.Fatal("rating subject 9 restored its watch on an episode now mapped to subject 10")
	}
}

func TestSyncPolicyRateAfterConfirmedRemoval(t *testing.T) {
	ctx := t.Context()
	s := collectionServer{t: t, status: int(domain.Doing), score: 7, state: []int{0}}
	a := ratingApp(t, s.serve)
	signInRating(t, a)
	followOK(t, a.SyncCollections(ctx))
	s.status, s.score = 0, 0
	for range 2 {
		followOK(t, a.SyncCollections(ctx))
	}
	r, err := a.SyncRecord(ctx, 5, 9)
	followOK(t, err)
	if r.Status.Value != 0 || r.Pending() || len(s.writes) != 0 {
		t.Fatalf("expected a confirmed remote removal: %+v writes=%v", r, s.writes)
	}

	followOK(t, a.Rate(ctx, 9, 8))
	followOK(t, a.SyncRatings(ctx))
	followOK(t, a.SyncCollections(ctx))
	r, err = a.SyncRecord(ctx, 5, 9)
	followOK(t, err)
	if r.Score.Value != 8 || r.Score.Dirty || s.score != 8 {
		t.Fatalf("new rating stalled after removal: missing=%t score=%+v writes=%v", r.Missing, r.Score, s.writes)
	}
}
