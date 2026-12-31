package desktop

import (
	"context"
	"image/color"
	"net/http"
	"os"
	"testing"
	"time"

	"utsuri/internal/app"
	artworkclient "utsuri/internal/artwork"
	"utsuri/internal/domain"
	"utsuri/internal/schedule"
	"utsuri/internal/settings"
)

func TestDetailBackdropAfterEpisodes(t *testing.T) {
	reading, release := make(chan struct{}), make(chan struct{})
	r := metadataRig(t, func(req *http.Request) (int, string) {
		switch req.URL.Path {
		case "/v0/subjects/7":
			return 200, `{"id":7,"name":"春风"}`
		case "/v0/episodes":
			select {
			case <-reading:
			case <-req.Context().Done():
			}
			return 200, `{"data":[{"id":71,"type":0,"ep":1,"name":"山谷"}],"total":1}`
		}
		return 404, ""
	})
	pictures := detailArtworkCache(t, r, nil)
	r.desk.calls.subjectArtwork = func(ctx context.Context, m domain.Metadata) (domain.Artwork, error) {
		a, err := pictures.SubjectArtwork(ctx, m)
		if m.CheckedAt.IsZero() {
			// The file is on disk, but the episode list reaches the page first.
			close(reading)
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return a, err
	}
	still := writeSolidPNG(t, r.dir, "still.png", 160, 90, color.NRGBA{200, 100, 30, 255})
	r.desk.calls.fetchListedStill = func(context.Context, domain.Metadata, int) (domain.Still, error) {
		select {
		case <-release: // A second fetch must not hide a discarded still.
			return domain.Still{}, nil
		default:
			return domain.Still{File: still, Veiled: still}, nil
		}
	}
	r.desk.openListed(schedule.Entry{ID: 7, Title: "春风"})
	r.see("未看剧照已模糊")
	close(release)
	checkDetailBackdrop(t, r, pictures)
	if !r.HasText("未看剧照已模糊") {
		t.Fatal("recovering the backdrop dropped the visible still")
	}
}

func TestDetailBackdropOnLogoFailure(t *testing.T) {
	r := newRig(t)
	r.see("添加番剧文件夹")
	pictures := detailArtworkCache(t, r, []string{"/logo.png"})
	r.desk.openListed(schedule.Entry{ID: 7, Title: "春风"})
	r.see("在 Bangumi 查看")
	checkDetailBackdrop(t, r, pictures)
}

// Use the real picture cache with an in-memory transport for image downloads.
func detailArtworkCache(t *testing.T, r *rig, logos []string) *app.App {
	t.Helper()
	data, err := os.ReadFile(writeSolidPNG(t, r.dir, "sky.png", 160, 90, color.NRGBA{30, 100, 220, 255}))
	if err != nil {
		t.Fatal(err)
	}
	client := artworkclient.New("https://art.invalid")
	client.Transport = metadataTransport(func(req *http.Request) (int, string) {
		if req.URL.Path == "/t/p/original/sky.png" {
			return 200, string(data)
		}
		return 404, ""
	})
	pictures := app.New(app.Deps{Catalog: r.app.Catalog, Logger: r.desk.Logger, Artwork: client, ArtworkDir: r.dir})
	record := domain.ArtworkRecord{Main: 7, Links: []int{7}, CheckedAt: time.Now(), Backdrop: "/sky.png", Logos: logos}
	if err := pictures.SaveSeenArtwork(t.Context(), 7, record); err != nil {
		t.Fatal(err)
	}
	r.desk.calls.artworkAvailable = pictures.ArtworkAvailable
	r.desk.calls.fetchSubjectArt = pictures.FetchSubjectArtwork
	r.desk.calls.subjectArtwork = pictures.SubjectArtwork
	r.desk.set(func(p *settings.Settings) { p.Metadata, p.Artwork, p.Schedule = true, true, true })
	return pictures
}

func checkDetailBackdrop(t *testing.T, r *rig, pictures *app.App) {
	t.Helper()
	r.desk.requests.Wait()
	r.Frame()
	art, err := pictures.SubjectArtwork(t.Context(), domain.Metadata{Subject: domain.Subject{ID: 7}})
	if err != nil || art.Backdrop == "" {
		t.Fatalf("missing cached backdrop: %+v, %v", art, err)
	}
	if got := r.desk.backdropFor(listed(7)); got != art.Backdrop {
		t.Fatalf("backdrop on page = %q, cached = %q", got, art.Backdrop)
	}
	r.desk.requests.Wait() // decode the backdrop
	r.Frame()
	r.rest()
	if pixel := r.Image().RGBAAt(1250, 120); int(pixel.B)-int(pixel.R) < 100 {
		t.Fatalf("blue backdrop not visible: %v", pixel)
	}
	checkHeroBindings(t, r.Tester)
}
