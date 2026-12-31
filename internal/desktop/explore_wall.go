package desktop

import (
	"fmt"
	"slices"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var duoSearch = duotone("search")

type exploreSizes struct {
	top, strip, name, year float32
	tags, chip, above      float32
	menuW, menuH           float32
}

var (
	wideExplore  = exploreSizes{top: pageTop, strip: 60, name: 26, year: 14, tags: 16, chip: 14, above: 20, menuW: 148, menuH: 336}
	smallExplore = exploreSizes{top: pageTop - 4, strip: 48, name: 22, year: 12, tags: 12, chip: 13, above: 16, menuW: 128, menuH: 264}
)

const bleed = 12 // around the covers, for what grows past them

func (p *explorePage) sizes() exploreSizes {
	if p.room() < smallRoom {
		return smallExplore
	}
	return wideExplore
}

func (p *explorePage) grid() wallGrid { return showGrid(p.room(), p.bare()) }

// bare says that nothing on show has a cover. They would be a wall of the same
// icon.
func (p *explorePage) bare() bool {
	items := p.items.Get()
	return len(items) > 0 && !slices.ContainsFunc(items, func(v show) bool { return !p.coverOf(v).missing })
}

func (p *explorePage) page() {
	p.showBackdrop(p.showTint(func() (show, bool) {
		if items := p.items.Get(); len(items) > 0 && p.phase() == phaseShown {
			return items[0], true
		}
		return show{}, false
	}))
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
			ui.Box().Style(cover, p.stripSelection(), fadeOpacity, s.Opacity(func() float32 { return number01(!p.searching()) }))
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
						b.Style(width, s.Height(g.strip), s.NoShrink(true), s.Radius(stripRadius)).Children(func() {
							underlay(over, on, stripRadius)
							ui.Row().PassThrough(true).Style(cover, s.Justify(s.Center), s.Align(s.Baseline), s.Gap(8), in(time.Duration(i)*cellStep)).Children(func() {
								ui.Text(q.season()).Style(s.FontSize(g.name), s.FixedLineHeight(g.strip), s.FontWeight(s.Semibold), s.TextColor(func() s.Color {
									if !p.searching() && q == p.now {
										return accent
									}
									return ink
								}))
								ui.Text(fmt.Sprintf("%d 年", q.year)).Style(s.FontSize(g.year), s.FontFeatures("tnum"), s.NoWrap(true), s.TextColor(muted))
							})
						})
					}
				})
			})
		})
		open := ui.NewSignal(false)
		b := ui.ButtonBase().Label("年份").HasPopup(ui.PopupMenu).Expanded(open).OnClick(func() { open.Set(!open.Peek()) })
		over := hovering(b)
		b.Style(width, s.Height(g.strip), s.NoShrink(true), s.Radius(stripRadius)).Children(func() {
			underlay(over, func() bool { return false }, stripRadius)
			ui.Row().PassThrough(true).Style(cover, center, s.Gap(4), in(seasonsShown*cellStep)).Children(func() {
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
	ui.ScrollView().Role(ui.RoleRadioGroup).Label("年份列表").FocusGroup(ui.Vertical).Style(s.MaxHeight(g.menuH), s.Width(s.Fill)).Children(func() {
		for y := p.now.year; y >= firstYear; y-- {
			on := func() bool { return !p.searching() && p.season.Get().year == y }
			ui.ButtonBase().Role(ui.RoleRadio).Checked(on).Label(fmt.Sprintf("%d 年", y)).OnClick(func() {
				open.Set(false)
				q := quarter{y, 3}
				if y == p.now.year {
					q = p.now
				}
				p.first.Set(q)
				pick(q)
			}).Style(s.Width(s.Fill), s.Height(36), s.NoShrink(true), s.Radius(8), s.Padding(0, 12), s.Justify(s.Start), fadeColors, s.Hover(s.Background(wash)), s.Checked(s.Background(picked), s.TextColor(accent))).Children(func() {
				ui.Text(strconv.Itoa(y)).Style(s.FontSize(14), s.FontWeight(func() s.Weight {
					if on() {
						return s.Semibold
					}
					return s.Medium
				}), s.FontFeatures("tnum"), s.Grow(1), s.TextAlign(s.Start))
				ui.Show(on, func() { glyph(iconChecked, 16) })
			})
		}
	})
}

// Keep the source and genre groups intact. When there isn't room beside
// the sort control, the whole genre group takes the second line.
func (p *explorePage) choices(g exploreSizes, in s.Attr) {
	stack := func() bool { return p.room() < 928 }
	group := func(lo, hi int) {
		ui.Row().Style(s.Gap(4), s.NoShrink(true)).Children(func() {
			for i := lo; i < hi; i++ {
				name := tagNames[i]
				on := func() bool { return p.tags.Get().has(i) }
				ui.ButtonBase().Role(ui.RoleToggleButton).Checked(on).Label(name).OnClick(func() { p.tags.Set(p.tags.Peek().toggle(i)) }).Style(
					s.Height(32), s.NoShrink(true), s.Radius(16), s.Padding(0, 8), fadeColors, s.TextColor(soft),
					s.Hover(s.Background(wash)), s.Pressed(s.Background(washDown)), s.Checked(s.Background(picked), s.TextColor(accent))).Children(func() {
					ui.Text(name).Style(s.NoWrap(true), s.FontSize(g.chip), s.FontWeight(s.Medium))
				})
			}
		})
	}
	ui.Row().Style(s.Width(func() s.Length { return s.Px(p.room() + 8) }), s.MarginTop(g.tags), s.MarginLeft(-8), s.NoShrink(true), s.Gap(16), s.Align(s.Start), in).Children(func() {
		ui.Row().Role(ui.RoleGroup).Label("标签").FocusGroup(ui.Horizontal).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.PaddingTop(2), s.Gap(12),
			s.When(stack, s.Direction(s.Vertical), s.Align(s.Start), s.Gap(4))).Children(func() {
			group(0, sourceTags)
			ui.Show(func() bool { return !stack() }, func() {
				ui.Box().AccessHidden(true).Style(s.Width(1), s.Height(16), s.NoShrink(true), s.Background(hairline))
			})
			group(sourceTags, len(tagNames))
		})
		by := ui.NewSignal(int(p.rank.Peek()))
		segments(by, "排序", segment{name: "热度"}, segment{name: "评分"}).OnChange(func() { p.rank.Set(ranking(by.Peek())) })
		ui.Watch(p.rank.Get, func(v, _ ranking) { by.Set(int(v)) })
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
	waiting := func() bool {
		state := p.phase()
		return state == phaseWaiting || state == phaseShape || p.holding()
	}
	ui.ScrollView().TrackScroll(p.scroll(scrollExplore)).Busy(waiting).Style(
		s.Grow(1), s.Basis(0), s.MinHeight(0), s.Margin(0, 0, 0, -bleed), s.Padding(g.above, 0, 40, bleed),
	).Children(func() {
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
					return
				case v.phase == phaseShape:
					p.shape()
				case v.phase == phaseFailed:
					p.notice(blank{duo(duoAlert, 48), "加载失败", "请检查网络", func() {
						plainButton("重试", iconRefresh, func() { p.again.Set(p.again.Peek() + 1) })
					}})
				case v.none && on.ask.text != "":
					title := "没有找到“" + on.ask.text + "”"
					p.c.Announce(title)
					p.notice(blank{duo(duoSearch, 48), title, "", func() {
						plainButton("清除搜索", iconClose, func() {
							p.seek("")
							if p.find != nil {
								p.find()
							}
						})
					}})
				case v.none:
					p.notice(blank{duo(duoCompass, 48), "没有符合条件的番剧", "", func() {
						// Filtering can take an empty list to another empty list
						// without rebuilding the notice.
						ui.Show(func() bool {
							v := p.on.Get()
							return v != nil && (v.ask.tags != 0 || v.ask.by != byWatchers)
						}, func() {
							plainButton("清除条件", nil, func() {
								p.tags.Set(0)
								p.rank.Set(byWatchers)
							})
						})
					}})
				default:
					p.series(on, v.bare)
				}
			})
		})
	})
}

