package desktop

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/playback"
)

func TestDanmakuLaneSpacing(t *testing.T) {
	r := commentArea{w: 800, h: 60, area: 100, fixed: true}
	for _, widths := range [][2]float32{{40, 600}, {600, 40}, {30, 80}, {1200, 200}} {
		plan := r.arrange([]comment{
			{mode: "scroll", width: widths[0]},
			{mode: "scroll", width: widths[1], at: 500 * time.Millisecond},
			{mode: "scroll", width: widths[1], at: 5 * time.Second},
		})
		if len(plan) != 2 || plan[1].at != 5*time.Second {
			t.Fatalf("widths %v: wanted only the late follower, got %v", widths, plan)
		}
		for at := time.Duration(0); at < 13*time.Second; at += 10 * time.Millisecond {
			end := float32(-2000)
			plan.visible(at, r.w, func(a placement, x float32) {
				if x < end {
					t.Fatalf("widths %v at %v: %f overlaps %f", widths, at, x, end)
				}
				end = x + a.width
			})
		}
	}
}

func TestDanmakuArea(t *testing.T) {
	list := []comment{{mode: "top", width: 100}, {mode: "scroll", width: 50}, {mode: "scroll", width: 80}, {mode: "bottom", width: 200}}
	r := commentArea{w: 800, h: 420, area: 25, fixed: true}
	plan := r.arrange(list)
	if len(plan) != 3 || plan[0].y == plan[1].y || plan[1].y+laneHeight > 105 || plan[2].y < r.h*0.65 || plan[2].y+laneHeight >= r.h {
		t.Fatalf("want two lanes in the top quarter and one near the bottom, got %v", plan)
	}
	n := 0
	plan.visible(4*time.Second, r.w, func(a placement, x float32) {
		n++
		if !a.moving || x != (r.w-a.width)/2 {
			t.Errorf("at four seconds: %v at %v", a, x)
		}
	})
	if n != 1 {
		t.Fatalf("got %d comments after fixed ones expired", n)
	}
	r.area = 50
	if got := len(r.arrange(list)); got != 4 {
		t.Fatalf("got %d in half the picture", got)
	}
	r.fixed, r.still = false, true
	plan = r.arrange(list)
	if len(plan) != 2 {
		t.Fatal(plan)
	}
	for _, at := range []time.Duration{0, 3 * time.Second} {
		plan.visible(at, r.w, func(a placement, x float32) {
			if a.mode != "scroll" || a.moving || x != (r.w-a.width)/2 {
				t.Errorf("reduced motion: %v at %v", a, x)
			}
		})
	}
}

func TestDanmakuSeek(t *testing.T) {
	list := make([]comment, 12000)
	for i := range list {
		list[i] = comment{at: time.Duration(i) * 100 * time.Millisecond, mode: "scroll", width: float32(20 + i*137%550)}
	}
	r := commentArea{w: 1400, h: 900, area: 50}
	plan := r.arrange(list)
	type spot struct {
		at   time.Duration
		x, y float32
	}
	frame := func(plan commentPlan, at time.Duration) []spot {
		var got []spot
		plan.visible(at, r.w, func(a placement, x float32) { got = append(got, spot{a.at, x, a.y}) })
		return got
	}
	const to = 1099 * time.Second
	for at := time.Duration(0); at < to; at += time.Second {
		frame(plan, at)
	}
	want := frame(plan, to)
	if len(want) == 0 || len(want) > 80 {
		t.Fatalf("unexpected visible count %d", len(want))
	}
	seek := r.arrange(list)
	if !slices.Equal(frame(seek, to), want) {
		t.Fatal("direct seek changed the lanes")
	}
	frame(seek, to+20*time.Second)
	if !slices.Equal(frame(seek, to), want) {
		t.Fatal("backward seek changed the lanes")
	}
}

