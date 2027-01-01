package desktop

import (
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/playback"
)

func TestPlayerOpeningKeepsTitleAndBackUntilControlsWork(t *testing.T) {
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	m := playback.NewMock()
	m.HoldOpen = true
	r := newRigWith(t, func(deps *app.Deps, _ string) {
		deps.Engine = func() (playback.Backend, error) {
			<-gate
			return m, nil
		}
	}, "星海")
	r.see("开始播放")
	r.press("开始播放")
	p := r.desk.player.Peek()
	r.until("picture covers the page", r.desk.under.Peek)
	r.Advance(time.Second)
	if title, _ := p.names(); title != "星海" || !r.HasText("星海") {
		t.Errorf("the known title disappeared while opening: %q", title)
	}
	check := func() {
		t.Helper()
		if !r.shows("返回") || !r.HasText("正在打开") {
			t.Error("the user needs feedback and a way back")
		}
		if p.showTransport() || r.shows("播放位置") || r.shows("播放或暂停") {
			t.Error("inert controls offered before playback")
		}
	}
	check()
	release()
	r.until("file opening", func() bool { return p.open.Peek() != nil && len(m.State().Opens) == 1 })
	check()
	emitPlayerEvent(t, m, playback.EventLoaded, playback.OutcomeNone)
	r.until("controls ready", func() bool { return p.playing() && r.shows("播放或暂停") })
	r.Advance(enterTime)
	if b, ok := r.AccessNamed("播放位置"); !ok || b.Disabled {
		t.Error("seek control unavailable after load")
	}
	unknown := p.snap.Peek()
	unknown.Duration = 0
	p.snap.Set(unknown)
	r.Advance(enterTime)
	if b, ok := r.AccessNamed("播放位置"); !ok || !b.Disabled || r.HasText("-0:00") {
		t.Error("an unknown duration offered a fictitious seek range")
	}
}

func TestPlayerBackBeforeEngineReady(t *testing.T) {
	started, ready := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(ready) })
	defer release()
	m := playback.NewMock()
	r := newRigWith(t, func(deps *app.Deps, _ string) {
		deps.Engine = func() (playback.Backend, error) {
			close(started)
			<-ready
			return m, nil
		}
	}, "星海")
	r.see("开始播放")
	r.press("开始播放")
	waitChan(r, started)
	r.Advance(time.Second)
	r.press("返回")
	release()
	r.until("late engine closed", func() bool { return m.State().Closed })
	if len(m.State().Opens) != 0 {
		t.Fatal("opened a file after Back")
	}
}

func TestPlayerOpeningNextKeepsPreviousSurfaceOutOfControls(t *testing.T) {
	r, p, m := heldPlayer(t)
	// The same video surface stays ready while mpv opens the next file.
	p.started.Set(true)
	r.Advance(time.Second)
	r.Key(0, ui.KeyN)
	r.until("second file opening", func() bool {
		return len(m.State().Opens) == 2 && p.snap.Peek().State == playback.StateOpening
	})
	r.Advance(time.Second)
	if !r.shows("返回") || !r.HasText("正在打开") || p.showTransport() || r.shows("播放位置") {
		t.Errorf("old picture presented as a loaded file: %v", r.Texts())
	}
	// Session shortcuts remain available while the controls are hidden.
	r.Key(0, ui.KeyM)
	r.until("mute while opening", func() bool { return p.snap.Peek().Muted })
	emitPlayerEvent(t, m, playback.EventLoaded, playback.OutcomeNone)
	r.until("second file controls", func() bool { return p.showTransport() && r.shows("播放位置") })
	r.until("second file muted", func() bool { return m.State().Muted })
}

func TestPlayerOpeningRecommendationUsesRequestedSeries(t *testing.T) {
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	r := newRigWith(t, func(deps *app.Deps, _ string) {
		deps.Engine = func() (playback.Backend, error) {
			<-gate
			return playback.NewMock(), nil
		}
	}, "春风", "星海")
	r.until("library", func() bool {
		v := r.desk.shelf.Peek()
		return v != nil && len(v.cards) == 2
	})
	cards := r.desk.shelf.Peek().cards
	// Recommendations reuse the original card as the return destination.
	r.desk.play(app.PlayRequest{SeriesID: cards[1].Series.ID}, heroKey{cards[0].Series.ID})
	p := r.desk.player.Peek()
	r.until("picture covers the page", r.desk.under.Peek)
	if title, _ := p.names(); title != cards[1].Series.Title {
		t.Errorf("opening recommendation %q under %q", cards[1].Series.Title, title)
	}
}

