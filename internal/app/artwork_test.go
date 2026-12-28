package app

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"utsuri/internal/artwork"
	"utsuri/internal/domain"
	"utsuri/internal/numbering"
)

func TestArtworkCache(t *testing.T) {
	ctx := t.Context()
	a, _ := seasonApp(t)
	now := time.Now()
	a.d.Clock = func() time.Time { return now }
	a.d.ArtworkDir = t.TempDir()
	a.d.Artwork = artwork.New("https://art.invalid")
	const mapping = `{"schemaVersion":1,"subjects":[{"bangumiId":12,"targets":[{"type":"tv","id":42,"season":1}]},{"bangumiId":13,"targets":[{"type":"movie","id":19}]}]}`
	var b bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 320, 180))
	for i := range img.Pix {
		img.Pix[i] = byte(i)
	}
	followOK(t, png.Encode(&b, img))
	var stills, works atomic.Int32
	fail, broken := false, false
	a.d.Artwork.Transport = subjectHTTP(func(r *http.Request) (int, string) {
		switch r.URL.Host + r.URL.Path {
		case "github.com/open-ani/bangumi-tmdb/releases/latest/download/manifest.json":
			return 200, fmt.Sprintf(`{"schemaVersion":1,"sourceCommit":"%s","files":{"subjects.json":{"sha256":"%x"}}}`, strings.Repeat("a", 40), sha256.Sum256([]byte(mapping)))
		case "github.com/open-ani/bangumi-tmdb/releases/download/data-" + strings.Repeat("a", 40) + "/subjects.json":
			return 200, mapping
		case "art.invalid/v1/tv/42":
			works.Add(1)
			if broken {
				return 200, `{"schemaVersion":1,"backdrops":[{"path":"/broken.jpg"}],"logos":[]}`
			}
			if fail {
				return 502, ""
			}
			return 200, `{"schemaVersion":1,"backdrops":[{"path":"/a.jpg"}],"logos":[{"path":"/b.png"},{"path":"/c.webp"},{"path":"/d.jpg"},{"path":"/ignored.jpg"}]}`
		case "art.invalid/v1/tv/42/season/1":
			return 200, `{"schemaVersion":1,"episodes":[{"number":1,"airDate":null,"still":"/s.jpg"}]}`
		case "art.invalid/v1/movie/19":
			works.Add(1)
			return 200, `{"schemaVersion":1,"backdrops":[{"path":"/movie.jpg"}],"logos":[]}`
		case "image.tmdb.org/t/p/original/broken.jpg":
			return 200, "not an image"
		case "image.tmdb.org/t/p/original/s.jpg":
			stills.Add(1)
		case "image.tmdb.org/t/p/original/a.jpg", "image.tmdb.org/t/p/original/b.png", "image.tmdb.org/t/p/original/c.webp", "image.tmdb.org/t/p/original/d.jpg", "image.tmdb.org/t/p/original/movie.jpg":
		default:
			t.Error(r.URL)
			return 404, ""
		}
		return 200, b.String()
	})
	id := addShow(t, a, "Test", [2]int{1, 1})
	eps, err := a.Episodes(ctx, id)
	followOK(t, err)
	ep := eps[0].Episode.ID
	if changed, err := a.FetchArtwork(ctx, id); changed || err != nil {
		t.Fatal(err)
	}
	if f, err := a.FetchStill(ctx, id, ep); err != nil || f.File != "" {
		t.Fatal(f, err)
	}
	m := domain.Metadata{SeriesID: id, Origin: domain.OriginManual, Subject: domain.Subject{ID: 12}, Episodes: []domain.SubjectEpisode{regularEpisode(1, 1, "")}}
	save := func() { _, err := a.SaveMetadata(ctx, m, "", nil); followOK(t, err) }
	save()
	if changed, err := a.FetchArtwork(ctx, id); !changed || err != nil {
		t.Fatal(err)
	}
	if changed, err := a.FetchArtwork(ctx, id); changed || err != nil || works.Load() != 1 || stills.Load() != 0 {
		t.Fatal(changed, err)
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			if f, err := a.FetchStill(ctx, id, ep); err != nil || f.Veiled == "" {
				t.Error(f, err)
			}
		})
	}
	wg.Wait()
	art, err := a.Artwork(ctx, id)
	if err != nil || art.Backdrop == "" || len(art.Logos) != 3 || stills.Load() != 1 {
		t.Fatal(art, err)
	}
	for path, width := range map[string]int{art.Stills[ep].File: 584, art.Stills[ep].Veiled: 292} {
		data, err := os.ReadFile(path)
		followOK(t, err)
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width != width {
			t.Fatal(cfg, err)
		}
	}
	m.More = []domain.SeasonSubject{{Season: 2, Subject: domain.Subject{ID: 13}}}
	save()
	_, err = a.FetchArtwork(ctx, id)
	followOK(t, err)
	if works.Load() != 2 {
		t.Fatal("new link did not refresh")
	}
	now = now.Add(14 * day)
	fail = true
	if _, err = a.FetchArtwork(ctx, id); err == nil {
		t.Fatal("missing failure")
	}
	got, err := a.Artwork(ctx, id)
	if err != nil || got.Backdrop != art.Backdrop {
		t.Fatal(got, err)
	}
	_, err = a.FetchArtwork(ctx, id)
	followOK(t, err)
	fail = false
	now = now.Add(retryAge) // one failure must not cost a day
	_, err = a.FetchArtwork(ctx, id)
	followOK(t, err)
	if works.Load() != 4 {
		t.Fatal(works.Load())
	}
	now = now.Add(14 * day)
	broken = true
	if _, err = a.FetchArtwork(ctx, id); err == nil {
		t.Fatal("invalid image")
	}
	got, err = a.Artwork(ctx, id)
	if err != nil || got.Backdrop != art.Backdrop || len(got.Logos) != 3 {
		t.Fatal(got, err)
	}
	// The same work without a series: Bangumi's own episodes have stills.
	seen := domain.Metadata{Subject: domain.Subject{ID: 12, Episodes: 1}, Episodes: []domain.SubjectEpisode{regularEpisode(121, 1, "")}}
	broken = false
	changed, err := a.FetchSubjectArtwork(ctx, seen)
	followOK(t, err)
	st, err := a.FetchListedStill(ctx, seen, 121)
	followOK(t, err)
	got, err = a.SubjectArtwork(ctx, seen)
	if err != nil || !changed || got.Backdrop != art.Backdrop || st.File == "" || got.Listed[121] != st || len(got.Stills) > 0 {
		t.Fatal(changed, got, st, err)
	}
	if seasons := a.Seasons(nil, seen); len(seasons) != 1 || len(seasons[0].Episodes) != 1 || seasons[0].Episodes[0].Online.ID != 121 {
		t.Fatal(seasons)
	}
	broken = false
	now = now.Add(122 * day)
	_, err = a.FetchStill(ctx, id, ep)
	followOK(t, err)
	if stills.Load() != 2 {
		t.Fatal("stale still")
	}
	m.Subject.ID = 13
	m.More = nil
	save()
	_, err = a.FetchArtwork(ctx, id)
	followOK(t, err)
	got, err = a.Artwork(ctx, id)
	if err != nil || got.Backdrop == "" || got.Backdrop == art.Backdrop || len(got.Stills) > 0 {
		t.Fatal(got, err)
	}
	now = now.Add(20 * day)
	_, err = a.Artwork(ctx, id)
	followOK(t, err)
	if _, err = os.Stat(art.Backdrop); !os.IsNotExist(err) {
		t.Fatal("old file remains")
	}
}

func TestStillDoubt(t *testing.T) {
	m := domain.Metadata{Season: 1, Subject: domain.Subject{ID: 1, Episodes: 1}, Episodes: []domain.SubjectEpisode{regularEpisode(11, 1, "")}, More: []domain.SeasonSubject{{Season: 2, Subject: domain.Subject{ID: 2}, Episodes: []domain.SubjectEpisode{regularEpisode(21, 1, ""), regularEpisode(22, 2, "")}}}}
	eps := []domain.EpisodeView{numbered(1, 1, 1), numbered(2, 2, 2)}
	n := 2
	r := domain.ArtworkRecord{Targets: map[int][]domain.ArtTarget{2: {{Type: "tv", ID: 7, Season: &n}}}, Seasons: map[string][]domain.ArtEpisode{"7/2": {{Number: 1, Still: "a"}, {Number: 2, Still: "b"}}}}
	if !numbering.New(m, eps).Episodes(eps)[2].Doubt || len(stillPaths(m, eps, r, 2)) != 0 {
		t.Fatal("ambiguous still")
	}
	eps = append(eps, numbered(3, 2, 3))
	if stillPaths(m, eps, r, 2)[2] != "a" {
		t.Fatal("continuing still")
	}
}
