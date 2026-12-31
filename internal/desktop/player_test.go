package desktop

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/playback"
	"utsuri/internal/settings"
)

// Keep new files opening until the test supplies a load or failure.
func heldPlayer(t *testing.T, tracks ...playback.Track) (*rig, *player, *playback.Mock) {
	t.Helper()
	m := playback.NewMock()
	m.HoldOpen = true
	m.Streams = tracks
	r := newRigWith(t, func(d *app.Deps, _ string) {
		d.Engine = func() (playback.Backend, error) { return m, nil }
	}, "星海")
	r.see("开始播放")
	r.press("开始播放")
	p := r.desk.player.Peek()
	r.until("first open", func() bool { return len(m.State().Opens) == 1 })
	emitPlayerEvent(t, m, playback.EventLoaded, playback.OutcomeNone)
	r.until("playing episode one", func() bool { return p.playing() && p.bill.Peek() != nil })
	r.until("picture covers the page", r.desk.under.Peek)
	return r, p, m
}

func emitPlayerEvent(t *testing.T, m *playback.Mock, kind playback.EventKind, outcome playback.Outcome) {
	t.Helper()
	opens := m.State().Opens
	e := playback.Event{Generation: opens[len(opens)-1].Generation, Kind: kind, Outcome: outcome, Duration: m.Duration}
	if err := m.Emit(t.Context(), e); err != nil {
		t.Fatal(err)
	}
}

// Capture what a fast backend sees before the caller can send another command.
type initialEngine struct {
	*playback.Mock
	opening, starting chan playback.MockState
}

func (m *initialEngine) Open(ctx context.Context, req playback.OpenRequest) error {
	m.opening <- m.State()
	return m.Mock.Open(ctx, req)
}

func (m *initialEngine) SetPaused(ctx context.Context, paused bool) error {
	if !paused {
		m.starting <- m.State()
	}
	return m.Mock.SetPaused(ctx, paused)
}

func TestPlayerInitialControls(t *testing.T) {
	m := &initialEngine{playback.NewMock(), make(chan playback.MockState, 1), make(chan playback.MockState, 1)}
	m.Shaders = true
	r := newRigWith(t, func(d *app.Deps, _ string) {
		d.Engine = func() (playback.Backend, error) { return m, nil }
	}, "星海")
	r.see("开始播放")
	r.desk.set(func(s *settings.Settings) {
		s.Volume, s.Speed, s.Upscale = 0, 1.25, "light"
	})
	r.press("开始播放")
	r.until("first unpause", func() bool { return len(m.starting) > 0 })
	if tier := (<-m.opening).Upscale; tier != playback.UpscaleLight {
		t.Errorf("upscale at open = %q", tier)
	}
	if s := <-m.starting; s.Volume != 0 || s.Speed != 1.25 || !s.Paused {
		t.Errorf("first unpause: volume %v, speed %v, paused %v", s.Volume, s.Speed, s.Paused)
	}
}

