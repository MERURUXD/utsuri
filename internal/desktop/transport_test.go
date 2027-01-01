package desktop

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/playback"
)

type testBar struct {
	send                       func(BarEvent)
	state                      BarState
	position, duration, actual time.Duration
	focused                    BarAction
	closed                     bool
	panel                      BarPopover
	shown                      int
	reject                     bool
}

func (b *testBar) Display(v BarState) { b.state = v }
func (b *testBar) Popover(v BarPopover) bool {
	b.panel = v
	b.shown++
	return !b.reject
}
func (b *testBar) selectRow(action BarAction, value int64) {
	b.send(BarEvent{Action: action, Value: value, Generation: b.panel.Generation, Popover: b.panel.ID})
}
func (b *testBar) SetTime(pos, duration, actual time.Duration) {
	b.position, b.duration, b.actual = pos, duration, actual
}
func (b *testBar) Focus(action BarAction) { b.focused = action }
func (b *testBar) Close()                 { b.closed = true }
func (b *testBar) press(action BarAction, value int64) {
	b.send(BarEvent{Action: action, Value: value, Generation: b.state.Generation, Frame: ui.Rect{X: 754, Y: 54, W: 44, H: 46}})
}

func barPlayer(t *testing.T) (*rig, *player, *playback.Mock, *testBar) {
	t.Helper()
	m := playback.NewMock()
	m.Shaders = true
	m.Streams = []playback.Track{{Kind: playback.TrackSubtitle, ID: "s1", Language: "zh-Hans", Selected: true}}
	r := newRigWith(t, func(d *app.Deps, _ string) {
		d.Engine = func() (playback.Backend, error) { return m, nil }
	}, "星海")
	b := attachTestBar(r)
	r.SetTitleBar(ui.TitleBar{Height: 52, Left: 74, ControlsLeft: 14, Bottom: 33})
	r.see("开始播放")
	r.press("开始播放")
	p := r.desk.player.Peek()
	r.until("native controls", func() bool { return b.state.Visible && b.state.Playing && p.bill.Peek() != nil })
	wakePlayerControls(r)
	return r, p, m, b
}

func TestNativeTransportPlayback(t *testing.T) {
	r, p, m, b := barPlayer(t)
	if !b.state.Available || b.state.Previous || !b.state.Next || b.state.Volume != 100 || b.duration != m.Duration || b.state.SeekStep != 10 {
		t.Fatalf("controls don't reflect player: %+v, duration %v", b.state, b.duration)
	}
	for _, name := range []string{"播放位置", "静音", "倍速", "播放或暂停", "全屏"} {
		if r.shows(name) {
			t.Fatalf("duplicate control %s", name)
		}
	}
	b.press(BarPlay, 0)
	r.until("paused", func() bool { return m.State().Paused && !b.state.Playing })
	b.press(BarMute, 0)
	r.until("muted", func() bool { return m.State().Muted && b.state.Volume == 0 })
	b.press(BarVolume, 37)
	r.until("volume restored", func() bool { return !m.State().Muted && b.state.Volume == 37 })
	b.press(BarForward, 0)
	r.until("forward", func() bool { return b.actual == 10*time.Second })
	b.press(BarRewind, 0)
	r.until("backward", func() bool { return b.actual == 0 })
	release := holdPlayerCommands(p)
	b.press(BarSeek, int64(time.Second))
	b.press(BarSeek, int64(23*time.Second))
	r.Frame()
	if b.position != 23*time.Second || b.actual != 0 {
		t.Fatalf("seek should preview without waiting for playback: %s, actual %s", b.position, b.actual)
	}
	release()
	r.until("seek landed", func() bool { return b.actual == 23*time.Second })
	b.press(BarPlay, 0)
	r.until("playing", func() bool { return b.state.Playing })
	b.press(BarTracking, 1)
	r.Frame()
	r.Advance(12 * time.Second)
	if p.hold.Peek() != 1 || !b.state.Visible {
		t.Fatal("idle timer interrupted drag")
	}
	b.press(BarTracking, 0)
	r.Frame()
	r.Advance(12 * time.Second)
	if p.hold.Peek() != 0 || b.state.Visible || !b.state.Available {
		t.Fatal("idle did not leave assistive controls available")
	}
	r.ClickAt(ui.Point{X: 720, Y: 820})
	r.until("picture paused", func() bool { return !b.state.Playing && b.state.Visible })
	r.desk.ToggleFullScreen = func() { r.SetTitleBar(ui.TitleBar{}) }
	b.press(BarFullscreen, 0)
	r.until("fullscreen", func() bool { return b.state.Fullscreen })
	r.Resize(900, 600)
	r.Frame()
	if b.state.Bottom != playerBottom(600) {
		t.Fatal("bar did not follow window size")
	}
}

