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
	panelW = 720
	panelH = 104
)

// playerBottom is the room below the controls in a window of a height.
func playerBottom(h float32) float32 { return max(16, min(40, h/27)) }

// view is the player: the picture, and glass over it.
func (p *player) view() {
	ui.OnCleanup(func() {
		p.stopMedia()
		if p.rest != nil {
			p.rest()
		}
	})
	root := ui.Themed(ui.NewMemo(func() *ui.Theme {
		dark := *themeOf(true, p.shades.Get())
		dark.Background = s.Transparent
		return &dark
	}))
	root.Style(cover, s.TextColor(ink), s.Cursor(func() s.CursorShape {
		if p.bar.Get() {
			return s.CursorDefault
		}
		return s.CursorNone
	}), ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: enterTime}, ExitDuration: openTime}), s.Exit(s.Opacity(0.999)))
	root.OnPointerMove(func(_, _ float32) { p.wake() })
	root.Children(func() {
		p.stage()
		ui.Show(func() bool { return p.end.Get() != endNone }, p.after)
		ui.Show(func() bool { return p.err.Get() != nil }, p.trouble)
		p.chrome()
		p.danmakuOnlineView()
	})
	free := func(fn func()) func() {
		return func() {
			if p.err.Peek() == nil {
				fn()
			}
		}
	}
	ui.Shortcut(0, ui.KeySpace, free(p.toggle))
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

// source is the color of what was pressed.
func (p *player) source() tone {
	switch k := p.origin.(type) {
	case stillKey:
		return k.tone
	case cardKey:
		return k.tone
	case sceneKey:
		return toneOf(k.series)
	case heroKey:
		return toneOf(k.series)
	case coverKey:
		return toneOf(k.series)
	}
	return 0
}

// stage holds the picture. It grows from the card that was pressed, and goes
// back into it.
func (p *player) stage() {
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
		// A press plays or pauses, two in a row go full screen.
		ui.Box().Style(cover).OnPointer(func(e ui.PointerEvent) {
			if e.Kind != ui.PointerPress || e.Button != 0 {
				return
			}
			if e.Clicks == 2 {
				p.ToggleFullScreen()
			}
			p.toggle()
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
				ui.Column().PassThrough(true).Style(cover, center, s.Gap(14), fade).Children(func() {
					ui.Spinner().Style(s.Size(s.Px(34)), s.TextColor(white))
					ui.Text(func() string {
						if p.started.Get() {
							return "正在缓冲"
						}
						if at := p.snap.Get().Item.Start; at > 0 {
							return "从 " + clock(at) + " 继续播放"
						}
						return "正在打开"
					}).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(white))
				})
			})
		})
	})
}

