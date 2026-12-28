package bangumi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"utsuri/internal/domain"
)

type metadataTransport func(*http.Request) *http.Response

func (f metadataTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }
func fakeClient(f metadataTransport) *Client                                  { return &Client{HTTP: &http.Client{Transport: f}} }
func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestSubjectRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const item = `{"id":9,"name":"A &amp; B","name_cn":"甲","platform":"WEB","date":"2025-01-01","summary":"a&lt;b","total_episodes":12,"images":{"common":"c","grid":"g"},"rating":{"score":8.1,"total":123,"rank":2,"count":{"1":2,"10":121}},"tags":[{"name":"a&amp;b","count":1}],"infobox":[{"key":"别名","value":[{"v":"X&amp;Y"},{}]},{"key":"别名","value":"XYZ"},{"key":"x","value":true}]}`
		calls := 0
		c := fakeClient(func(r *http.Request) *http.Response {
			calls++
			if r.Header.Get("User-Agent") != "utsuri" || r.URL.Host != "test.invalid" {
				t.Fatal("request headers or base")
			}
			switch r.Method + " " + r.URL.RequestURI() {
			case "POST /v0/search/subjects?limit=7":
				var got, want any
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
					t.Fatal(err)
				}
				json.Unmarshal([]byte(`{"keyword":"A","sort":"match","filter":{"type":[2],"nsfw":false}}`), &want)
				if !reflect.DeepEqual(got, want) {
					t.Fatal(got)
				}
				return response(200, `{"data":[`+item+`,{}]}`)
			case "GET /v0/subjects/9":
				return response(200, item)
			case "GET /v0/episodes?subject_id=9&limit=100&offset=0":
				return response(200, `{"total":4,"data":[{"id":11,"type":0,"name":"a","name_cn":"&lt;b","sort":28,"ep":1,"airdate":"2025-01-01"}]}`)
			case "GET /v0/episodes?subject_id=9&limit=100&offset=1":
				return response(200, `{"total":4,"data":[{"type":1,"ep":3},{"type":2},{"type":9}]}`)
			}
			t.Fatal("unexpected request")
			return nil
		})
		c.Base = "https://test.invalid/"
		list, err := c.Search(t.Context(), "A", 7)
		if err != nil || len(list) != 2 {
			t.Fatal(list, err)
		}
		got, err := c.Subject(t.Context(), 9)
		want := domain.Subject{ID: 9, Original: "A & B", Title: "甲", Aliases: []string{"X&Y", "XYZ"}, Kind: domain.SeriesTV, Summary: "a<b", AirDate: "2025-01-01", Episodes: 12, Score: 8.1, Votes: 123, Rank: 2, Counts: [10]int{0: 2, 9: 121}, Tags: []string{"a&b"}, CoverURL: "c", URL: "https://bgm.tv/subject/9"}
		if err != nil || !reflect.DeepEqual(got, want) || !reflect.DeepEqual(got, list[0]) {
			t.Fatal(got, err)
		}
		eps, err := c.Episodes(t.Context(), 9)
		if err != nil || calls != 4 || len(eps) != 4 || eps[0].Title != "<b" || eps[0].Sort != 28 || eps[0].Number != 1 || eps[1].Number != 0 || eps[1].Kind != domain.EpisodeSpecial || eps[2].Kind != domain.EpisodeOpening || eps[3].Kind != domain.EpisodeOther {
			t.Fatal(eps, err)
		}
	})
}

func TestMetadataRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct {
			status, calls int
			elapsed       time.Duration
			code          domain.Code
		}{
			{429, 3, 60 * time.Second, domain.CodeUnavailable}, {503, 3, 1500 * time.Millisecond, domain.CodeUnavailable}, {403, 1, 0, domain.CodeInvalidArgument}, {404, 1, 0, domain.CodeNotFound}, {0, 3, 61500 * time.Millisecond, domain.CodeTimeout},
		} {
			start := time.Now()
			calls := 0
			c := fakeClient(func(r *http.Request) *http.Response {
				calls++
				if tc.status == 0 {
					<-r.Context().Done()
					return response(504, "")
				}
				res := response(tc.status, "")
				if tc.status == 429 {
					res.Header.Set("Retry-After", "9999")
				}
				return res
			})
			_, err := c.Subject(t.Context(), 1)
			if calls != tc.calls || time.Since(start) != tc.elapsed || domain.CodeOf(err) != tc.code {
				t.Errorf("%d: %v %d %v", tc.status, err, calls, time.Since(start))
			}
		}
	})
}