func TestPlayerControlLayout(t *testing.T) {
	r, p := danmakuPlayer(t, "")
	r.SetTitleBar(ui.TitleBar{Height: 52, Left: 74, ControlsLeft: 14, Bottom: 33})
	snap := p.snap.Peek()
	snap.State = playback.StatePaused
	snap.Duration = 12*time.Hour + 18*time.Minute
	snap.Position = 72 * time.Minute
	snap.Speed = 1.25
	snap.Upscale = playback.UpscaleRestore
	p.snap.Set(snap)
	for _, width := range []float32{900, 1280, 1920} {
		r.Resize(width, max(600, width*9/16))
		r.Advance(time.Second)
		panel := r.at("播放控制")
		if panel.X < 16 || panel.W > 900 || math.Abs(float64(panel.X+panel.W/2-width/2)) > 1 {
			t.Errorf("expected a centered floating panel in a window %v wide, got %+v", width, panel)
		}
		if got := r.middle("播放或暂停").X; math.Abs(float64(got-width/2)) > 1 {
			t.Errorf("play is at %v in a window %v wide", got, width)
		}
		right := panel.X + 12
		for _, label := range []string{"静音", "音量", "倍速", "上一集", "后退", "播放或暂停", "前进", "下一集", "弹幕", "超分", "字幕和音轨", "选集", "全屏"} {
			b := r.at(label)
			if b.X < right || b.W == 0 || b.X+b.W > panel.X+panel.W-12 || b.Y+b.H > panel.Y+panel.H-8 {
				t.Errorf("%s at %+v overlaps a neighbor or leaves the panel %+v", label, b, panel)
			}
			right = b.X + b.W
		}
		bar := r.at("播放位置")
		for _, label := range []string{"1:12:00", "-11:06:00"} {
			if b := r.at(label); b.H > bar.H || b.Y < bar.Y-1 || b.Y+b.H > bar.Y+bar.H+1 {
				t.Errorf("%s wraps or leaves the timeline: %+v vs %+v", label, b, bar)
			}
		}
		for _, x := range []float32{bar.X + 1, bar.X + bar.W - 1} {
			r.MoveTo(ui.Point{X: x, Y: bar.Y + bar.H/2})
			r.Advance(300 * time.Millisecond)
			found := false
			for _, v := range r.AccessAll() {
				if strings.Contains(v.Name, "往前") || strings.Contains(v.Name, "往后") {
					found = true
					if b := v.UnclippedBounds; b.X < 16 || b.X+b.W > width-16 || b.Y+b.H > panel.Y {
						t.Errorf("preview %q at %+v clipped or covering controls", v.Name, b)
					}
				}
			}
			if !found {
				t.Error("timeline preview missing")
			}
		}
	}
}

func TestPlayerPanelLeavesPictureOutsideUntinted(t *testing.T) {
	r, p := danmakuPlayer(t, "")
	r.Resize(1280, 720)
	r.Advance(time.Second)
	panel := r.at("播放控制")
	y := int(panel.Y + panel.H/2)
	outside := r.Image().RGBAAt(20, y)
	// The gap between the two rows belongs to the panel, even where
	// there are no buttons. Both accessibility settings make it opaque.
	p.wake()
	r.SetPreferences(ui.Preferences{ReduceTransparency: true})
	r.Advance(enterTime)
	x := int(panel.X + panel.W/2)
	gap := int(r.at("播放或暂停").Y) - 5
	solid := r.Image().RGBAAt(x, gap)
	p.wake()
	r.SetPreferences(ui.Preferences{HighContrast: true})
	r.Advance(enterTime)
	contrast := r.Image().RGBAAt(x, gap)
	p.bar.Set(false)
	r.Advance(time.Second)
	picture := r.Image().RGBAAt(20, y)
	if outside != picture {
		t.Errorf("showing the panel tinted the edge of the picture: %v vs %v", outside, picture)
	}
	if solid == r.Image().RGBAAt(x, gap) {
		t.Error("no solid backing behind the controls with reduced transparency")
	}
	if contrast == r.Image().RGBAAt(x, gap) {
		t.Error("no solid backing behind the controls with high contrast")
	}
}

