package desktop

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/settings"
	"utsuri/internal/watch"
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

func TestHomeResumeEarlierProgressOnNextEpisode(t *testing.T) {
	r := newRig(t, "纸船")
	r.see("开始播放")
	id := r.desk.shelf.Peek().cards[0].Series.ID
	eps, err := r.app.Episodes(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	saveProgress(t, r, app.PlayRequest{EpisodeID: eps[1].Episode.ID}, 8*time.Minute)
	// The first episode finished strictly after the checkpoint, even at millisecond precision.
	if err := r.app.Catalog.(watch.Store).SetWatched(t.Context(), eps[0].Episode.ID, true, time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	r.reload()
	items := r.desk.shelf.Peek().next
	if len(items) != 1 || items[0].Episode == nil || items[0].Episode.ID != eps[1].Episode.ID || items[0].Resume != 0 || items[0].New() {
		t.Fatalf("expected episode two as next up, got %+v", items)
	}
	if !r.shows("继续播放") || r.shows("播放下一集") {
		t.Fatalf("saved position missing from the home action: %q", r.Texts())
	}
	r.desk.set(func(s *settings.Settings) { s.Resume = false })
	r.rest()
	if !r.shows("从头播放") || r.shows("继续播放") {
		t.Fatalf("resume disabled on next episode: %q", r.Texts())
	}
	r.desk.set(func(s *settings.Settings) { s.Resume = true })
	r.rest()
	r.press("更多")
	r.Advance(menuTime)
	if !r.shows("从头播放") {
		t.Errorf("missing restart action: %q", r.Texts())
	}
	r.Key(0, ui.KeyEscape)
	r.rest()
	r.press("继续播放")
	m := nextMock(r)
	r.until("next episode playback", func() bool { return len(m.State().Opens) > 0 })
	got := m.State().Opens[0]
	if got.Path != eps[1].Assets[0].Path || got.Start != 8*time.Minute {
		t.Errorf("expected episode two at eight minutes, got %+v", got)
	}
}
