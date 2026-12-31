package desktop

import (
	"fmt"
	"slices"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/desktop/glass"
)

var duoSearch = duotone("search")

// exploreSizes are the sizes of the page.
type exploreSizes struct {
	top, strip, x      float32
	name, line, year   float32
	tags, chip, inset  float32 // room above the tags, their letters and the room beside those
	above              float32 // the covers
	least, gapX, tileH float32 // of a cover, and what is below it
	vacant             float32 // room above an empty page
	menuW, menuH       float32
}

var (
	wideExplore  = exploreSizes{top: pageTop, strip: 84, x: 20, name: 34, line: 42, year: 14, tags: 14, chip: 14, inset: 9, above: 16, least: 140, gapX: 20, vacant: 132, menuW: 148, menuH: 336}
	smallExplore = exploreSizes{top: pageTop - 6, strip: 64, x: 14, name: 24, line: 30, year: 12, tags: 10, chip: 13, inset: 8, above: 12, least: 110, gapX: 16, vacant: 60, menuW: 128, menuH: 264}
)

const bleed = 12 // around the covers, for what grows past them

func (p *explorePage) sizes() exploreSizes {
	if p.room() < smallRoom {
		return smallExplore
	}
	return wideExplore
}

// wallGrid is how the series stand.
type wallGrid struct {
	bare       bool // cards of text, for want of any cover
	cols       int
	h          float32
	gapX, gapY float32
}

func (p *explorePage) grid() wallGrid {
	if p.bare() {
		return wallGrid{true, fits(p.room(), cardMin, cardGap), 76, cardGap, cardGap}
	}
	g := p.sizes()
	n := fits(p.room(), g.least, g.gapX)
	return wallGrid{false, n, (p.room()-g.gapX*float32(n-1))/float32(n)*1.5 + tileText, g.gapX, 18}
}

// bare says that nothing on show has a cover. They would be a wall of the same
// icon.
func (p *explorePage) bare() bool {
	items := p.items.Get()
	return len(items) > 0 && !slices.ContainsFunc(items, func(v show) bool { return !p.coverOf(v).missing })
}

func (p *explorePage) page() {
	c := ui.Current()
	p.tint = p.followTint()
	ui.Box().PassThrough(true).AccessHidden(true).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(func() s.Length { return s.Px(c.Size().Get().Height * 0.52) }),
		s.Background(p.tint.color.Get), blend).Children(func() {
		ui.Box().Style(cover, ui.GradientFill(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{{Color: groundUp, At: 0}, {Color: ground, At: 1}}}))
	})
	enters := !p.entered
	ui.DynamicOn(p.sizes, func(g exploreSizes) {
		in := func(delay time.Duration) s.Attr {
			if enters {
				return arriving(0, 8, delay)
			}
			return s.Of()
		}
		ui.Column().Style(cover, s.PaddingLeft(p.left), s.X(p.drift), s.PaddingTop(g.top)).Children(func() {
			p.strip(g, in)
			p.choices(g, in(4*cellStep))
			p.wall(g)
		})
		enters = false
	})
}

type tintOf struct{ color *ui.Signal[s.Color] }

// followTint takes the color behind the page from the first cover.
func (p *explorePage) followTint() *tintOf {
	type source struct {
		calendarCover
		tone tone
		none bool
	}
	out := &tintOf{ui.NewSignal(raised)}
	look := ui.NewSignal(coverLook{})
	turn := 0
	ui.Watch(func() source {
		if items := p.items.Get(); len(items) > 0 && p.phase() == phaseShown {
			return source{p.coverOf(items[0]), items[0].tone(), false}
		}
		return source{none: true}
	}, func(v, _ source) {
		turn++
		mine := turn
		look.Set(coverLook{}) // so that the same cover counts again after none
		switch {
		case v.none:
			out.color.Set(raised)
		case v.missing:
			out.color.Set(v.tone.color())
		case v.file != "":
			p.resolveCoverLook(v.file, v.tone, look, func() bool { return mine == turn })
		}
	})
	ui.Watch(look.Get, func(v, _ coverLook) {
		if v != (coverLook{}) {
			sat := min(max(v.sat*0.5, 0.07), 0.40)
			out.color.Set(s.LightDark(hsl(v.hue, sat, 0.89), hsl(v.hue, sat, 0.23)))
		}
	})
	return out
}

