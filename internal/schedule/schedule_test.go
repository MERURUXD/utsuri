package schedule

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"utsuri/internal/domain"
)

func TestFetchParsesAndCaches(t *testing.T) {
	const payload = `[
		{
			"weekday": {"en": "Mon", "cn": "星期一", "ja": "月耀日", "id": 1},
			"items": [
				{
					"id": 101,
					"url": "http://bgm.tv/subject/101",
					"type": 2,
					"name": "Alpha &amp; Beta",
					"name_cn": "甲 &lt;乙&gt;",
					"air_date": "2026-10-05",
					"air_weekday": 1,
					"rating": {"total": 321, "count": {"10": 20}, "score": 7.6},
					"rank": 900,
					"collection": {"doing": 1234},
					"extra_unknown": {"nested": true}
				},
				{
					"id": 102,
					"url": "http://bgm.tv/subject/102",
					"name": "Only&#39;Original",
					"name_cn": "",
					"air_date": "0000-00-00",
					"air_weekday": 1
				},
				{
					"id": 103,
					"url": "http://bgm.tv/subject/103",
					"name": "",
					"name_cn": "  "
				},
				{
					"id": 104,
					"url": "http://bgm.tv/subject/104",
					"name_cn": "Only &quot;CN&quot;"
				}
			]
		},
		{
			"weekday": {"en": "Sun", "cn": "星期日", "ja": "日曜日", "id": 7},
			"items": [
				{
					"id": 201,
					"url": "http://bgm.tv/subject/201",
					"name": "Sunday Show",
					"air_date": "2026-10-11",
					"air_weekday": 7
				}
			]
		}
	]`

	var (
		mu          sync.Mutex
		gotMethod   string
		gotPath     string
		gotQuery    string
		gotUA       string
		gotCookie   string
		gotReferer  string
		gotReqCount int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotReqCount++
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotUA = r.Header.Get("User-Agent")
		gotCookie = r.Header.Get("Cookie")
		gotReferer = r.Header.Get("Referer")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(payload))
	}))
	t.Cleanup(srv.Close)

	dir := filepath.Join(t.TempDir(), "cache")
	fixedNow := time.Date(2026, 10, 6, 12, 30, 0, 0, time.UTC)
	c := New(dir, srv.Client())
	c.baseURL = srv.URL
	c.now = func() time.Time { return fixedNow }

	week, err := c.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}

	mu.Lock()
	reqCount, method, path, query, ua, cookie, referer := gotReqCount, gotMethod, gotPath, gotQuery, gotUA, gotCookie, gotReferer
	mu.Unlock()

	if reqCount != 1 {
		t.Fatalf("request count = %d, want 1", reqCount)
	}
	if method != http.MethodGet || path != "/calendar" || query != "" {
		t.Fatalf("request = %s %s?%s, want GET /calendar", method, path, query)
	}
	if ua != "utsuri" {
		t.Errorf("User-Agent = %q, want %q", ua, "utsuri")
	}
	if cookie != "" {
		t.Errorf("Cookie = %q, want empty", cookie)
	}
	if referer != "" {
		t.Errorf("Referer = %q, want empty", referer)
	}

	want := Week{
		FetchedAt: fixedNow,
		Format:    format,
	}
	want.Days[time.Monday] = []Entry{
		{
			ID:       101,
			Title:    "甲 <乙>",
			Original: "Alpha & Beta",
			AirDate:  time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC),
			Weekday:  time.Monday,
			URL:      "http://bgm.tv/subject/101",
			Score:    7.6,
			Votes:    321,
			Doing:    1234,
		},
		{
			ID:       102,
			Title:    "Only'Original",
			Original: "Only'Original",
			Weekday:  time.Monday,
			URL:      "http://bgm.tv/subject/102",
		},
		{
			ID:       104,
			Title:    `Only "CN"`,
			Original: "",
			Weekday:  time.Monday,
			URL:      "http://bgm.tv/subject/104",
		},
	}
	want.Days[time.Sunday] = []Entry{
		{
			ID:       201,
			Title:    "Sunday Show",
			Original: "Sunday Show",
			AirDate:  time.Date(2026, 10, 11, 0, 0, 0, 0, time.UTC),
			Weekday:  time.Sunday,
			URL:      "http://bgm.tv/subject/201",
		},
	}

	if !reflect.DeepEqual(week, want) {
		t.Fatalf("Fetch() =\n%#v\nwant:\n%#v", week, want)
	}

	info, err := os.Stat(c.cachePath())
	if err != nil {
		t.Fatalf("Stat(cache) error = %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("cache mode = %o, want 600", perm)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(cache) error = %v", err)
	}
	if len(entries) != 1 {
		t.Errorf("cache dir has %d files, want 1 (no leftover temp files)", len(entries))
	}

	cached, ok := c.Cached()
	if !ok {
		t.Fatal("Cached() ok = false, want true")
	}
	if !reflect.DeepEqual(cached, want) {
		t.Fatalf("Cached() =\n%#v\nwant:\n%#v", cached, want)
	}
}

