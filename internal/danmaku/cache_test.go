package danmaku

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"utsuri/internal/domain"
)

func TestBangumiStaleCacheOnOutage(t *testing.T) {
	ctx := t.Context()
	now := time.Unix(1735660800, 0)
	calls, status := 0, http.StatusOK
	body := `{"success":true,"bangumi":null}`
	c := &Client{Dir: t.TempDir(), Now: func() time.Time { return now },
		HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			calls++
			return response(status, body), nil
		})}}
	for range 2 {
		if _, err := c.BangumiBySubject(ctx, 7, false); domain.CodeOf(err) != domain.CodeNotFound {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatal("did not reuse a fresh negative mapping")
	}
	body = `{"success":true,"bangumi":{"animeId":42}}`
	_, err := c.BangumiByID(ctx, 42, false)
	check(t, err)

	now, status = now.Add(13*time.Hour), http.StatusServiceUnavailable
	if _, err := c.BangumiBySubject(ctx, 7, false); domain.CodeOf(err) != domain.CodeUnavailable || !strings.Contains(err.Error(), http.StatusText(status)) {
		t.Errorf("stale negative mapping hid the outage: %v", err)
	}
	if show, err := c.BangumiByID(ctx, 42, false); err != nil || show.ID != 42 || calls != 4 {
		t.Fatalf("lost offline mapping: %v, %v, calls %d", show, err, calls)
	}
}

func TestCacheOverlappingLookups(t *testing.T) {
	for _, tc := range []struct {
		name    string
		subject int
		status  int
		want    int64
	}{
		{"same key", 7, 200, 74},
		{"other key", 8, 200, 42},
		{"failed refresh", 7, 503, 42},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			started, release := make(chan struct{}), make(chan struct{})
			calls := 0
			c := &Client{Dir: t.TempDir(), HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				if calls == 1 {
					close(started)
					<-release
					return response(200, `{"bangumi":{"animeId":42}}`), nil
				}
				return response(tc.status, `{"bangumi":{"animeId":74}}`), nil
			})}}
			var wg sync.WaitGroup
			wg.Go(func() {
				if show, err := c.BangumiBySubject(ctx, 7, false); err != nil || show.ID != 42 {
					t.Errorf("first lookup: %v, %v", show, err)
				}
			})
			<-started
			show, err := c.BangumiBySubject(ctx, tc.subject, true)
			close(release)
			wg.Wait()
			if tc.status == 200 {
				check(t, err)
				if show.ID != 74 {
					t.Fatal("refresh returned", show)
				}
			} else if domain.CodeOf(err) != domain.CodeUnavailable {
				t.Fatalf("refresh: %v, %v", show, err)
			}
			reopened := &Client{Dir: c.Dir, HTTP: c.HTTP}
			if show, err := reopened.BangumiBySubject(ctx, 7, false); err != nil || show.ID != tc.want || calls != 2 {
				t.Fatalf("disk cache: %v, %v, calls %d, want ID %d without a request", show, err, calls, tc.want)
			}
		})
	}
}

func TestCacheReleasesFinishedKeys(t *testing.T) {
	b := &Bilibili{Dir: t.TempDir(), HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(200, `<i><d p="1,1,25,1">good</d></i>`), nil
	})}}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			if _, _, err := b.Comments(t.Context(), int64(i%4+1), true); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := len(b.writes.active); n != 0 {
		t.Fatalf("kept %d keys after all requests finished", n)
	}
}

func TestCommentCacheKeepsLastUsableAnswer(t *testing.T) {
	for _, service := range []domain.DanmakuService{domain.Dandanplay, domain.Bilibili} {
		t.Run(string(service), func(t *testing.T) {
			ctx := t.Context()
			dir := t.TempDir()
			first := time.Unix(1735660800, 0)
			now := first
			clock := func() time.Time { return now }
			good, empty := `{"comments":[{"p":"1,1,1","m":"good"}]}`, `{"comments":[{"p":"1,7,1","m":"script"}]}`
			if service == domain.Bilibili {
				good, empty = `<i><d p="1,1,25,1">good</d></i>`, `<i/>`
			}
			body := good
			var cancel context.CancelFunc
			httpClient := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				if cancel != nil {
					cancel()
				}
				return response(200, body), nil
			})}
			get := (&Client{Dir: dir, Now: clock, HTTP: httpClient}).Comments
			if service == domain.Bilibili {
				get = (&Bilibili{Dir: dir, Now: clock, HTTP: httpClient}).Comments
			}
			checkCached := func() {
				t.Helper()
				list, at, err := get(ctx, 1, false)
				if err != nil || len(list) != 1 || list[0].Text != "good" || !at.Equal(first) {
					t.Fatalf("lost cached comments: %v %v %v", list, at, err)
				}
			}
			checkCached()
			now, body = first.Add(freshFor+time.Hour), empty
			checkCached()
			if list, _, err := get(ctx, 2, false); err != nil || len(list) != 0 {
				t.Fatalf("empty without cache: %v %v", list, err)
			}
			if _, _, err := get(ctx, 1, true); err != nil {
				t.Fatal(err)
			}
			body = "invalid"
			checkCached()

			late, stop := context.WithCancel(ctx)
			defer stop()
			body, cancel = good, stop
			if _, _, err := get(late, 1, true); domain.CodeOf(err) != domain.CodeCanceled {
				t.Fatalf("accepted late response: %v", err)
			}
			body, cancel = "invalid", nil
			checkCached()
		})
	}
}