func (p *explorePage) notice(v blank) {
	ui.Column().Style(s.PaddingTop(func() float32 { return max(32, (p.c.Size().Get().Height-480)*0.30) }), s.Align(s.Center), arriving(0, 0, 0)).Children(func() {
		ui.Box().AccessHidden(true).Style(s.MarginBottom(16), s.NoShrink(true)).Children(v.picture)
		ui.Text(v.title).Role(ui.RoleHeading).Style(h2, s.TextAlign(s.Center), s.MaxWidth(480), s.MaxLines(3), s.Balance(true)).TooltipTruncated()
		if v.text != "" {
			ui.Text(v.text).Style(s.FontSize(14), s.TextColor(muted), s.TextAlign(s.Center), s.MaxWidth(420), s.FixedLineHeight(22), s.MarginTop(4))
		}
		ui.Row().Style(s.Gap(8), s.MarginTop(20), s.NoShrink(true)).Children(v.actions)
	})
}

// The previous cards stay visible for a short wait but no longer belong
// to the selected season, search or filters. Keep filter actions available.
func (p *explorePage) holding() bool {
	v := p.on.Get()
	return v != nil && v.ask != p.ask()
}

func (p *explorePage) series(on *findings, bare bool) {
	in := s.Of()
	if on.turn > 0 && !on.cascade {
		in = arriving(on.way, 0, 0)
	}
	// Disabled reports the cards to assistive technology. IgnoreInput also
	// keeps a secondary click from reaching a card's own context menu.
	holding := ui.NewMemo(p.holding)
	ui.Column().Disabled(holding).DimDisabled(false).IgnoreInput(holding).Style(in).Children(func() {
		cascade, cols, n := on.cascade, showGrid(ui.Untrack(p.room), bare).cols, 0
		wait := tileWait
		if on.turn > 0 {
			wait = 0 // the rest of the page is there already
		}
		wall := showWall{desk: p.desk, key: p.key, facts: p.facts, open: p.openShow}
		p.showColumns(bare).Children(func() {
			ui.ForStore(p.items.Get, func(v show) int { return v.entry.ID }, func(v *ui.Store[show]) {
				in := entrance{style: s.Of()}
				if cascade {
					in = arrival(0, 20, wait+tileStep*time.Duration(min(n%cols+2*(n/cols), 12)))
					n++
				}
				wall.cell(v, bare, in)
			})
		})
		cascade = false
		ui.Show(func() bool { v := p.on.Get(); return v != nil && v.stuck }, func() {
			ui.Row().Style(s.Height(44), s.MarginTop(16), s.Gap(4), s.Justify(s.Center), s.FontSize(14), s.TextColor(muted), fade).Children(func() {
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

func (p *explorePage) shape() { p.wallShape(3) }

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
	searchBox().Style(s.Width(func() s.Length {
		if d.room() < smallRoom {
			return s.Px(200)
		}
		return s.Px(260)
	})).Children(func() {
		glyph(iconSearch, 16).Style(s.TextColor(muted))
		f := ui.TextInputBase(x.text).Placeholder("在 Bangumi 找番")
		f.Label("搜索").Ref(&in).FocusRing(false).Style(s.Grow(1), s.MinWidth(0), s.FontSize(13), s.TextColor(ink), s.PlaceholderColor(muted), s.Height(barHeight))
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