type stubJar struct {
	mu      sync.Mutex
	cookies []*http.Cookie
}

func (j *stubJar) SetCookies(_ *url.URL, cookies []*http.Cookie) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.cookies = append(j.cookies, cookies...)
}

func (j *stubJar) Cookies(_ *url.URL) []*http.Cookie {
	j.mu.Lock()
	defer j.mu.Unlock()
	return append([]*http.Cookie(nil), j.cookies...)
}

func TestNoCookiesOrRefererAcrossRedirect(t *testing.T) {
	var (
		mu   sync.Mutex
		seen []http.Header
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Clone())
		mu.Unlock()
		if r.URL.Path == "/calendar" {
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "secret"})
			http.Redirect(w, r, "/final", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("[]"))
	}))
	t.Cleanup(srv.Close)

	jar := &stubJar{cookies: []*http.Cookie{{Name: "preexisting", Value: "leak"}}}
	hc := srv.Client()
	hc.Jar = jar

	c := New(t.TempDir(), hc)
	c.baseURL = srv.URL

	if _, err := c.Fetch(context.Background()); err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	mu.Lock()
	headers := append([]http.Header(nil), seen...)
	mu.Unlock()
	if len(headers) != 2 {
		t.Fatalf("saw %d requests, want 2", len(headers))
	}
	for i, h := range headers {
		if got := h.Get("Cookie"); got != "" {
			t.Errorf("request %d sent Cookie %q", i, got)
		}
		if got := h.Get("Referer"); got != "" {
			t.Errorf("request %d sent Referer %q", i, got)
		}
		if got := h.Get("User-Agent"); got != "utsuri" {
			t.Errorf("request %d sent User-Agent %q, want %q", i, got, "utsuri")
		}
	}
	if hc.Jar != jar {
		t.Error("New mutated caller's http.Client.Jar")
	}
}

func TestNewAndCachedNeverFetch(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	c := New(t.TempDir(), srv.Client())
	c.baseURL = srv.URL

	if _, ok := c.Cached(); ok {
		t.Fatal("Cached() ok = true on empty dir, want false")
	}
	if called {
		t.Fatal("server was contacted without calling Fetch")
	}
}

func TestCachedCorruptCountsAsAbsent(t *testing.T) {
	cases := []string{
		"{not json",
		"null",
		"{}",
		"",
	}
	for _, raw := range cases {
		dir := t.TempDir()
		c := New(dir, nil)
		if err := os.WriteFile(c.cachePath(), []byte(raw), 0o600); err != nil {
			t.Fatalf("WriteFile error = %v", err)
		}
		if _, ok := c.Cached(); ok {
			t.Errorf("Cached() ok = true for %q, want false", raw)
		}
	}
}

