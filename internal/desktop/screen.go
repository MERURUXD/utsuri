package desktop

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/desktop/glass"
	"utsuri/internal/domain"
	"utsuri/internal/playback"
)

const (
	timelineH   = 24
	controlsGap = 12
	panelPad    = 12
	panelW      = 864                                       // room for the longest speed and upscaling labels
	panelH      = 2*panelPad + timelineH + controlsGap + 52 // also reserved by toasts
)

// Measure from the button row past the timeline and the top rim of the glass.
var aboveTimeline = ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: panelPad + timelineH + controlsGap + 16, EdgeMargin: 24}

// Keep the controls and the toasts above them on the same four-point grid.
func playerBottom(h float32) float32 { return max(20, min(40, 4*float32(math.Round(float64(h)/112)))) }

// view is the player: the picture, and glass over it.
func (p *player) view() {
	ui.OnCleanup(func() {
		p.stopMedia()
		if p.rest != nil {
			p.rest()
		}
	})
	// Only the container is transparent. The theme background is also
	// the default text color on inverse surfaces such as tooltips.
	root := ui.Themed(func() *ui.Theme { return themeOf(true, p.shades.Get()) })
	root.Style(cover, s.Background(s.Transparent), s.TextColor(ink), s.Cursor(func() s.CursorShape {
		if p.bar.Get() {
			return s.CursorDefault
		}
		return s.CursorNone
	}), ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: enterTime}, ExitDuration: openTime}), s.Exit(s.Opacity(0.999)))
	root.OnPointerMove(func(_, _ float32) {
		// A press can arrive with a move before the next frame. Let the
		// picture take it while the controls are still out of sight.
		if p.bar.Peek() {
			p.wake()
		} else if p.rest == nil {
			p.rest = p.c.After(0, p.wake)
		}
	})
	root.Children(func() {
		secondPress := ui.NewSignal(false)
		p.stage(root, secondPress)
		ui.Show(func() bool { return p.end.Get() != endNone }, p.after)
		ui.Show(func() bool { return p.err.Get() != nil }, p.trouble)
		p.chrome(secondPress.Get)
		p.danmakuOnlineView()
	})
	free := func(fn func()) func() {
		return func() {
			if p.err.Peek() == nil {
				fn()
			}
		}
	}
	ui.Shortcut(0, ui.KeySpace, p.toggle)
	ui.Shortcut(0, ui.KeyLeft, free(func() { p.step(-1) }))
	ui.Shortcut(0, ui.KeyRight, free(func() { p.step(1) }))
	ui.Shortcut(0, ui.KeyUp, func() { p.volume(p.snap.Peek().Volume + 5) })
	ui.Shortcut(0, ui.KeyDown, func() { p.volume(p.snap.Peek().Volume - 5) })
	ui.Shortcut(0, ui.KeyM, p.mute)
	ui.Shortcut(0, ui.KeyD, p.toggleDanmaku)
	ui.Shortcut(0, ui.KeyF, p.ToggleFullScreen)
	ui.Shortcut(0, ui.KeyN, p.advance)
	ui.Shortcut(0, ui.KeyP, p.previous)
	ui.Shortcut(0, ui.KeyEscape, func() {
		if p.full() {
			p.entered = false
			p.ToggleFullScreen()
			return
		}
		p.back()
	})
}

func (p *player) sourceSeries() domain.SeriesID {
	// Recommendations keep the original return target across series.
	if p.req.SeriesID != 0 {
		return p.req.SeriesID
	}
	switch k := p.origin.(type) {
	case cardKey:
		return k.series
	case sceneKey:
		return k.series
	case heroKey:
		return k.series
	case coverKey:
		return k.series
	case stillKey:
		return p.at.Get().series
	}
	return 0
}

// source is the color of what was pressed.
func (p *player) source() tone {
	if k, ok := p.origin.(stillKey); ok {
		return k.tone
	}
	return toneOf(p.sourceSeries())
}