func TestNativeTransportSeekCompletesBeforeCommandReturns(t *testing.T) {
	r, p, m, b := barPlayer(t)
	// Hold the command queue and deliver the seek through the session
	// directly. Its updates can reach the window before the command returns.
	release := holdPlayerCommands(p)
	defer release()
	mid := m.Duration / 2
	b.press(BarSeek, int64(mid))
	r.Frame()
	if err := p.open.Peek().SeekTo(t.Context(), mid, playback.SeekExact); err != nil {
		t.Fatal(err)
	}
	r.until("seek completed", func() bool { return b.actual == mid })
	nearEnd := m.Duration - 4*time.Second
	if err := m.Emit(t.Context(), playback.Event{Generation: b.state.Generation, Kind: playback.EventPosition, Position: nearEnd}); err != nil {
		t.Fatal(err)
	}
	r.until("playback advanced", func() bool { return b.actual == nearEnd })
	if b.position != nearEnd {
		t.Errorf("timeline still shows %s at %s", b.position, nearEnd)
	}
	b.press(BarForward, 0)
	r.Frame()
	if b.position != m.Duration {
		t.Fatalf("stepped to %s from %s, want %s", b.position, nearEnd, m.Duration)
	}
}

func TestNativeTransportMenus(t *testing.T) {
	r, p, m, b := barPlayer(t)
	for _, menu := range []struct {
		action          BarAction
		current, choice string
	}{
		{BarSpeed, "1×", "1.25×"}, {BarUpscale, "关闭", "省电"}, {BarTracks, "简体", "字幕延后"},
	} {
		b.press(menu.action, 0)
		r.until("menu", func() bool { return r.popup.close != nil && b.state.Active == menu.action })
		if !r.popupItem(menu.current).Checked {
			t.Errorf("missing current selection %s", menu.current)
		}
		r.Advance(12 * time.Second)
		r.Key(0, ui.KeyRight)
		r.Key(0, ui.KeyEscape)
		if !b.state.Visible || p.leaving || p.hold.Peek() != 1 {
			t.Fatal("menu lost the window")
		}
		r.choosePopup(menu.choice)
		if menu.action == BarTracks {
			r.choosePopup(menu.choice)
			r.closePopup()
		}
		r.Advance(45 * time.Millisecond)
		r.Key(0, ui.KeyEscape)
		if p.hold.Peek() != 0 || b.state.Active != BarNone || p.leaving {
			t.Fatal("Escape dismissed the player too")
		}
	}
	r.until("menu commands", func() bool {
		return b.state.Speed == "1.25×" && b.state.Tier == "省电" && m.State().SubtitleDelay == 200*time.Millisecond
	})
	if len(m.State().Seeks) != 0 {
		t.Fatal("menu navigation caused a seek")
	}
	r.Advance(time.Second)
	r.Key(0, ui.KeyEscape)
	if !p.leaving {
		t.Fatal("second Escape did not leave the player")
	}
}

