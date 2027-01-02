package desktop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestDanmakuMenuRetriesFailedEdits(t *testing.T) {
	r, p := danmakuPlayer(t, "")
	openDanmakuMenu(r)
	path := filepath.Join(r.dir, "settings.json")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	r.press("75%")
	r.Key(0, ui.KeyTab)
	if !r.Focused("字号") {
		t.Fatal("Tab from area did not reach scale")
	}
	r.Key(0, ui.KeyRight)
	if v := p.prefs.Peek(); v.DanmakuArea != 50 || v.DanmakuScale != 100 {
		t.Fatalf("failed edits changed area or scale to %d, %d", v.DanmakuArea, v.DanmakuScale)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	// Retry without reopening. Both inputs must start at the saved values.
	r.Key(0, ui.KeyRight)
	r.press("75%")
	if v := p.prefs.Peek(); v.DanmakuArea != 75 || v.DanmakuScale != 105 {
		t.Fatalf("retry saved area and scale %d, %d", v.DanmakuArea, v.DanmakuScale)
	}
}