func TestPlayerSeekPreviewFollowsControls(t *testing.T) {
	r, p := danmakuPlayer(t, "")
	bar := r.at("播放位置")
	// Near the bottom the pointer stays inside the bar even as it slides away.
	r.MoveTo(ui.Point{X: bar.X + bar.W/2, Y: bar.Y + bar.H - 2})
	r.see("往后")
	r.Advance(12 * time.Second)
	if p.bar.Peek() || r.HasText("往后") {
		t.Fatal("the seek preview stayed over the picture after the controls hid")
	}
	r.MoveTo(ui.Point{X: bar.X, Y: bar.Y - 40})
	r.Advance(400 * time.Millisecond)
	if !p.bar.Peek() || r.HasText("往后") {
		t.Fatal("moving over the picture should reveal the controls without the old preview")
	}
}

func TestPlayerEndTitlesFitAfterResize(t *testing.T) {
	r, p := danmakuPlayer(t, "")
	r.until("episode titles", func() bool { return p.bill.Peek() != nil && p.bill.Peek().next != nil })
	b := *p.bill.Peek()
	series, next := *b.series, *b.next
	series.Title = strings.Repeat("特别篇 夏日海边与灯塔 ", 18)
	next.Episode.Title = strings.Repeat("The last train ", 36)
	b.series, b.next = &series, &next
	p.bill.Set(&b)
	p.end.Set(endNext)
	p.left.Set(12)
	r.Advance(time.Second)
	r.Resize(900, 600)
	r.Advance(time.Second)
	check := func(label string) {
		t.Helper()
		v, ok := r.AccessNamed(label)
		b := v.UnclippedBounds
		if !ok || b.X < 16 || b.X+b.W > 884 || b.Y < 80 || b.Y+b.H > 584 || b.H == 0 {
			t.Errorf("end screen item %q outside the viewing area: %+v", label, b)
		}
	}
	check("立即播放")
	check(episodeName(next.Episode) + "　" + next.Episode.Title)
	p.end.Set(endDone)
	r.Advance(time.Second)
	check(series.Title + "，已看完")
	check("重看")
}

func TestPlayerEpisodeMenuKeepsFullNames(t *testing.T) {
	r, p := danmakuPlayer(t, "")
	r.SetPreferences(ui.Preferences{ReduceMotion: true, ReduceTransparency: true})
	r.Resize(900, 600)
	r.until("episode list", func() bool { return p.bill.Peek() != nil && len(p.bill.Peek().eps) == 3 })
	b := *p.bill.Peek()
	b.eps = slices.Clone(b.eps)
	b.eps[0].Episode.Title = strings.Repeat("海雾与口琴 ", 24) + "上篇"
	b.eps[1].Episode.Title = strings.Repeat("海雾与口琴 ", 24) + "下篇"
	b.eps[1].Assets = nil
	p.bill.Set(&b)
	r.press("选集")
	r.Advance(menuTime)
	for i, ep := range b.eps[:2] {
		full := episodeName(ep.Episode) + "　" + ep.Episode.Title
		row, ok := r.AccessByRole(ui.RoleRadio, full)
		if !ok || row.Checked != (i == 0) || row.Disabled != (i == 1) {
			t.Fatalf("incorrect episode choice %d: %+v", i, row)
		}
		if bounds := row.UnclippedBounds; bounds.X < 16 || bounds.X+bounds.W > 884 || bounds.Y+bounds.H > r.at("播放位置").Y {
			t.Errorf("episode row overlaps the controls or window edge: %+v", bounds)
		}
	}
	if len(r.Untracked()) != 0 || len(r.StaticEffects()) != 0 {
		t.Errorf("untracked reads %v, static effects %v", r.Untracked(), r.StaticEffects())
	}
	r.Key(0, ui.KeyEscape)
	if p.hold.Peek() != 0 || r.desk.player.Peek() != p {
		t.Fatal("Escape must dismiss the episode list and leave playback in place")
	}
}

