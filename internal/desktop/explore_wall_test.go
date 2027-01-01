package desktop

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/schedule"
)

func TestExploreKeyboardFocusClearsGlass(t *testing.T) {
	r := newExploreRig(t, func(searched) (int, []searchHit, int) { return 0, nil, 200 })
	r.SetReduceMotion(true)
	var week schedule.Week
	for i := range 36 {
		week.Days[0] = append(week.Days[0], schedule.Entry{ID: i + 1, Title: fmt.Sprintf("番剧%d", i), Doing: 100 - i})
	}
	r.open(week)
	r.wait("番剧0")
	scroll := r.desk.scroll(scrollExplore)
	for _, width := range []float32{900, 1440} {
		r.Resize(width, 600)
		scroll.ScrollTo(0, 0)
		r.rest()
		top := r.at("番剧0").Y
		check := func(name string) {
			t.Helper()
			v, ok := r.AccessByRole(ui.RoleButton, name)
			if !ok || !v.Focused || v.Bounds != v.UnclippedBounds || v.Bounds.Y < top-0.5 {
				t.Errorf("width %v: %s focused=%t at %v, glass ends at %v", width, name, v.Focused, v.UnclippedBounds, top)
			}
		}
		if err := r.Focus("番剧5"); err != nil {
			t.Fatal(err)
		}
		scroll.ScrollTo(0, scroll.MaxY())
		r.rest()
		if scroll.Y() == 0 || scroll.Y() != scroll.MaxY() {
			t.Fatalf("manual scroll while focused: %v of %v", scroll.Y(), scroll.MaxY())
		}
		r.Key(ui.Shift, ui.KeyTab)
		r.rest()
		check("番剧4")
		// The next card is in the same row, fully inside the scroll view
		// but partly under the glass after a small manual scroll.
		scroll.ScrollTo(0, scroll.Y()+10)
		r.rest()
		r.Key(0, ui.KeyTab)
		r.rest()
		check("番剧5")
	}
	if len(r.Untracked())+len(r.StaticEffects()) != 0 {
		t.Fatal(r.Untracked(), r.StaticEffects())
	}
}

func TestExploreGlassDoesNotExposeCoveredCards(t *testing.T) {
	r := newExploreRig(t, func(searched) (int, []searchHit, int) { return 0, nil, 200 })
	r.SetReduceMotion(true)
	var week schedule.Week
	for i := range 36 {
		week.Days[0] = append(week.Days[0], schedule.Entry{ID: i + 1, Title: fmt.Sprintf("番剧%d", i), Doing: 100 - i})
	}
	r.open(week)
	r.wait("番剧0")
	scroll := r.desk.scroll(scrollExplore)
	for _, width := range []float32{900, 1440} {
		r.Resize(width, 600)
		scroll.ScrollTo(0, 0)
		r.rest()
		card := r.at("番剧0")
		// Place the first card behind the gap between seasons and tags.
		gap := ui.Point{X: card.Center().X, Y: r.at("原创").Y - 6}
		scroll.ScrollTo(0, card.Center().Y-gap.Y)
		r.rest()
		button, ok := r.AccessByRole(ui.RoleButton, "番剧0")
		b := button.UnclippedBounds
		if !ok || gap.Y < b.Y || gap.Y > b.Y+b.H || gap.X < b.X || gap.X > b.X+b.W {
			t.Fatalf("width %v: no card at %v, got %v", width, gap, b)
		}
		r.RightClickAt(gap)
		if len(r.Menu()) != 0 {
			t.Errorf("width %v: covered card accepted context menu input", width)
			r.CloseMenu()
		}
		r.ClickAt(gap)
		r.rest()
		if r.desk.at.Peek().page != pageExplore {
			t.Fatalf("width %v: clicked through the filters", width)
		}
		scroll.ScrollTo(0, 0)
		r.rest()
		r.RightClickAt(card.Center())
		if len(r.Menu()) == 0 {
			t.Fatal("visible card no longer accepts input")
		}
		r.CloseMenu()
	}
}