func (p *explorePage) searching() bool { return p.asked.Get() != "" }

// strip offers the seasons, the newest first, and the years before them.
func (p *explorePage) strip(g exploreSizes, in func(time.Duration) s.Attr) {
	cell := func() float32 { return p.room() / (seasonsShown + 1) }
	width := s.Width(func() s.Length { return s.Px(cell()) })
	place := func() float32 {
		a, b := p.first.Get(), p.season.Get()
		return float32((a.year-b.year)*4 + a.part - b.part)
	}
	at := ui.AnimateTo(place, slide)
	pick := func(q quarter) {
		p.seek("")
		p.season.Set(q)
	}
	ui.Row().Style(s.Height(g.strip), s.NoShrink(true)).Children(func() {
		mark := ui.Box().PassThrough(true).AccessHidden(true).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), width, s.Height(g.strip), s.X(func() float32 { return at.Get() * cell() }), in(cellStep))
		mark.Children(func() {
			ui.Box().Style(cover, s.Radius(16), s.Background(surface), s.Shadow(rest), fadeOpacity, s.Opacity(func() float32 { return number01(!p.searching()) }))
		})
		last := p.first.Peek()
		ui.Row().Role(ui.RoleRadioGroup).Label("选一季").FocusGroup(ui.Horizontal).Style(s.Height(g.strip), s.NoShrink(true)).Children(func() {
			ui.DynamicOn(p.first.Get, func(first quarter) {
				turned := s.Of()
				if first != last {
					way := float32(16)
					if last.before(first) {
						way = -way
					}
					turned = arriving(way, 0, 0)
				}
				last = first
				ui.Row().Style(s.Height(g.strip), s.NoShrink(true), turned).Children(func() {
					for i := range seasonsShown {
						q := first.add(-i)
						on := func() bool { return !p.searching() && p.season.Get() == q }
						b := ui.ButtonBase().Role(ui.RoleRadio).Checked(on).Label(fmt.Sprintf("%d 年%s季", q.year, q.season())).OnClick(func() { pick(q) })
						over := hovering(b)
						main, side := ink, muted
						if q == p.now {
							main, side = accent, accent
						}
						b.Style(width, s.Height(g.strip), s.NoShrink(true), s.Radius(16)).Children(func() {
							underlay(over, on, 16)
							ui.Column().PassThrough(true).Style(cover, s.PaddingLeft(g.x), s.Justify(s.Center), s.Align(s.Start), in(time.Duration(i)*cellStep)).Children(func() {
								ui.Text(q.season()).Style(s.FontSize(g.name), s.FixedLineHeight(g.line), s.FontWeight(s.Medium), s.TextColor(main))
								ui.Text(fmt.Sprintf("%d 年", q.year)).Style(s.FontSize(g.year), s.FixedLineHeight(20), s.FontFeatures("tnum"), s.TextColor(side))
							})
						})
					}
				})
			})
		})
		open := ui.NewSignal(false)
		b := ui.ButtonBase().Label("年份").HasPopup(ui.PopupMenu).OnClick(func() { open.Set(!open.Peek()) })
		over := hovering(b)
		b.Style(width, s.Height(g.strip), s.NoShrink(true), s.Radius(16)).Children(func() {
			underlay(over, func() bool { return false }, 16)
			ui.Row().PassThrough(true).Style(cover, s.PaddingLeft(g.x), s.Gap(6), in(seasonsShown*cellStep)).Children(func() {
				ui.Text("年份").Style(s.FontSize(g.year+1), s.FontWeight(s.Medium))
				glyph(iconChevronDown, 16, over)
			})
		})
		floating(b, open, ui.Placement{Align: s.End}, g.menuW, func() { p.years(g, open, pick) })
	})
}

