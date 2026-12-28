package artwork

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"utsuri/internal/domain"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReleaseCache(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	const good = `{"schemaVersion":1,"subjects":[{"bangumiId":12,"targets":[{"type":"tv","id":37527,"season":0,"episode":1}]}]}`
	data := good
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
	commit := strings.Repeat("a", 40)
	calls := 0
	c := New("https://example.invalid")
	c.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		var body string
		switch r.URL.String() {
		case releases + "latest/download/manifest.json":
			body = fmt.Sprintf(`{"schemaVersion":1,"sourceCommit":"%s","files":{"subjects.json":{"sha256":"%s"}}}`, commit, hash)
		case releases + "download/data-" + strings.Repeat("a", 40) + "/subjects.json":
			body = data
		default:
			t.Fatal(r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	for _, at := range []time.Time{now, now.Add(6 * 24 * time.Hour)} {
		m, err := c.Lookup(t.Context(), dir, []int{12}, at)
		if err != nil || m[12][0].ID != 37527 || calls != 2 {
			t.Fatal(m, err, calls)
		}
	}
	for _, bad := range []string{"hash", "json", "schema", "commit"} {
		switch bad {
		case "hash":
			hash = strings.Repeat("0", 64)
		case "json":
			data = "{"
			hash = fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
		case "schema":
			data = strings.Replace(good, "Version\":1", "Version\":2", 1)
			hash = fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
		case "commit":
			commit = strings.Repeat("x", 40)
		}
		m, err := c.Lookup(t.Context(), dir, []int{12}, now.Add(8*24*time.Hour))
		if err == nil || len(m[12]) != 1 {
			t.Fatal(bad, m, err)
		}
		b, err := os.ReadFile(filepath.Join(dir, "subjects.json"))
		if err != nil || string(b) != good {
			t.Fatal(bad, err)
		}
	}
}

func TestService(t *testing.T) {
	for _, url := range []string{"", "http://example.org", "https://a@b", "https://host?q", "https://host/path", "http://127.0.0.1.evil.invalid"} {
		if New(url) != nil {
			t.Error(url)
		}
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != "utsuri" || r.URL.RawQuery != "" || r.Method != "GET" {
			t.Error("request")
		}
		switch r.URL.Path {
		case "/v1/tv/1":
			w.WriteHeader(404)
		case "/v1/tv/2":
			w.Header().Set("Retry-After", "999")
			w.WriteHeader(503)
		case "/v1/tv/3":
			http.Redirect(w, r, "/unexpected", 302)
		case "/v1/tv/4":
			<-r.Context().Done()
		default:
			t.Error(r.URL)
		}
	}))
	defer s.Close()
	for i, code := range []domain.Code{domain.CodeNotFound, domain.CodeUnavailable, domain.CodeUnavailable, domain.CodeTimeout} {
		c := New(s.URL)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		if i == 3 {
			cancel()
			ctx, cancel = context.WithTimeout(t.Context(), 50*time.Millisecond)
		}
		_, _, err := c.Work(ctx, "tv", i+1)
		cancel()
		if domain.CodeOf(err) != code {
			t.Errorf("%d: %v", i, err)
		}
		if i == 1 && (time.Until(c.resume) < 29*time.Second || time.Until(c.resume) > 30*time.Second) {
			t.Error(c.resume)
		}
	}
}

func TestRedirectAndPictureLimits(t *testing.T) {
	for _, path := range []string{"/x.png?x", "/a/../x.jpg", "/x.svg", "x.webp", "//x.jpg", "/a.jpg\n"} {
		if PictureURL(path) != "" {
			t.Error(path)
		}
	}
	for _, address := range []string{"https://github.com.evil.invalid", "https://bad.invalid", "http://github.com", "https://x@github.com"} {
		c := New("https://example.invalid")
		calls := 0
		c.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": {address}}, Body: http.NoBody}, nil
		})
		if _, err := c.download(t.Context()); err == nil || calls != 1 {
			t.Fatal(address, calls)
		}
		if _, _, err := c.Picture(t.Context(), "/x.jpg", false); err == nil || calls != 2 {
			t.Fatal(address, calls)
		}
	}
}

