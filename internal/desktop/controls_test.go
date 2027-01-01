package desktop

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/playback"
	"utsuri/internal/settings"
)

// nextMock waits for a new mock engine while pumping UI frames so posted
// callbacks (such as playAsset or restart) can run.
func nextMock(r *rig) *playback.Mock {
	r.Helper()
	var m *playback.Mock
	r.until("next playback mock", func() bool {
		select {
		case m = <-r.mocks:
			return true
		default:
			return false
		}
	})
	return m
}

func TestPlayerSeekAndPauseControls(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	h := listen(r)
	p, m := startMedia(r, h)
	r.rest()

	// Space toggles pause and play while the player has focus, and the play/pause button does too.
	r.Key(0, ui.KeySpace)
	r.until("paused by Space", func() bool { return m.State().Paused })
	r.Key(0, ui.KeySpace)
	r.until("resumed by Space", func() bool { return !m.State().Paused })

	// Seeking backward at 0:00 clamps to 0 without going negative.
	r.Key(0, ui.KeyLeft)
	r.until("seek clamped at start", func() bool {
		seeks := m.State().Seeks
		return len(seeks) >= 1 && seeks[len(seeks)-1] == 0
	})
	if !r.HasExactText("0:00") {
		t.Fatalf("expected 0:00 after clamping at start, got %q", r.Texts())
	}

	// Default SeekStep is 10 s; Right advances by 10 s and clicking 前进 advances another 10 s.
	r.Key(0, ui.KeyRight)
	r.until("stepped forward 10s", func() bool {
		seeks := m.State().Seeks
		return len(seeks) >= 2 && seeks[len(seeks)-1] == 10*time.Second && p.snap.Peek().Position == 10*time.Second
	})
	r.see("0:10")

	r.press("前进")
	r.until("button stepped forward to 20s", func() bool {
		return p.snap.Peek().Position == 20*time.Second
	})
	r.see("0:20")

	r.press("后退")
	r.until("button stepped back to 10s", func() bool {
		return p.snap.Peek().Position == 10*time.Second
	})
	r.see("0:10")

	r.press("播放或暂停")
	r.until("paused by button", func() bool { return m.State().Paused })
	r.press("播放或暂停")
	r.until("resumed by button", func() bool { return !m.State().Paused })

	// Hovering along the timeline shows a preview timestamp; clicking seeks there.
	if bar, ok := r.AccessNamed("播放位置"); ok && bar.Bounds.W > 0 {
		mid := ui.Point{X: bar.Bounds.X + bar.Bounds.W/2, Y: bar.Bounds.Y + bar.Bounds.H/2}
		r.MoveTo(mid)
		r.see("往后")
		r.ClickAt(mid)
		r.until("timeline click sought forward", func() bool { return p.snap.Peek().Position > 5*time.Minute })
	}

	// Stepping past the end clamps to the episode duration and never marks it watched.
	nearEnd := m.Duration - 4*time.Second
	if err := m.Emit(t.Context(), playback.Event{Generation: p.snap.Peek().Generation, Kind: playback.EventPosition, Position: nearEnd}); err != nil {
		t.Fatal(err)
	}
	r.until("near end position", func() bool { return p.snap.Peek().Position == nearEnd })
	r.press("前进")
	r.until("clamped to duration", func() bool {
		seeks := m.State().Seeks
		return len(seeks) > 0 && seeks[len(seeks)-1] == m.Duration
	})
	r.see("24:00")

	r.press("返回")
	r.until("engine closed", func() bool { return m.State().Closed })
	cards, err := r.app.Series(t.Context(), domain.SeriesQuery{})
	if err != nil || len(cards) != 1 || cards[0].Watched != 0 {
		t.Fatalf("seeking to the end marked watched: cards=%+v err=%v", cards, err)
	}
}