func TestDanmakuClock(t *testing.T) {
	var c commentClock
	now := time.Unix(1, 0)
	s := playback.Snapshot{State: playback.StatePlaying, Speed: 2}
	c.sync(now, s, playback.UpdateState, true)
	now = now.Add(250 * time.Millisecond)
	s.Position = 470 * time.Millisecond
	c.sync(now, s, playback.UpdatePosition, false)
	if got := c.position(now); got != 500*time.Millisecond {
		t.Fatalf("jump on sample: %v", got)
	}
	if got := c.position(now.Add(40 * time.Millisecond)); got <= 550*time.Millisecond || got >= 580*time.Millisecond {
		t.Fatalf("no gradual correction: %v", got)
	}
	now = now.Add(250 * time.Millisecond)
	s.Position = 970 * time.Millisecond
	for _, state := range []playback.Snapshot{
		{State: playback.StatePaused}, {State: playback.StatePlaying, Buffering: true}, {State: playback.StatePlaying, Seeking: true},
	} {
		state.Speed = 2
		c.sync(now, state, playback.UpdateState, false)
		now = now.Add(time.Second)
		if got := c.position(now); got != s.Position {
			t.Fatalf("moved while frozen: %v", got)
		}
		c.sync(now, s, playback.UpdateState, false)
	}
	s.Position += 50 * time.Millisecond
	c.sync(now, s, playback.UpdateSeeked, false)
	if got := c.position(now); got != s.Position {
		t.Fatalf("small seek must jump: %v", got)
	}
}

func TestDanmakuStaleLoad(t *testing.T) {
	r := newRig(t)
	d := r.desk.desk
	path := filepath.Join(r.dir, "old.mkv")
	if err := os.WriteFile(filepath.Join(r.dir, "old.xml"), []byte(`<i><d p="0,1,25,0">old</d></i>`), 0o600); err != nil {
		t.Fatal(err)
	}
	p := &player{desk: d, ctx: d.ctx, snap: ui.NewSignal(playback.Snapshot{})}
	first := playback.Snapshot{Item: playback.Item{Path: path}, Generation: 1}
	p.updateDanmaku(playback.Update{Snapshot: first})
	p.snap.Set(first)
	// The old result is queued on the UI thread when the item changes.
	d.requests.Wait()
	p.updateDanmaku(playback.Update{Snapshot: playback.Snapshot{Generation: 2}})
	r.Frame()
	if p.danmaku.list.Peek() != nil {
		t.Fatal("the last item supplied the new one's comments")
	}
}