// stage holds the picture. It grows from the card that was pressed, and goes
// back into it.
func (p *player) stage(root ui.Element, secondPress *ui.Signal[bool]) {
	light, dark, _ := p.source().color().Pair()
	from := light
	if ui.Untrack(func() bool { return p.c.Theme().Dark }) {
		from = dark
	}
	ui.Box().Style(cover, s.Background(dark.Mix(s.Hex("#000000"), 0.62)), s.Overflow(s.Clip), carry(p.origin, false)).Children(func() {
		// It grows in the color of the card and darkens as it lands.
		ui.Box().Style(cover, s.Background(from), s.Opacity(func() float32 {
			if p.grown.Get() {
				return 0
			}
			return 1
		}), ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: enterTime, Ease: arrive}}))
		ui.DynamicOn(p.open.Get, func(pb *app.Playback) {
			if pb == nil || p.video == nil {
				return
			}
			shown := ui.NewMemo(func() bool { return p.video.Ready() && p.video.Err() == nil && p.err.Get() == nil })
			ui.Watch(shown.Get, func(on, _ bool) { p.started.Set(on) })
			ui.Box().Style(cover, s.Background(s.Hex("#000000")), s.Opacity(func() float32 {
				if shown.Get() {
					return 1
				}
				return 0
			}), ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 320 * time.Millisecond}})).Children(func() {
				ui.Video(p.video).Fit(ui.FillBox).Style(cover, s.Width(s.Fill), s.Height(s.Fill))
			})
			ui.Watch(func() [2]int {
				v, k := p.c.Size().Get(), p.c.Scale().Get()
				return [2]int{int(math.Round(float64(v.Width * k))), int(math.Round(float64(v.Height * k)))}
			}, func(v, _ [2]int) {
				if v[0] > 0 && v[1] > 0 {
					p.screen.Resize(v[0], v[1])
				}
			})
		})
		p.drawDanmaku()
		// MyGo restarts the click count on a different target. Let a second
		// press through controls that woke or finished loading between clicks.
		var revealed bool
		root.ObserveInput(func(e ui.InputEvent) {
			if e.Kind == ui.InputPointerDown && e.Button == 0 {
				secondPress.Set(revealed && e.Clicks == 2)
				revealed = false
			}
		}).OnPressInside(func() { secondPress.Set(false) })

		// A press plays or pauses, two in a row go full screen.
		ui.Box().Style(cover).OnPointer(func(e ui.PointerEvent) {
			if e.Kind != ui.PointerPress || e.Button != 0 {
				return
			}
			revealed = e.Clicks == 1 && !p.showTransport()
			if e.Clicks == 2 {
				p.ToggleFullScreen()
			}
			p.togglePlayback(e.Clicks)
		})
		wait := func() bool {
			v := p.snap.Get()
			return p.err.Get() == nil && p.end.Get() == endNone && (!p.started.Get() || v.State == playback.StateOpening || v.Buffering)
		}
		ui.Show(wait, func() {
			// Short waits need no word.
			late := ui.NewSignal(false)
			stop := p.c.After(400*time.Millisecond, func() { late.Set(true) })
			ui.OnCleanup(stop)
			ui.Show(late.Get, func() {
				ui.Row().IgnoreInput(true).Style(cover, center, fade).Children(func() {
					ui.Row().Material(glassFor(glass.Panel, false)).Style(s.Height(48), s.Padding(0, 20), s.Gap(12), s.Radius(24)).Children(func() {
						ui.Spinner().Style(s.Size(s.Px(20)), s.TextColor(white))
						ui.Text(func() string {
							if p.started.Get() && p.snap.Get().State != playback.StateOpening {
								return "正在缓冲"
							}
							if at := p.snap.Get().Item.Start; at > 0 {
								return "从 " + clock(at) + " 继续播放"
							}
							return "正在打开"
						}).Style(s.FontSize(14), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.TextColor(white))
					})
				})
			})
		})
	})
}

func (p *player) names() (title, sub string) {
	b := p.bill.Get()
	if b == nil {
		// Keep the title of the card until the library identifies the file.
		// Flashing a release filename here also shifts the heading twice.
		if v, id := p.shelf.Get(), p.sourceSeries(); v != nil && id != 0 {
			for _, c := range v.cards {
				if c.Series.ID == id {
					return c.Series.Title, ""
				}
			}
		}
		if p.req.Path != "" {
			return filepath.Base(p.req.Path), ""
		}
		return "", ""
	}
	if b.series == nil {
		if v := p.snap.Get().Item.Path; v != "" {
			return filepath.Base(v), ""
		}
		return "", ""
	}
	sub = episodeName(b.ep.Episode)
	if b.ep.Episode.Title != "" {
		sub += "　" + b.ep.Episode.Title
	}
	return b.series.Title, sub
}

func vanish(show func() bool, y float32) s.Attr {
	return s.Of(s.Opacity(func() float32 {
		if show() {
			return 1
		}
		return 0
	}), s.Y(func() float32 {
		if show() {
			return 0
		}
		return y
	}), ui.Animate(&ui.Transition{Opacity: true, Pose: true, Animation: ui.Animation{Duration: enterTime, Ease: arrive}}))
}

// Titles on the picture and the end cards need contrast even on pure white.
func playerShade(angle float32) s.Attr {
	return ui.GradientFill(ui.LinearGradient{Angle: angle, Stops: []ui.GradientStop{
		{Color: s.RGBA(0, 0, 0, 0.84), At: 0},
		{Color: s.RGBA(0, 0, 0, 0.68), At: 0.40},
		{Color: s.RGBA(0, 0, 0, 0.20), At: 0.75},
		{Color: s.Transparent, At: 1},
	}})
}

func (p *player) statusVisible() bool { return p.err.Get() != nil || p.end.Get() != endNone }

func (p *player) transportUnavailable() bool {
	// The surface can still be showing the previous episode while opening.
	return p.statusVisible() || p.open.Get() == nil || p.snap.Get().State == playback.StateOpening
}

