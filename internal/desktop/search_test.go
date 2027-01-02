package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/schedule"
)

func TestSearchMountSwitchesWithPage(t *testing.T) {
	r := newExploreRig(t, func(v searched) (int, []searchHit, int) {
		return 0, nil, 200
	})
	r.open(schedule.Week{})
	d := r.desk
	d.Find()
	r.Type("雨")
	if d.explore.text.Peek() != "雨" || d.query.Peek() != "" {
		t.Fatalf("explore=%q library=%q find=%t focused=%t", d.explore.text.Peek(), d.query.Peek(), d.find != nil, r.Focused("搜索"))
	}
	r.Key(0, ui.KeyEscape)
	r.rest()
	if d.explore.text.Peek() != "" || d.explore.asked.Peek() != "" || len(r.requests()) != 0 {
		t.Fatal("Escape did not cancel the pending search")
	}
	r.Type("雪")
	d.open(route{page: pageHome})
	r.rest()
	if d.explore.text.Peek() != "" {
		t.Fatal("exploration query survived navigation")
	}
	d.Find()
	r.Type("風")
	if d.query.Peek() != "風" || d.at.Peek().page != pageLibrary {
		t.Fatal("Find did not target the library after leaving exploration")
	}
	r.Key(0, ui.KeyEscape)
	r.Type("星")
	if d.query.Peek() != "星" {
		t.Fatal("Escape did not clear and retain focus")
	}
	d.open(route{page: pageExplore})
	r.rest()
	if d.query.Peek() != "" {
		t.Fatal("library query survived navigation")
	}
}

func TestSearchFindIgnoresDrop(t *testing.T) {
	r := newRig(t, "月")
	r.see("新添加")
	r.desk.drop.Set(true)
	r.desk.Find()
	if r.Focused("搜索") {
		t.Fatal("Find took focus through the drop target")
	}
}
