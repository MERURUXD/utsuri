package desktop

import (
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/schedule"
)

func TestExploreFiltersFit(t *testing.T) {
	r := newExploreRig(t, func(searched) (int, []searchHit, int) { return 0, nil, 200 })
	r.SetReduceMotion(true)
	r.open(schedule.Week{})
	for _, width := range []float32{1280, 1200, 1192, 1100, 1080, 900} {
		r.Resize(width, 600)
		r.rest()
		order := r.at("排序")
		for _, name := range tagNames {
			item, ok := r.AccessByRole(ui.RoleToggleButton, name)
			b := item.Bounds
			if !ok || b.Empty() || b.W+0.5 < item.UnclippedBounds.W || !b.Intersect(order).Empty() {
				t.Errorf("width %v: %s at %v, want all of %v clear of sorting at %v", width, name, b, item.UnclippedBounds, order)
			}
		}
	}
	// The two rows are one keyboard group, including its last tag.
	if err := r.Focus(tagNames[0]); err != nil {
		t.Fatal(err)
	}
	r.Key(0, ui.KeyEnd)
	if !r.Focused("运动") {
		t.Fatal("End did not reach the last genre")
	}
	r.Key(0, ui.KeySpace)
	if v, ok := r.AccessNamed("运动"); !ok || !v.Checked {
		t.Fatal("last genre not selected")
	}
	r.wait("清除条件")
	if err := r.Focus("热度"); err != nil {
		t.Fatal(err)
	}
	r.Key(0, ui.KeyRight)
	r.until("sort by score", func() bool { return r.desk.rank.Peek() == byScore && r.Checked("评分") })
	r.press("清除条件")
	r.until("original order", func() bool {
		return r.desk.rank.Peek() == byWatchers && r.Checked("热度") && !r.Checked("运动") && !r.named("清除条件")
	})
	if untracked, static := r.Untracked(), r.StaticEffects(); len(untracked)+len(static) > 0 {
		t.Errorf("untracked reads %q, static effects %q", untracked, static)
	}
}

func TestExploreCardReadsItsFacts(t *testing.T) {
	const title = "风从海岸吹向远方时我们曾经在车站等过的那一班列车"
	r := newExploreRig(t, func(searched) (int, []searchHit, int) { return 0, nil, 200 })
	var w schedule.Week
	entry := schedule.Entry{ID: 1, Title: title, Score: 8.6, Votes: 300, Doing: 31000}
	w.Days[time.Monday] = []schedule.Entry{entry}
	r.Resize(900, 600)
	r.open(w)
	r.wait(title)
	check := func() {
		t.Helper()
		v, ok := r.AccessByRole(ui.RoleButton, title)
		if !ok || v.Description != "8.6 分　3.1 万人在看" {
			t.Fatalf("missing title or facts for %q: %q", v.Name, v.Description)
		}
	}
	check()
	// A single cover switches the same entry from a text card to a poster.
	r.desk.calendarCover("offline").Set(calendarCover{file: writeSolidPNG(t, t.TempDir(), "cover.png", 40, 60, color.NRGBA{R: 100, A: 255})})
	next := *r.desk.week.Peek()
	entry.Cover = "offline"
	next.Days[time.Monday] = []schedule.Entry{entry}
	r.desk.week.Set(&next)
	r.rest()
	check()
}

func TestExploreYearPickerAnchorAndLifetime(t *testing.T) {
	r := newExploreRig(t, func(searched) (int, []searchHit, int) { return 0, nil, 200 })
	r.Resize(900, 600)
	var selectYear func(int)
	cancelled := 0
	current := quarterAt(time.Now())
	r.desk.PickYear = func(box ui.Rect, first, last, selected int, done func(int)) func() {
		if box.W < 44 || box.W > 80 || box.H > 30 || box.H < 24 || box.Intersect(r.at("年份")).W < box.W-0.1 || box.Intersect(r.at("年份")).H < box.H-0.1 {
			t.Errorf("unexpected picker bounds %v", box)
		}
		if first != firstYear || last != current.year || selected != r.desk.explore.season.Peek().year {
			t.Errorf("wrong year range or selection: %d…%d (%d)", first, last, selected)
		}
		selectYear = done
		return func() { cancelled++ }
	}
	r.open(schedule.Week{})
	r.press("年份")
	if selectYear == nil {
		t.Fatal("picker did not open")
	}
	selectYear(0)
	r.rest()
	if r.desk.explore.season.Peek() != current {
		t.Fatal("cancelling the picker changed the season")
	}
	r.Key(0, ui.KeyDown)
	if v, ok := r.AccessNamed("年份"); !ok || !v.Expanded {
		t.Fatal("keyboard did not reopen the picker")
	}
	selectYear(firstYear)
	r.rest()
	want := quarter{firstYear, 3}
	if got := r.desk.explore.season.Peek(); got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
	r.press("年份")
	r.press("首页")
	r.rest()
	selectYear(current.year)
	if r.desk.explore.season.Peek() != want || cancelled != 1 {
		t.Fatalf("a closed picker outlived its page, cancellations %d", cancelled)
	}
}