func (p *player) showTransport() bool { return p.controls() && !p.transportUnavailable() }

func (p *player) transport(label string, icon any, side float32, style dress, do func()) ui.Element {
	return roundButton(label, icon, side, dressing{dress: style}, do).TooltipPlacement(aboveTimeline)
}

func (p *player) chrome(secondPress func() bool) {
	frame := p.c.TitleBar()
	// Wake for keyboard navigation without taking Tab from focus traversal.
	ui.Watch(func() bool { return p.c.KeyDown(ui.KeyTab) }, func(down, _ bool) {
		if down && !p.leaving {
			p.wake()
		}
	})
	inset := func() float32 { return min(56, max(28, 4*float32(math.Round(float64(p.c.Size().Get().Width)/128)))) }
	// Opacity alone leaves buttons and their tooltips holding clicks, focus and Escape.
	ui.Row().DragWindow().IgnoreInput(func() bool { return !p.controls() || secondPress() }).Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(80), s.PaddingRight(inset), vanish(p.controls, -10)).Children(func() {
		ui.Row().Style(s.Gap(16), s.MinWidth(0), s.MaxWidth(s.Percent(68)), s.Height(s.Fill),
			s.PaddingLeft(func() float32 { return max(inset(), frame.Get().Left+16) })).Children(func() {
			// Shade only the title end. Comments crossing the open part of
			// the picture keep their color while the controls are visible.
			ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Width(s.Percent(192)), s.MinWidth(460), s.Height(160), playerShade(180)).
				Mask(ui.Mask{Image: ui.LinearGradient{Angle: 100, Stops: []ui.GradientStop{
					{Color: white, At: 0.46},
					{Color: white.Alpha(0.88), At: 0.54},
					{Color: white.Alpha(0.32), At: 0.68},
					{Color: white.Alpha(0.08), At: 0.80},
					{Color: s.Transparent, At: 0.92},
				}}})
			roundButton("返回", iconChevronLeft, 40, dressing{dress: glassy}, p.back)
			ui.Column().Style(s.MinWidth(0), s.Gap(4)).Children(func() {
				ui.Text(func() string { t, _ := p.names(); return t }).Role(ui.RoleHeading).TruncateMiddle().TooltipTruncated().
					Style(s.FontSize(18), s.FontWeight(s.Semibold), s.FixedLineHeight(24), s.TextColor(white), cut)
				sub := ui.NewMemo(func() string { _, t := p.names(); return t })
				ui.Show(func() bool { return sub.Get() != "" }, func() {
					ui.Text(sub).TooltipTruncated().ContentTransition(swap).
						Style(s.FontSize(13), s.FontWeight(s.Medium), s.FixedLineHeight(18), s.TextColor(pale), cut)
				})
			})
		})
	})

	side := func() s.Length { return s.Px(max(16, (p.c.Size().Get().Width-panelW)/2)) }
	// Idle controls remain available to screen readers. Before playback,
	// only Back is actionable and the timeline has no meaningful range.
	ui.Column().Label("播放控制").Material(glassFor(glass.Toolbar, false)).IgnoreInput(func() bool { return !p.showTransport() || secondPress() }).
		Disabled(p.transportUnavailable).DimDisabled(false).AccessHidden(p.transportUnavailable).Style(
		s.Position(s.Absolute), s.Left(side), s.Right(side),
		s.Bottom(func() s.Length { return s.Px(playerBottom(p.c.Size().Get().Height)) }),
		s.Padding(panelPad, 20), s.Radius(28),
		s.Gap(controlsGap), s.TextColor(white), vanish(p.showTransport, 16)).Children(func() {
		p.timeline()
		// Give the wings equal room so that changing speed or shader names
		// never moves Play away from the center of the picture.
		wing := s.Of(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(4))
		ui.Row().Style(s.Height(huge52.height())).Children(func() {
			ui.Row().Style(wing).Children(func() {
				p.loudness()
				p.speedMenu()
			})
			ui.Row().Style(s.Gap(8), s.NoShrink(true)).Children(func() {
				p.transport("上一集", iconPrevious, 40, ghost, p.previous).Disabled(func() bool {
					v := p.snap.Get()
					return v.State == playback.StateOpening || v.Index <= 0
				})
				p.transport("后退", iconRewind, large44.height(), ghost, func() { p.step(-1) })
				p.transport("播放或暂停", func() *mark {
					if v := p.snap.Get().State; v == playback.StatePlaying || v == playback.StateOpening {
						return iconPause
					}
					return iconPlay
				}, huge52.height(), hero, p.toggle)
				p.transport("前进", iconForward, large44.height(), ghost, func() { p.step(1) })
				p.transport("下一集", iconNext, 40, ghost, p.advance).Disabled(func() bool {
					return p.snap.Get().State == playback.StateOpening || !p.follows()
				})
			})
			ui.Row().Style(wing, s.Justify(s.End)).Children(func() {
				p.danmakuMenu()
				p.upscaleMenu()
				p.trackMenu()
				p.listMenu()
				p.transport("全屏", iconFullscreen, large44.height(), ghost, p.ToggleFullScreen)
			})
		})
	})
}

