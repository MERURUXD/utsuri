package desktop

import (
	"slices"
	"strings"
	"testing"
	"time"

	"utsuri/internal/settings"
)

func TestHomeResumePreference(t *testing.T) {
	r, pending := twoStarted(t)
	const garden = "铁皮花园，第 1 集"
	r.pick(garden)
	r.see("继续播放")
	if err := r.Focus(garden); err != nil {
		t.Fatal(err)
	}
	setResume := func(on bool) {
		r.desk.set(func(s *settings.Settings) { s.Resume = on })
		r.rest()
	}
	setResume(false)
	if r.chosen() != garden || !r.Focused(garden) {
		t.Errorf("changing the start position disturbed the selected card: %q", r.chosen())
	}
	if !r.shows("从头播放") || r.shows("继续播放") {
		t.Errorf("resume disabled on a series: %q", r.Texts())
	}
	if err := r.RightClick(garden); err != nil {
		t.Fatal(err)
	}
	if menu := r.Menu(); slices.Contains(menu, "从头播放") || !slices.Contains(menu, "标记为看过") {
		t.Errorf("unexpected actions with resume disabled: %q", menu)
	}
	r.CloseMenu()
	const clip = "mystery_clip.mkv，待确认"
	r.pick(clip)
	if err := r.RightClick(clip); err != nil {
		t.Fatal(err)
	}
	if menu := r.Menu(); len(menu) == 0 || menu[0] != "在访达中显示" {
		t.Errorf("unexpected pending file menu: %q", menu)
	}
	r.CloseMenu()
	r.press("从头播放")
	m := nextMock(r)
	r.until("pending file opened", func() bool { return len(m.State().Opens) > 0 })
	if got := m.State().Opens[0]; got.Path != pending || got.Start != 0 {
		t.Fatalf("opened %q at %v, want the chosen file from the start", got.Path, got.Start)
	}
	r.rest()
	r.press("返回")
	r.until("player closed", func() bool { return m.State().Closed && r.desk.player.Peek() == nil })
	drainDownloads(r)
	r.pick(garden)
	setResume(true)
	if static := r.StaticEffects(); len(static) != 0 {
		t.Errorf("static effects: %q", static)
	}
	r.press("继续播放")
	m = nextMock(r)
	r.until("episode opened", func() bool { return len(m.State().Opens) > 0 })
	if got := m.State().Opens[0]; !strings.Contains(got.Path, "铁皮花园") || got.Start != 3*time.Minute {
		t.Fatalf("opened %q at %v, want the saved episode and position", got.Path, got.Start)
	}
}