func TestFetchErrors(t *testing.T) {
	t.Run("non-200 status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		t.Cleanup(srv.Close)

		c := New(t.TempDir(), srv.Client())
		c.baseURL = srv.URL

		_, err := c.Fetch(context.Background())
		if err == nil {
			t.Fatal("Fetch() error = nil, want error")
		}
		if got := domain.CodeOf(err); got != domain.CodeUnavailable {
			t.Errorf("CodeOf(err) = %q, want %q", got, domain.CodeUnavailable)
		}
	})

	t.Run("body exceeds 8 MiB", func(t *testing.T) {
		oversized := bytes.Repeat([]byte(" "), maxBodyBytes+1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(oversized)
		}))
		t.Cleanup(srv.Close)

		c := New(t.TempDir(), srv.Client())
		c.baseURL = srv.URL

		_, err := c.Fetch(context.Background())
		if err == nil {
			t.Fatal("Fetch() error = nil, want error")
		}
		if got := domain.CodeOf(err); got != domain.CodeUnavailable {
			t.Errorf("CodeOf(err) = %q, want %q", got, domain.CodeUnavailable)
		}
	})

	t.Run("invalid JSON", func(t *testing.T) {
		for _, body := range []string{"{broken", "null"} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			c := New(t.TempDir(), srv.Client())
			c.baseURL = srv.URL

			_, err := c.Fetch(context.Background())
			srv.Close()
			if err == nil {
				t.Fatalf("Fetch(%q) error = nil, want error", body)
			}
			if got := domain.CodeOf(err); got != domain.CodeUnavailable {
				t.Errorf("Fetch(%q) CodeOf(err) = %q, want %q", body, got, domain.CodeUnavailable)
			}
		}
	})

	t.Run("canceled context", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("[]"))
		}))
		t.Cleanup(srv.Close)

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		c := New(t.TempDir(), srv.Client())
		c.baseURL = srv.URL

		_, err := c.Fetch(ctx)
		if err == nil {
			t.Fatal("Fetch() error = nil, want error")
		}
		if got := domain.CodeOf(err); got != domain.CodeCanceled {
			t.Errorf("CodeOf(err) = %q, want %q", got, domain.CodeCanceled)
		}
		if !errors.Is(err, context.Canceled) {
			t.Errorf("errors.Is(err, context.Canceled) = false")
		}
	})

	t.Run("client timeout", func(t *testing.T) {
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}))
		t.Cleanup(func() {
			close(release)
			srv.Close()
		})

		hc := srv.Client()
		hc.Timeout = 20 * time.Millisecond
		c := New(t.TempDir(), hc)
		c.baseURL = srv.URL

		_, err := c.Fetch(context.Background())
		if err == nil {
			t.Fatal("Fetch() error = nil, want error")
		}
		if got := domain.CodeOf(err); got != domain.CodeTimeout {
			t.Errorf("CodeOf(err) = %q, want %q", got, domain.CodeTimeout)
		}
	})
}

func TestNewNilClientDefaultTimeout(t *testing.T) {
	c := New(t.TempDir(), nil)
	if c.http == nil {
		t.Fatal("Client.http is nil")
	}
	if c.http.Timeout != 15*time.Second {
		t.Errorf("Timeout = %v, want 15s", c.http.Timeout)
	}
}

func TestOldCacheIsIncomplete(t *testing.T) {
	c := New(t.TempDir(), nil)
	if err := os.WriteFile(c.cachePath(), []byte(`{"days":[null,null,null,null,null,null,null],"fetched_at":"2026-10-06T12:30:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if w, ok := c.Cached(); !ok || w.Complete() {
		t.Errorf("Cached() = %+v, %v; want an incomplete week", w, ok)
	}
}

func TestCoverAddress(t *testing.T) {
	for raw, want := range map[string]string{
		"": "",
		" http://lain.bgm.tv/pic/cover/l/ab/cd/1.jpg ": "https://lain.bgm.tv/r/400/pic/cover/l/ab/cd/1.jpg",
		"https://lain.bgm.tv/pic/cover/l/ab/cd/1.jpg":  "https://lain.bgm.tv/r/400/pic/cover/l/ab/cd/1.jpg",
		"http://lain.bgm.tv/img/other.png":             "https://lain.bgm.tv/img/other.png",
	} {
		if got := coverAddress(raw); got != want {
			t.Errorf("%q: %q", raw, got)
		}
	}
	w, err := parseCalendar([]byte(`[{"weekday":{"id":1},"items":[{"id":1,"name":"a","images":{"large":"http://lain.bgm.tv/pic/cover/l/x.jpg"}},{"id":2,"name":"b","images":null}]}]`), time.Now())
	if err != nil || len(w.Days[time.Monday]) != 2 || w.Days[time.Monday][0].Cover != "https://lain.bgm.tv/r/400/pic/cover/l/x.jpg" || w.Days[time.Monday][1].Cover != "" {
		t.Error(w, err)
	}
}