func (p *player) loudness() {
	level := ui.NewSignal(100.0)
	ui.Watch(func() float64 {
		if v := p.snap.Get(); !v.Muted {
			return v.Volume
		}
		return 0
	}, func(v, _ float64) { level.Set(v) })
	p.transport("静音", func() *mark {
		if v := p.snap.Get(); v.Muted || v.Volume == 0 {
			return iconMuted
		}
		return iconVolume
	}, large44.height(), ghost, p.mute)
	paintSlider(ui.SliderBase(level, 0, 100, ui.SliderOptions{Step: 1}), level, func() (float64, float64) { return 0, 100 }, white, track).
		Label("音量").Tooltip(func() string { return fmt.Sprintf("%.0f%%", level.Get()) }).TooltipPlacement(aboveTimeline).
		Style(s.Width(112), s.MarginRight(12)).OnChange(func() { p.volume(level.Peek()) })
}

func (p *player) timeline() {
	at := ui.NewSignal(0.0)
	ui.Watch(func() float64 { return p.now().Seconds() }, func(v, _ float64) { at.Set(v) })
	all := func() float64 { return max(p.snap.Get().Duration.Seconds(), 0.001) }
	over := ui.NewSignal(-1.0) // where the pointer is, from 0 to 1
	stamp := func(fn func() string, align s.Alignment) {
		ui.Text(fn).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.NoWrap(true),
			s.MinWidth(func() s.Length {
				if p.snap.Get().Duration >= time.Hour {
					return s.Px(80)
				}
				return s.Px(52)
			}), s.NoShrink(true), s.TextAlign(align))
	}
	ui.Row().Style(s.Gap(12)).Children(func() {
		stamp(func() string { return clock(p.now()) }, s.Start)
		ui.Box().Style(s.Grow(1), s.Height(timelineH)).Children(func() {
			bar := ui.SliderBase(at, 0, all, ui.SliderOptions{LargeStep: 60}).Label("播放位置").
				Disabled(func() bool { return p.snap.Get().Duration <= 0 })
			paintSlider(bar, at, func() (float64, float64) { return 0, all() }, accent, track).Style(cover).
				OnChange(func() { p.seek(time.Duration(at.Peek() * float64(time.Second))) }).
				OnHover(func(in bool) {
					if !in {
						over.Set(-1)
					}
				}).OnPointerMove(func(x, _ float32) { over.Set(min(max(float64(x-knobW/2)/float64(max(bar.Bounds().W-knobW, 1)), 0), 1)) })
			size := bar.Size()
			// The pointer crosses the timeline on the way to every menu.
			ui.Show(func() bool {
				return over.Get() >= 0 && p.hold.Get() == 0 && p.showTransport() && p.snap.Get().Duration > 0
			}, func() {
				// Anchor to the hovered instant, letting MyGo keep the full
				// timestamp in the window, even at either end after a resize.
				anchor := ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Top(0), s.Size(s.Px(1)), s.Left(func() s.Length {
					return s.Px(float32(max(over.Get(), 0))*max(size.Get().Width-knobW, 1) + knobW/2)
				}))
				ui.AttachTo(anchor, ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: panelPad + 8, EdgeMargin: 16}, func(panel ui.Element) {
					panel.IgnoreInput(true).Style(fade, s.Padding(8, 16), s.Radius(16), s.Background(surface), s.TextColor(ink), s.Shadow(rest))
					ui.Text(func() string {
						to := time.Duration(max(over.Get(), 0) * all() * float64(time.Second))
						text := clock(to)
						switch by := to - p.snap.Get().Position; {
						case by > time.Second:
							text += "　往后 " + clock(by)
						case by < -time.Second:
							text += "　往前 " + clock(-by)
						}
						return text
					}).Style(s.FontSize(13), s.FixedLineHeight(16), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.NoWrap(true))
				})
			})
		})
		stamp(func() string {
			total := p.snap.Get().Duration
			if total <= 0 {
				return "–:––"
			}
			return "-" + clock(total-p.now())
		}, s.End)
	})
}

func menuIcon(label string, icon *mark) ui.Element {
	return iconButton(label, icon, large44.height(), nil)
}

// Speed and upscaling each offer one set of choices. Other panels
// keep separate Tab stops for their groups and settings.
func (p *player) menu(b ui.Element, width float32, fn func(shut func())) {
	p.menuPanel(b, width, func(shut func()) {
		playerMenuGroup().Children(func() { fn(shut) })
	})
}