// years leads to the newest season of a year. Its four stand together with the
// one before them.
func (p *explorePage) years(g exploreSizes, open *ui.Signal[bool], pick func(quarter)) {
	ui.ScrollView().Style(s.MaxHeight(g.menuH), s.Width(s.Fill)).Children(func() {
		for y := p.now.year; y >= firstYear; y-- {
			on := func() bool { return p.season.Get().year == y }
			ui.ButtonBase().Role(ui.RoleRadio).Checked(on).Label(fmt.Sprintf("%d 年", y)).OnClick(func() {
				open.Set(false)
				q := quarter{y, 3}
				if y == p.now.year {
					q = p.now
				}
				p.first.Set(q)
				pick(q)
			}).Style(s.Width(s.Fill), s.Height(34), s.NoShrink(true), s.Radius(8), s.Padding(0, 12), s.Justify(s.Start), fadeColors, s.Hover(s.Background(wash)), s.Checked(s.TextColor(accent))).Children(func() {
				ui.Text(strconv.Itoa(y)).Style(s.FontSize(14), s.FontWeight(func() s.Weight {
					if on() {
						return s.Semibold
					}
					return s.Medium
				}), s.FontFeatures("tnum"))
			})
		}
	})
}

// choices are the tags, and the order at the end of their line.
func (p *explorePage) choices(g exploreSizes, in s.Attr) {
	word := func(role ui.AccessRole, name string, on func() bool, do func(), looks ...s.Attr) {
		ui.ButtonBase().Role(role).Checked(on).Label(name).OnClick(do).Style(s.Height(32), s.NoShrink(true), s.Radius(8), s.Padding(0, g.inset), fadeColors, s.Hover(s.Background(wash))).Style(looks...).Children(func() {
			ui.Text(name).Style(s.NoWrap(true), s.FontSize(g.chip), s.FontWeight(func() s.Weight {
				if on() {
					return s.Semibold
				}
				return s.Medium
			}))
		})
	}
	ui.Row().Style(s.Width(func() s.Length { return s.Px(p.room() + 2*g.inset) }), s.MarginTop(g.tags), s.MarginLeft(-g.inset), s.NoShrink(true), s.Gap(12), in).Children(func() {
		ui.Row().Role(ui.RoleGroup).Label("标签").FocusGroup(ui.Horizontal).ScrollbarAxes(false, false).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(2), s.Overflow(s.ScrollX)).Children(func() {
			for i, name := range tagNames {
				if i == sourceTags {
					ui.Box().AccessHidden(true).Style(s.Width(1), s.Height(16), s.NoShrink(true), s.Margin(0, 8), s.Background(hairline))
				}
				word(ui.RoleToggleButton, name, func() bool { return p.tags.Get().has(i) }, func() { p.tags.Set(p.tags.Peek().toggle(i)) },
					s.TextColor(ink), s.Checked(s.Background(picked), s.TextColor(accent)))
			}
		})
		ui.Row().Role(ui.RoleRadioGroup).Label("排序").FocusGroup(ui.Horizontal).Style(s.NoShrink(true)).Children(func() {
			for by, name := range []string{"热度", "评分"} {
				word(ui.RoleRadio, name, func() bool { return p.rank.Get() == ranking(by) }, func() { p.rank.Set(ranking(by)) },
					s.TextColor(muted), s.Checked(s.TextColor(ink)))
			}
		})
	})
}

