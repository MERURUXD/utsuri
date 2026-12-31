package danmaku

import (
	"context"
	"net/http"
	"testing"
	"time"

	"utsuri/internal/domain"
)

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