func TestRequestGate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		starts := make(chan time.Time, 3)
		release := make(chan struct{})
		c := fakeClient(func(r *http.Request) *http.Response {
			starts <- time.Now()
			<-release
			return response(200, `{"id":1}`)
		})
		done := make(chan error, 3)
		go func() { _, err := c.Subject(t.Context(), 1); done <- err }()
		first := <-starts
		go func() { _, err := c.Search(t.Context(), "x", 1); done <- err }()
		if (<-starts).Sub(first) < 100*time.Millisecond {
			t.Fatal("missing gap")
		}
		ctx, cancel := context.WithCancel(t.Context())
		go func() { _, err := c.Episodes(ctx, 1); done <- err }()
		synctest.Wait()
		if len(starts) != 0 {
			t.Fatal("third request started")
		}
		cancel()
		if domain.CodeOf(<-done) != domain.CodeCanceled {
			t.Fatal("waiting request not canceled")
		}
		close(release)
		for range 2 {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestImageLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const root = "https://lain.bgm.tv"
		c := fakeClient(func(r *http.Request) *http.Response {
			if r.URL.Host != "lain.bgm.tv" {
				t.Fatal("foreign host")
			}
			switch r.URL.Path {
			case "/redirect":
				res := response(302, "")
				res.Header.Set("Location", "https://bgm.tv.invalid/a")
				return res
			case "/big":
				return response(200, "GIF89a"+strings.Repeat("x", 8<<20))
			case "/bad":
				return response(200, "<html>")
			}
			return response(200, "GIF89a")
		})
		for _, addr := range []string{"http://lain.bgm.tv/a", "https://notbgm.tv/a", root + "/redirect", root + "/big", root + "/bad"} {
			if _, err := c.Image(t.Context(), addr); err == nil {
				t.Fatal(addr)
			}
		}
		if b, err := c.Image(t.Context(), root+"/ok"); err != nil || string(b) != "GIF89a" {
			t.Fatal(err)
		}
	})
}

func TestRetryCancellationAndPageBound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		c := fakeClient(func(r *http.Request) *http.Response {
			calls++
			if r.URL.Path == "/v0/episodes" {
				return response(200, `{"total":99999,"data":[{"id":1}]}`)
			}
			return response(503, "")
		})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { _, err := c.Search(ctx, "Sky", 5); done <- err }()
		synctest.Wait()
		cancel()
		if err := <-done; domain.CodeOf(err) != domain.CodeCanceled || calls != 1 {
			t.Fatal(err, calls)
		}
		calls = 0
		eps, err := c.Episodes(t.Context(), 1)
		if err == nil || len(eps) != 0 || calls != 100 {
			t.Fatal(err, calls)
		}
	})
}

func TestBrowse(t *testing.T) {
	var body string
	c := fakeClient(func(r *http.Request) *http.Response {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		body = r.Method + " " + r.URL.RequestURI() + " " + string(data)
		return response(200, `{"total":43,"data":[
			{"id":9,"name":"A","name_cn":"甲&amp;乙","date":"2025-07-02","images":{"large":"l","common":"c"},"rating":{"score":8.1,"total":123},"collection":{"doing":7}},
			{"id":0,"name":"nothing"}]}`)
	})
	got, err := c.Browse(t.Context(), domain.SubjectQuery{From: "2025-07-01", Until: "2025-10-01", Tags: []string{"奇幻"}, ByScore: true, MinVotes: 50}, 40)
	want := domain.SubjectList{Total: 43, Next: 42, Items: []domain.SubjectBrief{{ID: 9, Title: "甲&乙", Original: "A", AirDate: "2025-07-02", CoverURL: "c", URL: "https://bgm.tv/subject/9", Score: 8.1, Votes: 123, Doing: 7}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if want := `POST /v0/search/subjects?limit=20&offset=40 {"filter":{"air_date":["\u003e=2025-07-01","\u003c2025-10-01"],"nsfw":false,"rating_count":["\u003e=50"],"tag":["奇幻"],"type":[2]},"keyword":"","sort":"score"}`; body != want {
		t.Errorf("asked %s", body)
	}
	if got, err = c.Browse(t.Context(), domain.SubjectQuery{Text: "雪"}, 41); err != nil || got.Next != 0 {
		t.Errorf("the last page leads to %d, %v", got.Next, err)
	}
	if want := `POST /v0/search/subjects?limit=20&offset=41 {"filter":{"nsfw":false,"type":[2]},"keyword":"雪","sort":"heat"}`; body != want {
		t.Errorf("asked %s", body)
	}
}
