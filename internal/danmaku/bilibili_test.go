package danmaku

import (
	"bytes"
	"compress/flate"
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"utsuri/internal/domain"
)

const season = `{"code":0,"result":{"season_id":9,"title":"星海","episodes":[
	{"cid":11,"title":"1","long_title":"启程","section_type":0,"duration":1440000},
	{"cid":92,"title":"2","long_title":"潮汐","section_type":1,"badge":"预告","duration":30000},
	{"cid":12,"title":"2","long_title":"潮汐","section_type":0,"duration":1441000},
	{"cid":13,"title":"总集篇","long_title":"","section_type":0,"duration":1440000}]}}`

func deflated(t *testing.T, text string) *http.Response {
	t.Helper()
	var b bytes.Buffer
	z, err := flate.NewWriter(&b, flate.BestSpeed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(z, text); err != nil || z.Close() != nil {
		t.Fatal(err)
	}
	return response(200, b.String(), "Content-Encoding", "deflate")
}

func TestBilibili(t *testing.T) {
	now := time.Unix(1735660800, 0)
	var asked []string
	status := 200
	b := &Bilibili{
		Dir: t.TempDir(), Now: func() time.Time { return now },
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			asked = append(asked, r.URL.Host+r.URL.RequestURI())
			if r.Header.Get("User-Agent") != "utsuri" || r.Header.Get("Cookie") != "" {
				t.Error(r.Header)
			}
			if status != 200 {
				return response(status, "<html>"), nil
			}
			switch r.URL.RequestURI() {
			case "/pgc/review/user?media_id=5":
				return response(200, `{"code":0,"result":{"media":{"season_id":9}}}`), nil
			case "/pgc/view/web/season?season_id=9", "/pgc/view/web/season?ep_id=8":
				return response(200, season), nil
			case "/12.xml":
				return deflated(t, `<?xml version="1.0" encoding="UTF-8"?><i><chatid>12</chatid><d p="2.5,1,25,16777215,1,0,a,1">后</d><d p="1,5,25,255,1,0,a,2">先</d></i>`), nil
			}
			return response(200, `{"code":-404,"message":"啥都木有"}`), nil
		})},
	}
	ctx := t.Context()

	for _, w := range []Work{{Media: 5}, {Season: 9}, {Episode: 8}} {
		list, err := b.Episodes(ctx, w, false)
		if err != nil || len(list) != 3 {
			t.Fatal(w, list, err)
		}
		e := list[1]
		if e.ID != 12 || e.Work != 9 || e.Service != domain.Bilibili || e.Number != 2 || e.Anime != "星海" || e.Title != "第2话 潮汐" || e.Length != 1441*time.Second {
			t.Fatalf("%+v", e)
		}
		if list[2].Number != -1 || list[2].Title != "总集篇" {
			t.Fatalf("%+v", list[2])
		}
	}
	list, at, err := b.Comments(ctx, 12, false)
	if err != nil || len(list) != 2 || list[0].Text != "先" || list[0].Mode != Top || !at.Equal(now) {
		t.Fatal(list, at, err)
	}
	if _, err := b.Episodes(ctx, Work{Season: 404}, false); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatal(err)
	}

	// Answers are reused, and once stale still beat none.
	n := len(asked)
	if _, _, err := b.Comments(ctx, 12, false); err != nil || len(asked) != n {
		t.Fatal(asked[n:], err)
	}
	now, status = now.Add(freshFor+time.Hour), http.StatusPreconditionFailed
	if list, _, err := b.Comments(ctx, 12, false); err != nil || len(list) != 2 || len(asked) != n+1 {
		t.Fatal(list, asked[n:], err)
	}
	// Turned away, it asks nothing more for a while.
	if _, err := b.Episodes(ctx, Work{Season: 77}, false); !errors.Is(err, ErrLimited) || len(asked) != n+1 {
		t.Fatal(asked[n:], err)
	}
	now, status = now.Add(pause+time.Second), 200
	if _, err := b.Episodes(ctx, Work{Season: 9}, true); err != nil || len(asked) != n+2 {
		t.Fatal(asked[n:], err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.Episodes(canceled, Work{Season: 78}, false); domain.CodeOf(err) != domain.CodeCanceled {
		t.Fatal(err)
	}
}

func TestBilibiliRefusesInJSON(t *testing.T) {
	b := &Bilibili{HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(200, `{"code":-412,"message":"request was banned"}`), nil
	})}}
	if _, err := b.Episodes(t.Context(), Work{Season: 1}, false); !errors.Is(err, ErrLimited) {
		t.Fatal(err)
	}
}

func TestBilibiliTable(t *testing.T) {
	b := &Bilibili{Table: "5\t100\t星の海\t星海\tStar Sea\n6\t0\t星海 第二季\n7\t101\t别的\n"}
	if w, ok := b.Subject(100); !ok || w.Media != 5 {
		t.Fatal(w, ok)
	}
	if w, ok := b.Subject(0); ok {
		t.Fatal("a shared work was found by no subject", w)
	}
	if got := b.Named("ＳＴＡＲ sea！"); len(got) != 1 || got[0].Media != 5 {
		t.Fatal(got)
	}
	if got := b.Search("星海", 4); len(got) != 2 || got[0].Media != 5 || got[1].Media != 6 {
		t.Fatal(got)
	}
	if got := b.Search("星海", 1); len(got) != 1 {
		t.Fatal(got)
	}
	if b.Search("星", 4) != nil || b.Named("！") != nil {
		t.Fatal("too little to go by")
	}

	// The one built in.
	real, subjects, n := &Bilibili{}, map[int]bool{}, 0
	for r := range real.rows() {
		n++
		if r.subject > 0 && subjects[r.subject] {
			t.Error("subject listed twice:", r.subject)
		}
		subjects[r.subject] = true
	}
	if got := real.Named("葬送的芙莉莲"); n < 3000 || len(got) != 1 || got[0].Media != 21087073 {
		t.Fatal(n, got)
	}
}

func TestParseWork(t *testing.T) {
	for text, want := range map[string]Work{
		"https://www.bilibili.com/bangumi/play/ss46089?from=x": {Season: 46089},
		" bilibili.com/bangumi/play/ep779775 ":                 {Episode: 779775},
		"https://www.bilibili.com/bangumi/media/md21087073/":   {Media: 21087073},
		"https://m.bilibili.com/bangumi/play/ss1":              {Season: 1},
		"https://www.bilibili.com/video/BV1xx411c7mD":          {},
		"https://evil.example/bilibili.com/bangumi/play/ss1":   {},
		"葬送的芙莉莲":                                               {},
	} {
		if got, ok := ParseWork(text); got != want || ok != (want != Work{}) {
			t.Error(text, got, ok)
		}
	}
}