func (p *player) menuPanel(b ui.Element, width float32, fn func(shut func())) {
	open := ui.NewSignal(false)
	shut := func() { open.Set(false) }
	b.HasPopup(ui.PopupMenu).TooltipPlacement(aboveTimeline).Style(s.When(open.Get, s.Background(picked))).OnClick(func() { open.Set(!open.Peek()) })
	// A long label's tooltip is a layer of its own. Close the menu in
	// one Escape whether focus is on its button or inside the panel.
	b.OnKey(func(k ui.KeyEvent) bool {
		if k.Key != ui.KeyEscape || k.Mods != 0 || !open.Peek() {
			return false
		}
		shut()
		return true
	})
	// Tab can continue past a non-modal popover. Once it does, the next
	// control and its tooltip should have the space to themselves.
	b.OnFocusLeave(func() {
		if p.c.KeyDown(ui.KeyTab) {
			shut()
		}
	})
	ui.Watch(open.Get, func(on, was bool) {
		if on != was {
			p.keep(on)
		}
	})
	floating(b, open, aboveTimeline, width, func() {
		g := p.snap.Peek().Generation
		ui.Watch(func() bool { return p.statusVisible() || p.snap.Get().Generation != g }, func(close, _ bool) {
			if close {
				shut()
			}
		})
		panel := ui.Column().Style(s.NoShrink(true), s.Gap(2)).OnShortcut(0, ui.KeyEscape, shut)
		// Widgets and focus groups take arrows first. An empty menu, its
		// anchor or a lone action must not pass them on to playback.
		for _, key := range []ui.Key{ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown} {
			panel.OverlayShortcut(0, key, func() {})
		}
		panel.Children(func() { fn(shut) })
	})
}

func (p *player) speedMenu() {
	b := iconButtonText("倍速", func() string { return number(math.Round(p.snap.Get().Speed*100)/100) + "×" })
	p.menu(b, 152, func(shut func()) {
		for _, v := range speeds {
			option(number(v)+"×", func() bool { return math.Abs(p.snap.Get().Speed-v) < 0.001 }, func() { p.speed(v); shut() }, nil)
		}
	})
}

func iconButtonText(label string, text func() string) ui.Element {
	return ui.ButtonBase().Label(label).Tooltip(label).Style(fadeColors, s.NoShrink(true), s.Height(40), s.MinWidth(48), s.Padding(0, 12), s.Radius(20),
		s.Disabled(s.Opacity(0.45)), s.Hover(s.Background(wash)), s.Pressed(s.Background(washDown))).Children(func() {
		ui.Text(text).ContentTransition(digit).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.NoWrap(true))
	})
}

func trackName(t playback.Track) string {
	name := language(t.Language)
	switch {
	case name == "" && t.Title != "":
		name = t.Title
	case name == "":
		name = "未知语言"
	case t.Title != "" && t.Title != t.Language:
		name += "，" + t.Title
	}
	return name
}

// Playback menus use a common hit area and leave the full label available
// to the keyboard and screen readers when a long title has to be cut.
func playerRow(label string, do func()) ui.Element {
	return ui.ButtonBase().Label(label).TooltipTruncated().OnClick(do).Style(
		s.Width(s.Fill), s.NoShrink(true), s.MinHeight(40), s.Padding(8, 12), s.Gap(12), s.Radius(8), s.Justify(s.Start),
		fadeColors, s.Hover(s.Background(wash)), s.Pressed(s.Background(washDown)), s.Checked(s.Background(picked)),
	)
}

func playerDivider() {
	ui.Box().Style(s.Height(1), s.Margin(8, 12), s.NoShrink(true), s.Background(hairline))
}

func trackChoice(name string, external bool, on func() bool, do func()) {
	if external {
		name += "（外挂）"
	}
	row := playerRow(name, do).Role(ui.RoleRadio)
	if on != nil {
		row.Checked(on)
	}
	row.Children(func() {
		label := ui.Text(name).Style(body, s.Grow(1), s.MinWidth(0), s.TextAlign(s.Start), cut)
		if external {
			label.TruncateMiddle()
		}
		if on != nil {
			ui.Show(on, func() { glyph(iconChecked, 18).Style(s.TextColor(accent)) })
		}
	})
}

// Selection has its own binding. Keep focus when only the check mark moves,
// but rebuild the actions when even a same-named sidecar changes path.
func sameTrackChoices(a, b *streams) bool {
	return slices.Equal(a.files, b.files) && slices.EqualFunc(a.tracks, b.tracks, func(x, y playback.Track) bool {
		x.Selected, y.Selected = false, false
		return x == y
	})
}