func TestPlayerTooltipContrast(t *testing.T) {
	r, p := danmakuPlayer(t, "")
	r.MoveTo(r.middle("全屏"))
	r.Advance(time.Second)
	tip, ok := r.AccessByRole(ui.RoleTooltip, "")
	if !ok {
		t.Fatal("no tooltip for the fullscreen button")
	}
	// The text is in the access tree even when the player's transparent
	// background has made the tooltip ink transparent. Check the inside.
	b, im := tip.Bounds, r.Image()
	if bar := r.at("播放位置"); b.Y+b.H > bar.Y {
		t.Errorf("tooltip at %+v obscures the timeline at %+v", b, bar)
	}
	lo, hi := 255, 0
	for y := int(b.Y) + 4; y < int(b.Y+b.H)-4; y++ {
		for x := int(b.X) + 4; x < int(b.X+b.W)-4; x++ {
			v := int(im.RGBAAt(x, y).G)
			lo, hi = min(lo, v), max(hi, v)
		}
	}
	if hi-lo < 100 {
		t.Fatalf("tooltip text invisible at %+v: pixel range %d to %d", b, lo, hi)
	}
	r.Advance(12 * time.Second)
	if _, visible := r.AccessByRole(ui.RoleTooltip, ""); p.bar.Peek() || visible {
		t.Fatal("the tooltip stayed over the picture after the controls hid")
	}
	r.Key(0, ui.KeyTab)
	r.Advance(400 * time.Millisecond)
	if !p.bar.Peek() || !r.Focused("返回") {
		t.Error("Tab did not reveal and focus the controls")
	}
}

func TestPlayerHiddenControlsGivePressToPicture(t *testing.T) {
	for _, label := range []string{"返回", "播放位置", "静音", "下一集", "选集", "全屏"} {
		t.Run(label, func(t *testing.T) {
			r, p := danmakuPlayer(t, "")
			m := <-r.mocks
			r.Resize(900, 600)
			r.SetTitleBar(ui.TitleBar{Height: 52, Left: 74, ControlsLeft: 14, Bottom: 33})
			r.Advance(time.Second)
			at := r.middle(label)
			if label == "播放位置" {
				// The slider slides down on its way out. Stay within both positions.
				at.Y += 10
			}
			r.MoveTo(at)
			r.Advance(12 * time.Second)
			v, ok := r.AccessNamed(label)
			if p.bar.Peek() || !ok || v.Disabled {
				t.Fatal("idle controls should remain available to assistive technology")
			}
			r.ClickAt(at)
			if p.leaving || p.hold.Peek() != 0 || r.Focused(label) || p.aim.Peek() >= 0 {
				t.Fatal("press on the picture reached a hidden control")
			}
			r.until("picture paused", func() bool { return m.State().Paused })
			if s := m.State(); len(s.Opens) != 1 || len(s.Seeks) != 0 || s.Muted {
				t.Fatalf("press changed playback beyond pausing: %+v", s)
			}
		})
	}
}

func TestPlayerTakesKeyboardDuringEntrance(t *testing.T) {
	r := newRig(t, "星海")
	r.see("开始播放")
	r.rest()
	r.press("开始播放")

	// Back is available independently of I/O. Check focus while the page
	// still paints, without advancing the animation to wait for a file.
	r.Advance(openTime * 3 / 4)
	if r.desk.under.Peek() || !r.shows("返回") {
		t.Fatal("missed the overlap between the page and player")
	}
	if r.Focused("开始播放") || r.shows("开始播放") {
		t.Fatal("the covered page still offers a play button")
	}
	r.Key(0, ui.KeyTab)
	if !r.Focused("返回") {
		t.Fatal("Tab left the player")
	}
	r.Key(0, ui.KeySpace)
	r.until("returned to the page", func() bool { return r.desk.player.Peek() == nil && r.shows("首页") })
}

func TestPlayerHiddenControlsReleaseKeys(t *testing.T) {
	r, p := danmakuPlayer(t, "")
	r.SetTitleBar(ui.TitleBar{Height: 52, Left: 74, ControlsLeft: 14, Bottom: 33})
	r.Advance(12 * time.Second)
	r.Key(0, ui.KeyTab)
	if !r.Focused("返回") || !p.bar.Peek() {
		t.Fatal("Tab did not reach Back")
	}
	r.Advance(12 * time.Second)
	r.Key(0, ui.KeySpace)
	if p.leaving || r.Focused("返回") {
		t.Fatal("hidden Back took Space")
	}
	r.until("Space paused playback", func() bool { return p.snap.Peek().State == playback.StatePaused })
	r.Key(0, ui.KeySpace)
	r.until("Space resumed playback", func() bool { return p.playing() })
	r.Advance(12 * time.Second)
	r.Key(ui.Shift, ui.KeyTab)
	if !r.Focused("全屏") || !p.bar.Peek() {
		t.Fatal("Shift+Tab did not reach Fullscreen")
	}
}

