package bangumi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"utsuri/internal/domain"
)

type exchange struct {
	request, body string
	status        int
	reply         string
}

// Use the OAuth transport boundary so even the original host, escaped path
// and redirect policy are exercised without sending credentials anywhere.
func collectionService(t *testing.T, steps ...exchange) OAuth {
	t.Helper()
	t.Cleanup(func() {
		if len(steps) != 0 {
			t.Errorf("%d missing requests, next %s", len(steps), steps[0].request)
		}
	})
	return OAuth{Transport: oauthTransport(func(r *http.Request) (*http.Response, error) {
		got := r.Method + " " + r.URL.RequestURI()
		if len(steps) == 0 {
			t.Fatalf("unexpected request %s", got)
		}
		step := steps[0]
		steps = steps[1:]
		if got != step.request || r.URL.Scheme != "https" || r.URL.Host != "api.bgm.tv" || r.Header.Get("Authorization") != "Bearer test" || r.UserAgent() != "utsuri" {
			t.Fatalf("request %s, want %s with OAuth headers", got, step.request)
		}
		if step.body == "" {
			if r.Body != nil || r.Header.Get("Content-Type") != "" {
				t.Fatal("unexpected body")
			}
		} else {
			if r.Body == nil || r.Header.Get("Content-Type") != "application/json" {
				t.Fatal("expected JSON")
			}
			defer r.Body.Close()
			body, err := io.ReadAll(r.Body)
			var actual, want any
			if err != nil || json.Unmarshal(body, &actual) != nil || json.Unmarshal([]byte(step.body), &want) != nil || !reflect.DeepEqual(actual, want) {
				t.Fatalf("%s body %s, want %s", got, body, step.body)
			}
		}
		return oauthReply(step.status, step.reply), nil
	})}
}

const (
	anime          = `{"subject_id":7,"subject_type":2,"type":3,"private":true,"rate":8,"updated_at":"2026-01-02T03:04:05.123+08:00","subject":{"id":7,"type":2,"name":" A &amp; B ","name_cn":"甲","short_summary":"&lt;short","images":{"common":"c"},"date":"2025-01-01","eps":12,"score":7.5,"rank":8,"tags":[{"name":"tag"}]}}`
	noDetails      = `{"subject_id":8,"subject_type":2,"type":1,"private":false,"rate":0,"updated_at":"2026-01-02T03:04:05Z"}`
	collectionsGET = "GET /v0/users/user/collections?subject_type=2&limit=50&offset="
	episodesGET    = "GET /v0/users/-/collections/7/episodes?limit=100&offset="
)

func TestOAuthCollections(t *testing.T) {
	ctx := t.Context()
	o := collectionService(t,
		exchange{collectionsGET + "0", "", 200, `{"total":2,"offset":0,"data":[` + anime + `]}`},
		exchange{collectionsGET + "1", "", 200, strings.Repeat(" ", 65536) + `{"total":2,"offset":1,"data":[` + anime + "," + noDetails + `]}`},
		exchange{"GET /v0/users/a%2Fb%3F/collections/8", "", 200, noDetails},
		exchange{"GET /v0/users/user/collections/7", "", 200, anime},
		exchange{collectionsGET + "0", "", 200, `{"total":0,"data":[]}`},
	)
	list, err := o.Collections(ctx, "test", "user")
	if err != nil || len(list) != 2 {
		t.Fatal(list, err)
	}
	want := domain.Subject{ID: 7, Kind: domain.SeriesUnknown, Original: "A & B", Title: "甲", Summary: "<short", AirDate: "2025-01-01", Episodes: 12, Score: 7.5, Rank: 8, Tags: []string{"tag"}, CoverURL: "c", URL: "https://bgm.tv/subject/7"}
	first := list[0]
	if !reflect.DeepEqual(first.Subject, want) || first.Type != domain.Doing || first.Rate != 8 || !first.Private || !first.UpdatedAt.Equal(time.Date(2026, 1, 1, 19, 4, 5, 123000000, time.UTC)) {
		t.Fatalf("first %+v", first)
	}
	if list[1].Subject.ID != 8 || list[1].Type != domain.Wish || list[1].Private || list[1].Rate != 0 {
		t.Fatal(list[1])
	}
	single, err := o.Collection(ctx, "test", "a/b?", 8)
	if err != nil || !reflect.DeepEqual(single, list[1]) {
		t.Fatal(single, err)
	}
	single, err = o.Collection(ctx, "test", "user", 7)
	if err != nil || !reflect.DeepEqual(single, first) {
		t.Fatal(single, err)
	}
	if empty, err := o.Collections(ctx, "test", "user"); err != nil || len(empty) != 0 {
		t.Fatal(empty, err)
	}
}