func TestPlayerVolumeBoundsAndMute(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	h := listen(r)
	p, m := startMedia(r, h)
	r.rest()

	// Starting at 100, KeyUp stays clamped at 100.
	r.Key(0, ui.KeyUp)
	r.Advance(100 * time.Millisecond)
	if v := m.State().Volume; v != 100 {
		t.Fatalf("volume exceeded upper bound: %v", v)
	}

	// Lower volume twice (100 -> 95 -> 90).
	r.Key(0, ui.KeyDown)
	r.until("volume 95", func() bool { return m.State().Volume == 95 && p.snap.Peek().Volume == 95 })
	r.Key(0, ui.KeyDown)
	r.until("volume 90", func() bool { return m.State().Volume == 90 && p.snap.Peek().Volume == 90 })

	// Muting shows 0 on the slider while keeping the engine's stored volume at 90.
	r.Key(0, ui.KeyM)
	r.until("muted", func() bool { return m.State().Muted && p.snap.Peek().Muted })
	r.until("slider reflects mute", func() bool {
		v, ok := r.AccessNamed("音量")
		return ok && v.Now == 0
	})
	if m.State().Volume != 90 {
		t.Fatalf("mute altered saved volume: %v", m.State().Volume)
	}

	// Clicking 静音 unmutes and restores 90.
	r.press("静音")
	r.until("unmuted", func() bool { return !m.State().Muted && !p.snap.Peek().Muted })
	r.until("slider restored to 90", func() bool {
		v, ok := r.AccessNamed("音量")
		return ok && v.Now == 90
	})
	if m.State().Volume != 90 {
		t.Fatalf("unmute did not restore volume 90, got %v", m.State().Volume)
	}

	// Raising volume while muted clears mute and adjusts volume.
	r.Key(0, ui.KeyM)
	r.until("muted again", func() bool { return m.State().Muted && p.snap.Peek().Muted })
	r.Key(0, ui.KeyUp)
	r.until("KeyUp unmuted and raised to 95", func() bool {
		st := m.State()
		sn := p.snap.Peek()
		return !st.Muted && st.Volume == 95 && !sn.Muted && sn.Volume == 95
	})

	// Lower all the way to 0 and press Down once more to verify lower bound clamping.
	for target := 90.0; target >= 0; target -= 5 {
		r.Key(0, ui.KeyDown)
		want := target
		r.until("lowering volume", func() bool { return m.State().Volume == want && p.snap.Peek().Volume == want })
	}
	r.Key(0, ui.KeyDown)
	r.Advance(100 * time.Millisecond)
	if v := m.State().Volume; v != 0 {
		t.Fatalf("volume went below 0: %v", v)
	}

	// Leaving the player saves the changed volume to settings.
	r.press("返回")
	r.until("engine closed", func() bool { return m.State().Closed })
	r.until("volume saved in settings", func() bool { return r.prefs.Get().Volume == 0 })
}

func TestPlayerSpeedMenu(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	h := listen(r)
	_, m := startMedia(r, h)
	wakePlayerControls(r)

	r.openPopup("倍速")
	if row := r.popupItem("1×"); !row.Checked {
		t.Fatalf("default speed 1× not checked: %+v", row)
	}

	r.choosePopup("1.5×")
	r.until("speed set to 1.5", func() bool { return m.State().Speed == 1.5 })
	r.see("1.5×")

	r.openPopup("倍速")
	if row := r.popupItem("1.5×"); !row.Checked {
		t.Fatalf("selected speed 1.5× not checked: %+v", row)
	}
	r.choosePopup("0.75×")
	r.until("speed set to 0.75", func() bool { return m.State().Speed == 0.75 })
}

func wakePlayerControls(r *rig) {
	r.Helper()
	// Playback can start before the picture has landed, and waiting for
	// episode metadata can outlast the idle timer.
	p := r.desk.player.Peek()
	r.until("player arrival", func() bool { return p.grown.Peek() && r.desk.under.Peek() })
	r.MoveTo(ui.Point{X: 400, Y: 300})
	r.Advance(enterTime)
}