func TestPlayerHiddenTooltipReleasesEscape(t *testing.T) {
	r, p := danmakuPlayer(t, "")
	r.SetTitleBar(ui.TitleBar{Height: 52, Left: 74, ControlsLeft: 14, Bottom: 33})
	r.MoveTo(r.middle("全屏"))
	r.Advance(time.Second)
	if _, ok := r.AccessByRole(ui.RoleTooltip, ""); !ok {
		t.Fatal("expected fullscreen tooltip")
	}
	r.Advance(12 * time.Second)
	r.Key(0, ui.KeyEscape)
	if !p.leaving {
		t.Fatal("hidden tooltip swallowed Escape")
	}
}

func TestPlayerStatusCancelsHeldTransport(t *testing.T) {
	for _, status := range []string{"ended", "failed"} {
		t.Run(status, func(t *testing.T) {
			r, p := danmakuPlayer(t, "")
			at := r.middle("选集")
			r.Press(at, 0)
			if status == "ended" {
				p.end.Set(endNext)
			} else {
				p.err.Set(domain.E(domain.CodeOpenFailed, "play", nil))
			}
			r.Frame()
			r.Release(at)
			if p.hold.Peek() != 0 {
				t.Fatal("releasing the old press opened the hidden episode menu")
			}
		})
	}
}

func TestPlayerStatusExcludesTransport(t *testing.T) {
	r, p := danmakuPlayer(t, "")
	r.Resize(900, 600)
	r.Advance(time.Second)
	at := r.middle("选集")
	r.press("选集")
	r.Advance(menuTime)
	p.end.Set(endNext)
	r.Advance(time.Second)
	if p.hold.Peek() != 0 {
		t.Fatal("menu outlived the transport")
	}
	check := func(action string) {
		t.Helper()
		if _, ok := r.AccessNamed("播放位置"); ok {
			t.Error("unavailable transport in accessibility tree")
		}
		r.ClickAt(at)
		if p.hold.Peek() != 0 {
			t.Fatal("hidden episode menu opened")
		}
		found := false
		for range 6 {
			r.Key(0, ui.KeyTab)
			found = found || r.Focused(action)
			if r.Focused("播放位置") || r.Focused("静音") || r.Focused("选集") || r.Focused("全屏") {
				t.Fatal("Tab reached hidden playback controls")
			}
		}
		if !found {
			t.Fatalf("Tab did not reach %s", action)
		}
	}
	check("立即播放")
	p.end.Set(endNone)
	p.err.Set(domain.E(domain.CodeOpenFailed, "play", nil))
	r.Advance(time.Second)
	check("重试")
	p.err.Set(nil)
	r.Advance(time.Second)
	r.press("选集")
	if p.hold.Peek() != 1 {
		t.Fatal("menu inaccessible after recovery")
	}
}

func TestPlayerMenuExcludesSeekPreview(t *testing.T) {
	r, p := danmakuPlayer(t, "")
	r.Resize(900, 600)
	r.Advance(enterTime)
	bar := r.at("播放位置")
	cross := ui.Point{X: bar.X + bar.W*0.88, Y: bar.Y + bar.H/2}
	for _, menu := range []string{"选集", "字幕和音轨", "弹幕", "倍速"} {
		native := menu == "字幕和音轨" || menu == "倍速"
		if native {
			r.openPopup(menu)
		} else {
			r.press(menu)
		}
		r.Advance(menuTime)
		r.MoveTo(cross)
		r.Advance(enterTime)
		if p.hold.Peek() != 1 || r.HasText("往后") {
			t.Errorf("moving across the timeline to %s did not leave the menu clear", menu)
		}
		if native {
			r.closePopup()
		} else {
			r.Key(0, ui.KeyEscape)
		}
		r.Advance(menuTime)
		if p.hold.Peek() != 0 || p.leaving {
			t.Fatalf("unexpected state after dismissing %s", menu)
		}
	}
	r.MoveTo(r.middle("播放位置"))
	r.see("往后")
}