func TestOAuthEpisodeStates(t *testing.T) {
	o := collectionService(t,
		exchange{episodesGET + "0", "", 200, `{"total":4,"offset":0,"data":[
			{"type":2,"episode":{"id":10,"subject_id":7,"type":0,"name":" A ","name_cn":"甲&amp;乙","airdate":"2026-01-02","sort":28,"ep":1},"updated_at":1700000000},
			{"type":0,"episode":{"id":11,"type":1,"name":"SP","sort":1.5,"ep":9},"updated_at":0}]}`},
		exchange{episodesGET + "2", "", 200, `{"total":4,"offset":2,"data":[
			{"type":1,"episode":{"id":12,"type":2},"updated_at":0},
			{"type":3,"episode":{"id":13,"type":3},"updated_at":0}]}`},
	)
	got, err := o.EpisodeStates(t.Context(), "test", 7)
	want := []domain.EpisodeState{
		{Type: 2, UpdatedAt: time.Unix(1700000000, 0).UTC(), Episode: domain.SubjectEpisode{ID: 10, Kind: domain.EpisodeRegular, Original: "A", Title: "甲&乙", AirDate: "2026-01-02", Sort: 28, Number: 1}},
		{Episode: domain.SubjectEpisode{ID: 11, Kind: domain.EpisodeSpecial, Original: "SP", Title: "SP", Sort: 1.5}},
		{Type: 1, Episode: domain.SubjectEpisode{ID: 12, Kind: domain.EpisodeOpening}},
		{Type: 3, Episode: domain.SubjectEpisode{ID: 13, Kind: domain.EpisodeEnding}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestOAuthCollectionWrites(t *testing.T) {
	ctx := t.Context()
	const patch = "PATCH /v0/users/-/collections/7"
	const post = "POST /v0/users/-/collections/7"
	o := collectionService(t,
		exchange{patch, `{"type":4}`, 204, ""},
		exchange{post, `{"type":1,"private":false}`, 204, ""},
		exchange{post, `{"type":5,"private":true}`, 204, ""},
		exchange{patch + "/episodes", `{"episode_id":[10,12,13],"type":2}`, 204, ""},
		exchange{patch + "/episodes", `{"episode_id":[12],"type":0}`, 204, ""},
		exchange{patch, `{"rate":0}`, 204, ""},
		exchange{post, `{"rate":7,"type":2}`, 204, ""},
		exchange{"GET /v0/users/user/collections/7", "", 200, `{"rate":7}`},
	)
	if err := o.SetCollection(ctx, "test", 7, domain.OnHold, nil); err != nil {
		t.Fatal(err)
	}
	if err := o.SetCollection(ctx, "test", 7, domain.Wish, new(false)); err != nil {
		t.Fatal(err)
	}
	if err := o.SetCollection(ctx, "test", 7, domain.Dropped, new(true)); err != nil {
		t.Fatal(err)
	}
	if err := o.SetEpisodeStates(ctx, "test", 7, []int{10, 12, 13}, 2); err != nil {
		t.Fatal(err)
	}
	if err := o.SetEpisodeStates(ctx, "test", 7, []int{12}, 0); err != nil {
		t.Fatal(err)
	}
	if err := o.SetRating(ctx, "test", 7, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := o.SetRating(ctx, "test", 7, 7, 2); err != nil {
		t.Fatal(err)
	}
	if got, err := o.Rating(ctx, "test", "user", 7); err != nil || got != 7 {
		t.Fatal(got, err)
	}
}

func TestOAuthIncompleteCollections(t *testing.T) {
	first := exchange{collectionsGET + "0", "", 200, `{"total":2,"data":[` + anime + `]}`}
	for name, reply := range map[string]string{
		"empty":         `{"total":2,"data":[]}`,
		"duplicate":     `{"total":2,"data":[` + anime + `]}`,
		"changed total": `{"total":1,"data":[` + noDetails + `]}`,
		"wrong offset":  `{"total":2,"offset":0,"data":[` + noDetails + `]}`,
		"missing total": `{"data":[` + noDetails + `]}`,
		"missing data":  `{"total":2}`,
		"malformed":     `{"total":2,`,
		"invalid item":  `{"total":2,"data":[null]}`,
	} {
		t.Run(name, func(t *testing.T) {
			o := collectionService(t, first, exchange{collectionsGET + "1", "", 200, reply})
			if got, err := o.Collections(t.Context(), "test", "user"); got != nil || domain.CodeOf(err) != domain.CodeUnavailable {
				t.Fatal(got, err)
			}
		})
	}
	o := collectionService(t, first, exchange{collectionsGET + "1", "", 503, ""})
	if got, err := o.Collections(t.Context(), "test", "user"); got != nil || domain.CodeOf(err) != domain.CodeUnavailable {
		t.Fatal(got, err)
	}
}

func TestOAuthInvalidCollectionReplies(t *testing.T) {
	for _, reply := range []string{
		noDetails, strings.Replace(anime, `"id":7`, `"id":9`, 1),
		strings.Replace(anime, `"subject_type":2`, `"subject_type":1`, 1),
		strings.Replace(anime, `"type":3`, `"type":0`, 1),
		strings.Replace(anime, `"rate":8`, `"rate":11`, 1),
		strings.Replace(anime, `"private":true`, `"private":null`, 1),
		strings.Replace(anime, "2026-01-02", "bad", 1),
	} {
		o := collectionService(t, exchange{"GET /v0/users/user/collections/7", "", 200, reply})
		if got, err := o.Collection(t.Context(), "test", "user", 7); domain.CodeOf(err) != domain.CodeUnavailable || got.Subject.ID != 0 {
			t.Fatal(got, err)
		}
	}
	for _, row := range []string{
		`{"type":2,"episode":{"type":0}}`,
		`{"type":2,"episode":{"type":0,"id":9,"subject_id":8}}`,
		`{"episode":{"type":0,"id":9}}`,
		`{"type":4,"episode":{"type":0,"id":9}}`,
		`{"type":0,"episode":{"type":0,"id":9},"updated_at":-1}`,
	} {
		o := collectionService(t, exchange{episodesGET + "0", "", 200, `{"total":1,"data":[` + row + `]}`})
		if got, err := o.EpisodeStates(t.Context(), "test", 7); domain.CodeOf(err) != domain.CodeUnavailable || got != nil {
			t.Fatal(got, err)
		}
	}
}

func TestOAuthCollectionStatus(t *testing.T) {
	for status, want := range map[int]domain.Code{
		400: domain.CodeInvalidArgument, 422: domain.CodeInvalidArgument,
		401: domain.CodeInvalidState, 403: domain.CodeInvalidState, 404: domain.CodeNotFound,
		429: domain.CodeUnavailable, 500: domain.CodeUnavailable, 503: domain.CodeUnavailable,
	} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			o := collectionService(t,
				exchange{"GET /v0/users/personal/collections/7", "", status, strings.Repeat("private", 10000)},
				exchange{"PATCH /v0/users/-/collections/7/episodes", `{"episode_id":[9],"type":2}`, status, "private"},
			)
			_, readErr := o.Collection(t.Context(), "test", "personal", 7)
			writeErr := o.SetEpisodeStates(t.Context(), "test", 7, []int{9}, 2)
			for _, err := range []error{readErr, writeErr} {
				var httpErr *HTTPError
				if domain.CodeOf(err) != want || !errors.As(err, &httpErr) || httpErr.StatusCode != status || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "personal") {
					t.Fatal(err)
				}
			}
		})
	}
	o := collectionService(t, exchange{"PATCH /v0/users/-/collections/7", `{"type":2}`, 200, `{}`})
	if err := o.SetCollection(t.Context(), "test", 7, domain.Done, nil); domain.CodeOf(err) != domain.CodeUnavailable {
		t.Fatal(err)
	}
}

