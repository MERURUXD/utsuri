package danmaku

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"utsuri/internal/domain"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func response(code int, body string, headers ...string) *http.Response {
	h := make(http.Header)
	for i := 0; i+1 < len(headers); i += 2 {
		h.Set(headers[i], headers[i+1])
	}
	return &http.Response{
		StatusCode: code,
		Status:     http.StatusText(code),
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestClient(t *testing.T) {
	now := time.Unix(1735660800, 0)
	var calls int
	broken := false
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		if r.URL.Host == "cdn.example" {
			for name := range r.Header {
				if len(name) > 2 && name[:2] == "X-" {
					t.Error("credentials reached another host:", name)
				}
			}
			return response(http.StatusOK, `{"count":2,"comments":[{"cid":2,"p":"9.50,1,255,b","m":"two"},{"cid":1,"p":"1.00,5,16777215,a","m":"one"}]}`), nil
		}
		calls++
		if broken {
			return response(http.StatusForbidden, "", "X-Error-Message", "Invalid Signature"), nil
		}
		if r.Header.Get("X-AppId") != "id" || r.Header.Get("X-Timestamp") == "" || r.Header.Get("X-AppSecret") != "" {
			t.Error(r.Header)
		}
		switch r.URL.Path {
		case "/api/v2/match":
			var v struct {
				FileName, FileHash string
				FileSize           int64
				VideoDuration      int
			}
			if json.NewDecoder(r.Body).Decode(&v) != nil || v.FileName != "[组] 番 01" || v.FileSize != 5 || v.VideoDuration != 90 {
				t.Error(v)
			}
			if sum := md5.Sum([]byte("video")); v.FileHash != hex.EncodeToString(sum[:]) {
				t.Error(v.FileHash)
			}
			return response(http.StatusOK, `{"success":true,"errorCode":0,"isMatched":true,"matches":[{"animeId":42,"episodeId":123450001,"animeTitle":"番","episodeTitle":"第1话","shift":-1.5}]}`), nil
		case "/api/v2/comment/123450001":
			// Fixed values: sha256("id" + "1735660800" + path + "secret").
			if got := r.Header.Get("X-Signature"); r.Header.Get("X-Timestamp") == "1735660800" && got != "GDwmmyUF2QREyjSR5HonmWGmSQxULCHF1TO4d2ChKfE=" {
				t.Error("signature", got)
			}
			if r.URL.Query().Get("withRelated") != "true" {
				t.Error(r.URL)
			}
			return response(http.StatusFound, "", "Location", "https://cdn.example/c.json"), nil
		case "/api/v2/search/episodes":
			switch r.URL.Query().Get("anime") {
			case "孤独 摇滚":
				return response(http.StatusOK, `{"errorCode":0,"animes":[{"animeTitle":"孤独摇滚","episodes":[{"episodeId":7,"episodeTitle":"第2话"},{"episodeId":0}]}]}`), nil
			case "失败零":
				return response(http.StatusOK, `{"success":false,"errorCode":0,"errorMessage":"denied"}`), nil
			default:
				return response(http.StatusOK, `{"success":false,"errorCode":5,"errorMessage":"nope"}`), nil
			}
		}
		return response(http.StatusNotFound, ""), nil
	})

	ctx := t.Context()
	c := &Client{
		AppID: "id", Secret: "secret", Base: "https://api.example",
		HTTP: &http.Client{Transport: rt}, Dir: filepath.Join(t.TempDir(), "cache"),
		Now: func() time.Time { return now },
	}
	path := filepath.Join(t.TempDir(), "[组] 番 01.mkv")
	check(t, os.WriteFile(path, []byte("video"), 0600))
	list, exact, err := c.Match(ctx, File{path, 90 * time.Second}, false)
	check(t, err)
	if !exact || len(list) != 1 || list[0] != (Episode{domain.Dandanplay, 123450001, 42, "番", "第1话", -1500 * time.Millisecond}) {
		t.Fatal(list, exact)
	}
	got, at, err := c.Comments(ctx, 123450001, false)
	check(t, err)
	if !at.Equal(now) || len(got) != 2 || got[0] != (Comment{time.Second, Top, 0xffffff, "one", 1}) || got[1].Color != 255 {
		t.Fatal(got, at)
	}

	before, first := calls, now
	now = now.Add(freshFor - time.Second)
	_, _, err = c.Comments(ctx, 123450001, false)
	check(t, err)
	if calls != before {
		t.Fatal("ignored a fresh cache")
	}
	_, at, err = c.Comments(ctx, 123450001, true)
	check(t, err)
	if calls != before+1 || !at.Equal(now) {
		t.Fatal("refresh did nothing", at, first)
	}
	now = now.Add(2 * freshFor)
	broken = true
	if got, at, err = c.Comments(ctx, 123450001, false); err != nil || len(got) != 2 || !at.Before(now) {
		t.Fatal("no stale answer", err)
	}
	if _, _, err = c.Comments(ctx, 123450001, true); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("refresh hid error: %v", err)
	}
	if _, _, err = c.Comments(ctx, 9, false); domain.CodeOf(err) != domain.CodeUnavailable || !errors.Is(err, ErrUnauthorized) {
		t.Fatal(err)
	}
	broken = false
	found, err := c.Search(ctx, " 孤独 摇滚 ", "2")
	check(t, err)
	if len(found) != 1 || found[0] != (Episode{Service: domain.Dandanplay, ID: 7, Anime: "孤独摇滚", Title: "第2话"}) {
		t.Fatal(found)
	}
	if _, err = c.Search(ctx, "别的", ""); domain.CodeOf(err) != domain.CodeUnavailable {
		t.Fatal(err)
	}
	if _, err = c.Search(ctx, "失败零", ""); domain.CodeOf(err) != domain.CodeUnavailable {
		t.Fatalf("expected error on success=false with errorCode=0, got %v", err)
	}
	if _, err = c.Search(ctx, "a", ""); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err = c.Comments(canceled, 10, false); domain.CodeOf(err) != domain.CodeCanceled {
		t.Fatal(err)
	}
	now = now.Add(2 * keepFor)
	_, err = c.Search(ctx, "孤独 摇滚", "3")
	check(t, err)
	if files, _ := os.ReadDir(c.Dir); len(files) != 1 {
		t.Fatal("old answers were kept", files)
	}
}

