package desktop

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"utsuri/internal/domain"
)

func TestQuarters(t *testing.T) {
	q := quarterOf("2026-12-10")
	if q != (quarter{2026, 3}) || q.String() != "秋 2026" || q.add(1) != (quarter{2027, 0}) || q.add(-4).String() != "秋 2025" {
		t.Errorf("quarters around %v", q)
	}
	if !q.add(-1).before(q) || q.before(q) || q.start() != time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC) {
		t.Error("order of quarters")
	}
	if u := quarterOf("2026"); u.known() || u.String() != "其他" {
		t.Errorf("unknown date %v", u)
	}
}

// Without the user's word only local pictures show; with it the rest follows.
func TestArtForPages(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	r.see("最近添加")
	// Home can appear during the launch scan, whose reload reads the pictures
	// again while calls are being replaced below.
	drainDownloads(r)
	id := r.desk.shelf.Peek().cards[0].Series.ID
	var fetched atomic.Int32
	var still atomic.Bool
	kept := domain.Still{File: "still", Veiled: "veiled"}
	r.desk.calls.artwork = func(context.Context, domain.SeriesID) (domain.Artwork, error) {
		if fetched.Load() == 0 {
			return domain.Artwork{Logos: []string{"logo"}}, nil
		}
		a := domain.Artwork{Logos: []string{"logo"}, Backdrop: "wide"}
		if still.Load() { // like the real one, a reading has what was fetched
			a.Stills = map[domain.EpisodeID]domain.Still{5: kept}
		}
		return a, nil
	}
	r.desk.calls.fetchArtwork = func(context.Context, domain.SeriesID) (bool, error) { fetched.Add(1); return true, nil }
	r.desk.calls.fetchStill = func(_ context.Context, _ domain.SeriesID, ep domain.EpisodeID) (domain.Still, error) {
		still.Store(true)
		return kept, nil
	}
	art := func() *domain.Artwork { return r.desk.picturesOf(id).Peek() }
	needs := []artNeed{{series: id, episode: 5}, {series: id}, {series: listed(7)}}

	r.desk.findArt(t.Context(), nil, needs)
	r.until("local pictures", func() bool { return len(art().Logos) == 1 })
	r.desk.requests.Wait()
	if fetched.Load() != 0 || art().Backdrop != "" {
		t.Fatal("fetched without consent")
	}
	r.desk.findArt(t.Context(), t.Context(), needs)
	rest := func() bool { return art().Backdrop == "wide" && art().Stills[5].File == "still" }
	r.until("the rest", rest)
	r.desk.requests.Wait()

	// A later reload of the library reads the pictures again and keeps them.
	r.desk.reload()
	drainDownloads(r)
	if !rest() {
		t.Fatalf("a reload lost pictures: %+v", *art())
	}
}