func danmakuPlayer(t *testing.T, xml string) (*rig, *player) {
	t.Helper()
	r := newRig(t, "星海")
	if xml != "" {
		path := filepath.Join(r.dir, "media", "星海 (2024)", "[组] 星海 - 01 [1080p].xml")
		if err := os.WriteFile(path, []byte(xml), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r.see("开始播放")
	r.press("开始播放")
	p := r.desk.player.Peek()
	r.until("comments loaded", func() bool { return p.snap.Peek().State == playback.StatePlaying && p.danmaku.list.Peek() != nil })
	// The rig has no video surface. Clear the wait spinner as a first frame would.
	p.started.Set(true)
	r.Advance(time.Second)
	return r, p
}

func openDanmakuMenu(r *rig) {
	r.Helper()
	// Waiting for an online response can outlast the idle timer.
	r.MoveTo(ui.Point{X: 400, Y: 300})
	r.Advance(enterTime)
	r.press("弹幕")
	r.rest()
}

func TestDanmakuMenu(t *testing.T) {
	r, p := danmakuPlayer(t, "")
	if r.FrameRequested() {
		t.Error("repainting with no comments")
	}
	openDanmakuMenu(r)
	for _, label := range []string{"没有弹幕文件", "显示弹幕", "显示区域", "字号", "不透明度"} {
		if !r.HasText(label) {
			t.Errorf("missing %q in %q", label, r.Texts())
		}
	}
	r.press("75%")
	r.press("显示弹幕")
	if v := p.prefs.Peek(); v.DanmakuArea != 75 || v.Danmaku {
		t.Fatalf("menu did not save %d, %v", v.DanmakuArea, v.Danmaku)
	}
	r.ClickAt(ui.Point{X: 80, Y: 200})
	r.Key(0, ui.KeyD)
	if !r.prefs.Get().Danmaku {
		t.Fatal("D did not enable danmaku")
	}
}

func TestDanmakuMenuKeys(t *testing.T) {
	r := newOnlineRig(t, testRoundTripper(func(*http.Request) (*http.Response, error) {
		return fakeResponse(http.StatusOK, `{"isMatched":false,"matches":[]}`), nil
	}), true, "星海")
	p := startOnlinePlayer(t, r)
	m := <-r.mocks
	waitReady(r, func() bool { return p.danmaku.status.Peek() == danmakuReady })
	openDanmakuMenu(r)
	r.Key(0, ui.KeyTab)
	r.Key(0, ui.KeyDown)
	if !r.Focused("重新获取") {
		t.Fatal("Down did not move between source actions")
	}
	r.Key(0, ui.KeyTab)
	r.Key(0, ui.KeyDown)
	r.Key(0, ui.KeyRight)
	if !r.Focused("显示弹幕") {
		t.Fatal("Tab did not reach the switch or arrows moved focus away")
	}
	for _, key := range []ui.Key{ui.KeyRight, ui.KeyDown, ui.KeyLeft} {
		r.Key(0, ui.KeyTab)
		r.Key(0, key)
	}
	if v := p.prefs.Peek(); v.DanmakuArea != 75 || v.DanmakuScale != 95 || v.DanmakuOpacity != 75 {
		t.Fatalf("native keys changed area, size, opacity to %d, %d, %d", v.DanmakuArea, v.DanmakuScale, v.DanmakuOpacity)
	}
	r.Key(0, ui.KeyEscape)
	if !r.Focused("弹幕") || p.hold.Peek() != 0 || p.leaving {
		t.Fatal("Escape did not return to the danmaku button")
	}
	checkPlayerMenuCommands(r, m)
}

func TestDanmakuFrames(t *testing.T) {
	r, p := danmakuPlayer(t, `<i><d p="0,1,25,16711680">流星</d><d p="2,5,25,0">流星</d><d p="10,1,25,0">流星</d><d p="11,1,25,0">流星</d></i>`)
	v := p.danmaku.list.Peek()
	if len(v.all) != 4 || len(v.merged) != 2 || v.merged[0].text != "流星 ×3" || v.scroll[0].text != "流星 ×2" {
		t.Fatalf("unexpected merge: %+v", v)
	}
	if !r.FrameRequested() {
		t.Fatal("no frames between position updates")
	}
	if _, ok := r.AccessNamed("流星 ×3"); ok {
		t.Error("comments entered the access tree")
	}
	red := func() int {
		im := r.Image()
		for x := 0; x < im.Bounds().Dx(); x++ {
			for y := 0; y < 65; y++ {
				c := im.RGBAAt(x, y)
				if c.R > 120 && c.G < 70 && c.B < 70 {
					return x
				}
			}
		}
		t.Fatal("no red text painted")
		return 0
	}
	before := red()
	r.Advance(150 * time.Millisecond)
	if after := red(); after >= before {
		t.Fatalf("not scrolling: %d to %d", before, after)
	}
	r.SetPreferences(ui.Preferences{ReduceMotion: true})
	r.Frame()
	center := red()
	r.Advance(150 * time.Millisecond)
	if center > 720 || center < 620 || red() != center || r.FrameRequested() {
		t.Fatal("reduced motion should stand centered without requesting continuous frames")
	}
	r.SetPreferences(ui.Preferences{})
	r.Key(0, ui.KeySpace)
	r.until("paused", func() bool { return p.snap.Peek().State == playback.StatePaused })
	r.rest()
	if r.FrameRequested() {
		t.Fatal("paused player keeps repainting")
	}
	r.Key(0, ui.KeySpace)
	r.until("resumed", func() bool { return p.snap.Peek().State == playback.StatePlaying })
	r.Advance(time.Second)
	if !r.FrameRequested() {
		t.Fatal("frames did not resume")
	}
	r.Key(0, ui.KeyD)
	r.rest()
	if r.FrameRequested() {
		t.Fatal("disabled overlay keeps repainting")
	}
}

func TestDanmakuSettings(t *testing.T) {
	r := newRig(t)
	w := ui.NewTester(r.desk.SettingsView, 560, 620)
	defer w.Close()
	if err := w.Click("字幕和音轨"); err != nil {
		t.Fatal(err)
	}
	w.Advance(time.Second)
	w.Scroll(ui.Point{X: 300, Y: 440}, 0, 600)
	w.Advance(time.Second)
	if err := w.Click("显示弹幕"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"25%", "字号", "不透明度", "显示固定弹幕", "合并重复弹幕"} {
		if a, ok := w.AccessNamed(name); !ok || !a.Disabled {
			t.Errorf("%q not disabled: %+v", name, a)
		}
	}
}
