package danmaku

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"utsuri/internal/domain"
)

func TestBangumiLookupBySubjectAndByWork(t *testing.T) {
	ctx := t.Context()
	now := time.Unix(1700000000, 0)
	var paths []string
	body := `{"success":true,"bangumi":{"animeId":15,"animeTitle":"星海","episodes":[
	    {"episodeId":10000000001,"episodeTitle":"正片","episodeNumber":"01","seasonId":23},
	    {"episodeId":10000000002,"episodeTitle":"特典","episodeNumber":"SP1","seasonId":"24"},
	    {"episodeId":10000000003,"episodeNumber":2},
	    {"episodeId":10000000004,"episodeNumber":null}]}}`
	c := &Client{AppID: "test", Secret: "test", Base: "https://api.example", Dir: t.TempDir(), Now: func() time.Time { return now },
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Method != http.MethodGet || r.URL.RawQuery != "" || r.Body != nil || r.Header.Get("X-Signature") == "" {
				t.Errorf("expected signed ID-only lookup, got %s %s", r.Method, r.URL)
			}
			paths = append(paths, r.URL.Path)
			return response(200, body), nil
		})}}
	show, err := c.BangumiBySubject(ctx, 7, false)
	check(t, err)
	if show.ID != 15 || show.Title != "星海" || len(show.Episodes) != 4 || show.Episodes[0].ID != 10000000001 ||
		show.Episodes[0].Number != "01" || show.Episodes[1].Number != "SP1" || show.Episodes[2].Number != "2" || show.Episodes[3].Number != "" {
		t.Fatal(show)
	}
	_, err = c.BangumiBySubject(ctx, 7, false)
	check(t, err)
	_, err = c.BangumiByID(ctx, 15, false)
	check(t, err)
	if !slices.Equal(paths, []string{"/api/v2/bangumi/bgmtv/7", "/api/v2/bangumi/15"}) {
		t.Fatal(paths)
	}
	body = `{"success":true,"bangumi":{"animeId":16,"episodes":[]}}`
	if _, err = c.BangumiByID(ctx, 15, true); domain.CodeOf(err) != domain.CodeUnavailable {
		t.Fatal("wrong ID accepted", err)
	}
	body = `{`
	now = now.Add(2 * freshFor)
	old, err := c.BangumiByID(ctx, 15, false)
	check(t, err)
	if old.ID != 15 || len(old.Episodes) != 4 {
		t.Fatal("lost the last good answer", old)
	}
	if _, err = c.BangumiBySubject(ctx, 7, true); domain.CodeOf(err) != domain.CodeUnavailable {
		t.Fatal("refresh hid failure", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = c.BangumiBySubject(cancelled, 7, false); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, bad := range []int{0, -1} {
		if _, err = c.BangumiBySubject(ctx, bad, false); domain.CodeOf(err) != domain.CodeInvalidArgument {
			t.Fatal(err)
		}
		if _, err = c.BangumiByID(ctx, int64(bad), false); domain.CodeOf(err) != domain.CodeInvalidArgument {
			t.Fatal(err)
		}
	}
}

func TestBangumiUnavailableAndLimited(t *testing.T) {
	ctx := t.Context()
	now := time.Unix(1700000000, 0)
	calls := 0
	status := http.StatusNotFound
	body := ""
	c := &Client{Base: "https://api.example", Now: func() time.Time { return now }, HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return response(status, body, "Retry-After", "60"), nil
	})}}
	if _, err := c.BangumiBySubject(ctx, 3, false); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatal(err)
	}
	status, body = 200, `{"success":true,"bangumi":null}`
	if _, err := c.BangumiBySubject(ctx, 3, false); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatal(err)
	}
	status = 429
	if _, err := c.BangumiBySubject(ctx, 3, false); !errors.Is(err, ErrLimited) {
		t.Fatal(err)
	}
	status, body = 200, `{"success":true,"bangumi":{"animeId":2,"animeTitle":"银河","episodes":[]}}`
	if _, err := c.BangumiByID(ctx, 2, true); !errors.Is(err, ErrLimited) || calls != 3 {
		t.Fatalf("ignored Retry-After: %v, calls %d", err, calls)
	}
	now = now.Add(time.Minute)
	if _, err := c.BangumiByID(ctx, 2, false); err != nil || calls != 4 {
		t.Fatalf("recovery: %v, calls %d", err, calls)
	}
}