func TestPlayerResumeAcrossEpisodes(t *testing.T) {
	const first, second = 4 * time.Minute, 8 * time.Minute
	for _, tc := range []struct {
		name                   string
		disable, restart, auto bool
		wantFirst, wantSecond  time.Duration
	}{
		{name: "default", wantFirst: first, wantSecond: second},
		{name: "start over once", restart: true, wantSecond: second},
		{name: "disabled next button", disable: true},
		{name: "disabled countdown", disable: true, auto: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, "纸船")
			r.see("最近添加")
			id := r.desk.shelf.Peek().cards[0].Series.ID
			eps, err := r.app.Episodes(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			saveProgress(t, r, app.PlayRequest{EpisodeID: eps[0].Episode.ID}, first)
			saveProgress(t, r, app.PlayRequest{EpisodeID: eps[1].Episode.ID}, second)
			if tc.disable {
				r.desk.set(func(s *settings.Settings) { s.Resume = false })
			}
			r.desk.openSeries(id, "")
			r.until("episode one", func() bool { return r.shows("第 1 集") })
			r.rest()
			if tc.restart {
				if err := r.RightClick("第 1 集"); err != nil {
					t.Fatal(err)
				}
				if err := r.ChooseMenuItem("从头播放"); err != nil {
					t.Fatal(err)
				}
			} else {
				r.press("第 1 集")
			}
			m := nextMock(r)
			p := r.desk.player.Peek()
			checkStart := func(i int, want time.Duration) {
				t.Helper()
				r.until("episode loaded", func() bool { return p.playing() && p.snap.Peek().Index == i })
				got := m.State().Opens[i]
				if got.Path != eps[i].Assets[0].Path || got.Start != want || p.snap.Peek().Position != want {
					t.Fatalf("episode %d opened %q at %v, player at %v, want %v", i+1, got.Path, got.Start, p.snap.Peek().Position, want)
				}
			}
			checkStart(0, tc.wantFirst)
			wakePlayerControls(r)
			if tc.auto {
				emitPlayerEvent(t, m, playback.EventEnded, playback.OutcomeEOF)
				r.see("立即播放")
				r.Advance(time.Duration(p.left.Peek()) * time.Second)
			} else {
				r.press("下一集")
			}
			checkStart(1, tc.wantSecond)
		})
	}
}

func TestPlayerNextFromEnd(t *testing.T) {
	for _, via := range []string{"button", "countdown", "shortcut"} {
		t.Run(via, func(t *testing.T) {
			r, p, m := heldPlayer(t)
			emitPlayerEvent(t, m, playback.EventEnded, playback.OutcomeEOF)
			r.see("立即播放")
			r.Advance(enterTime)
			switch via {
			case "button":
				r.press("立即播放")
			case "countdown":
				r.Advance(time.Duration(p.left.Peek()) * time.Second)
			case "shortcut":
				r.Key(0, ui.KeyN)
			}
			r.until("opening episode two", func() bool { return p.snap.Peek().Index == 1 && len(m.State().Opens) == 2 })
			if p.end.Peek() != endNone || p.left.Peek() != -1 || p.tick != nil || r.HasText("立即播放") {
				t.Errorf("old ending while opening: %q", r.Texts())
			}
			emitPlayerEvent(t, m, playback.EventEnded, playback.OutcomeError)
			r.see("重试")
			r.Advance(enterTime)
			if _, ok := r.AccessNamed("立即播放"); ok || p.end.Peek() != endNone {
				t.Errorf("ending still actionable over failure: %q", r.Texts())
			}
			r.press("播放下一集")
			r.until("opening episode three", func() bool { return p.snap.Peek().Index == 2 })
			if p.err.Peek() != nil || r.HasText("重试") {
				t.Errorf("old error while opening: %q", r.Texts())
			}
		})
	}
}

func holdPlayerCommands(p *player) func() {
	release := make(chan struct{})
	p.work <- func(ctx context.Context) {
		select {
		case <-release:
		case <-ctx.Done():
		}
	}
	return func() { close(release) }
}

