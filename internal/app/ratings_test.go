package app

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"utsuri/internal/bangumi"
	"utsuri/internal/domain"
	"utsuri/internal/watch"
)

type ratingVault struct{ data []byte }

func (v *ratingVault) Get(string) ([]byte, error)      { return v.data, nil }
func (v *ratingVault) Set(_ string, data []byte) error { v.data = data; return nil }
func (v *ratingVault) Delete(string) error             { v.data = nil; return nil }

func ratingApp(t *testing.T, api subjectHTTP) *App {
	a, _ := seasonApp(t)
	now := time.Now()
	a.d.Clock = func() time.Time { return now }
	a.d.OAuth = bangumi.OAuth{ClientID: "test", ClientSecret: "dummy", Transport: api}
	a.d.Vault = &ratingVault{}
	a.d.Store = a.Catalog.(watch.Store)
	return a
}

func signInRating(t *testing.T, a *App) {
	followOK(t, a.saveCredentials(t.Context(), credentials{Account: domain.Account{ID: 5, Name: "alice"}, Access: "dummy", Refresh: "test", Expires: a.d.Clock().Add(48 * time.Hour)}))
}

func TestRateCollection(t *testing.T) {
	ctx := t.Context()
	var requests []string
	status := 204
	scores := map[string]int{}
	a := ratingApp(t, func(r *http.Request) (int, string) {
		if r.Header.Get("Authorization") != "Bearer dummy" {
			t.Fatal("authorization")
		}
		body := ""
		if r.Body != nil {
			b, _ := io.ReadAll(r.Body)
			body = string(b)
		}
		if strings.HasSuffix(r.URL.Path, "/episodes") && r.Method == "GET" {
			return 200, `{"total":1,"data":[{"episode":{"id":11,"subject_id":9,"type":0,"ep":1},"type":0,"updated_at":0}]}`
		}
		id := strings.TrimPrefix(r.URL.Path, "/v0/users/-/collections/")
		if r.Method == "GET" {
			id = strings.TrimPrefix(r.URL.Path, "/v0/users/alice/collections/")
			score, ok := scores[id]
			if !ok {
				return 404, ""
			}
			n, _ := strconv.Atoi(id)
			return 200, subjectReply(n, 3, score, true, 1)
		}
		requests = append(requests, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+body))
		if r.Method == "POST" {
			scores[id] = 0
		} else if status == 204 {
			var v struct{ Rate int }
			if err := json.Unmarshal([]byte(body), &v); err != nil {
				t.Fatal(err)
			}
			scores[id] = v.Rate
		}
		return status, `{"error":"dummy"}`
	})
	for _, bad := range [][2]int{{0, 2}, {1, -1}, {1, 11}} {
		if domain.CodeOf(a.Rate(ctx, bad[0], bad[1])) != domain.CodeInvalidArgument {
			t.Fatal(bad)
		}
	}
	followOK(t, a.Rate(ctx, 9, 7))
	followOK(t, a.SyncRatings(ctx))
	followOK(t, a.Rate(ctx, 9, 0))
	signInRating(t, a)
	followOK(t, a.SyncRatings(ctx))
	if len(requests) != 0 {
		t.Fatal(requests)
	}
	id := addShow(t, a, "Blue", [2]int{1, 1})
	m := domain.Metadata{SeriesID: id, Subject: domain.Subject{ID: 9}, Episodes: []domain.SubjectEpisode{regularEpisode(11, 1, "")}, Origin: domain.OriginManual}
	_, err := a.SaveMetadata(ctx, m, "", nil)
	followOK(t, err)
	eps, err := a.Episodes(ctx, id)
	followOK(t, err)
	followOK(t, a.SetWatched(ctx, eps[0].Episode.ID, true))
	followOK(t, a.Rate(ctx, 9, 8))
	if changed, err := a.PullRating(ctx, 9); changed || err != nil {
		t.Fatal(changed, err)
	}
	followOK(t, a.SyncRatings(ctx))
	followOK(t, a.Rate(ctx, 9, 0))
	followOK(t, a.SyncRatings(ctx))
	scores["9"] = 9
	if changed, err := a.PullRating(ctx, 9); !changed || err != nil {
		t.Fatal(changed, err)
	}
	r, err := a.Rating(ctx, 9)
	if err != nil || r.Score != 9 || r.Pending {
		t.Fatal(r, err)
	}
	followOK(t, a.Rate(ctx, 10, 4))
	followOK(t, a.SyncRatings(ctx))
	expect(t, strings.Join(requests, "\n"), `POST /v0/users/-/collections/9 {"type":3,"private":true}
PATCH /v0/users/-/collections/9 {"rate":8}
PATCH /v0/users/-/collections/9/episodes {"episode_id":[11],"type":2}
PATCH /v0/users/-/collections/9 {"rate":0}
POST /v0/users/-/collections/10 {"type":3,"private":true}
PATCH /v0/users/-/collections/10 {"rate":4}`)
	status = 401
	followOK(t, a.Rate(ctx, 9, 5))
	if err := a.SyncRatings(ctx); err == nil || strings.Contains(err.Error(), "dummy") {
		t.Fatal(err)
	}
	if r, err := a.Rating(ctx, 9); err != nil || !r.Pending {
		t.Fatal(r, err)
	}
}