func TestOAuthCollectionValidation(t *testing.T) {
	o := collectionService(t)
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if domain.CodeOf(err) != domain.CodeInvalidArgument {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"", " ", ".", ".."} {
		_, err := o.Collections(ctx, "test", name)
		check(err)
		_, err = o.Collection(ctx, "test", name, 7)
		check(err)
	}
	_, err := o.Collections(ctx, "", "user")
	check(err)
	_, err = o.Collection(ctx, "test", "user", 0)
	check(err)
	_, err = o.EpisodeStates(ctx, "test", -1)
	check(err)
	check(o.SetCollection(ctx, "test", 0, domain.Done, nil))
	check(o.SetCollection(ctx, "test", 7, domain.Uncollected, nil))
	check(o.SetCollection(ctx, "test", 7, 6, new(true)))
	check(o.SetEpisodeStates(ctx, "test", 0, []int{1}, 2))
	check(o.SetEpisodeStates(ctx, "test", 7, nil, 2))
	check(o.SetEpisodeStates(ctx, "test", 7, []int{1, 0}, 2))
	check(o.SetEpisodeStates(ctx, "test", 7, []int{1}, -1))
	check(o.SetEpisodeStates(ctx, "test", 7, []int{1}, 4))
}

func TestOAuthCollectionCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	o := collectionService(t)
	if err := o.SetCollection(ctx, "test", 7, domain.Done, nil); domain.CodeOf(err) != domain.CodeCanceled || !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	ctx, cancel = context.WithTimeout(t.Context(), 0)
	defer cancel()
	if _, err := o.EpisodeStates(ctx, "test", 7); domain.CodeOf(err) != domain.CodeTimeout {
		t.Fatal(err)
	}
}

