package danmaku

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"utsuri/internal/domain"
)

func TestClient(t *testing.T) {
	now := time.Unix(1735660800, 0)
	var calls int
	broken := false
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for name := range r.Header {
			if len(name) > 2 && name[:2] == "X-" {
				t.Error("credentials reached another host:", name)
			}
		}
		w.Write([]byte(`{"count":2,"comments":[{"cid":2,"p":"9.50,1,255,b","m":"two"},{"cid":1,"p":"1.00,5,16777215,a","m":"one"}]}`))
	}))
	defer cdn.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if broken {
			w.Header().Set("X-Error-Message", "Invalid Signature")
			w.WriteHeader(http.StatusForbidden)
			return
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
			w.Write([]byte(`{"success":true,"errorCode":0,"isMatched":true,"matches":[{"episodeId":123450001,"animeTitle":"番","episodeTitle":"第1话","shift":-1.5}]}`))
		case "/api/v2/comment/123450001":
			// Fixed values: sha256("id" + "1735660800" + path + "secret").
			if got := r.Header.Get("X-Signature"); r.Header.Get("X-Timestamp") == "1735660800" && got != "GDwmmyUF2QREyjSR5HonmWGmSQxULCHF1TO4d2ChKfE=" {
				t.Error("signature", got)
			}
			if r.URL.Query().Get("withRelated") != "true" {
				t.Error(r.URL)
			}
			http.Redirect(w, r, cdn.URL, http.StatusFound)
		case "/api/v2/search/episodes":
			if r.URL.Query().Get("anime") != "孤独 摇滚" {
				w.Write([]byte(`{"success":false,"errorCode":5,"errorMessage":"nope"}`))
				return
			}
			w.Write([]byte(`{"errorCode":0,"animes":[{"animeTitle":"孤独摇滚","episodes":[{"episodeId":7,"episodeTitle":"第2话"},{"episodeId":0}]}]}`))
		}
	}))
	defer api.Close()

	ctx := t.Context()
	c := &Client{AppID: "id", Secret: "secret", Base: api.URL, Dir: filepath.Join(t.TempDir(), "cache"), Now: func() time.Time { return now }}
	path := filepath.Join(t.TempDir(), "[组] 番 01.mkv")
	check(t, os.WriteFile(path, []byte("video"), 0600))
	list, exact, err := c.Match(ctx, File{path, 90 * time.Second}, false)
	check(t, err)
	if !exact || len(list) != 1 || list[0] != (Episode{123450001, "番", "第1话", -1500 * time.Millisecond}) {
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
	if _, _, err = c.Comments(ctx, 9, false); domain.CodeOf(err) != domain.CodeUnavailable {
		t.Fatal(err)
	}
	broken = false
	found, err := c.Search(ctx, " 孤独 摇滚 ", "2")
	check(t, err)
	if len(found) != 1 || found[0] != (Episode{ID: 7, Anime: "孤独摇滚", Title: "第2话"}) {
		t.Fatal(found)
	}
	if _, err = c.Search(ctx, "别的", ""); domain.CodeOf(err) != domain.CodeUnavailable {
		t.Fatal(err)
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