func TestNativeTransportPanels(t *testing.T) {
	r, p, m, b := barPlayer(t)
	r.Resize(900, 600)
	b.press(BarDanmaku, 0)
	r.until("native danmaku", func() bool { return b.panel.Danmaku != nil })
	if b.panel.ID == 0 || !b.panel.Danmaku.Show || r.shows("字号") {
		t.Fatal("system and window popovers must not overlap")
	}
	b.selectRow(BarDanmakuArea, 75)
	r.Frame()
	if p.prefs.Peek().DanmakuArea != 75 || b.state.Active != BarDanmaku || p.hold.Peek() != 1 {
		t.Fatal("danmaku panel failed")
	}
	first := b.panel
	b.press(BarEpisodes, 0)
	r.until("episodes", func() bool { return b.state.Active == BarEpisodes && b.panel.Episodes != nil })
	b.send(BarEvent{Action: BarDismiss, Generation: first.Generation, Popover: first.ID})
	r.Advance(12 * time.Second)
	if p.hold.Peek() != 1 || !b.state.Visible || b.panel.Danmaku != nil {
		t.Fatal("switching panels left danmaku open")
	}
	rows := b.panel.Episodes.Rows
	if len(rows) < 2 || !rows[0].Current || rows[1].Current || rows[1].Name != "第 2 集" || r.shows("第 2 集") {
		t.Fatalf("native episode choices = %+v", rows)
	}
	// During first responder handoff the anchor still shields the player.
	r.Key(0, ui.KeyDown)
	r.Key(0, ui.KeyEscape)
	r.Frame()
	if p.hold.Peek() != 0 || b.state.Active != BarNone || b.focused != BarEpisodes || p.leaving {
		t.Fatalf("focus after Escape = %d, active = %d, held = %d", b.focused, b.state.Active, p.hold.Peek())
	}
	b.press(BarEpisodes, 0)
	r.until("reopened list", func() bool { return b.state.Active == BarEpisodes })
	b.selectRow(BarEpisode, int64(rows[1].ID))
	r.until("next", func() bool { return b.state.Previous && p.snap.Peek().Index == 1 && b.state.Playing })
	if p.hold.Peek() != 0 || len(m.State().Seeks) != 0 || m.State().Volume != 100 {
		t.Fatal("navigation leaked into playback")
	}
	if len(r.Untracked())+len(r.StaticEffects()) != 0 {
		t.Fatal(r.Untracked(), r.StaticEffects())
	}
}

func TestNativeTransportLifetime(t *testing.T) {
	r, p, m, b := barPlayer(t)
	first := b.state.Generation
	release := holdPlayerCommands(p)
	b.press(BarTracks, 0)
	r.Frame()
	b.press(BarVolume, 52)
	r.Frame()
	release()
	r.until("commands drained", func() bool { return b.state.Volume == 52 })
	if r.popup.close != nil {
		t.Fatal("tracks appeared after focus moved")
	}
	b.press(BarTracking, 1)
	r.Frame()
	b.press(BarNext, 0)
	r.until("next", func() bool { return b.state.Generation > first && b.state.Playing })
	b.send(BarEvent{Action: BarSeek, Generation: first, Value: int64(time.Second)})
	b.send(BarEvent{Action: BarPlay, Generation: first})
	b.press(BarPrevious, 0)
	r.until("previous", func() bool { return p.snap.Peek().Index == 0 && b.state.Playing })
	if len(m.State().Seeks) > 0 || p.hold.Peek() != 0 {
		t.Fatal("previous session still controls playback")
	}
	p.danmaku.picker.Set(true)
	r.Frame()
	if b.state.Available || b.state.Visible {
		t.Fatal("native controls above a dialog")
	}
	p.danmaku.picker.Set(false)
	emitPlayerEvent(t, m, playback.EventEnded, playback.OutcomeEOF)
	r.until("end card", func() bool { return p.end.Peek() == endNext })
	b.press(BarPlay, 0)
	r.Frame()
	if b.state.Available || b.state.Visible || p.end.Peek() != endNext {
		t.Fatal("native controls active on end card")
	}
	r.press("立即播放")
	r.until("controls restored", func() bool { return b.state.Playing && b.state.Available && b.state.Visible })
	r.press("返回")
	r.until("closed", func() bool { return b.closed && m.State().Closed })
	b.press(BarPlay, 0)
	r.Frame()
	if r.desk.player.Peek() != nil {
		t.Fatal("stale callback revived player")
	}
}

func TestNativeTransportKeyboard(t *testing.T) {
	r, p, _, b := barPlayer(t)
	r.Advance(12 * time.Second)
	r.Key(0, ui.KeyTab)
	if !r.Focused("返回") {
		t.Fatal("first Tab should reach Back")
	}
	r.Key(0, ui.KeyTab)
	if b.focused != BarSeek || r.Focused("返回") {
		t.Fatal("Tab did not reach native timeline")
	}
	b.press(BarBackFocus, 0)
	r.Frame()
	if !r.Focused("返回") {
		t.Fatal("Tab did not return to Back")
	}
	r.Key(ui.Shift, ui.KeyTab)
	if b.focused != BarFullscreen {
		t.Fatal("Shift+Tab did not reach fullscreen")
	}
	b.focused = BarNone
	r.Advance(12 * time.Second)
	r.Key(ui.Shift, ui.KeyTab)
	if b.focused != BarFullscreen || !p.bar.Peek() {
		t.Fatal("reverse Tab did not wake fullscreen")
	}
}