func TestClientErrorClassification(t *testing.T) {
	ctx := t.Context()
	cases := []struct {
		name     string
		rt       roundTripFunc
		wantCode domain.Code
		wantErr  error
		noRetry  bool
	}{
		{
			name: "403 invalid signature",
			rt: func(*http.Request) (*http.Response, error) {
				return response(http.StatusForbidden, "", "X-Error-Message", "Invalid Signature"), nil
			},
			wantCode: domain.CodeUnavailable,
			wantErr:  ErrUnauthorized,
		},
		{
			name:     "401 unauthorized",
			rt:       func(*http.Request) (*http.Response, error) { return response(http.StatusUnauthorized, ""), nil },
			wantCode: domain.CodeUnavailable,
			wantErr:  ErrUnauthorized,
		},
		{
			name:     "429 rate limited",
			rt:       func(*http.Request) (*http.Response, error) { return response(http.StatusTooManyRequests, ""), nil },
			wantCode: domain.CodeUnavailable,
			wantErr:  ErrLimited,
			noRetry:  true,
		},
		{
			name: "403 quota limited",
			rt: func(*http.Request) (*http.Response, error) {
				return response(http.StatusForbidden, "", "X-Error-Message", "Quota limit exceeded"), nil
			},
			wantCode: domain.CodeUnavailable,
			wantErr:  ErrLimited,
			noRetry:  true,
		},
		{
			name:     "unreachable network error",
			rt:       func(*http.Request) (*http.Response, error) { return nil, errors.New("connection refused") },
			wantCode: domain.CodeUnavailable,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			c := &Client{
				AppID: "my-secret-id", Secret: "my-secret-key", Base: "https://api.example",
				HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					return tc.rt(r)
				})},
			}
			_, _, err := c.Comments(ctx, 1, false)
			if domain.CodeOf(err) != tc.wantCode {
				t.Fatalf("code=%v, want %v (err=%v)", domain.CodeOf(err), tc.wantCode, err)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("err=%v, want %v", err, tc.wantErr)
			}
			if tc.wantErr == nil && (errors.Is(err, ErrUnauthorized) || errors.Is(err, ErrLimited)) {
				t.Fatalf("unreachable error misclassified: %v", err)
			}
			if calls != 1 {
				t.Fatalf("expected single attempt without retry loop, got %d calls", calls)
			}
			if strings.Contains(err.Error(), "my-secret-id") || strings.Contains(err.Error(), "my-secret-key") {
				t.Fatalf("credentials leaked in error: %v", err)
			}
		})
	}
}