func TestRatingInFlight(t *testing.T) {
	ctx := t.Context()
	for _, pull := range []bool{false, true} {
		started, release := make(chan struct{}), make(chan struct{})
		calls := 0
		score := 0
		a := ratingApp(t, func(r *http.Request) (int, string) {
			if r.Method == "GET" {
				if pull && calls == 0 {
					calls++
					close(started)
					<-release
				}
				return 200, subjectReply(7, 3, score, true, 1)
			}
			calls++
			if !pull && calls == 1 {
				close(started)
				<-release
			}
			var payload map[string]int
			if json.NewDecoder(r.Body).Decode(&payload) != nil || len(payload) != 1 {
				t.Error("unexpected patch")
			}
			score = payload["rate"]
			return 204, ""
		})
		signInRating(t, a)
		if !pull {
			followOK(t, a.Rate(ctx, 7, 6))
		}
		done := make(chan error)
		go func() {
			if pull {
				_, err := a.PullRating(ctx, 7)
				done <- err
			} else {
				done <- a.SyncRatings(ctx)
			}
		}()
		<-started
		followOK(t, a.Rate(ctx, 7, 8))
		if !pull {
			followOK(t, a.Rate(ctx, 7, 0))
		}
		close(release)
		followOK(t, <-done)
		r, err := a.Rating(ctx, 7)
		if err != nil || !r.Pending || pull && r.Score != 8 || !pull && r.Score != 0 {
			t.Fatal(r, err)
		}
		go func() { done <- a.SyncRatings(ctx) }()
		followOK(t, a.SyncRatings(ctx))
		followOK(t, <-done)
		if calls != 2 {
			t.Fatal(calls)
		}
	}
}

func TestCountsDue(t *testing.T) {
	now := time.Now()
	sub := domain.Subject{ID: 1, Votes: 1}
	if subjectDue(sub, domain.OriginManual, now.Add(-23*time.Hour), now) || !subjectDue(sub, domain.OriginManual, now.Add(-day), now) {
		t.Fatal("daily refresh")
	}
	sub.Counts[0] = 1
	if subjectDue(sub, domain.OriginManual, now.Add(-day), now) {
		t.Fatal("already filled")
	}
}

func TestRefusedRatingHoldsUpNoOther(t *testing.T) {
	ctx := t.Context()
	a := ratingApp(t, func(r *http.Request) (int, string) {
		if strings.HasSuffix(r.URL.Path, "/9") {
			return 400, "{}"
		}
		if r.Method == "GET" {
			return 200, subjectReply(10, 3, 0, true, 1)
		}
		return 204, ""
	})
	signInRating(t, a)
	followOK(t, a.Rate(ctx, 9, 8))
	followOK(t, a.Rate(ctx, 10, 4))
	if err := a.SyncRatings(ctx); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatal(err)
	}
	for subject, pending := range map[int]bool{9: true, 10: false} {
		if r, err := a.Rating(ctx, subject); err != nil || r.Pending != pending {
			t.Fatal(r, err)
		}
	}
}