func TestPlayerDoubleClick(t *testing.T) {
	for _, action := range []string{"opening", "playing", "paused", "next", "space", "external resume"} {
		t.Run(action, func(t *testing.T) {
			ready := make(chan struct{})
			m := playback.NewMock()
			r := newRigWith(t, func(d *app.Deps, _ string) {
				d.Engine = func() (playback.Backend, error) {
					select {
					case <-ready:
					case <-t.Context().Done():
					}
					return m, nil
				}
			}, "星海")
			r.see("开始播放")
			r.press("开始播放")
			r.until("picture covers the page", r.desk.under.Peek)
			p := r.desk.player.Peek()
			if action != "opening" {
				close(ready)
				r.until("playing", p.playing)
			}
			if action == "paused" {
				r.Key(0, ui.KeySpace)
				r.until("paused", func() bool { return p.snap.Peek().State == playback.StatePaused && m.State().Paused })
			}

			full := 0
			r.desk.ToggleFullScreen = func() { full++ }
			at := ui.Point{X: 500, Y: 380}
			// Both presses can see the same snapshot even when the queue changes files.
			release := holdPlayerCommands(p)
			r.ClickAt(at)
			switch action {
			case "opening":
				close(ready)
				r.until("playing between clicks", p.playing)
			case "next":
				r.Key(0, ui.KeyN)
			case "space":
				r.Key(0, ui.KeySpace)
			case "external resume":
				release()
				r.until("first press paused", func() bool { return m.State().Paused && !p.playing() })
				emitPlayerEvent(t, m, playback.EventPaused, playback.OutcomeNone)
				r.until("engine resumed between clicks", func() bool { return p.playing() && !m.State().Paused })
			}
			r.PressButton(at, 0, 2)
			r.ReleaseButton(at, 0)
			if action != "external resume" {
				release()
			}
			if action == "next" {
				r.until("next loaded", func() bool { return p.snap.Peek().Index == 1 && p.snap.Peek().State != playback.StateOpening })
			}
			r.Key(0, ui.KeyM)
			r.until("commands drained", func() bool { return m.State().Muted })
			// Wait for the backend reports as well as the commands they answer.
			if err := m.Emit(t.Context(), playback.Event{Generation: p.snap.Peek().Generation, Kind: playback.EventPosition, Position: time.Second}); err != nil {
				t.Fatal(err)
			}
			r.until("reports drained", func() bool { return p.snap.Peek().Position == time.Second })
			wantPaused := action == "paused" || action == "space"
			if full != 1 || m.State().Paused != wantPaused || (p.snap.Peek().State == playback.StatePaused) != wantPaused {
				t.Fatalf("double click: fullscreen toggles %d, paused %t, state %v", full, m.State().Paused, p.snap.Peek().State)
			}
		})
	}
}

type heldPauseRead struct {
	*playback.Mock
	reading, release chan struct{}
}