func TestPlayerFullscreenAndEscape(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	// ControlsLeft > 0 represents a windowed macOS title bar (not fullscreen).
	fullscreen := false
	toggles := 0
	r.SetTitleBar(ui.TitleBar{Height: 52, Left: 74, ControlsLeft: 14, Bottom: 33})
	r.desk.ToggleFullScreen = func() {
		toggles++
		fullscreen = !fullscreen
		if fullscreen {
			r.SetTitleBar(ui.TitleBar{})
		} else {
			r.SetTitleBar(ui.TitleBar{Height: 52, Left: 74, ControlsLeft: 14, Bottom: 33})
		}
	}

	h := listen(r)
	p, m := startMedia(r, h)
	r.rest()
	if p.full() {
		t.Fatal("player thinks windowed title bar is fullscreen")
	}

	// F enters fullscreen; Escape leaves fullscreen without leaving the player.
	r.Key(0, ui.KeyF)
	if !fullscreen || !p.full() || toggles != 1 {
		t.Fatalf("KeyF did not enter fullscreen: full=%v toggles=%d", fullscreen, toggles)
	}
	r.Key(0, ui.KeyEscape)
	if fullscreen || p.full() || toggles != 2 {
		t.Fatalf("Escape in fullscreen did not exit fullscreen: full=%v toggles=%d", fullscreen, toggles)
	}
	if r.desk.player.Peek() == nil {
		t.Fatal("Escape while fullscreen left the player instead of exiting fullscreen")
	}

	// A second Escape while windowed leaves the player.
	r.Key(0, ui.KeyEscape)
	r.until("returned to home", func() bool { return r.desk.player.Peek() == nil && r.HasText("最近添加") })
	r.until("engine closed", func() bool { return m.State().Closed })

	// AutoFullscreen enters fullscreen on open and exits automatically when leaving.
	r.desk.c.Post(func() { r.desk.set(func(v *settings.Settings) { v.AutoFullscreen = true }) })
	r.until("auto fullscreen saved", func() bool { return r.prefs.Get().AutoFullscreen })

	_, m2 := startMedia(r, h)
	wakePlayerControls(r)
	if !fullscreen || toggles != 3 {
		t.Fatalf("AutoFullscreen did not enter fullscreen: full=%v toggles=%d", fullscreen, toggles)
	}
	r.press("返回")
	r.until("auto fullscreen exited on leave", func() bool { return !fullscreen && toggles == 4 })
	r.until("second engine closed", func() bool { return m2.State().Closed })
}

func TestPlayerResumeAfterLeaving(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	h := listen(r)
	p, m := startMedia(r, h)

	const pos = 5 * time.Minute
	if err := m.Emit(t.Context(), playback.Event{Generation: p.snap.Peek().Generation, Kind: playback.EventPosition, Position: pos}); err != nil {
		t.Fatal(err)
	}
	r.until("position reached 5m", func() bool { return p.snap.Peek().Position == pos })

	wakePlayerControls(r)
	r.press("返回")
	r.until("engine closed", func() bool { return m.State().Closed })
	r.see("继续播放")

	items, err := r.app.Continue(t.Context(), 5)
	if err != nil || len(items) != 1 || items[0].Resume != pos {
		t.Fatalf("store continue items = %+v, err = %v", items, err)
	}

	// Clicking 继续播放 resumes from the saved position.
	r.press("继续播放")
	m2 := <-r.mocks
	r.until("resumed at saved position", func() bool {
		opens := m2.State().Opens
		return len(opens) == 1 && opens[0].Start == pos
	})
}

func TestPlayerAfterDoneAndSuggest(t *testing.T) {
	r := newRig(t, "海雾与口琴", "铁皮花园")
	r.see("新添加")
	r.press("追番")
	r.until("library loaded", func() bool { _, ok := r.AccessNamed("海雾与口琴，未看"); return ok })
	r.rest()
	r.press("海雾与口琴，未看")
	r.see("第 3 集")
	r.rest()

	// Play the final episode directly so finishing it lands on endDone with a suggestion.
	h := listen(r)
	r.press("第 3 集")
	m := <-r.mocks
	r.until("playing episode 3", func() bool {
		return r.desk.player.Peek() != nil && r.desk.player.Peek().bill.Peek() != nil && r.HasText("第 3 集")
	})
	p := r.desk.player.Peek()

	if err := m.Emit(t.Context(), playback.Event{Generation: p.snap.Peek().Generation, Kind: playback.EventEnded, Outcome: playback.OutcomeEOF}); err != nil {
		t.Fatal(err)
	}
	r.see("全 3 集")
	r.see("海雾与口琴，已看完")
	r.see("接下来看")
	r.see("铁皮花园")
	r.rest()

	// 重看 replays the final episode in place.
	r.press("重看")
	r.until("replayed episode 3", func() bool {
		opens := m.State().Opens
		// An end that carries the first generation would be ignored as stale.
		return len(opens) == 2 && p.snap.Peek().Generation == opens[1].Generation && p.end.Peek() == endNone
	})

	// Finish again and accept the suggested show.
	if err := m.Emit(t.Context(), playback.Event{Generation: p.snap.Peek().Generation, Kind: playback.EventEnded, Outcome: playback.OutcomeEOF}); err != nil {
		t.Fatal(err)
	}
	r.see("接下来看")
	r.rest()
	r.press("铁皮花园")
	m2 := nextMock(r)
	r.until("switched to suggested show", func() bool {
		return len(m2.State().Opens) == 1 && h.info.Title == "铁皮花园"
	})
	r.see("铁皮花园")
}

