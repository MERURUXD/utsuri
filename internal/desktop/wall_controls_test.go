package desktop

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestWallSegmentsRefresh(t *testing.T) {
	chosen, count, covered := ui.NewSignal(1), ui.NewSignal("2"), ui.NewSignal(false)
	w := ui.NewTester(func() {
		systemWallSegments(chosen, "分类", covered.Get, segment{name: "全部"}, segment{name: "未看", count: count.Get})
	}, 360, 100)
	defer w.Close()
	for _, hide := range []bool{false, true, false} {
		covered.Set(hide)
		count.Set("3")
		w.Advance(time.Second)
		if !w.Checked("未看 3") || w.HasText("未看 2") {
			t.Fatalf("lost selection or stale count with occlusion %v: %v", hide, w.Texts())
		}
	}
	if err := w.Focus("未看 3"); err != nil {
		t.Fatal(err)
	}
	covered.Set(true)
	w.Advance(time.Second)
	if !w.Focused("未看 3") {
		t.Fatal("sort lost keyboard focus under the title bar")
	}
	w.Key(0, ui.KeyHome)
	if chosen.Peek() != 0 {
		t.Fatal("Home did not select the first filter")
	}
}

func TestPosterWidthRetry(t *testing.T) {
	r := wallRig(t, []wallShow{{name: "甲", ago: 1}})
	r.press("海报大小、排序、媒体库文件夹")
	r.chooseMenu("海报大小…")
	r.rest()
	before := r.desk.prefs.Peek().PosterWidth
	path := filepath.Join(r.dir, "settings.json")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	r.Key(0, ui.KeyRight)
	if got := r.desk.prefs.Peek().PosterWidth; got != before {
		t.Fatalf("failed save changed width to %d", got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	r.Key(0, ui.KeyRight)
	if got := r.desk.Settings.Get().PosterWidth; got != before+10 {
		t.Fatalf("retry saved width %d, want %d", got, before+10)
	}
}