func TestMatch(t *testing.T) {
	n := 1
	target := domain.ArtTarget{Type: "tv", ID: 2, Season: &n, Episode: 3, EpisodeEnd: 4}
	rows := []domain.ArtEpisode{{Number: 2, AirDate: "2026-01-02", Still: "outside"}, {Number: 4, Still: "four"}, {Number: 3, Still: "three"}}
	sub := domain.Subject{ID: 9, Episodes: 2}
	eps := []domain.SubjectEpisode{{ID: 1}, {ID: 2}}
	r := domain.ArtworkRecord{Targets: map[int][]domain.ArtTarget{9: {target}}, Seasons: map[string][]domain.ArtEpisode{"2/1": rows}}
	check := func(want string) {
		t.Helper()
		if got := Match(r, sub, eps)[eps[0].ID]; got != want {
			t.Fatalf("got %q want %q", got, want)
		}
	}
	check("three")
	eps[0].AirDate = "2026-01-02"
	rows[1].AirDate = "2026-01-03"
	check("four")
	eps[1].AirDate = "2026-01-03"
	check("")
	eps[1].AirDate = ""
	rows[2].AirDate = "2026-01-02"
	check("")
	rows[1].AirDate = "2026-01-10"
	check("three")
	rows[2].AirDate = "2026-01-12"
	check("")
	eps[0].AirDate = ""
	target.Episode, target.EpisodeEnd = 0, 0
	r.Targets[9] = []domain.ArtTarget{target}
	check("")
	r.Seasons["2/1"] = rows[1:]
	check("three")
	r.Targets[9] = append(r.Targets[9], domain.ArtTarget{Type: "tv", ID: 4})
	check("")
}

func TestRejectLargeAndTruncatedImages(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	header := b.Bytes()[:33]
	c := New("https://example.invalid")
	size := int64(len(header))
	c.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, ContentLength: size, Body: io.NopCloser(bytes.NewReader(header))}, nil
	})
	for _, test := range []string{"truncated", "pixels", "bytes"} {
		switch test {
		case "pixels":
			binary.BigEndian.PutUint32(header[16:], 10000)
			binary.BigEndian.PutUint32(header[20:], 5000)
			binary.BigEndian.PutUint32(header[29:], crc32.ChecksumIEEE(header[12:29]))
		case "bytes":
			header = b.Bytes()
			size = 16<<20 + 1
		}
		if _, _, err := c.Picture(t.Context(), "/x.png", false); domain.CodeOf(err) != domain.CodeUnavailable {
			t.Fatal(test, err)
		}
	}
}

// A season that came out on one day has no date that tells its episodes apart.
func TestMatchOneDay(t *testing.T) {
	season := 1
	r := domain.ArtworkRecord{
		Targets: map[int][]domain.ArtTarget{9: {{Type: "tv", ID: 2, Season: &season}}},
		Seasons: map[string][]domain.ArtEpisode{"2/1": {{Number: 2, AirDate: "2026-01-02", Still: "two"}, {Number: 1, AirDate: "2026-01-02", Still: "one"}}},
	}
	eps := []domain.SubjectEpisode{{ID: 1, AirDate: "2026-01-02"}, {ID: 2, AirDate: "2026-01-02"}}
	if got := Match(r, domain.Subject{ID: 9, Episodes: 2}, eps); got[1] != "one" || got[2] != "two" {
		t.Fatal(got)
	}
	if got := Match(r, domain.Subject{ID: 9, Episodes: 3}, eps); len(got) != 0 {
		t.Fatal(got)
	}
}

// body gives a byte after each wait, then stays silent or ends.
type body struct {
	ctx   context.Context
	waits []time.Duration
	hangs bool
}

func (b *body) Close() error { return nil }
func (b *body) Read(p []byte) (int, error) {
	if len(b.waits) == 0 && !b.hangs {
		return 0, io.EOF
	}
	wait := time.Hour
	if len(b.waits) > 0 {
		wait, b.waits = b.waits[0], b.waits[1:]
	}
	select {
	case <-time.After(wait):
		p[0] = 'x'
		return 1, nil
	case <-b.ctx.Done():
		return 0, b.ctx.Err()
	}
}

// The mapping took 32 seconds on a slow line and was cut off after 30.
func TestSlowTransfer(t *testing.T) {
	for _, hangs := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			c := New("https://example.invalid")
			c.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, ContentLength: -1, Body: &body{r.Context(), []time.Duration{20 * time.Second, 20 * time.Second, 20 * time.Second}, hangs}}, nil
			})
			start := time.Now()
			data, err := c.get(t.Context(), "https://example.invalid/", 100, false)
			switch took := time.Since(start); {
			case !hangs && (err != nil || string(data) != "xxx"):
				t.Fatalf("slow transfer: %q %v", data, err)
			case hangs && (domain.CodeOf(err) != domain.CodeTimeout || took != 90*time.Second):
				t.Fatalf("silent transfer: %v after %v", err, took)
			}
		})
	}
}

func TestConnectAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		c := New("https://example.invalid")
		c.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
			if calls++; calls < 3 {
				return nil, io.ErrUnexpectedEOF
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok"))}, nil
		})
		if data, err := c.get(t.Context(), "https://example.invalid/", 100, false); err != nil || string(data) != "ok" {
			t.Fatal(string(data), err)
		}
		calls = -10
		if _, err := c.get(t.Context(), "https://example.invalid/", 100, false); domain.CodeOf(err) != domain.CodeUnavailable || calls != -7 {
			t.Fatal(err, calls)
		}
	})
}