// wall is the part of the page that a choice changes.
func (p *explorePage) wall(g exploreSizes) {
	type part struct {
		phase phase
		turn  int
		none  bool
		bare  bool
	}
	ui.ScrollView().TrackScroll(p.scroll(scrollExplore)).Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Margin(0, 0, 0, -bleed), s.Padding(g.above, 0, 40, bleed)).Children(func() {
		ui.Column().Style(s.Width(func() s.Length { return s.Px(p.room()) })).Children(func() {
			ui.DynamicOn(func() part {
				v := part{phase: p.phase()}
				if on := p.on.Get(); on != nil {
					v.turn = on.turn
				}
				if v.phase == phaseShown {
					v.none, v.bare = len(p.items.Get()) == 0, p.bare()
				}
				return v
			}, func(v part) {
				on := p.on.Peek()
				switch {
				case v.phase == phaseWaiting:
					p.waiting(p.shape)
				case v.phase == phaseShape:
					p.shape()
				case v.phase == phaseFailed:
					p.notice(g, blank{duo(duoAlert, 48), "加载失败", "请检查网络", func() {
						plainButton("重试", iconRefresh, func() { p.again.Set(p.again.Peek() + 1) })
					}})
				case v.none && on.ask.text != "":
					title := "没有找到“" + on.ask.text + "”"
					p.c.Announce(title)
					p.notice(g, blank{duo(duoSearch, 48), title, "", func() { plainButton("清除搜索", nil, func() { p.seek("") }) }})
				case v.none:
					p.notice(g, blank{duo(duoCompass, 48), "没有符合条件的番剧", "", func() {
						if on.ask.tags == 0 && on.ask.by == byWatchers {
							return
						}
						plainButton("清除条件", nil, func() {
							p.tags.Set(0)
							p.rank.Set(byWatchers)
						})
					}})
				default:
					p.series(on, v.bare)
				}
			})
		})
	})
}

func (p *explorePage) notice(g exploreSizes, v blank) {
	ui.Column().Style(s.PaddingTop(g.vacant), s.Align(s.Center), arriving(0, 0, 0)).Children(func() {
		ui.Box().AccessHidden(true).Style(s.MarginBottom(18), s.NoShrink(true)).Children(v.picture)
		ui.Text(v.title).Role(ui.RoleHeading).Style(h2, s.TextAlign(s.Center), s.MaxWidth(480))
		if v.text != "" {
			ui.Text(v.text).Style(s.FontSize(14), s.TextColor(muted), s.TextAlign(s.Center), s.MaxWidth(420), s.FixedLineHeight(22), s.MarginTop(6))
		}
		ui.Row().Style(s.Gap(10), s.MarginTop(20), s.NoShrink(true)).Children(v.actions)
	})
}

func (p *explorePage) series(on *findings, bare bool) {
	in := s.Of()
	if on.turn > 0 && !on.cascade {
		in = arriving(on.way, 0, 0)
	}
	ui.Column().Style(in).Children(func() {
		now := ui.Untrack(p.grid)
		grid := ui.Box().Style(s.Columns(func() s.TrackList { return s.Repeat(p.grid().cols, s.Fr(1)) }), s.GapX(now.gapX), s.GapY(now.gapY))
		cascade, cols, n := on.cascade, now.cols, 0
		wait := tileWait
		if on.turn > 0 {
			wait = 0 // the rest of the page is there already
		}
		grid.Children(func() {
			ui.ForStore(p.items.Get, func(v show) int { return v.entry.ID }, func(v *ui.Store[show]) {
				in := s.Of()
				if cascade {
					in = arriving(0, 20, wait+tileStep*time.Duration(min(n%cols+2*(n/cols), 12)))
					n++
				}
				if bare {
					p.card(v, in)
				} else {
					p.tile(v, in)
				}
			})
		})
		cascade = false
		ui.Show(func() bool { v := p.on.Get(); return v != nil && v.stuck }, func() {
			ui.Row().Style(s.Height(44), s.MarginTop(18), s.Gap(4), s.Justify(s.Center), s.FontSize(14), s.TextColor(muted), fade).Children(func() {
				ui.Text("加载失败")
				button("重试", dressing{dress: link}, p.nextAgain)
			})
		})
	})
}