func TestPlayerMenuEscapeWithTooltip(t *testing.T) {
	r, p := danmakuPlayer(t, "")
	r.Resize(900, 600)
	r.until("episodes", func() bool { return p.bill.Peek() != nil && len(p.bill.Peek().eps) == 3 })
	b := *p.bill.Peek()
	b.eps = slices.Clone(b.eps)
	b.eps[2].Episode.Title = strings.Repeat("列车经过的站台 ", 10)
	p.bill.Set(&b)
	r.press("选集")
	r.Advance(menuTime)
	row, ok := r.AccessByRole(ui.RoleRadio, episodeName(b.eps[2].Episode)+"　"+b.eps[2].Episode.Title)
	if !ok {
		t.Fatal("missing episode title")
	}
	v := row.Bounds
	r.MoveTo(ui.Point{X: v.X + v.W/2, Y: v.Y + v.H/2})
	r.Advance(time.Second)
	if _, ok := r.AccessByRole(ui.RoleTooltip, ""); !ok {
		t.Fatal("no tooltip for the clipped title")
	}
	r.Key(0, ui.KeyEscape)
	r.Advance(menuTime)
	if p.hold.Peek() != 0 || p.leaving || !r.Focused("选集") {
		t.Fatal("Escape should dismiss the menu together with the title tip and restore focus")
	}
}

func checkPlayerMenuCommands(r *rig, m *playback.Mock) {
	r.Helper()
	// Mute runs after any commands the menu leaked.
	r.Key(0, ui.KeyM)
	r.until("muted", func() bool { return m.State().Muted })
	if s := m.State(); s.Volume != 100 || len(s.Seeks) != 0 || s.SubtitleDelay != 0 {
		r.Fatalf("menu navigation changed playback: %+v", s)
	}
}

func TestPlayerChoiceMenuKeys(t *testing.T) {
	m := playback.NewMock()
	m.Shaders = true
	m.Streams = []playback.Track{
		{Kind: playback.TrackSubtitle, ID: "s1", Language: "zh-Hans", Selected: true},
		{Kind: playback.TrackSubtitle, ID: "s2", Language: "zh-Hant"},
		{Kind: playback.TrackAudio, ID: "a1", Language: "ja", Selected: true},
		{Kind: playback.TrackAudio, ID: "a2", Language: "en"},
	}
	r := newRigWith(t, func(d *app.Deps, _ string) {
		d.Engine = func() (playback.Backend, error) { return m, nil }
	}, "星海")
	r.see("开始播放")
	r.press("开始播放")
	p := r.desk.player.Peek()
	r.until("tracks", func() bool { return p.playing() && len(p.tracks.Peek().tracks) == 4 })
	r.Advance(time.Second)

	for _, menu := range []struct{ name, current, next string }{
		{"倍速", "1×", "1.25×"}, {"超分", "关闭", "省电"}, {"字幕和音轨", "简体", "繁体"},
	} {
		if err := r.Focus(menu.name); err != nil {
			t.Fatal(err)
		}
		for _, key := range []ui.Key{ui.KeyDown, ui.KeyUp, ui.KeyEnter, ui.KeySpace} {
			r.Key(0, key)
			r.until(menu.name+" menu", func() bool { return r.popup.close != nil })
			if !r.popupItem(menu.current).Checked || r.popupItem(menu.next).Checked {
				t.Fatalf("opening %s with %v changed the selection", menu.name, key)
			}
			r.Advance(10 * time.Second)
			if !p.controls() || p.hold.Peek() != 1 {
				t.Fatalf("controls disappeared under %s", menu.name)
			}
			if _, ok := r.AccessByRole(ui.RoleTooltip, ""); ok {
				t.Fatalf("tooltip remained over %s after %v", menu.name, key)
			}
			// A window can also receive a key while the system is tracking
			// the menu. It must not seek, change volume or leave playback.
			r.Key(0, ui.KeyRight)
			r.Key(0, ui.KeyDown)
			r.Key(0, ui.KeyEscape)
			if p.leaving {
				t.Fatalf("Escape reached playback under %s", menu.name)
			}
			r.closePopup()
			if p.hold.Peek() != 0 || p.leaving || !r.Focused(menu.name) {
				t.Fatalf("lost focus after dismissing %s", menu.name)
			}
		}
	}
	checkPlayerMenuCommands(r, m)
}

func TestPlayerMenuCancelKey(t *testing.T) {
	for _, echoed := range []bool{true, false} {
		r, p := danmakuPlayer(t, "")
		r.SetTitleBar(ui.TitleBar{Height: 52, Left: 74, ControlsLeft: 14, Bottom: 33})
		wakePlayerControls(r)
		r.openPopup("字幕和音轨")
		r.closePopup()
		if echoed {
			// Tracking can finish before the same Escape reaches the window.
			r.Advance(45 * time.Millisecond)
			r.Key(0, ui.KeyEscape)
			if p.leaving || !r.Focused("字幕和音轨") {
				t.Fatal("cancelling the menu also left playback or lost focus")
			}
		} else {
			r.Advance(time.Second)
		}
		r.Key(0, ui.KeyEscape)
		if !p.leaving {
			t.Fatalf("lost a separate Escape after menu dismissal (echoed=%t)", echoed)
		}
	}
}