func (p *player) trackMenu() {
	b := menuIcon("字幕和音轨", iconSubtitles).Disabled(func() bool { return p.snap.Get().State == playback.StateOpening })
	p.menuPanel(b, 376, func(shut func()) {
		g := p.snap.Peek().Generation
		p.listTracks(g)
		ui.DynamicOnFunc(p.tracks.Get, func(v *streams) {
			tracks := v.tracks
			off := func(k playback.TrackKind) bool {
				return !slices.ContainsFunc(p.tracks.Get().tracks, func(t playback.Track) bool { return t.Kind == k && t.Selected })
			}
			list := func(k playback.TrackKind) {
				for _, t := range tracks {
					if t.Kind != k {
						continue
					}
					trackChoice(trackName(t), t.External, func() bool {
						return slices.ContainsFunc(p.tracks.Get().tracks, func(v playback.Track) bool { return v.Kind == k && v.ID == t.ID && v.Selected })
					}, func() { p.choose(g, k, t.ID) })
				}
			}
			heading("字幕")
			playerChoices("字幕", func() {
				list(playback.TrackSubtitle)
				for _, sub := range v.files {
					if slices.ContainsFunc(tracks, func(t playback.Track) bool { return t.External && t.Title == sub.Title }) {
						continue
					}
					name := language(sub.Language)
					if name == "" {
						name = filepath.Base(sub.Path)
					}
					trackChoice(name, true, nil, func() { p.addSubtitle(g, sub.Path, sub.Title, sub.Language) })
				}
				trackChoice("关闭", false, func() bool { return off(playback.TrackSubtitle) }, func() { p.choose(g, playback.TrackSubtitle, "") })
			})
			menuAction("添加字幕文件…", iconPlus, func() {
				if path := p.PickSubtitle(); path != "" && p.current(g) {
					p.addSubtitle(g, path, filepath.Base(path), "")
				}
			})
			ui.Row().FocusGroup(ui.Horizontal|ui.Vertical).Style(s.Height(44), s.Padding(0, 12), s.Gap(4), s.NoShrink(true)).Children(func() {
				ui.Text("字幕延迟").Style(body, s.Grow(1))
				p.nudge(g, "字幕提前", "−", -100*time.Millisecond)
				ui.Text(func() string { return fmt.Sprintf("%.1f 秒", p.delay.Get().Seconds()) }).ContentTransition(digit).Style(s.MinWidth(72), s.NoWrap(true), s.TextAlign(s.Center), s.FontFeatures("tnum"))
				p.nudge(g, "字幕延后", "+", 100*time.Millisecond)
			})
			if slices.ContainsFunc(tracks, func(t playback.Track) bool { return t.Kind == playback.TrackAudio }) {
				playerDivider()
				heading("音轨")
				playerChoices("音轨", func() { list(playback.TrackAudio) })
			}
		}, sameTrackChoices)
	})
}

func (p *player) nudge(g playback.Generation, label, sign string, by time.Duration) {
	ui.ButtonBase().Label(label).Tooltip(label).OnClick(func() {
		v := p.delay.Peek() + by
		p.delay.Set(v)
		p.doFor(g, func(ctx context.Context, pb *app.Playback) error { return pb.SetSubtitleDelay(ctx, v) })
	}).Style(s.Size(s.Px(small32.height())), s.Radius(small32.height()/2), s.Background(picked), s.FontSize(16), s.FontWeight(s.Semibold),
		fadeColors, s.Hover(s.Background(raisedUp)), s.Pressed(s.Background(washDown))).Children(func() { ui.Text(sign) })
}

func (p *player) choose(g playback.Generation, k playback.TrackKind, id playback.TrackID) {
	p.doFor(g, func(ctx context.Context, pb *app.Playback) error { return pb.SelectTrack(ctx, k, id) })
	p.listTracks(g)
}

func (p *player) addSubtitle(g playback.Generation, path, title, lang string) {
	p.doFor(g, func(ctx context.Context, pb *app.Playback) error { return pb.AddSubtitle(ctx, path, title, lang, true) })
	p.listTracks(g)
}

// Arrows move focus within a group. Only Enter or Space activates a row.
func playerMenuGroup() ui.Element {
	return ui.Column().FocusGroup(ui.Horizontal|ui.Vertical).Style(s.Gap(2), s.NoShrink(true))
}

func playerChoices(label string, rows func()) {
	playerMenuGroup().Role(ui.RoleRadioGroup).Label(label).Children(rows)
}