func TestOAuthEpisodeStatesIncomplete(t *testing.T) {
	const page = `{"total":2,"data":[{"episode":{"id":1,"type":0},"type":2,"updated_at":0}]}`
	for _, second := range []exchange{
		{episodesGET + "1", "", 200, page},
		{episodesGET + "1", "", 429, "slow down"},
		{episodesGET + "1", "", 200, `{"total":0,"data":[]}`},
	} {
		o := collectionService(t, exchange{episodesGET + "0", "", 200, page}, second)
		if got, err := o.EpisodeStates(t.Context(), "test", 7); got != nil || domain.CodeOf(err) != domain.CodeUnavailable {
			t.Fatal(got, err)
		}
	}
}

func TestOAuthCollectionsInterrupted(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	o := OAuth{Transport: oauthTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return oauthReply(200, `{"total":2,"data":[`+anime+`]}`), nil
		}
		cancel()
		return nil, errors.New("private")
	})}
	if got, err := o.Collections(ctx, "test", "user"); got != nil || calls != 2 || !errors.Is(err, context.Canceled) || domain.CodeOf(err) != domain.CodeCanceled || strings.Contains(err.Error(), "private") {
		t.Fatal(got, err)
	}
}

func TestOAuthCollectionsResponseLimit(t *testing.T) {
	o := collectionService(t, exchange{collectionsGET + "0", "", 200, strings.Repeat(" ", 8<<20) + `{"total":0,"data":[]}`})
	if got, err := o.Collections(t.Context(), "test", "user"); got != nil || domain.CodeOf(err) != domain.CodeUnavailable {
		t.Fatal(got, err)
	}
}