func (p *player) names() (title, sub string) {
	b := p.bill.Get()
	if b == nil || b.series == nil {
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

func (p *player) chrome() {
	frame := p.c.TitleBar()
	ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Height(130), vanish(p.controls, 0),
		ui.GradientFill(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{{Color: s.RGBA(0, 0, 0, 0.6), At: 0}, {Color: s.RGBA(0, 0, 0, 0), At: 1}}}))
	ui.Row().DragWindow().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(64), s.Gap(12), s.PaddingRight(24),
		s.PaddingLeft(func() float32 { return max(24, frame.Get().ControlsLeft+14) }), vanish(p.controls, -10)).Children(func() {
		roundButton("返回", iconChevronLeft, 40, dressing{dress: glassy}, p.back)
		ui.Column().Style(s.TextColor(white), s.MinWidth(0)).Children(func() {
			ui.Text(func() string { t, _ := p.names(); return t }).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.FixedLineHeight(20), cut)
			ui.Text(func() string { _, t := p.names(); return t }).ContentTransition(ui.ContentTransition{Animation: ui.Animation{Duration: enterTime}}).Style(s.FontSize(12), s.FontWeight(s.Medium), s.FixedLineHeight(17), cut)
		})
	})
	show := func() bool { return p.controls() && p.err.Get() == nil && p.end.Get() == endNone }
	ui.Row().PassThrough(true).Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Justify(s.Center), s.Bottom(func() s.Length {
		return s.Px(playerBottom(p.c.Size().Get().Height))
	}), vanish(show, 16)).Children(func() {
		bar := ui.Column().Label("播放控制")
		bar.Material(glassFor(glass.Panel, false)).Style(s.Width(func() s.Length { return s.Px(min(panelW, p.c.Size().Get().Width-32)) }), s.Height(panelH), s.Radius(24), s.Padding(12, 20, 10, 20), s.Gap(6), s.TextColor(white)).Children(func() {
			ui.Row().Style(s.Height(44)).Children(func() {
				ui.Row().Style(s.Grow(1), s.Basis(0), s.Gap(4)).Children(func() {
					p.loudness()
					p.speedMenu()
				})
				ui.Row().Style(s.Gap(6)).Children(func() {
					iconButton("上一集", iconPrevious, 38, p.previous).Disabled(func() bool { return p.snap.Get().Index <= 0 })
					iconButton("后退", iconRewind, 38, func() { p.step(-1) })
					iconButton("播放或暂停", func() *mark {
						if v := p.snap.Get().State; v == playback.StatePlaying || v == playback.StateOpening {
							return iconPause
						}
						return iconPlay
					}, 48, p.toggle).Style(s.Pressed(s.Scale(0.92)))
					iconButton("前进", iconForward, 38, func() { p.step(1) })
					iconButton("下一集", iconNext, 38, p.advance).Disabled(func() bool { return !p.follows() })
				})
				ui.Row().Style(s.Width(250), s.Gap(4), s.Justify(s.End)).Children(func() {
					p.danmakuMenu()
					p.upscaleMenu()
					p.trackMenu()
					p.listMenu()
					iconButton("全屏", iconFullscreen, 38, p.ToggleFullScreen)
				})
			})
			p.timeline()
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
	iconButton("静音", func() *mark {
		if v := p.snap.Get(); v.Muted || v.Volume == 0 {
			return iconMuted
		}
		return iconVolume
	}, 38, p.mute)
	paintSlider(ui.SliderBase(level, 0, 100, ui.SliderOptions{Step: 1}), level, func() (float64, float64) { return 0, 100 }, white, track).
		Label("音量").Style(s.Width(84)).OnChange(func() { p.volume(level.Peek()) })
}

func (p *player) timeline() {
	at := ui.NewSignal(0.0)
	ui.Watch(func() float64 { return p.now().Seconds() }, func(v, _ float64) { at.Set(v) })
	all := func() float64 { return max(p.snap.Get().Duration.Seconds(), 0.001) }
	over := ui.NewSignal(-1.0) // where the pointer is, from 0 to 1
	stamp := func(fn func() string, align s.Alignment) {
		ui.Text(fn).Style(s.FontSize(13), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.Width(58), s.NoShrink(true), s.TextAlign(align))
	}
	ui.Row().Style(s.Gap(10)).Children(func() {
		stamp(func() string { return clock(p.now()) }, s.Start)
		ui.Box().Style(s.Grow(1), s.Height(24)).Children(func() {
			bar := ui.SliderBase(at, 0, all, ui.SliderOptions{LargeStep: 60}).Label("播放位置")
			paintSlider(bar, at, func() (float64, float64) { return 0, all() }, accent, track).Style(cover).
				OnChange(func() { p.seek(time.Duration(at.Peek() * float64(time.Second))) }).
				OnHover(func(in bool) {
					if !in {
						over.Set(-1)
					}
				}).OnPointerMove(func(x, _ float32) { over.Set(min(max(float64(x-knobW/2)/float64(max(bar.Bounds().W-knobW, 1)), 0), 1)) })
			ui.Show(func() bool { return over.Get() >= 0 && p.snap.Get().Duration > 0 }, func() {
				ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Top(-46), s.Width(150), s.Left(func() s.Length {
					return s.Px(float32(max(over.Get(), 0))*max(bar.Bounds().W-knobW, 1) + knobW/2 - 75)
				}), fade).Children(func() {
					ui.Row().Style(s.Justify(s.Center)).Children(func() {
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
						}).Style(s.Padding(5, 11), s.Radius(9), s.Background(s.RGBA(22, 22, 22, 0.88)), s.FontSize(12), s.FontWeight(s.Semibold), s.NoWrap(true))
					})
				})
			})
		})
		stamp(func() string { return "-" + clock(p.snap.Get().Duration-p.now()) }, s.End)
	})
}