func (p *player) listMenu() {
	p.menuPanel(menuIcon("选集", iconList), 400, func(shut func()) {
		g := p.snap.Peek().Generation
		ui.DynamicOn(p.bill.Get, func(b *billing) {
			if b == nil || b.series == nil {
				heading("文件待确认")
				return
			}
			if len(b.ep.Assets) > 1 {
				heading("版本")
				playerChoices("版本", func() {
					for _, a := range b.ep.Assets {
						p.version(a, func() bool { return a.Path != "" && a.Path == p.snap.Get().Item.Path }, func() {
							shut()
							p.doFor(g, func(ctx context.Context, pb *app.Playback) error { return pb.SwitchVersion(ctx, a.Asset.ID) })
						})
					}
				})
				playerDivider()
			}
			heading("选集")
			playerChoices("剧集", func() {
				var entry ui.Element
				for _, e := range b.eps {
					current := e.Episode.ID == b.ep.Episode.ID
					index, title := episodeName(e.Episode), e.Episode.Title
					name := index
					if title != "" {
						name += "　" + title
					}
					available := local(e) != nil
					row := playerRow(name, func() {
						shut()
						if !current {
							p.jump(e)
						}
					}).Role(ui.RoleRadio).Checked(current).Disabled(!available)
					row.Children(func() {
						color := muted
						if title == "" {
							color = ink
						}
						if current {
							color = accent
						}
						ui.Text(index).Style(s.MinWidth(60), s.NoShrink(true), s.FontFeatures("tnum"), s.FontWeight(s.Semibold), s.TextColor(color))
						ui.Text(title).Style(body, cut, s.Grow(1), s.MinWidth(0), s.TextAlign(s.Start))
						if current {
							glyph(iconPlay, 16).Style(s.TextColor(accent))
						}
						if e.Watch.Watched {
							glyph(iconChecked, 16).Style(s.TextColor(muted))
						}
					})
					if available && (current || !entry.Valid()) {
						entry = row
					}
				}
				entry.AutoFocus()
			})
		})
	})
}

// Playback status sits directly on the dimmed last frame. Reserve the
// title bar above it, even for the longest titles in the smallest window.
func playerMessage(content func()) {
	ui.Column().Style(cover, center, s.Gap(8), s.TextColor(white), s.Padding(80, 48), appear).Children(content)
}

func playerActions(content func()) {
	ui.Row().Style(s.Gap(12), s.MarginTop(20), s.NoShrink(true)).Children(content)
}

// after is what shows when an episode is over.
func (p *player) after() {
	ui.Box().Style(cover, s.Background(ground.Alpha(0.84)), fade)
	ui.Dynamic(func() {
		e, b := p.end.Get(), p.bill.Get()
		if b == nil {
			b = &billing{}
		}
		done := "已看完"
		if b.ep != nil {
			done = episodeName(b.ep.Episode) + "已看完"
		}
		if e == endNext {
			p.upNext(b, done)
			return
		}
		if e != endMissing && e != endDone {
			return
		}
		status, title, back := "", done, "返回"
		if e == endMissing {
			status, title, back = done, "缺少"+episodeName(b.next.Episode), "返回番剧"
		} else if b.series != nil && len(b.eps) > 1 {
			status = fmt.Sprintf("全 %d 集", len(b.eps))
			title = b.series.Title + "，已看完"
		}
		playerMessage(func() {
			if status != "" {
				ui.Text(status).Style(strong, s.TextColor(pale), s.FontFeatures("tnum"))
			}
			ui.Text(title).Role(ui.RoleHeading).TruncateMiddle().TooltipTruncated().Style(
				s.FontSize(36), s.FontWeight(s.Bold), s.LineHeight(1.3), s.TextAlign(s.Center), s.MaxWidth(720), s.MaxLines(2), s.Balance(true))
			playerActions(func() {
				heroButton(back, iconChevronLeft, false, p.back)
				button("重看", dressing{dress: secondary, size: large44, icon: iconRefresh}, func() {
					p.playIndex(p.snap.Peek().Index)
				})
			})
			if e == endDone {
				ui.Show(func() bool { return p.c.Size().Get().Height >= 640 }, func() { p.suggest(b) })
			}
		})
	})
}

func (p *player) suggest(b *billing) {
	v := p.shelf.Peek()
	if v == nil {
		return
	}
	var cards []domain.SeriesCard
	for _, c := range v.added {
		if c.Watched == 0 && c.LastWatchedAt == nil && c.Playable > 0 && (b.series == nil || c.Series.ID != b.series.ID) && len(cards) < 5 {
			cards = append(cards, c)
		}
	}
	if len(cards) == 0 {
		return
	}
	ui.Text("接下来看").Role(ui.RoleHeading).Style(h3, s.MarginTop(32), s.MarginBottom(4))
	ui.Row().Style(s.Gap(16), s.NoShrink(true)).Children(func() {
		for _, c := range cards {
			ui.ButtonBase().Label(c.Series.Title).TooltipTruncated().OnClick(func() { p.restart(app.PlayRequest{SeriesID: c.Series.ID}) }).
				Style(s.Width(128), s.Height(192), s.Radius(12), s.Overflow(s.Clip), raise, s.Hover(s.Y(-3), s.Shadow(lift))).Children(func() {
				p.art(toneOf(c.Series.ID), c.Series.CoverPath, 128, 192).Style(cover)
				if c.Series.CoverPath != "" {
					ui.Box().Style(s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0), s.Height(112), playerShade(0))
				}
				ui.Text(c.Series.Title).Style(strong, s.Position(s.Absolute), s.Left(12), s.Right(12), s.Bottom(12),
					s.MaxLines(2), s.Balance(true), s.TextAlign(s.Start), s.TextColor(white))
			})
		}
	})
}