func (p *explorePage) key(v show) coverKey {
	return coverKey{v.series(), "explore/" + strconv.Itoa(v.entry.ID)}
}

func (p *explorePage) openShow(v show) {
	p.desk.openFound(v, p.key(v).shelf)
}

// openFound leads to the page of a series, taking the cover on shelf along.
func (d *desk) openFound(v show, shelf string) {
	if v.id != 0 {
		d.openSeries(v.id, shelf)
	} else if d.prefs.Peek().Schedule {
		d.open(route{page: pageSeries, series: v.series(), entry: v.entry, shelf: shelf})
	}
}

// facts read the list the item is in, not the one asked for next.
func (p *explorePage) facts(v show) string {
	on := p.on.Get()
	if on == nil {
		return ""
	}
	return exploreFacts(v.entry, on.ask, on.ask.season == p.now)
}

func (p *explorePage) label(v *ui.Store[show]) func() string {
	return func() string {
		out := v.Get().entry.Title
		if v.Get().id != 0 {
			out += "，在追番里"
		}
		return out
	}
}

func (p *explorePage) bookmark(v *ui.Store[show], size float32, place ...s.Attr) {
	ui.Show(func() bool { return v.Get().id != 0 }, func() {
		ui.Row().AccessHidden(true).Style(s.NoShrink(true), s.TextColor(accent)).Style(place...).Children(func() { glyph(iconFollowed, size) })
	})
}

func (p *explorePage) tile(v *ui.Store[show], in s.Attr) {
	ui.Box().Style(s.MinWidth(0), settle).Children(func() {
		ui.ButtonBase().Group().Label(p.label(v)).OnClick(func() { p.openShow(v.Peek()) }).ContextMenu(p.showMenu(v)).Style(
			s.Direction(s.Vertical), s.Align(s.Stretch), s.Justify(s.Start), s.Width(s.Fill), s.Radius(12), in,
		).Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.AspectRatio(2.0/3), s.NoShrink(true), raise, s.GroupHover(s.Y(-3))).Children(func() { p.picture(v) })
			ui.Column().Style(s.Height(tileText), s.PaddingTop(9), s.Gap(2), s.NoShrink(true)).Children(func() {
				ui.Row().Style(s.Align(s.Start), s.Gap(4)).Children(func() {
					p.bookmark(v, 13, s.Height(18))
					ui.Text(func() string { return v.Get().entry.Title }).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.FontSize(13), s.FixedLineHeight(18), s.FontWeight(s.Semibold), s.MaxLines(2), s.TextAlign(s.Start)).TooltipTruncated()
				})
				ui.Text(func() string { return p.facts(v.Get()) }).Style(small, cut, s.TextAlign(s.Start))
			})
		})
	})
}

// picture is a cover that flies to the page of its series and back.
func (p *explorePage) picture(v *ui.Store[show]) {
	type look struct {
		calendarCover
		tone tone
		key  coverKey
	}
	const w, h = 151, 226
	ui.DynamicOn(func() look { v := v.Get(); return look{p.coverOf(v), v.tone(), p.key(v)} }, func(l look) {
		var el ui.Element
		switch {
		case l.file != "":
			el = p.artAt(l.tone, l.file, w, h, coverSide)
		case l.missing:
			el = sleeve(l.tone, w, h, nil)
		default:
			el = sleeve(l.tone, w, h, func() {})
		}
		el.Style(cover, s.Radius(12), carry(l.key, true))
	})
}

