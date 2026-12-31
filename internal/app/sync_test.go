package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/watch"
)

type collectionServer struct {
	t             *testing.T
	status, score int
	private       bool
	state         []int
	writes        []string
	afterWrite    func()
	broken, lose  bool
}

func subjectReply(id, status, score int, private bool, n int) string {
	return fmt.Sprintf(`{"subject_id":%d,"subject_type":2,"type":%d,"private":%t,"rate":%d,"updated_at":"2024-02-01T00:00:00Z","subject":{"id":%d,"type":2,"name":"Sky %d","eps":%d,"date":"2020-01-01"}}`, id, status, private, score, id, id, n)
}

func (s *collectionServer) serve(r *http.Request) (int, string) {
	if r.Header.Get("Authorization") != "Bearer dummy" {
		s.t.Error("wrong account")
		return 401, ""
	}
	if s.broken {
		return 503, ""
	}
	path := r.URL.Path
	episodes := strings.HasSuffix(path, "/episodes")
	if r.Method == "GET" {
		row := subjectReply(9, s.status, s.score, s.private, len(s.state))
		if strings.HasSuffix(path, "/collections") {
			if s.status == 0 {
				return 200, `{"total":0,"data":[]}`
			}
			return 200, `{"total":1,"data":[` + row + "]}"
		}
		if s.status == 0 {
			return 404, ""
		}
		if !episodes {
			return 200, row
		}
		var rows []string
		for i, v := range s.state {
			rows = append(rows, fmt.Sprintf(`{"episode":{"id":%d,"subject_id":9,"type":0,"ep":%d,"airdate":"2020-01-01"},"type":%d,"updated_at":0}`, 11+i, i+1, v))
		}
		return 200, fmt.Sprintf(`{"total":%d,"data":[%s]}`, len(rows), strings.Join(rows, ","))
	}
	var data struct {
		Type, Rate *int
		Private    *bool
		IDs        []int `json:"episode_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
		s.t.Error(err)
		return 400, ""
	}
	if data.Private != nil {
		if r.Method != "POST" {
			s.t.Error("overwrote privacy")
		}
		s.private = *data.Private
	}
	if episodes {
		for _, id := range data.IDs {
			s.state[id-11] = *data.Type
		}
		s.writes = append(s.writes, fmt.Sprint("episodes ", data.IDs, " ", *data.Type))
	} else if data.Type != nil {
		s.status = *data.Type
		s.writes = append(s.writes, r.Method+" "+strconv.Itoa(s.status))
	} else if data.Rate != nil {
		s.score = *data.Rate
		s.writes = append(s.writes, "rate "+strconv.Itoa(s.score))
	}
	if s.afterWrite != nil {
		s.afterWrite()
	}
	if s.lose {
		s.lose = false
		return 503, ""
	}
	return 204, ""
}

func syncShow(t *testing.T, a *App, n int) []domain.EpisodeView {
	t.Helper()
	id := addShow(t, a, "Sky", pairs(1, n)...)
	m := domain.Metadata{SeriesID: id, Season: 1, Subject: domain.Subject{ID: 9, Title: "Sky", Episodes: n}, Origin: domain.OriginManual}
	for i := range n {
		m.Episodes = append(m.Episodes, regularEpisode(11+i, float64(i+1), "2020-01-01"))
	}
	_, err := a.SaveMetadata(t.Context(), m, "", nil)
	followOK(t, err)
	eps, err := a.Episodes(t.Context(), id)
	followOK(t, err)
	return eps
}

func TestSyncLocalFirstAndCompletion(t *testing.T) {
	ctx := t.Context()
	s := collectionServer{t: t, state: []int{0, 0, 0}, broken: true}
	a := ratingApp(t, s.serve)
	signInRating(t, a)
	eps := syncShow(t, a, 3)
	for _, v := range eps[:2] {
		followOK(t, a.SetWatched(ctx, v.Episode.ID, true))
	}
	if a.SyncCollections(ctx) == nil {
		t.Fatal("offline")
	}
	s.broken = false
	followOK(t, a.SyncCollections(ctx))
	if !s.private || !slices.Equal(s.writes, []string{"POST 3", "episodes [11 12] 2"}) {
		t.Fatal(s.private, s.writes)
	}
	followOK(t, a.SetWatched(ctx, eps[2].Episode.ID, true))
	s.lose = true
	if a.SyncCollections(ctx) == nil {
		t.Fatal("lost reply")
	}
	followOK(t, a.SyncCollections(ctx))
	followOK(t, a.SyncCollections(ctx))
	if !slices.Equal(s.writes, []string{"POST 3", "episodes [11 12] 2", "episodes [13] 2", "PATCH 2"}) {
		t.Fatal(s.writes)
	}
	followOK(t, a.SetWatched(ctx, eps[1].Episode.ID, false))
	followOK(t, a.SyncCollections(ctx))
	if s.state[1] != 0 || s.status != 2 {
		t.Fatal(s.writes)
	}
}

func TestSyncRemoteDoesNotInventHistory(t *testing.T) {
	ctx := t.Context()
	s := collectionServer{t: t, status: 3, state: []int{2, 2, 0}}
	a := ratingApp(t, s.serve)
	signInRating(t, a)
	eps := syncShow(t, a, 3)
	asset := eps[0].Assets[0].Asset.ID
	at := a.d.Clock().Add(-time.Hour)
	h := domain.WatchHistory{AssetID: asset, StartedAt: at}
	hid, err := a.d.Store.StartHistory(ctx, h)
	followOK(t, err)
	h.ID = hid
	followOK(t, a.d.Store.SaveCheckpoint(ctx, watch.Checkpoint{History: h, Progress: domain.PlaybackProgress{AssetID: asset, Position: 5 * time.Minute, Duration: 20 * time.Minute}, At: at}))
	followOK(t, a.SyncCollections(ctx))
	got, err := a.EpisodeByID(ctx, eps[0].Episode.ID)
	followOK(t, err)
	if !got.Watch.Watched || got.Watch.Count != 0 || got.Assets[0].Progress.Position != 5*time.Minute {
		t.Fatal(got)
	}
	next, err := a.UpNext(ctx, 3)
	followOK(t, err)
	if len(next) != 1 || next[0].Episode.ID != eps[2].Episode.ID {
		t.Fatal(next)
	}
	s.state[0] = 0
	followOK(t, a.SyncCollections(ctx))
	got, err = a.EpisodeByID(ctx, eps[0].Episode.ID)
	followOK(t, err)
	if got.Watch.Watched || got.Assets[0].Progress.Position != 5*time.Minute || len(s.writes) > 0 {
		t.Fatal(got, s.writes)
	}
	plays, err := a.History(ctx, 0, 0)
	followOK(t, err)
	if len(plays) != 1 {
		t.Fatal(plays)
	}
	followOK(t, a.SignOut(ctx))
	got, err = a.EpisodeByID(ctx, eps[1].Episode.ID)
	followOK(t, err)
	if got.Watch.Watched {
		t.Fatal("signed-out state inherited an import")
	}
}

func TestSyncImportConflictAndAccount(t *testing.T) {
	ctx := t.Context()
	s := collectionServer{t: t, status: 3, score: 5, state: []int{0}}
	a := ratingApp(t, s.serve)
	sub := domain.Subject{ID: 9, Title: "Sky"}
	followOK(t, a.SetCollection(ctx, sub, domain.Wish))
	followOK(t, a.Rate(ctx, 9, 7))
	signInRating(t, a)
	followOK(t, a.SyncCollections(ctx))
	list, err := a.Collection(ctx, "", domain.SortTitle)
	followOK(t, err)
	if len(list) != 1 || list[0].Follow != nil || list[0].Subject().ID != 9 || list[0].Card.Series.ID != 0 {
		t.Fatal(list)
	}
	p, err := a.ImportPreview(ctx)
	followOK(t, err)
	if p.Account != 5 || p.Conflicts != 2 || len(s.writes) > 0 {
		t.Fatal(p, s.writes)
	}
	followOK(t, a.ConfirmImport(ctx, p, true))
	followOK(t, a.SyncCollections(ctx))
	cs, err := a.SyncConflicts(ctx)
	followOK(t, err)
	if len(cs) != 2 || len(s.writes) > 0 {
		t.Fatal(cs, s.writes)
	}
	for _, c := range cs {
		followOK(t, a.ResolveSyncConflict(ctx, c, c.Rating))
	}
	followOK(t, a.SyncCollections(ctx))
	if s.score != 7 || s.status != 3 {
		t.Fatal(s.writes)
	}
	followOK(t, a.Rate(ctx, 9, 8))
	followOK(t, a.SignOut(ctx))
	followOK(t, a.saveCredentials(ctx, credentials{Account: domain.Account{ID: 6, Name: "bob"}, Access: "other", Refresh: "other", Expires: time.Now().Add(72 * time.Hour)}))
	followOK(t, a.SyncRatings(ctx))
	r, err := a.Rating(ctx, 9)
	followOK(t, err)
	if r.Score != 0 || r.Pending {
		t.Fatal(r)
	}
	signInRating(t, a)
	followOK(t, a.SyncRatings(ctx))
	if s.score != 8 {
		t.Fatal(s.writes)
	}
}

func TestSyncCanceledAccount(t *testing.T) {
	ctx := t.Context()
	entered := make(chan struct{})
	a := ratingApp(t, func(r *http.Request) (int, string) {
		close(entered)
		<-r.Context().Done()
		return 200, `{"total":0,"data":[]}`
	})
	signInRating(t, a)
	done := make(chan error, 1)
	go func() { done <- a.SyncCollections(ctx) }()
	<-entered
	followOK(t, a.SignOut(context.Background()))
	if err := <-done; err == nil {
		t.Fatal("retired session succeeded")
	}
}

func TestSyncLargeCollectionUsesBoundedBackgroundReads(t *testing.T) {
	ctx := t.Context()
	const total = 2050
	pages, details := 0, 0
	a := ratingApp(t, func(r *http.Request) (int, string) {
		if r.Method != "GET" {
			t.Fatal("unexpected write")
		}
		if strings.HasSuffix(r.URL.Path, "/collections") {
			pages++
			offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
			limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
			var rows []string
			for i := offset + 1; i <= min(total, offset+limit); i++ {
				status := 2
				if i == total {
					status = 3
				}
				rows = append(rows, subjectReply(i, status, 0, true, 12))
			}
			return 200, fmt.Sprintf(`{"total":%d,"offset":%d,"data":[%s]}`, total, offset, strings.Join(rows, ","))
		}
		if strings.HasSuffix(r.URL.Path, "/episodes") {
			details++
			if details == 1 && !strings.Contains(r.URL.Path, "/2050/") {
				t.Fatal("backlog before active titles", r.URL)
			}
			return 200, `{"total":0,"data":[]}`
		}
		parts := strings.Split(r.URL.Path, "/")
		id, _ := strconv.Atoi(parts[len(parts)-1])
		return 200, subjectReply(id, 2, 0, true, 12)
	})
	signInRating(t, a)
	for pass := 1; pass <= 2; pass++ {
		changed, err := a.syncCollections(ctx, syncScheduled, 0)
		followOK(t, err)
		if pages != 41 || details != pass*4 || changed != (pass == 1) {
			t.Fatal(pass, pages, details, changed)
		}
		titles, err := a.Collection(ctx, "", domain.SortTitle)
		followOK(t, err)
		if len(titles) != total {
			t.Fatal(len(titles))
		}
	}
}

func TestSyncLocalWatchBeforeFirstLogin(t *testing.T) {
	ctx := t.Context()
	s := collectionServer{t: t, status: 3, state: []int{0, 0}}
	a := ratingApp(t, s.serve)
	eps := syncShow(t, a, 2)
	id := eps[0].Episode.ID
	followOK(t, a.SetWatched(ctx, id, true))
	signInRating(t, a)
	followOK(t, a.SyncCollections(ctx))
	v, err := a.EpisodeByID(ctx, id)
	followOK(t, err)
	if !v.Watch.Watched || len(s.writes) > 0 {
		t.Fatal(v.Watch, s.writes)
	}
	preview, err := a.ImportPreview(ctx)
	followOK(t, err)
	if preview.Episodes != 1 {
		t.Fatal(preview)
	}
	followOK(t, a.ConfirmImport(ctx, preview, true))
	followOK(t, a.SyncCollections(ctx))
	if !slices.Equal(s.writes, []string{"episodes [11] 2"}) {
		t.Fatal(s.writes)
	}
}

func TestSyncQueuedActionBelongsToVisibleAccount(t *testing.T) {
	a := ratingApp(t, nil)
	ctx := ForAccount(t.Context(), 0)
	signInRating(t, a)
	for _, err := range []error{a.SetWatched(ctx, 1, true), a.Rate(ctx, 9, 8), a.SetCollection(ctx, domain.Subject{ID: 9}, domain.Doing), a.SetSyncOptions(ctx, domain.SyncOptions{Public: true})} {
		if domain.CodeOf(err) != domain.CodeCanceled {
			t.Fatal(err)
		}
	}
	rows, err := a.SyncRecords(t.Context(), 5, false)
	followOK(t, err)
	if len(rows) > 0 {
		t.Fatal(rows)
	}
}

func TestSyncPlaybackOwnerSurvivesSwitch(t *testing.T) {
	ctx := t.Context()
	a := ratingApp(t, nil)
	e := syncShow(t, a, 1)[0]
	at := a.d.Clock()
	h := domain.WatchHistory{AssetID: e.Assets[0].Asset.ID, StartedAt: at}
	id, err := a.d.Store.StartHistory(ctx, h)
	followOK(t, err)
	h.ID = id
	owner := a.currentOwner()
	signInRating(t, a)
	followOK(t, a.d.Store.SaveCheckpoint(ctx, watch.Checkpoint{History: h, Progress: domain.PlaybackProgress{AssetID: h.AssetID}, At: at, Completed: true, Owner: &owner}))
	for _, user := range []int{0, 5} {
		rows, err := a.WatchChanges(ctx, user)
		followOK(t, err)
		if (len(rows) == 1) != (user == 0) {
			t.Fatal(user, rows)
		}
	}
}