func TestPlayerEmptyMenuKeys(t *testing.T) {
	r, p := danmakuPlayer(t, "")
	m := <-r.mocks
	r.until("identified episode", func() bool { return p.bill.Peek() != nil })
	p.bill.Set(nil)
	r.press("选集")
	r.see("文件待确认")
	r.Key(0, ui.KeyDown)
	r.Key(0, ui.KeyRight)
	r.Key(0, ui.KeyTab)
	if p.hold.Peek() != 0 || !r.Focused("全屏") {
		t.Fatal("Tab did not leave the empty menu")
	}
	checkPlayerMenuCommands(r, m)
	r.Key(0, ui.KeyRight)
	r.until("seek shortcut restored", func() bool { return p.snap.Peek().Position == 10*time.Second })
	bar := r.at("播放位置")
	r.Drag(bar.Center(), ui.Point{X: bar.X + bar.W*0.75, Y: bar.Center().Y})
	r.until("timeline drag", func() bool { return p.snap.Peek().Position > 17*time.Minute })
}

func TestPlayerEpisodeMenuKeys(t *testing.T) {
	r, p := danmakuPlayer(t, "")
	m := <-r.mocks
	r.Resize(900, 600)
	r.until("episodes", func() bool { return p.bill.Peek() != nil && len(p.bill.Peek().eps) == 3 })
	b := *p.bill.Peek()
	b.eps = slices.Clone(b.eps)
	b.eps[1].Assets = nil
	p.bill.Set(&b)
	r.press("选集")
	r.Advance(menuTime)
	check := func(label string) {
		t.Helper()
		v, ok := r.AccessByRole(ui.RoleRadio, label)
		if !ok || !v.Focused || v.Disabled || v.Checked != (label == "第 1 集") {
			t.Fatalf("expected focus on %q without changing selection: %+v", label, v)
		}
	}
	check("第 1 集")
	r.Key(0, ui.KeyDown)
	check("第 3 集")
	r.Key(0, ui.KeyRight)
	check("第 1 集")
	r.Key(0, ui.KeyLeft)
	check("第 3 集")
	r.Key(0, ui.KeyUp)
	check("第 1 集")
	r.Key(0, ui.KeyEnter)
	if p.hold.Peek() != 0 || !r.Focused("选集") {
		t.Fatal("Enter on the current episode should close and return focus")
	}
	r.Advance(menuTime)
	r.Key(0, ui.KeySpace)
	r.Advance(menuTime)
	check("第 1 集")
	r.Key(0, ui.KeyDown)
	r.Key(0, ui.KeySpace)
	r.until("third episode playing", func() bool { return p.snap.Peek().Index == 2 && p.playing() })
	if s := m.State(); p.hold.Peek() != 0 || len(s.Opens) != 2 || len(s.Seeks) != 0 || s.Volume != 100 || s.Paused {
		t.Fatalf("menu keys leaked to the player: %+v", s)
	}
	r.Key(0, ui.KeyDown)
	r.until("volume shortcut restored", func() bool { return m.State().Volume == 95 })
	r.Advance(12 * time.Second)
	r.Key(0, ui.KeySpace)
	r.until("Space paused the picture", func() bool { return m.State().Paused })
	if p.hold.Peek() != 0 {
		t.Fatal("Space reopened the hidden menu")
	}
}