func (p *explorePage) card(v *ui.Store[show], in s.Attr) {
	ui.Box().Style(s.MinWidth(0), settle).Children(func() {
		ui.Box().Style(in).Children(func() {
			ui.ButtonBase().Label(p.label(v)).OnClick(func() { p.openShow(v.Peek()) }).ContextMenu(p.showMenu(v)).Style(
				s.Direction(s.Vertical), s.Align(s.Stretch), s.Justify(s.Center), s.Width(s.Fill), s.Height(76), s.Padding(0, 16), s.Gap(2), s.Radius(14),
				s.Background(surface), s.Shadow(rest), raise, s.Hover(s.Shadow(lift), s.Y(-2)), s.Pressed(s.Y(0)),
			).Children(func() {
				ui.Row().Style(s.Gap(5)).Children(func() {
					p.bookmark(v, 14)
					ui.Text(func() string { return v.Get().entry.Title }).Style(strong, cut, s.Grow(1), s.Basis(0), s.MinWidth(0), s.TextAlign(s.Start)).TooltipTruncated()
				})
				ui.Text(func() string { return p.facts(v.Get()) }).Style(small, cut, s.TextAlign(s.Start))
			})
		})
	})
}

// shape is the wall before its series are there.
func (p *explorePage) shape() {
	g := ui.Untrack(p.sizes)
	ui.DynamicOn(func() int { return fits(p.room(), g.least, g.gapX) }, func(n int) {
		ui.Box().AccessHidden(true).Style(s.Columns(s.Repeat(n, s.Fr(1))), s.GapX(g.gapX), s.GapY(18), fade).Children(func() {
			for range 3 * n {
				ui.Column().Style(s.MinWidth(0)).Children(func() {
					ui.Box().Style(s.Width(s.Fill), s.AspectRatio(2.0/3), s.Radius(12), s.Background(wash))
					ui.Column().Style(s.Height(tileText), s.PaddingTop(12), s.Gap(9)).Children(func() {
						ui.Box().Style(s.Width(s.Percent(84)), s.Height(12), s.Radius(6), s.Background(wash))
						ui.Box().Style(s.Width(s.Percent(60)), s.Height(10), s.Radius(5), s.Background(wash))
					})
				})
			}
		})
	})
}

// exploreTools is the button that asks anew, with its icon turning once.
func (d *desk) exploreTools() {
	x := d.explore
	turn := ui.NewAnimated(0, ui.Animation{Duration: openTime, Ease: glide})
	icon := func(size float32, _ func() bool) ui.Element {
		return glyph(iconRefresh, size).Style(ui.LivePose(ui.AnimatedPose{Rotate: turn}))
	}
	roundButton("刷新", icon, barHeight, dressing{dress: glassy}, func() {
		turn.Set(turn.Target() + 360)
		x.again.Set(x.again.Peek() + 1)
	}).Disabled(func() bool { w := d.week.Get(); return x.busy.Get() || w != nil && w.busy })
}

// exploreSearch takes the place of the search in the library.
func (d *desk) exploreSearch() {
	x := d.explore
	var in ui.Element
	ui.Row().Material(glassFor(glass.Clear, false)).Style(s.Height(barHeight), s.Radius(barHeight/2), s.MinWidth(150), s.TextColor(ink), s.Padding(0, 6, 0, 13), s.Gap(8), s.Width(func() s.Length {
		if d.room() < smallRoom {
			return s.Px(200)
		}
		return s.Px(260)
	})).Children(func() {
		glyph(iconSearch, 16)
		f := ui.TextInputBase(x.text).Placeholder("在 Bangumi 找番")
		f.Label("搜索").Ref(&in).Style(s.Grow(1), s.MinWidth(0), s.FontSize(13), s.TextColor(ink), s.PlaceholderColor(muted), s.Height(barHeight))
		f.OnKey(func(e ui.KeyEvent) bool {
			if e.Key == ui.KeyEscape && x.text.Peek() != "" {
				x.seek("")
				return true
			}
			return false
		})
		ui.Show(func() bool { return x.text.Get() != "" }, func() {
			iconButton("清除搜索", iconClose, 24, func() {
				x.seek("")
				in.Focus()
			})
		})
	})
	d.find = func() { in.Focus() }
}