func (m *heldPauseRead) Paused(ctx context.Context) (bool, error) {
	select {
	case m.reading <- struct{}{}:
	default:
	}
	select {
	case <-m.release:
		return m.Mock.Paused(ctx)
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func TestPlayerDoubleClickDuringPauseRead(t *testing.T) {
	m := &heldPauseRead{playback.NewMock(), make(chan struct{}, 1), make(chan struct{})}
	r := newRigWith(t, func(d *app.Deps, _ string) {
		d.Engine = func() (playback.Backend, error) { return m, nil }
	}, "星海")
	r.see("开始播放")
	r.press("开始播放")
	p := r.desk.player.Peek()
	r.until("playing", func() bool { return p.playing() && r.desk.under.Peek() })
	r.Key(0, ui.KeyM)
	r.until("initial commands drained", func() bool { return m.State().Muted })

	// The engine has paused, but the session still reports playing.
	if err := m.Emit(t.Context(), playback.Event{Generation: p.snap.Peek().Generation, Kind: playback.EventPaused, Flag: true}); err != nil {
		t.Fatal(err)
	}
	waitChan(r, m.reading)
	at := ui.Point{X: 500, Y: 380}
	r.ClickAt(at)
	r.Key(0, ui.KeyM)
	r.until("first click accepted before readback", func() bool { return !p.snap.Peek().Muted })
	close(m.release)
	r.until("first click resumed playback", func() bool { return !m.State().Paused && !m.State().Muted })

	r.ClickCount(at, 2)
	r.Key(0, ui.KeyM)
	r.until("second click drained", func() bool { return m.State().Muted })
	if !m.State().Paused {
		t.Fatalf("double click lost the external pause: engine paused false, session %s", p.open.Peek().Snapshot().State)
	}
	r.until("pause restored", func() bool { return p.snap.Peek().State == playback.StatePaused })
}

func TestPlayerDoubleClickOverHiddenControls(t *testing.T) {
	for _, label := range []string{"返回", "播放位置", "静音", "下一集", "选集", "全屏"} {
		t.Run(label, func(t *testing.T) {
			r, p, m := heldPlayer(t)
			full := 0
			r.desk.ToggleFullScreen = func() { full++ }
			r.Advance(time.Second)
			at := r.middle(label)
			r.MoveTo(at)
			r.Advance(12 * time.Second)
			if p.bar.Peek() {
				t.Fatal("controls did not hide")
			}

			r.ClickAt(at)
			r.until("first press paused", func() bool { return m.State().Paused && !p.playing() })
			r.Advance(enterTime)
			r.ClickCount(at, 2)
			if full != 1 || p.leaving || p.hold.Peek() != 0 || r.Focused(label) || p.aim.Peek() >= 0 {
				t.Fatalf("second press reached %s: fullscreen toggles %d, leaving %t, menus %d, focused %t, seek %v",
					label, full, p.leaving, p.hold.Peek(), r.Focused(label), p.aim.Peek())
			}
			r.until("picture resumed", func() bool { return p.playing() && !m.State().Paused })
			if s := m.State(); len(s.Opens) != 1 || len(s.Seeks) != 0 || s.Muted {
				t.Fatalf("double click changed playback: %+v", s)
			}
			r.Key(0, ui.KeyTab)
			if !r.Focused("返回") {
				t.Fatal("Tab did not reach Back after the double click")
			}
		})
	}
}

func TestPlayerBackWhileOpeningNext(t *testing.T) {
	r, p, m := heldPlayer(t)
	r.Key(0, ui.KeyN)
	r.until("second file opening", func() bool {
		return len(m.State().Opens) == 2 && p.snap.Peek().State == playback.StateOpening
	})
	updates, off := p.open.Peek().Subscribe()
	defer off()
	r.press("返回")
	// Don't advance the animation clock. A load that finishes during the
	// return animation must not start playback or create a history entry.
	deadline := time.After(3 * time.Second)
	for {
		select {
		case u, ok := <-updates:
			if !ok || u.Kind == playback.UpdateItemEnded {
				return
			}
			if u.Snapshot.State == playback.StatePlaying {
				t.Fatal("new episode played after Back")
			}
		case <-deadline:
			t.Fatal("opening episode left active during the return animation")
		}
	}
}

func TestPlayerSecondNextPressDoesNotPauseTheNewFile(t *testing.T) {
	r, p, m := heldPlayer(t)
	full := 0
	r.desk.ToggleFullScreen = func() { full++ }
	p.started.Set(true)
	r.Advance(time.Second)
	at := r.middle("下一集")
	r.ClickAt(at)
	r.until("second file opening", func() bool {
		return len(m.State().Opens) == 2 && p.snap.Peek().State == playback.StateOpening
	})
	// The second press now hits the picture as the controls fade out.
	r.ClickCount(at, 2)
	// Let any command from that press run while the file is still opening.
	drained := make(chan struct{})
	p.work <- func(context.Context) { close(drained) }
	waitChan(r, drained)
	emitPlayerEvent(t, m, playback.EventLoaded, playback.OutcomeNone)
	r.until("second file loaded", func() bool { return p.snap.Peek().State != playback.StateOpening })
	if full != 0 || !p.playing() || p.snap.Peek().Index != 1 {
		t.Fatalf("second press changed playback: fullscreen toggles %d, index %d, state %v", full, p.snap.Peek().Index, p.snap.Peek().State)
	}
}

func TestPlayerDoubleClickAcrossFileLoad(t *testing.T) {
	r, p, m := heldPlayer(t)
	full := 0
	r.desk.ToggleFullScreen = func() { full++ }
	r.Advance(time.Second)
	at := r.middle("静音")
	r.MoveTo(at)
	r.Key(0, ui.KeyN)
	r.until("opening next episode", func() bool {
		return len(m.State().Opens) == 2 && p.controls() && !p.showTransport()
	})
	r.Advance(enterTime)
	r.ClickAt(at)
	emitPlayerEvent(t, m, playback.EventLoaded, playback.OutcomeNone)
	r.until("controls reappear", p.showTransport)
	r.Advance(enterTime)
	r.ClickCount(at, 2)
	if full != 1 || m.State().Muted {
		t.Fatalf("the second click reached the new controls: fullscreen toggles %d, muted %t", full, m.State().Muted)
	}
}

func TestPlayerRevealedControlsTakeNewClicks(t *testing.T) {
	r, p, m := heldPlayer(t)
	r.SetPreferences(ui.Preferences{ReduceMotion: true})
	r.Advance(time.Second)
	at := r.middle("静音")
	r.MoveTo(at)
	r.Advance(12 * time.Second)
	r.ClickAt(at)
	r.Key(0, ui.KeyTab)
	if !r.Focused("返回") {
		t.Fatal("Tab did not reach Back after a single press")
	}
	// A new click at the same point belongs to the now visible button.
	r.ClickAt(at)
	r.until("muted", func() bool { return m.State().Muted })
	r.ClickCount(at, 2)
	r.until("unmuted", func() bool { return !m.State().Muted })
	if p.playing() || !m.State().Paused {
		t.Fatal("visible button presses reached the picture")
	}
}

func TestPlayerNextOnlyOnce(t *testing.T) {
	r, p, m := heldPlayer(t)
	emitPlayerEvent(t, m, playback.EventEnded, playback.OutcomeEOF)
	r.see("立即播放")
	r.Advance(enterTime)
	// Both inputs arrive before the first command reaches the player.
	release := holdPlayerCommands(p)
	r.press("立即播放")
	r.Key(0, ui.KeyN)
	release()
	r.until("next open", func() bool { return p.snap.Peek().Index > 0 })
	r.Key(0, ui.KeyN)
	r.Advance(10 * time.Second)
	r.Key(0, ui.KeyM)
	r.until("commands drained", func() bool { return p.snap.Peek().Muted })
	if v := p.snap.Peek(); v.Index != 1 || v.Generation != 2 {
		t.Fatalf("repeated advance skipped episode two: %+v", v)
	}
}

func TestPlayerShutdownDuringCountdown(t *testing.T) {
	r, p, m := heldPlayer(t)
	emitPlayerEvent(t, m, playback.EventEnded, playback.OutcomeEOF)
	r.see("立即播放")
	emitPlayerEvent(t, m, playback.EventShutdown, playback.OutcomeNone)
	r.see("重试")
	if p.tick != nil || p.left.Peek() != -1 || p.end.Peek() != endNone || r.HasText("立即播放") {
		t.Fatalf("countdown survived engine shutdown: %q", r.Texts())
	}
}

func TestPlayerRetryFailedVersion(t *testing.T) {
	r, _, _ := customRig(t, map[string]string{
		"星海/[甲组] 星海 - 01 [1080p].mkv": "one",
		"星海/[甲组] 星海 - 02 [1080p].mkv": "two",
		"星海/[乙组] 星海 - 02 [720p].mkv":  "alternate",
	}, nil)
	p, m := startMedia(r, listen(r))
	r.Key(0, ui.KeyN)
	r.until("versions of episode two", func() bool {
		b := p.bill.Peek()
		return p.playing() && b != nil && len(b.ep.Assets) == 2
	})
	wakePlayerControls(r)
	r.press("选集")
	r.Advance(menuTime)
	group := "乙组"
	if strings.Contains(p.snap.Peek().Item.Path, group) {
		group = "甲组"
	}
	r.press(group)
	r.until("alternate version playing", func() bool { return p.playing() && strings.Contains(p.snap.Peek().Item.Path, group) })
	want := p.snap.Peek().Item.Path
	emitPlayerEvent(t, m, playback.EventEnded, playback.OutcomeError)
	r.see("重试")
	r.Advance(enterTime)
	r.press("重试")
	r.until("retry playing", func() bool { return r.desk.player.Peek() != nil && r.desk.player.Peek().playing() })
	if got := r.desk.player.Peek().snap.Peek().Item.Path; got != want {
		t.Fatalf("retried %q, want failed version %q", got, want)
	}
}

func TestPlayerRetryBeforeFirstOpen(t *testing.T) {
	first := true
	r := newRigWith(t, func(d *app.Deps, _ string) {
		d.Engine = func() (playback.Backend, error) {
			if first {
				first = false
				return nil, domain.E(domain.CodeBackendUnavailable, "engine", nil)
			}
			return playback.NewMock(), nil
		}
	}, "星海")
	r.see("开始播放")
	r.press("开始播放")
	r.see("重试")
	r.until("picture covers the page", r.desk.under.Peek)
	r.Advance(enterTime)
	r.press("重试")
	r.until("initial request playing", func() bool {
		p := r.desk.player.Peek()
		return p != nil && p.playing() && r.HasText("第 1 集")
	})
}

func TestPlayerRetryFirstItemAfterWatch(t *testing.T) {
	for _, shutdown := range []bool{false, true} {
		name := "file"
		if shutdown {
			name = "backend"
		}
		t.Run(name, func(t *testing.T) {
			r := newRig(t, "星海")
			p, m := startMedia(r, listen(r))
			r.until("first item identified", func() bool { return p.bill.Peek() != nil && p.bill.Peek().ep != nil })
			r.until("player shown", r.desk.under.Peek)
			s, b := p.snap.Peek(), p.bill.Peek()
			if p.req.SeriesID == 0 || s.Generation != 1 {
				t.Fatalf("expected series request for the first item: %+v", p.req)
			}
			if err := r.app.SetWatched(t.Context(), b.ep.Episode.ID, true); err != nil {
				t.Fatal(err)
			}
			if shutdown {
				emitPlayerEvent(t, m, playback.EventShutdown, playback.OutcomeNone)
			} else {
				emitPlayerEvent(t, m, playback.EventEnded, playback.OutcomeError)
			}
			r.see("重试")
			r.Advance(enterTime)
			next, err := r.app.SeriesByID(t.Context(), p.req.SeriesID)
			if err != nil || next.Next == nil || next.Next.ID == b.ep.Episode.ID {
				t.Fatalf("series must now point to another episode: %+v, %v", next.Next, err)
			}
			r.press("重试")
			r.until("reopened first item", func() bool { cur := r.desk.player.Peek(); return cur != nil && cur.playing() })
			if got := r.desk.player.Peek().snap.Peek().Item.Path; got != s.Item.Path {
				t.Fatalf("retry followed series progress to %q instead of %q", got, s.Item.Path)
			}
		})
	}
}

func TestPlayerRetryStartOver(t *testing.T) {
	for _, tc := range []struct {
		name  string
		index int
		start time.Duration
	}{
		{"restart", 0, 0},
		{"next", 1, 3 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := twoStarted(t) // Episode one has four minutes saved.
			if tc.index == 1 {
				id := seriesByTitle(t, r.app, "海雾与口琴").Series.ID
				eps, err := r.app.Episodes(t.Context(), id)
				if err != nil || len(eps) != 2 {
					t.Fatalf("expected two episodes, got %d: %v", len(eps), err)
				}
				saveProgress(t, r, app.PlayRequest{EpisodeID: eps[1].Episode.ID}, tc.start)
			}
			r.press("更多")
			r.Advance(menuTime)
			r.press("从头播放")
			m := nextMock(r)
			p := r.desk.player.Peek()
			r.until("first item from the start", func() bool { return p.playing() && p.snap.Peek().Item.Start == 0 })
			r.until("player shown", r.desk.under.Peek)
			if tc.index == 1 {
				r.Key(0, ui.KeyN)
				r.until("next episode", func() bool { return p.playing() && p.snap.Peek().Index == 1 })
			}
			item := p.snap.Peek().Item
			if item.Start != tc.start {
				t.Fatalf("opened at %v, want %v", item.Start, tc.start)
			}
			emitPlayerEvent(t, m, playback.EventShutdown, playback.OutcomeNone)
			r.see("重试")
			r.Advance(enterTime)
			r.press("重试")
			retry := nextMock(r)
			r.until("new backend opened", func() bool { return len(retry.State().Opens) != 0 })
			if got := retry.State().Opens[0]; got.Path != item.Path || got.Start != tc.start {
				t.Fatalf("same file: %t, retried at %v, want %v", got.Path == item.Path, got.Start, tc.start)
			}
		})
	}
}