func TestPlayerEpisodeMenuScroll(t *testing.T) {
	r, p := danmakuPlayer(t, "")
	r.until("episodes", func() bool { return p.bill.Peek() != nil && len(p.bill.Peek().eps) == 3 })
	b := *p.bill.Peek()
	b.eps = slices.Clone(b.eps)
	for i := 4; i <= 43; i++ {
		ep := b.eps[0]
		n := float64(i)
		ep.Episode.ID, ep.Episode.Number = domain.EpisodeID(i), &n
		ep.Episode.Title = strings.Repeat("山谷 ", 15) + "上篇"
		b.eps = append(b.eps, ep)
	}
	b.ep = &b.eps[35]
	p.bill.Set(&b)
	r.Resize(900, 600)
	r.Advance(enterTime)
	r.press("选集")
	check := func(n int) {
		t.Helper()
		r.Advance(menuTime)
		ep := b.eps[n-1].Episode
		label := episodeName(ep)
		if ep.Title != "" {
			label += "　" + ep.Title
		}
		v, ok := r.AccessByRole(ui.RoleRadio, label)
		if !ok || !v.Focused || v.Checked != (n == 36) || v.Offscreen || v.Bounds.H+1.1 < v.UnclippedBounds.H || v.Bounds.Y+v.Bounds.H > r.at("播放位置").Y {
			t.Fatalf("episode %d not visible and focused above the timeline: %+v", n, v)
		}
	}
	check(36)
	r.Key(0, ui.KeyDown)
	check(37)
	r.Key(0, ui.KeyEnd)
	check(43)
	r.Key(0, ui.KeyHome)
	check(1)
	r.Key(0, ui.KeyEscape)
	r.Advance(menuTime)
	r.Key(0, ui.KeyEnter)
	check(36)
	r.Scroll(ui.Point{X: 640, Y: 300}, 0, -1500)
	r.Advance(time.Second)
	if v, ok := r.AccessByRole(ui.RoleRadio, "第 1 集"); !ok || v.Offscreen {
		t.Fatal("could not scroll away from the current episode")
	}
	if len(r.Untracked()) != 0 || len(r.StaticEffects()) != 0 {
		t.Fatalf("untracked reads %v, static effects %v", r.Untracked(), r.StaticEffects())
	}
}

func TestPlayerEpisodeMenuVersionTab(t *testing.T) {
	r, p := danmakuPlayer(t, "")
	r.until("episode versions", func() bool { return p.bill.Peek() != nil && p.bill.Peek().ep != nil })
	b := *p.bill.Peek()
	ep := *b.ep
	first := ep.Assets[0]
	second := first
	first.Asset.Release.Group, second.Asset.Release.Group = "甲组", "乙组"
	second.Path += ".alternate"
	ep.Assets = []domain.AssetView{first, second}
	b.ep = &ep
	p.bill.Set(&b)
	r.press("选集")
	r.Advance(menuTime)
	r.Key(ui.Shift, ui.KeyTab)
	check := func(group string, current bool) {
		t.Helper()
		for _, v := range r.AccessAll() {
			if v.Role == ui.RoleRadio && v.Focused && strings.Contains(v.Name, group) && v.Checked == current {
				return
			}
		}
		t.Fatalf("missing focus on version %s", group)
	}
	check("甲组", true)
	r.Key(0, ui.KeyDown)
	check("乙组", false)
	r.Key(0, ui.KeyTab)
	if v, ok := r.AccessByRole(ui.RoleRadio, "第 1 集"); !ok || !v.Focused || !v.Checked {
		t.Fatal("Tab did not return to the playing episode")
	}
	r.Key(0, ui.KeyTab)
	if !r.Focused("全屏") || p.hold.Peek() != 0 {
		t.Fatal("Tab should leave the episode menu for Fullscreen")
	}
}

func TestPlayerReducedMotionHasNoEntranceDelay(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	r.SetPreferences(ui.Preferences{ReduceMotion: true})
	r.see("开始播放")
	r.press("开始播放")
	r.Frame()
	if p := r.desk.player.Peek(); p == nil || !p.grown.Peek() || !r.desk.under.Peek() {
		t.Fatal("player controls still waiting for an animation with reduced motion")
	}
	r.press("返回")
	r.Frame()
	if r.desk.player.Peek() != nil || r.desk.under.Peek() {
		t.Fatal("Back did not immediately restore the page")
	}
}

func TestPlayerBackButtonClearsWindowButtons(t *testing.T) {
	r, p := danmakuPlayer(t, "")
	r.Resize(900, 600)
	snap := p.snap.Peek()
	snap.State = playback.StatePaused
	p.snap.Set(snap)
	for _, bar := range []ui.TitleBar{
		{Height: 52, Left: 74, ControlsLeft: 14, Bottom: 33},
		{},
		{Height: 52, Left: 68, ControlsLeft: 14, Bottom: 33},
	} {
		r.SetTitleBar(bar)
		r.Advance(enterTime)
		back := r.at("返回")
		if bar.Left > 0 && back.X < bar.Left+12 || bar.Left == 0 && back.X > 40 {
			t.Fatalf("back button %+v misplaced for title bar %+v", back, bar)
		}
	}
}
