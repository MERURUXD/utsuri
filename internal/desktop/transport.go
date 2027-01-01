package desktop

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/playback"
)

// A Transport belongs to one player. The host may decline it, e.g. when
// running without the native library or in an offscreen window.
type TransportFactory func(func(BarEvent)) Transport

type Transport interface {
	Display(BarState)
	Popover(BarPopover) bool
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
	BarDismiss
	BarEpisode
	BarVersion
	BarShowDanmaku
	BarDanmakuArea
	BarDanmakuScale
	BarDanmakuOpacity
	BarDanmakuFixed
	BarDanmakuMerge
	BarDanmakuCandidate
	BarDanmakuSearch
	BarDanmakuRefresh
	BarDanmakuRestore
	BarDanmakuSettings
)

type BarEvent struct {
	Action     BarAction
	Generation playback.Generation
	Popover    uint64  // zero for controls on the bar itself
	Value      int64   // nanoseconds, percent, flag or row identifier
	Frame      ui.Rect // button in points from the top left of the bar
}

func (p *player) barAvailable() bool {
	return p.grown.Get() && !p.transportUnavailable() && !p.danmaku.picker.Get()
}

func (p *player) barState(active BarAction, next bool) BarState {
	v := p.snap.Get()
	volume := v.Volume
	if v.Muted {
		volume = 0
	}
	available := p.barAvailable()
	return BarState{
		Generation: v.Generation, Available: available, Visible: available && p.bar.Get(),
		Playing: p.playing(), Previous: v.Index > 0, Next: next,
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
	b.watch()
	ui.Watch(func() [3]time.Duration {
		v := p.snap.Get()
		return [3]time.Duration{p.now(), v.Duration, v.Position}
	}, func(v, _ [3]time.Duration) { b.view.SetTime(v[0], v[1], v[2]) })
	return true
}

func (b *barBinding) watch() {
	p := b.p
	// Playlist makes a copy. Its contents change with the item, never
	// with a position tick. The two popovers have their own inputs too.
	type itemKey struct {
		generation playback.Generation
		index      int
	}
	item := ui.NewMemo(func() itemKey {
		v := p.snap.Get()
		return itemKey{v.Generation, v.Index}
	})
	next := ui.NewMemo(func() bool {
		pb, i := p.open.Get(), item.Get().index
		return pb != nil && i >= 0 && i+1 < len(pb.Playlist())
	})
	content := ui.NewMemo(b.popoverContent)
	type update struct {
		BarState
		panel *BarPopover
	}
	ui.Watch(func() update {
		v := update{BarState: p.barState(b.active(), next.Get())}
		if opened := b.panel.Get(); opened.action != BarNone {
			if v.Visible && v.Generation == opened.generation {
				v.panel = content.Get()
			} else {
				v.Active = BarNone
			}
		}
		return v
	}, func(v, prev update) {
		if !v.Available || v.Generation != prev.Generation {
			b.request++
			b.setTracking(false)
		}
		if v.panel == nil {
			b.setPanel(BarNone)
		}
		// Display attaches the anchor and dismisses any previous popover
		// before its replacement can ask AppKit to show.
		if v.BarState != prev.BarState {
			b.view.Display(v.BarState)
		}
		if v.panel != nil && v.panel != prev.panel {
			b.showPopover(*v.panel)
		}
		if b.picker != 0 && !p.danmaku.picker.Peek() {
			if v.Visible && v.Generation == b.picker && v.Active == BarNone {
				b.view.Focus(BarDanmaku)
			}
			b.picker = 0
		}
	})
}

// The player owns playback and the idle timer. The binding lives for one
// view and coordinates focus between native controls and window overlays.
type barBinding struct {
	p                  *player
	view               Transport
	back, anchor, menu ui.Element
	frame              *ui.Signal[ui.Rect]
	open               *ui.Signal[bool]
	panel              *ui.Signal[barPanel]
	picker             playback.Generation
	choice             int64
	candidates         []barCandidate
	trigger            BarAction
	press              func()
	request            uint64
	tracking           bool
}

func (b *barBinding) active() BarAction {
	if b.open.Get() {
		return b.trigger
	}
	return b.panel.Get().action
}

func (b *barBinding) menus() {
	p := b.p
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
	b.panel = ui.NewSignal(barPanel{})
	b.anchor = target()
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
	// A key can reach the picture while AppKit transfers first responder
	// to the popover. Never seek, pause or exit full screen for that key.
	b.anchor.OnKey(func(k ui.KeyEvent) bool {
		target := b.panel.Peek().action
		if target == BarNone || k.Mods&^ui.Shift != 0 {
			return false
		}
		switch k.Key {
		case ui.KeyTab, ui.KeyEscape:
			if k.Key == ui.KeyTab && k.Mods == 0 {
				target++
			}
			b.setPanel(BarNone)
			b.view.Focus(target)
			return true
		case ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeySpace, ui.KeyEnter:
			return true
		}
		return false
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
	if e.Popover != 0 || e.Action >= BarDismiss {
		b.receivePopover(e)
		return
	}
	p.wake()
	if e.Action == BarTracking {
		b.setTracking(e.Value != 0)
	}
	if e.Action == BarActivity || b.open.Peek() {
		return
	}
	b.request++
	if e.Action != BarEpisodes && e.Action != BarDanmaku {
		b.setPanel(BarNone)
	}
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
		if b.panel.Peek().action == e.Action {
			b.setPanel(BarNone)
		} else {
			b.setPanel(e.Action)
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