func offlineSecondEpisode(r *rig) {
	r.Helper()
	t := r.T
	ctx := t.Context()
	root2Dir := filepath.Join(r.dir, "removable")
	ep2 := filepath.Join(root2Dir, "海雾与口琴", "[组] 海雾与口琴 - 02 [1080p].mkv")
	if err := os.MkdirAll(filepath.Dir(ep2), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ep2, []byte("episode two payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	root2, err := r.app.AddRoot(ctx, root2Dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.app.Scan(ctx, root2.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(root2Dir); err != nil {
		t.Fatal(err)
	}
	if _, err := r.app.Scan(ctx, root2.ID, nil); err != nil {
		t.Fatal(err)
	}
	r.desk.c.Post(r.desk.reload)
	r.see("开始播放")
}

func TestPlayerPreviewSkipsOfflineEpisode(t *testing.T) {
	r, _, _ := customRig(t, map[string]string{
		"海雾与口琴/[组] 海雾与口琴 - 01 [1080p].mkv": "episode one payload",
		"海雾与口琴/[组] 海雾与口琴 - 03 [1080p].mkv": "episode three payload",
	}, nil)
	offlineSecondEpisode(r)
	p, m := startMedia(r, listen(r))
	r.until("picture covers the page", r.desk.under.Peek)
	emitPlayerEvent(t, m, playback.EventEnded, playback.OutcomeEOF)
	r.see("立即播放")
	r.Advance(enterTime)
	if !r.HasExactText("第 3 集") || r.HasText("第 2 集") {
		t.Errorf("preview does not match the next playable item: %q", r.Texts())
	}
	r.press("立即播放")
	r.until("third episode playing", func() bool { return p.playing() && p.snap.Peek().Index == 1 && r.HasText("第 3 集") })
}

func TestPlayerAfterMissingNext(t *testing.T) {
	r, _, _ := customRig(t, map[string]string{
		"海雾与口琴/[组] 海雾与口琴 - 01 [1080p].mkv": "episode one payload",
	}, nil)
	offlineSecondEpisode(r)

	h := listen(r)
	p, m := startMedia(r, h)
	r.until("billing loaded with missing next", func() bool {
		b := p.bill.Peek()
		return b != nil && b.next != nil
	})
	emitPlayerEvent(t, m, playback.EventEnded, playback.OutcomeEOF)
	r.see("第 1 集已看完")
	r.see("缺少第 2 集")
	r.see("返回番剧")
	r.rest()

	r.press("返回番剧")
	r.until("left player", func() bool { return r.desk.player.Peek() == nil && m.State().Closed })
}

// A fullscreen transition can run a nested window loop just as a fast
// backend finishes opening. The opening snapshot must not win on return.
func TestPlayerLoadsWhileEnteringFullscreen(t *testing.T) {
	// Keep MyGo's shared raster workers outside this test's lifetime.
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	synctest.Test(t, func(t *testing.T) {
		m := playback.NewMock()
		m.HoldOpen = true
		r := newRigWith(t, func(deps *app.Deps, _ string) {
			deps.Engine = func() (playback.Backend, error) { return m, nil }
		}, "星海")
		r.see("开始播放")
		r.SetTitleBar(ui.TitleBar{Height: 52, ControlsLeft: 14})
		r.desk.set(func(v *settings.Settings) { v.AutoFullscreen = true })
		entered := false
		r.desk.ToggleFullScreen = func() {
			entered = true
			emitPlayerEvent(t, m, playback.EventLoaded, playback.OutcomeNone)
			synctest.Wait()
			r.SetTitleBar(ui.TitleBar{})
		}
		id := r.desk.shelf.Peek().cards[0].Series.ID
		r.desk.play(app.PlayRequest{SeriesID: id}, nil)
		synctest.Wait() // The opening update is ready when the window attaches.
		r.Frame()
		synctest.Wait() // Drain the updates delivered during the transition.
		r.Frame()
		p := r.desk.player.Peek()
		if !entered || !p.playing() {
			t.Fatalf("fullscreen=%v state=%v", entered, p.snap.Peek().State)
		}
	})
}
