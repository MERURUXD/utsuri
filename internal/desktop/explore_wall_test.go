package desktop

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/schedule"
)

func TestExploreKeyboardFocusClearsTitleBar(t *testing.T) {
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
		const top = barFade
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

func TestExploreTitleBarCoversCards(t *testing.T) {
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
		// An empty part of the title bar, over the first card.
		gap := ui.Point{X: r.at("刷新").X - 40, Y: barTop + barHeight/2}
		card = r.at("番剧0")
		gap.X = max(card.X+10, min(gap.X, card.X+card.W-10))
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
			t.Fatalf("width %v: clicked through the title bar", width)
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

func TestExploreFiltersScrollAway(t *testing.T) {
	r := newExploreRig(t, func(searched) (int, []searchHit, int) { return 0, nil, 200 })
	var week schedule.Week
	for i := range 60 {
		week.Days[0] = append(week.Days[0], schedule.Entry{ID: i + 1, Title: fmt.Sprintf("番剧%d", i), Doing: 100 - i, Score: 8, Votes: 100})
	}
	r.Resize(900, 600)
	r.open(week)
	r.wait("番剧0")
	scroll := r.desk.scroll(scrollExplore)
	now := r.desk.explore.now
	label := fmt.Sprintf("%d 年%s", now.year, now.season()) + "，回到顶部"
	if r.named(label) || r.named("回到顶部") {
		t.Fatal("the way back shows at the top")
	}
	for _, name := range []string{label, "回到顶部"} {
		scroll.ScrollTo(0, 200)
		r.rest()
		if !r.named(label) || r.named("回到顶部") {
			t.Fatal("past the seasons only the title bar should lead back")
		}
		if b := r.at("运动"); b.Y+b.H > barSolid && b.H > 0 {
			t.Fatalf("the tags stayed at %v", b)
		}
		scroll.ScrollTo(0, 700)
		r.rest()
		r.press(name)
		r.Advance(openTime / 3)
		if y := scroll.Y(); y <= 0 || y >= 700 {
			t.Fatalf("%s jumped to %v", name, y)
		}
		r.rest()
		if scroll.Y() != 0 || r.named(label) || r.named("回到顶部") {
			t.Fatalf("%s left the page at %v", name, scroll.Y())
		}
	}
	r.press("评分")
	r.rest()
	scroll.ScrollTo(0, 300)
	r.rest()
	if want := fmt.Sprintf("%d 年%s · 按评分，回到顶部", now.year, now.season()); !r.named(want) {
		t.Errorf("no %q in the title bar", want)
	}
	// With the keyboard the filters come back from behind the title bar.
	if err := r.Focus("番剧0"); err != nil {
		t.Fatal(err)
	}
	scroll.ScrollTo(0, 300)
	r.rest()
	r.Key(ui.Shift, ui.KeyTab)
	r.rest()
	if scroll.Y() != 0 || !r.Focused("评分") {
		t.Errorf("Tab went to the filters at %v", scroll.Y())
	}
	r.SetReduceMotion(true)
	scroll.ScrollTo(0, 700)
	r.rest()
	r.press("回到顶部")
	if scroll.Y() != 0 {
		t.Error("the way back moves in spite of reduced motion")
	}
	if untracked, static := r.Untracked(), r.StaticEffects(); len(untracked)+len(static) > 0 {
		t.Errorf("untracked reads %q, static effects %q", untracked, static)
	}
}