func (p *player) upNext(b *billing, done string) {
	name, series, length := "下一集", "", ""
	if n := b.next; n != nil && b.series != nil {
		name = episodeName(n.Episode)
		if n.Episode.Title != "" {
			name += "　" + n.Episode.Title
		}
		series = b.series.Title
		if b.nextDuration > 0 {
			length = clock(b.nextDuration)
		}
	}
	ui.Row().Style(cover, center, s.Gap(40), s.TextColor(white), s.Padding(80, 48), appear).Children(func() {
		ui.Show(func() bool { return p.left.Get() >= 0 }, p.countdownRing)
		ui.Column().Style(s.Align(s.Start), s.Gap(12), s.MinWidth(0), s.MaxWidth(688)).Children(func() {
			ui.Text(func() string {
				if n := p.left.Get(); n >= 0 {
					return fmt.Sprintf("%s，%d 秒后播放", done, n)
				}
				return done
			}).Style(strong, s.TextColor(pale), s.FontFeatures("tnum"))
			ui.Text(name).Role(ui.RoleHeading).TooltipTruncated().Style(s.FontSize(func() float32 {
				if p.c.Size().Get().Width < 1000 {
					return 32
				}
				return 40
			}), s.FontWeight(s.Bold), s.LineHeight(1.3), s.MaxLines(2), s.Balance(true), s.MaxWidth(s.Fill))
			if series != "" {
				ui.Row().Style(s.Gap(16), s.MaxWidth(s.Fill), s.TextColor(pale), s.FontSize(16)).Children(func() {
					ui.Text(series).TooltipTruncated().Style(s.MinWidth(0), cut)
					if length != "" {
						ui.Text(length).Style(s.NoShrink(true), s.FontFeatures("tnum"))
					}
				})
			}
			playerActions(func() {
				heroButton("立即播放", iconPlay, true, p.advance)
				button("返回", dressing{dress: secondary, size: huge52}, p.back)
			})
		})
	})
}

func (p *player) countdownRing() {
	const side = 112
	total := float32(max(p.prefs.Peek().NextDelay, 1))
	k := ui.AnimateTo(func() float32 { return float32(max(p.left.Get()-1, 0)) / total }, ui.Animation{Duration: time.Second, Ease: ui.Linear})
	// The sentence beside it already announces the remaining time.
	ring := ui.Box().AccessHidden(true).Style(center, s.Size(s.Px(side)), s.NoShrink(true), fade)
	live(ring, func() { k.Get() }, func(c *ui.Painter, r ui.Rect) {
		c.Border(r, track, 4, r.W/2)
		if v := float64(k.Peek()); v > 0 {
			var arc [65][2]float32
			for i := range arc {
				sin, cos := math.Sincos(2 * math.Pi * v * float64(i) / 64)
				arc[i] = [2]float32{r.X + r.W/2 + float32(sin)*(r.W/2-2), r.Y + r.H/2 - float32(cos)*(r.H/2-2)}
			}
			c.StrokePolyline(arc[:], 4, accent)
		}
	}).Children(func() {
		ui.Text(func() string { return fmt.Sprint(max(p.left.Get(), 0)) }).ContentTransition(digit).
			Style(s.FontSize(40), s.FontWeight(s.Semibold), s.FontFeatures("tnum"))
	})
}

// trouble replaces the picture when a file does not open.
func (p *player) trouble() {
	ui.Box().Style(cover, s.Background(ground.Alpha(0.88)), fade)
	playerMessage(func() {
		glyph(duoAlert, 48).Style(s.TextColor(danger), s.MarginBottom(8))
		ui.Text(func() string {
			if b := p.bill.Get(); b != nil && b.ep != nil {
				return episodeName(b.ep.Episode) + "无法播放"
			}
			return "无法播放"
		}).Role(ui.RoleHeading).Style(s.FontSize(32), s.FontWeight(s.Bold), s.LineHeight(1.25))
		ui.Text(func() string {
			if err := p.err.Get(); err != nil {
				return failure(err)
			}
			return ""
		}).Role(ui.RoleAlert).Style(s.FontSize(16), s.FixedLineHeight(24), s.TextColor(pale))
		ui.Show(func() bool { return p.snap.Get().Item.Start > 0 }, func() {
			ui.Text(func() string { return "已保存进度 " + clock(p.snap.Get().Item.Start) }).
				Style(body, s.FontFeatures("tnum"), s.TextColor(pale))
		})
		ui.Text(func() string { return home(p.snap.Get().Item.Path) }).Selectable().TruncateMiddle().TooltipTruncated().
			Style(s.FontSize(13), s.TextColor(muted), s.MaxWidth(560), cut)
		playerActions(func() {
			heroButton("重试", iconRefresh, false, p.retry)
			ui.Show(p.follows, func() {
				button("播放下一集", dressing{dress: secondary, size: large44, icon: iconNext}, p.advance)
			})
			button("返回", dressing{dress: ghost, size: large44}, p.back)
		})
	})
}
