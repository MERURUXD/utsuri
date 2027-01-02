package desktop

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/desktop/glass"
)

var duoSearch = duotone("search")

type exploreSizes struct {
	top, strip, name, year float32
	tags, chip, above      float32
}

// Covers fade into the ground behind the title bar: hardly visible down to
// barSolid, clear from barFade.
const (
	barSolid = barTop + barHeight + 8
	barFade  = barSolid + 44
)

var (
	wideExplore  = exploreSizes{top: pageTop, strip: 60, name: 26, year: 14, tags: 16, chip: 14, above: 20}
	smallExplore = exploreSizes{top: pageTop - 4, strip: 48, name: 22, year: 12, tags: 12, chip: 13, above: 16}
)

func (d *desk) exploreSizes() exploreSizes {
	if d.room() < smallRoom {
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
	tint := p.showTint(pageExplore, func() (show, bool) {
		if items := p.items.Get(); len(items) > 0 && p.phase() == phaseShown {
			return items[0], true
		}
		return show{}, false
	})
	p.showBackdrop(tint)
	enters := !p.entered
	ui.DynamicOn(p.exploreSizes, func(g exploreSizes) {
		in := func(delay time.Duration) s.Attr {
			if enters {
				return arriving(0, 8, delay)
			}
			return s.Of()
		}
		ui.Box().Style(cover, s.Left(func() s.Length { return s.Px(p.left() - edge) }), s.X(p.drift)).Children(func() {
			p.wall(g, in)
			scrim := ui.Box().PassThrough(true).AccessHidden(true).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(barFade))
			// Complete just as the names of the seasons reach the controls of the
			// bar, so that they do not pale while they are still to be used.
			reach := g.top + (g.strip-g.name)/2 - barTop - barHeight
			strength := ui.NewMemo(func() float32 { return max(0, min(1, p.scroll(scrollExplore).Y()/reach)) })
			live(scrim, func() { strength.Get() }, func(q *ui.Painter, r ui.Rect) {
				glass.Scrim(q, r, barSolid, strength.Peek())
			})
			p.topButton()
		})
		enters = false
	})
}

// exploreTop goes back to where the seasons and tags are.
func (d *desk) exploreTop() {
	scroll := d.scroll(scrollExplore)
	if ui.Untrack(d.c.Preferences).ReduceMotion {
		scroll.ScrollTo(0, 0)
		return
	}
	scroll.ScrollTo(0, 0, ui.Animation{Duration: openTime, Ease: glide})
}

// topButton waits until there is a window's worth of covers to go back over.
func (p *explorePage) topButton() {
	away := ui.NewMemo(func() bool { return p.scroll(scrollExplore).Y() > p.c.Size().Get().Height })
	ui.Show(away.Get, func() {
		up := func(size float32, _ func() bool) ui.Element { return glyph(iconChevronDown, size).Style(s.Rotate(180)) }
		ui.Box().Style(s.Position(s.Absolute), s.Right(edge), s.Bottom(edge), fade).Children(func() {
			roundButton("回到顶部", up, 44, dressing{dress: glassy}, p.exploreTop)
		})
	})
}

// narrowed says in the title bar what the covers were narrowed down to. The
// words of a search stay in their own field.
func (d *desk) narrowed() string {
	x := d.explore
	var out []string
	if q := x.season.Get(); x.asked.Get() == "" {
		out = append(out, fmt.Sprintf("%d 年%s", q.year, q.season()))
	}
	if tags := x.tags.Get().names(); len(tags) > 0 {
		out = append(out, strings.Join(tags, "、"))
	}
	if d.rank.Get() == byScore {
		out = append(out, "按评分")
	}
	return strings.Join(out, " · ")
}

// exploreNarrowed stands beside the title once the seasons are out of view.
func (d *desk) exploreNarrowed() {
	label := ui.NewMemo(d.narrowed)
	gone := ui.NewMemo(func() bool {
		g := d.exploreSizes()
		return label.Get() != "" && d.scroll(scrollExplore).Y() > g.top+g.strip-barSolid
	})
	ui.Show(gone.Get, func() {
		b := ui.ButtonBase().Label(func() string { return label.Get() + "，回到顶部" }).OnClick(d.exploreTop)
		b.Style(s.Height(28), s.MinWidth(0), s.Shrink(1), s.Padding(0, 9), s.Radius(8), s.TextColor(soft), fade,
			s.Hover(s.Background(wash)), s.Pressed(s.Background(washDown))).Children(func() {
			ui.Text(label.Get).Style(cut, s.MinWidth(0), s.FontSize(13), s.FontWeight(s.Medium), s.FontFeatures("tnum")).TooltipTruncated()
		})
	})
}

func (p *explorePage) searching() bool { return p.asked.Get() != "" }

// strip offers the seasons, the newest first, and the years before them.
func (p *explorePage) strip(g exploreSizes, in func(time.Duration) s.Attr) {
	const yearSpace = 84
	cell := func() float32 { return (p.room() - yearSpace) / seasonsShown }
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
		ui.Row().Style(s.Width(yearSpace), s.Justify(s.End), s.NoShrink(true), in(seasonsShown*cellStep)).Children(func() {
			p.yearTrigger(func(y int) {
				// Jump to the newest season of the chosen year.
				q := quarter{y, 3}
				if y == p.now.year {
					q = p.now
				}
				p.first.Set(q)
				pick(q)
			})
		})
	})
}

// YearPicker shows a native year grid. It reports zero for a dismissal.
// The returned function cancels an outstanding choice when the page leaves.
type YearPicker func(anchor ui.Rect, first, last, selected int, done func(int)) func()