func (p *player) menu(b ui.Element, width float32, fn func(shut func())) {
	open := ui.NewSignal(false)
	b.HasPopup(ui.PopupMenu).OnClick(func() { open.Set(!open.Peek()) })
	ui.Watch(open.Get, func(on, was bool) {
		if on != was {
			p.keep(on)
		}
	})
	floating(b, open, ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: 22, EdgeMargin: 12}, width, func() { fn(func() { open.Set(false) }) })
}

func (p *player) speedMenu() {
	b := iconButtonText("倍速", func() string { return number(math.Round(p.snap.Get().Speed*100)/100) + "×" })
	p.menu(b, 150, func(shut func()) {
		for _, v := range speeds {
			option(number(v)+"×", func() bool { return math.Abs(p.snap.Get().Speed-v) < 0.001 }, func() { p.speed(v); shut() }, nil)
		}
	})
}

func iconButtonText(label string, text func() string) ui.Element {
	return ui.ButtonBase().Label(label).Tooltip(label).Style(fadeColors, s.NoShrink(true), s.Height(38), s.MinWidth(38), s.Padding(0, 8), s.Radius(19), s.Hover(s.Background(wash)), s.Pressed(s.Background(washDown))).Children(func() {
		ui.Text(text).ContentTransition(digit).Style(s.FontSize(14), s.FontWeight(s.Semibold))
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

func (p *player) trackMenu() {
	p.menu(iconButton("字幕和音轨", iconSubtitles, 38, nil), 320, func(shut func()) {
		p.listTracks()
		ui.DynamicOn(func() int { v := p.tracks.Get(); return len(v.tracks)<<8 | len(v.files) }, func(int) {
			tracks := p.tracks.Peek().tracks
			off := func(k playback.TrackKind) bool {
				return !slices.ContainsFunc(p.tracks.Get().tracks, func(t playback.Track) bool { return t.Kind == k && t.Selected })
			}
			list := func(k playback.TrackKind) {
				for _, t := range tracks {
					if t.Kind != k {
						continue
					}
					name := trackName(t)
					if t.External {
						name += "（外挂）"
					}
					option(name, func() bool {
						return slices.ContainsFunc(p.tracks.Get().tracks, func(v playback.Track) bool { return v.Kind == k && v.ID == t.ID && v.Selected })
					}, func() { p.choose(k, t.ID) }, nil)
				}
			}
			heading("字幕")
			list(playback.TrackSubtitle)
			for _, sub := range p.tracks.Peek().files {
				if slices.ContainsFunc(tracks, func(t playback.Track) bool { return t.External && t.Title == sub.Title }) {
					continue
				}
				name := language(sub.Language)
				if name == "" {
					name = filepath.Base(sub.Path)
				}
				option(name+"（外挂）", func() bool { return false }, func() { p.addSubtitle(sub.Path, sub.Title, sub.Language) }, nil)
			}
			option("关闭", func() bool { return off(playback.TrackSubtitle) }, func() { p.choose(playback.TrackSubtitle, "") }, nil)
			ui.ButtonBase().OnClick(func() {
				if v := p.PickSubtitle(); v != "" {
					p.addSubtitle(v, filepath.Base(v), "")
				}
			}).Style(s.Height(36), s.Padding(0, 10), s.Gap(10), s.Radius(10), s.Justify(s.Start), s.NoShrink(true), fadeColors, s.Hover(s.Background(wash))).Children(func() {
				glyph(iconPlus, 16)
				ui.Text("添加字幕文件…").Style(s.FontWeight(s.Medium))
			})
			ui.Row().Style(s.Height(40), s.Padding(0, 10), s.Gap(8), s.NoShrink(true)).Children(func() {
				ui.Text("字幕延迟").Style(s.Grow(1), s.FontWeight(s.Medium))
				p.nudge("字幕提前", "−", -100*time.Millisecond)
				ui.Text(func() string { return fmt.Sprintf("%.1f 秒", p.delay.Get().Seconds()) }).ContentTransition(digit).Style(s.Width(56), s.TextAlign(s.Center), s.FontFeatures("tnum"))
				p.nudge("字幕延后", "+", 100*time.Millisecond)
			})
			if slices.ContainsFunc(tracks, func(t playback.Track) bool { return t.Kind == playback.TrackAudio }) {
				ui.Box().Style(s.Height(1), s.Margin(6, 10), s.NoShrink(true), s.Background(border))
				heading("音轨")
				list(playback.TrackAudio)
			}
		})
	})
}

func (p *player) nudge(label, sign string, by time.Duration) {
	ui.ButtonBase().Label(label).OnClick(func() {
		v := p.delay.Peek() + by
		p.delay.Set(v)
		p.do(func(ctx context.Context, pb *app.Playback) error { return pb.SetSubtitleDelay(ctx, v) })
	}).Style(s.Width(32), s.Height(28), s.Radius(7), s.Background(raised), s.FontWeight(s.Semibold), fadeColors, s.Hover(s.Background(raisedUp))).Children(func() { ui.Text(sign) })
}

func (p *player) choose(k playback.TrackKind, id playback.TrackID) {
	p.do(func(ctx context.Context, pb *app.Playback) error { return pb.SelectTrack(ctx, k, id) })
	p.listTracks()
}

func (p *player) addSubtitle(path, title, lang string) {
	p.do(func(ctx context.Context, pb *app.Playback) error { return pb.AddSubtitle(ctx, path, title, lang, true) })
	p.listTracks()
}

func (p *player) listMenu() {
	p.menu(iconButton("选集", iconList, 38, nil), 360, func(shut func()) {
		ui.DynamicOn(p.bill.Get, func(b *billing) {
			if b == nil || b.series == nil {
				heading("文件待确认")
				return
			}
			if len(b.ep.Assets) > 1 {
				heading("版本")
				for _, a := range b.ep.Assets {
					p.version(a, func() bool { return a.Path != "" && a.Path == p.snap.Get().Item.Path }, func() {
						shut()
						p.do(func(ctx context.Context, pb *app.Playback) error { return pb.SwitchVersion(ctx, a.Asset.ID) })
					})
				}
			}
			heading("选集")
			for _, e := range b.eps {
				name := episodeName(e.Episode)
				if e.Episode.Title != "" {
					name += "　" + e.Episode.Title
				}
				row := option(name, func() bool { return e.Episode.ID == b.ep.Episode.ID }, func() {
					shut()
					if e.Episode.ID != b.ep.Episode.ID {
						p.jump(e)
					}
				}, func() {
					if e.Watch.Watched {
						glyph(iconChecked, 16).Style(s.TextColor(muted))
					}
				})
				row.Disabled(local(e) == nil)
				if e.Episode.ID == b.ep.Episode.ID {
					p.c.Post(func() { row.ScrollIntoView(ui.ScrollIntoViewOptions{}) })
				}
			}
		})
	})
}

// after is what shows when an episode is over.
func (p *player) after() {
	ui.Box().Style(cover, s.Background(s.RGBA(6, 6, 6, 0.78)), fade)
	ui.DynamicOn(func() ending { return p.end.Get() }, func(e ending) {
		b := p.bill.Peek()
		if b == nil {
			b = &billing{}
		}
		done := "已看完"
		if b.ep != nil {
			done = episodeName(b.ep.Episode) + "已看完"
		}
		page := func(fn func()) {
			ui.Column().Style(cover, center, s.Gap(8), s.TextColor(white), s.Padding(80, 40), appear).Children(fn)
		}
		again := func() {
			p.end.Set(endNone)
			p.do(func(ctx context.Context, pb *app.Playback) error { return pb.Jump(ctx, max(0, pb.Snapshot().Index)) })
		}
		switch e {
		case endNext:
			p.upNext(b, done)
		case endMissing:
			page(func() {
				ui.Text(done).Style(s.FontSize(16), s.FontWeight(s.Semibold), s.TextColor(pale))
				ui.Text("缺少"+episodeName(b.next.Episode)).Style(s.FontSize(36), s.FontWeight(s.Bold), s.LineHeight(1.3))
				ui.Row().Style(s.Gap(12), s.MarginTop(20)).Children(func() {
					heroButton("返回番剧", iconChevronLeft, false, p.back)
					plainButton("重看", iconRefresh, again)
				})
			})
		case endDone:
			page(func() {
				title := done
				if b.series != nil && len(b.eps) > 1 {
					title = b.series.Title + "，已看完"
					ui.Text(fmt.Sprintf("全 %d 集", len(b.eps))).Style(s.FontSize(16), s.FontWeight(s.Semibold), s.TextColor(pale))
				}
				ui.Text(title).Style(s.FontSize(36), s.FontWeight(s.Bold), s.LineHeight(1.3), s.TextAlign(s.Center))
				ui.Row().Style(s.Gap(12), s.MarginTop(20)).Children(func() {
					heroButton("返回", iconChevronLeft, false, p.back)
					plainButton("重看", iconRefresh, again)
				})
				p.suggest(b)
			})
		}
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
	if len(cards) == 0 || p.c.Size().Peek().Height < 640 {
		return
	}
	ui.Text("接下来看").Style(s.FontSize(15), s.FontWeight(s.Semibold), s.MarginTop(36), s.MarginBottom(6))
	ui.Row().Style(s.Gap(16)).Children(func() {
		for _, c := range cards {
			ui.ButtonBase().Label(c.Series.Title).OnClick(func() { p.restart(app.PlayRequest{SeriesID: c.Series.ID}) }).Style(s.Width(132), s.Height(198), s.Radius(12), s.Overflow(s.Clip), raise, s.Hover(s.Y(-3), s.Shadow(lift))).Children(func() {
				p.art(toneOf(c.Series.ID), c.Series.CoverPath, 132, 198).Style(cover)
				ui.Text(c.Series.Title).Style(s.Position(s.Absolute), s.Left(12), s.Right(12), s.Bottom(12), s.FontSize(14), s.FontWeight(s.Semibold), s.LineHeight(1.4), s.MaxLines(2), s.TextAlign(s.Start), s.TextColor(white))
			})
		}
	})
}

func (p *player) upNext(b *billing, done string) {
	wide := p.c.Size().Peek().Width >= 1000
	w := float32(148)
	if !wide {
		w = 104
	}
	box := ui.Row().Style(cover, center, s.Gap(64), s.TextColor(white), s.Padding(80, 40), appear)
	if !wide {
		box.Style(s.Gap(32))
	}
	box.Children(func() {
		name, sub := "下一集", ""
		if n := b.next; n != nil && b.series != nil {
			name = episodeName(n.Episode)
			if n.Episode.Title != "" {
				name += "　" + n.Episode.Title
			}
			sub = b.series.Title
			if a := local(*n); a != nil && duration(*a) > 0 {
				sub += "，" + clock(duration(*a))
			}
		}
		ui.Show(func() bool { return p.left.Get() >= 0 }, func() {
			ui.Box().Style(s.Size(s.Px(w)), s.NoShrink(true)).Children(func() {
				total := float32(max(p.prefs.Peek().NextDelay, 1))
				k := ui.AnimateTo(func() float32 { return float32(max(p.left.Get()-1, 0)) / total }, ui.Animation{Duration: time.Second, Ease: ui.Linear})
				ui.Box().PassThrough(true).Style(cover, center, fade).Children(func() {
					live(ui.Box().Style(center, s.Size(s.Px(w)), s.Radius(w/2)), func() { k.Get() }, func(c *ui.Painter, r ui.Rect) {
						c.Border(r, track, 4, r.W/2)
						// The ring empties as the seconds go.
						if v := float64(k.Get()); v > 0 {
							var arc [][2]float32
							for i := range 65 {
								sin, cos := math.Sincos(2 * math.Pi * v * float64(i) / 64)
								arc = append(arc, [2]float32{r.X + r.W/2 + float32(sin)*(r.W/2-2), r.Y + r.H/2 - float32(cos)*(r.H/2-2)})
							}
							c.StrokePolyline(arc, 4, accent)
						}
					}).Children(func() {
						ui.Text(func() string { return fmt.Sprint(max(p.left.Get(), 0)) }).ContentTransition(digit).Style(s.FontSize(w*0.34), s.FontWeight(s.Bold), s.FontFeatures("tnum"))
					})
				})
			})
		})
		ui.Column().Style(s.Align(s.Start), s.Gap(10), s.MinWidth(0), s.MaxWidth(480)).Children(func() {
			ui.Text(func() string {
				if n := p.left.Get(); n >= 0 {
					return fmt.Sprintf("%s，%d 秒后播放", done, n)
				}
				return done
			}).Style(s.FontSize(16), s.FontWeight(s.Semibold), s.TextColor(pale))
			size := float32(48)
			if !wide {
				size = 30
			}
			ui.Text(name).Style(s.FontSize(size), s.FontWeight(s.Bold), s.LineHeight(1.25), s.MaxLines(2))
			ui.Text(sub).Style(s.FontSize(16), s.TextColor(pale))
			ui.Row().Style(s.Gap(14), s.MarginTop(22)).Children(func() {
				heroButton("立即播放", iconPlay, true, p.advance)
				plainButton("返回", nil, p.back).Style(s.Height(huge52.height()), s.Radius(huge52.height()/2), s.Padding(0, 24), s.FontSize(16))
			})
		})
	})
}

// trouble replaces the picture when a file does not open.
func (p *player) trouble() {
	ui.Box().Style(cover, s.Background(s.RGBA(6, 6, 6, 0.7)), fade)
	ui.Column().Style(cover, center, s.Gap(8), s.TextColor(white), s.Padding(80, 40), appear).Children(func() {
		glyph(duoAlert, 48).Style(s.TextColor(quiet), s.MarginBottom(8))
		ui.Text(func() string {
			if b := p.bill.Get(); b != nil && b.ep != nil {
				return episodeName(b.ep.Episode) + "无法播放"
			}
			return "无法播放"
		}).Style(s.FontSize(34), s.FontWeight(s.Bold), s.LineHeight(1.3))
		ui.Text(func() string {
			if err := p.err.Get(); err != nil {
				return failure(err)
			}
			return ""
		}).Style(s.FontSize(15), s.TextColor(pale))
		ui.Text(func() string {
			if at := p.snap.Get().Item.Start; at > 0 {
				return "已保存进度 " + clock(at) + ""
			}
			return ""
		}).Style(s.FontSize(15), s.TextColor(pale))
		ui.Text(func() string { return home(p.snap.Get().Item.Path) }).Selectable().Style(s.FontSize(13), s.TextColor(muted), s.MaxWidth(560), cut)
		ui.Row().Style(s.Gap(12), s.MarginTop(20)).Children(func() {
			heroButton("重试", iconRefresh, false, func() { p.restart(p.req) })
			ui.Show(p.follows, func() { plainButton("播放下一集", iconNext, p.advance) })
			plainButton("返回", nil, p.back)
		})
	})
}
