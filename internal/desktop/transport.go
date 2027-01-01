package desktop

import (
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/playback"
)

// A Transport belongs to one player. The host may decline it, e.g. when
// running without the native library or in an offscreen window.
type TransportFactory func(func(BarEvent)) Transport

type Transport interface {
	Display(BarState)
	SetTime(position, duration, actual time.Duration)
	Focus(BarAction)
	Close()
}

// Keep position ticks out of the discrete state sent across the bridge.
type BarState struct {
	Generation playback.Generation `json:"generation"`
	Available  bool                `json:"available"`
	Visible    bool                `json:"visible"`
	Playing    bool                `json:"playing"`
	Previous   bool                `json:"previous"`
	Next       bool                `json:"next"`
	Volume     float64             `json:"volume"`
	Speed      string              `json:"speed"`
	Tier       string              `json:"tier"`
	Shaders    bool                `json:"shaders"`
	Fullscreen bool                `json:"fullscreen"`
	SeekStep   int                 `json:"seekStep"`
	Bottom     float32             `json:"bottom"`
	Active     BarAction           `json:"active"`
}

// The first fourteen actions are the controls in keyboard order.
// Values are shared with Action in the AppKit library.
type BarAction int32

const (
	BarNone BarAction = iota
	BarSeek
	BarMute
	BarVolume
	BarSpeed
	BarPrevious
	BarRewind
	BarPlay
	BarForward
	BarNext
	BarDanmaku
	BarUpscale
	BarTracks
	BarEpisodes
	BarFullscreen
	BarActivity
	BarTracking
	BarBackFocus
	BarBlur
)

type BarEvent struct {
	Action     BarAction
	Generation playback.Generation
	Value      int64   // nanoseconds, volume percent or tracking flag
	Frame      ui.Rect // button in points from the top left of the bar
}

func (p *player) barAvailable() bool {
	return p.grown.Get() && !p.transportUnavailable() && !p.danmaku.picker.Get()
}

func (p *player) barState(active BarAction) BarState {
	v := p.snap.Get()
	volume := v.Volume
	if v.Muted {
		volume = 0
	}
	available := p.barAvailable()
	return BarState{
		Generation: v.Generation, Available: available, Visible: available && p.bar.Get(),
		Playing: p.playing(), Previous: v.Index > 0, Next: p.follows(),
		Volume: volume, Speed: p.speedLabel(), Tier: p.tierLabel(), Shaders: p.hasShaders(),
		Fullscreen: p.c.TitleBar().Get().ControlsLeft == 0, SeekStep: p.prefs.Get().SeekStep,
		Bottom: playerBottom(p.c.Size().Get().Height), Active: active,
	}
}

func (p *player) nativeTransport(back ui.Element) bool {
	if p.NewTransport == nil {
		return false
	}
	b := &barBinding{p: p, back: back}
	b.view = p.NewTransport(b.post)
	if b.view == nil {
		return false
	}
	ui.OnCleanup(func() {
		b.view.Close()
		b.view = nil
	})
	b.menus()
	b.keyboard()
	ui.Watch(func() BarState { return p.barState(b.active()) }, func(v, prev BarState) {
		if !v.Available || v.Generation != prev.Generation {
			b.request++
			b.setTracking(false)
			b.comments.Set(false)
			b.episodes.Set(false)
		}
		b.view.Display(v)
	})
	ui.Watch(func() [3]time.Duration {
		v := p.snap.Get()
		return [3]time.Duration{p.now(), v.Duration, v.Position}
	}, func(v, _ [3]time.Duration) { b.view.SetTime(v[0], v[1], v[2]) })
	return true
}

// The player owns playback and the idle timer. The binding lives for one
// view and coordinates focus between native controls and window overlays.
type barBinding struct {
	p                        *player
	view                     Transport
	back, anchor, menu       ui.Element
	frame                    *ui.Signal[ui.Rect]
	comments, episodes, open *ui.Signal[bool]
	trigger                  BarAction
	press                    func()
	request                  uint64
	tracking                 bool
}

func (b *barBinding) active() BarAction {
	switch {
	case b.comments.Get():
		return BarDanmaku
	case b.episodes.Get():
		return BarEpisodes
	case b.open.Get():
		return b.trigger
	}
	return BarNone
}