func (p *explorePage) yearTrigger(pick func(int)) {
	selected := func() int {
		if p.asked.Get() == "" {
			return p.season.Get().year
		}
		return 0
	}
	open := ui.NewSignal(false)
	b := ui.ButtonBase().Label("年份").Value(func() string {
		if y := selected(); y != 0 {
			return strconv.Itoa(y)
		}
		return ""
	})
	over := hovering(b)
	b.Style(s.Height(28), s.Padding(0, 9), s.Radius(8), s.Gap(4), s.TextColor(soft), fadeColors,
		s.Hover(s.Background(wash)), s.When(open.Get, s.Background(picked))).Children(func() {
		ui.Text("年份").Style(s.FontSize(13), s.FontWeight(s.Medium))
		glyph(iconChevronDown, 13, over)
	})
	if p.PickYear == nil {
		b.Menu(func(m *ui.Menu) {
			current := ui.Untrack(selected)
			for y := p.now.year; y >= firstYear; y-- {
				m.Item(fmt.Sprintf("%d 年", y)).Radio(current == y).OnClick(func() { pick(y) })
			}
		})
		return
	}
	var cancel func()
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	show := func() {
		if open.Peek() {
			return
		}
		open.Set(true)
		b.Focus(ui.FocusOptions{PreventScroll: true})
		cancel = p.PickYear(b.Bounds(), firstYear, p.now.year, ui.Untrack(selected), func(y int) {
			if !b.Valid() || p.at.Peek().page != pageExplore || p.player.Peek() != nil {
				return
			}
			cancel = nil
			open.Set(false)
			if y >= firstYear && y <= p.now.year {
				pick(y)
			}
		})
	}
	b.HasPopup(ui.PopupDialog).Expanded(open).OnClick(show).OnKey(func(e ui.KeyEvent) bool {
		if e.Mods != 0 || (e.Key != ui.KeyDown && e.Key != ui.KeyUp) {
			return false
		}
		show()
		return true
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
	ui.Row().Style(s.Width(func() s.Length { return s.Px(p.room() + 8) }), s.MarginTop(g.tags), s.MarginLeft(-8), s.ZIndex(1), s.NoShrink(true), s.Gap(16), s.Align(s.Start), in).Children(func() {
		ui.Row().Role(ui.RoleGroup).Label("标签").FocusGroup(ui.Horizontal).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.PaddingTop(2), s.Gap(12),
			s.When(stack, s.Direction(s.Vertical), s.Align(s.Start), s.Gap(4))).Children(func() {
			group(0, sourceTags)
			ui.Show(func() bool { return !stack() }, func() {
				ui.Box().AccessHidden(true).Style(s.Width(1), s.Height(16), s.NoShrink(true), s.Background(hairline))
			})
			group(sourceTags, len(tagNames))
		})
		by := ui.NewSignal(int(p.rank.Peek()))
		// The title scrim is painted in this same layer, below native views.
		covered := func() bool { return g.top+g.strip+g.tags-p.scroll(scrollExplore).Y() < barFade }
		wallSegments(by, "排序", covered, segment{name: "热度"}, segment{name: "评分"})
		ui.Watch(by.Get, func(v, _ int) { p.rank.Set(ranking(v)) })
		ui.Watch(p.rank.Get, func(v, _ ranking) { by.Set(int(v)) })
	})
}

// wall scrolls the seasons and tags away together with the covers.
func (p *explorePage) wall(g exploreSizes, in func(time.Duration) s.Attr) {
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
	scroll := ui.ScrollView().TrackScroll(p.scroll(scrollExplore)).Busy(waiting).Style(
		cover, s.Padding(g.top, 0, 40, edge),
	)
	scroll.ScrollbarInsets(s.Pad(barSolid, 0, 0))
	scroll.Children(func() {
		header := ui.Column().Style(s.NoShrink(true), s.ZIndex(1), s.PaddingBottom(g.above), s.Width(func() s.Length { return s.Px(p.room()) }))
		header.Children(func() {
			p.strip(g, in)
			p.choices(g, in(4*cellStep))
		})
		// Tab would reveal a control only up to the edge of the scroll view,
		// behind the title bar.
		ui.Watch(header.FocusWithin, func(focused, _ bool) {
			if focused && p.c.KeyDown(ui.KeyTab) {
				p.scroll(scrollExplore).ScrollTo(0, 0)
			}
		})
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
		move := ui.Animate(&ui.Transition{Position: true, Animation: ui.Animation{Duration: enterTime, Ease: arrive}})
		ui.Untrack(p.c.KeysDown) // Start tracking before the first Tab enters the grid.
		p.showColumns(bare).Children(func() {
			ui.ForStore(p.items.Get, func(v show) int { return v.entry.ID }, func(v *ui.Store[show]) {
				in := entrance{style: s.Of()}
				if cascade {
					in = arrival(0, 20, wait+tileStep*time.Duration(min(n%cols+2*(n/cols), 12)))
					n++
				}
				cell := ui.Box().Style(s.MinWidth(0), move)
				cell.Children(func() { wall.cell(v, bare, in) })
				// Tab reveals the button up to the scroll view's edge. Keep the
				// title bar's fade off it too, without following manual scrolling.
				ui.Watch(cell.FocusWithin, func(focused, _ bool) {
					if focused && p.c.KeyDown(ui.KeyTab) {
						const h = barFade
						cell.Reveal(ui.Rect{Y: -h, H: h})
					}
				})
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
		glyph(iconSearch, 16).Style(s.TextColor(soft))
		f := ui.TextInputBase(x.text).Placeholder("在 Bangumi 找番")
		f.Label("搜索").Ref(&in).FocusRing(false).Style(s.Grow(1), s.MinWidth(0), s.FontSize(13), s.TextColor(ink), s.PlaceholderColor(soft), s.Height(barHeight))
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
