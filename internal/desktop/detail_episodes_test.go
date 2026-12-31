package desktop

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

func TestDetailEpisodeNumberFits(t *testing.T) {
	// At 1324 DIPs the four-column grid gives each episode 256 DIPs.
	for _, n := range []float64{110, 111, 112, 110.5, 999.75} {
		e := domain.EpisodeView{
			Episode: domain.Episode{Number: &n},
			Assets:  []domain.AssetView{{Path: "one"}, {Path: "two"}},
		}
		if n == 999.75 {
			e.Assets = append(e.Assets, make([]domain.AssetView, 10)...)
		}
		e.Watch.Watched = true
		var row ui.Element
		w := ui.NewTester(func() {
			row = ui.Row().Style(s.Width(s.Fill)).Children(func() {
				new(desk).numberCard(app.SeasonEpisode{Number: n, Local: &e, Aired: true}, &detail{}, nil)
			})
		}, 256, 72)
		w.Advance(time.Second)
		if !w.HasExactText(episodeName(e.Episode)) || row.Truncated().Peek() {
			t.Errorf("episode %v lost its full number in the watched, multi-version card", n)
		}
		w.Close()
	}
}