func (b *barBinding) menus() {
	p := b.p
	// Keep the two interactive popovers in the same layer as their
	// dialogs and text inputs. Their anchor follows the bar on resize.
	b.frame = ui.NewSignal(ui.Rect{})
	bounds := func() ui.Rect {
		r, size := b.frame.Get(), p.c.Size().Get()
		r.X += (size.Width - panelW) / 2
		r.Y += size.Height - playerBottom(size.Height) - panelH
		return r
	}
	target := func() ui.Element {
		return ui.Box().PassThrough(true).TabStop(false).FocusRing(false).AccessHidden(true)
	}
	b.anchor = target().Style(
		s.Position(s.Absolute), s.Left(func() s.Length { return s.Px(bounds().X) }),
		s.Top(func() s.Length { return s.Px(bounds().Y) }),
		s.Width(func() s.Length { return s.Px(b.frame.Get().W) }),
		s.Height(func() s.Length { return s.Px(b.frame.Get().H) }))
	b.comments, b.episodes = ui.NewSignal(false), ui.NewSignal(false)
	p.playbackPanel(b.anchor, b.comments, danmakuWidth, p.danmakuPanel)
	p.playbackPanel(b.anchor, b.episodes, episodesWidth, p.listPanel)

	b.menu = target().IgnoreInput(func() bool { return !p.barAvailable() || !p.bar.Get() })
	b.open, b.press = p.popupAt(b.menu, bounds, func(show presentMenu) {
		switch b.trigger {
		case BarSpeed:
			p.speedChoices(show)
		case BarUpscale:
			p.upscaleChoices(show)
		case BarTracks:
			// All three menus share a focus target. A late reply must
			// still belong to the most recent button press.
			id := b.request
			p.trackChoices(func(items []*mygo.MenuItem) {
				if id == b.request && p.barAvailable() {
					show(items)
				}
			})
		}
	})
	p.keepWhileOpen(b.open)
}

func (b *barBinding) keyboard() {
	p := b.p
	focus := func(reverse bool) {
		p.wake()
		p.c.Blur()
		if reverse {
			b.view.Focus(BarFullscreen)
		} else if p.snap.Peek().Duration > 0 {
			b.view.Focus(BarSeek)
		} else {
			b.view.Focus(BarMute)
		}
	}
	b.back.OnKey(func(k ui.KeyEvent) bool {
		if k.Key == ui.KeyTab && k.Mods&^ui.Shift == 0 && p.barAvailable() {
			focus(k.Mods == ui.Shift)
			return true
		}
		return false
	})
	// Reverse traversal from the picture enters the last control. Leave
	// Tab entirely to the window while a panel or dialog is open.
	ui.Show(func() bool { return p.barAvailable() && b.active() == BarNone }, func() {
		ui.Shortcut(ui.Shift, ui.KeyTab, func() { focus(true) })
	})
	ui.Watch(b.active, func(a, prev BarAction) {
		if a == BarNone && prev != BarNone && !p.leaving && p.barAvailable() && b.anchor.Focused() {
			b.view.Focus(prev)
		}
	})
	b.anchor.OnFocusLeave(func() {
		if p.c.KeyDown(ui.KeyTab) && (b.comments.Peek() || b.episodes.Peek()) {
			target := b.active()
			b.comments.Set(false)
			b.episodes.Set(false)
			if p.c.Modifiers()&ui.Shift == 0 {
				target++
			}
			p.c.Blur()
			b.view.Focus(target)
		}
	})
}

func (b *barBinding) setTracking(on bool) {
	if b.tracking != on {
		b.tracking = on
		b.p.keep(on)
	}
}

// AppKit can send an action inside a nested tracking loop. Change the
// player only in a normal UI update, after checking its lifetime.
func (b *barBinding) post(e BarEvent) {
	b.p.c.Post(func() {
		if b.view != nil && b.p.current(e.Generation) && b.p.barAvailable() {
			b.receive(e)
		}
	})
}

func (b *barBinding) receive(e BarEvent) {
	p := b.p
	p.wake()
	if e.Action == BarTracking {
		b.setTracking(e.Value != 0)
	}
	if e.Action == BarActivity || b.open.Peek() {
		return
	}
	b.request++
	b.comments.Set(e.Action == BarDanmaku && !b.comments.Peek())
	b.episodes.Set(e.Action == BarEpisodes && !b.episodes.Peek())
	if b.menu.Focused() || b.back.Focused() {
		p.c.Blur()
	}
	switch e.Action {
	case BarSeek:
		if p.snap.Peek().Duration > 0 {
			p.seek(time.Duration(e.Value))
		}
	case BarMute:
		p.mute()
	case BarVolume:
		p.volume(float64(e.Value))
	case BarPrevious:
		p.previous()
	case BarRewind:
		p.step(-1)
	case BarPlay:
		p.toggle()
	case BarForward:
		p.step(1)
	case BarNext:
		p.advance()
	case BarFullscreen:
		p.ToggleFullScreen()
	case BarDanmaku, BarEpisodes:
		if b.comments.Peek() || b.episodes.Peek() {
			b.frame.Set(e.Frame)
			b.view.Focus(BarNone)
			b.anchor.Focus(ui.FocusOptions{PreventScroll: true})
		}
	case BarSpeed, BarUpscale, BarTracks:
		if e.Action != BarUpscale || p.hasShaders() {
			b.trigger = e.Action
			b.frame.Set(e.Frame)
			b.press()
		}
	case BarBackFocus:
		b.back.Focus(ui.FocusOptions{FocusVisible: true})
	}
}
