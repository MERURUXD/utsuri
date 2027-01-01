package desktop

import (
	"context"
	"math"
	"slices"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/desktop/glass"
	"utsuri/internal/domain"
	"utsuri/internal/schedule"
	"utsuri/internal/settings"
)

// wallTop is where the page begins to scroll: right below the tabs, so that
// the name of a season can stay there.
const wallTop = pageTop + choicesH - 4

// wallPage is the library with something in it, season by season.
type wallPage struct {
	*desk
	layout *ui.Memo[wallLayout]
	view   ui.Reader[ui.Size]
	want   *ui.Signal[domain.SeriesID] // destination of a jump beyond the mounted rows
	scroll *ui.ScrollState
	dlg    *editDialog
	cells  map[domain.SeriesID]ui.Element
	// goal is the year last asked for, which shows as long as the page stays
	// where that led.
	goal *ui.Signal[*yearGoal]
}

type yearGoal struct {
	year int
	y    float32
}

func (d *desk) wall(list *ui.Signal[*collected], filter *ui.Signal[domain.SeriesFilter], dlg *editDialog) {
	scroll := d.scroll("library")
	p := &wallPage{
		desk: d, scroll: scroll, dlg: dlg, cells: map[domain.SeriesID]ui.Element{},
		goal: ui.NewSignal[*yearGoal](nil), want: ui.NewSignal(domain.SeriesID(0)),
	}
	p.layout = ui.NewMemoFunc(func() wallLayout {
		titles := list.Get().in(filter.Get(), d.showHidden.Get())
		look := wallLookOf(d.room(), d.prefs.Get().PosterWidth, titles)
		return layWall(titles, d.captionOf, look, quarterAt(time.Now()), filter.Get())
	}, func(_, _ wallLayout) bool { return false })
	away := func() bool { v := d.shelf.Get(); return v != nil && len(v.offline()) > 0 }
	top := func() float32 {
		y := wallTop + d.stripSpace()
		if away() {
			y += 56
		}
		return y
	}
	ui.Show(away, func() {
		ui.Row().Style(s.Position(s.Absolute), s.Top(func() s.Length { return s.Px(top() - 54) }), s.Right(edge), s.Left(func() s.Length { return s.Px(d.edge()) }), s.ZIndex(2),
			s.Height(44), s.Padding(0, 16), s.Gap(11), s.Radius(12), s.Background(surface), s.Shadow(rest)).Children(func() {
			glyph(iconUnplugged, 18)
			ui.Text(d.offlineNote).Style(s.FontSize(14), cut)
		})
	})
	ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0), s.Top(func() s.Length { return s.Px(top()) })).Children(func() {
		// In a single season the heading has its own row. Keep it above
		// the viewport so keyboard focus can always scroll fully into view.
		single := func() bool { return p.layout.Get().oneSeason }
		const header = 44
		ui.Show(single, func() {
			ui.Row().Style(s.Height(header), s.PaddingTop(8), s.MarginLeft(d.left), s.X(d.drift), s.Gap(12)).Children(func() {
				first := func() wallSection {
					if sections := p.layout.Get().sections; len(sections) > 0 {
						return sections[0]
					}
					return wallSection{}
				}
				ui.Text(func() string {
					q := first().quarter
					if !q.known() {
						return "日期不明"
					}
					return seasonHeading(q)
				}).Role(ui.RoleHeading).Style(h3, s.FontFeatures("tnum"))
				ui.Text(func() string { return first().summary }).Style(small, s.FontFeatures("tnum"))
			})
		})
		view := ui.ScrollView().TrackScroll(scroll)
		p.view = view.Size()
		start := func() float32 {
			if single() {
				return header
			}
			return 0
		}
		view.Style(cover, s.Top(start)).Children(func() {
			ui.Box().Label("番剧").Style(s.NoShrink(true), s.MarginLeft(d.left), s.MarginRight(edge), s.X(d.drift), s.Height(func() s.Length { return s.Px(p.layout.Get().height + wallBottom) })).Children(func() {
				ui.ForStore(func() []wallSection { return p.layout.Get().sections }, func(v wallSection) quarter { return v.quarter }, p.section)
			})
		})
		ui.Box().PassThrough(true).AccessHidden(true).Style(s.Position(s.Absolute), s.Top(start), s.Left(0), s.Right(0),
			s.Height(func() float32 { return p.layout.Get().above })).Draw(func(q *ui.Painter, r ui.Rect) {
			glass.Feather(q, r, q.Theme().Background)
		})
		ui.Show(func() bool { return len(p.layout.Get().years()) > 1 }, p.years)
	})
}

func seasonHeading(q quarter) string { return strconv.Itoa(q.year) + " 年" + q.season() + "季" }

// section is one season. Its name holds to the top until the next one pushes
// it away.
func (p *wallPage) section(row *ui.Store[wallSection]) {
	q := row.Peek().quarter
	label, year, name := "没有首播日期", "日期不明", "其他"
	if q.known() {
		name, year = q.season(), strconv.Itoa(q.year)+" 年"
		label = seasonHeading(q)
	}
	compact := func() bool { return p.layout.Get().compact }
	color := func() s.Color {
		if row.Get().current {
			return accent
		}
		return ink
	}
	ui.Box().Role(ui.RoleRegion).Label(label).Style(s.Position(s.Absolute), s.Left(0), s.Right(func() s.Length { return s.Px(p.layout.Get().strip) }), settle,
		s.Top(func() s.Length { return s.Px(row.Get().top) }), s.Height(func() s.Length { return s.Px(row.Get().height) })).Children(func() {
		ui.Show(func() bool { return row.Get().top > 0 }, func() {
			ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Height(1), s.Background(hairline))
		})
		ui.Show(func() bool { return !p.layout.Get().oneSeason }, func() {
			ui.Column().Style(s.Position(s.Sticky), s.Top(0), s.Width(func() s.Length { return s.Px(p.layout.Get().gutter - 8) }), s.PaddingTop(func() float32 { return p.layout.Get().above - 4 }), s.Align(s.Start)).Children(func() {
				ui.DynamicOn(compact, func(tight bool) {
					large, high, mid, line, gap := float32(30), float32(40), float32(14), float32(20), float32(6)
					if tight {
						large, high, mid, line, gap = 22, 32, 13, 18, 4
					}
					ui.Text(name).Role(ui.RoleHeading).Style(s.FontSize(large), s.FixedLineHeight(high), s.FontWeight(s.Semibold), s.TextColor(color))
					ui.Text(year).Style(s.FontSize(mid), s.FixedLineHeight(line), s.TextColor(color), s.FontFeatures("tnum"))
					ui.Text(func() string { return row.Get().summary }).Style(small, s.MarginTop(gap), s.FontFeatures("tnum"))
				})
			})
		})
		// Covers far from the view are not there. The steps keep a scroll from
		// asking at every frame.
		seen := ui.NewMemo(func() [2]int {
			const step = 200
			y := p.scroll.Y() - row.Get().top
			return [2]int{int(math.Floor(float64(y-wallOverscan) / step)), int(math.Ceil(float64(y+p.c.Size().Get().Height+wallOverscan) / step))}
		})
		ui.ForStore(func() []wallItem {
			at, want := seen.Get(), p.want.Get()
			lo, hi := float32(at[0]*200), float32(at[1]*200)
			return slices.DeleteFunc(slices.Clone(row.Get().items), func(v wallItem) bool {
				if v.id == want || v.y+v.size.h+wallText >= lo && v.y <= hi {
					return false
				}
				b, ok := p.cells[v.id]
				return !ok || !b.FocusVisible()
			})
		}, func(v wallItem) domain.SeriesID { return v.id }, func(it *ui.Store[wallItem]) { p.cell(row, it) })
	})
}

// cell is a cover with the name and the one line under it.
func (p *wallPage) cell(row *ui.Store[wallSection], it *ui.Store[wallItem]) {
	d, id := p.desk, it.Peek().id
	key := coverKey{id, "library"}
	card := func() domain.SeriesCard { return it.Get().title.Card }
	missing := func() bool { c := card(); return c.Playable == 0 && c.Episodes > 0 }
	reason := func() string {
		if missing() {
			return d.shelf.Get().missingSeries(id)
		}
		return ""
	}
	say := ui.NewMemo(func() caption { return it.Get().caption })
	b := ui.ButtonBase().Group().Tooltip(reason).Label(func() string {
		out := card().Series.Title + "，" + say.Get().text
		if why := reason(); why != "" {
			out += "，" + why
		}
		return out
	}).OnClick(func() { d.openTitle(it.Peek().title, "library") })
	keepCardVisible(b, func() cardSpan {
		v := it.Get()
		return cardSpan{p.scroll, ui.Vertical, row.Get().top + v.y, v.size.h + wallText, p.view.Get().Height}
	})
	over := hovering(b)
	p.cells[id] = b
	ui.OnCleanup(func() {
		if p.cells[id] == b {
			delete(p.cells, id)
		}
	})
	b.OnKey(func(e ui.KeyEvent) bool { return p.move(id, e) })
	px := func(of func(wallItem) float32) func() s.Length { return func() s.Length { return s.Px(of(it.Get())) } }
	b.Style(s.Position(s.Absolute), s.Left(px(func(v wallItem) float32 { return v.x })), s.Top(px(func(v wallItem) float32 { return v.y })),
		s.Width(px(func(v wallItem) float32 { return v.size.w })), s.Height(px(func(v wallItem) float32 { return v.size.h + wallText })),
		s.Direction(s.Vertical), s.Align(s.Stretch), s.Justify(s.Start), s.Radius(tileRadius), settle)
	b.ContextMenu(func(m *ui.Menu) { d.titleMenu(it.Peek().title, p.dlg)(m) }).Children(func() {
		ui.Box().Style(s.Height(px(func(v wallItem) float32 { return v.size.h })), s.NoShrink(true), s.Radius(tileRadius), s.Shadow(rest), raise, s.GroupHover(s.Shadow(lift), s.Y(-3))).Children(func() {
			p.picture(it, key, missing)
			ui.Show(func() bool { return say.Get().play != "" && !missing() }, func() { p.play(it, key, say, over) })
		})
		ui.Row().Style(s.MarginTop(8), s.Gap(4), s.NoShrink(true)).Children(func() {
			ui.Text(func() string { return card().Series.Title }).TooltipTruncated().Style(strong, cut, s.Shrink(1), s.MinWidth(0), s.TextAlign(s.Start),
				s.FontSize(func() float32 {
					if it.Get().size.w < 112 {
						return 13
					}
					return 14
				}))
			ui.Show(func() bool { return card().Series.Favorite }, func() { glyph(iconHeartFull, 12).Style(s.TextColor(muted), s.NoShrink(true)) })
		})
		ui.Text(func() string { return say.Get().text }).TooltipTruncated().ContentTransition(ui.ContentTransition{Animation: ui.Animation{Duration: enterTime, Ease: arrive}}).Style(
			cut, s.MarginTop(2), s.FontSize(12), s.FixedLineHeight(17), s.TextAlign(s.Start), s.FontFeatures("tnum"),
			s.TextColor(func() s.Color {
				switch say.Get().tone {
				case captionCall:
					return accent
				case captionTrouble:
					return danger
				}
				return muted
			}), s.FontWeight(func() s.Weight {
				if say.Get().tone == captionCall {
					return s.Semibold
				}
				return s.Regular
			}))
	})
}

func (p *wallPage) picture(it *ui.Store[wallItem], key coverKey, missing func() bool) {
	if key.series < 0 {
		p.wallCover(it)
	}
	type look struct {
		file string
		side float32
		size float32 // of the box, for the mark that stands in
	}
	ui.DynamicOn(func() look {
		v := it.Get()
		file := v.title.Card.Series.CoverPath
		if v.id < 0 {
			file = p.calendarCover(v.title.Subject().CoverURL).Get().file
		}
		// In steps, so that a window being resized does not read them anew all
		// the time.
		return look{file, float32(math.Ceil(float64(v.size.h)/24) * 24), float32(math.Round(float64(v.size.w)/8) * 8)}
	}, func(v look) {
		p.artAt(toneOf(key.series), v.file, v.size, v.size*1.5, v.side).Style(cover, s.Radius(tileRadius), carry(key, true))
	})
	ui.Show(missing, func() {
		ui.Box().PassThrough(true).Style(cover, s.Radius(tileRadius), s.Background(s.RGBA(12, 12, 12, 0.55)))
		ui.Row().Style(s.Position(s.Absolute), s.Left(8), s.Top(8), s.Width(24), s.Height(24), s.Radius(6), center, s.Background(s.RGBA(10, 10, 10, 0.9)), s.TextColor(white)).Children(func() {
			glyph(iconUnplugged, 14)
		})
	})
}

func (p *wallPage) play(it *ui.Store[wallItem], key coverKey, say *ui.Memo[caption], over func() bool) {
	// A direct click on the cover opens its details. The play target
	// only takes a click once it can be seen.
	opacity, hidden := revealAction(over)
	wide := func() float32 { return min(100, it.Get().size.w-14) }
	b := ui.ButtonBase().TabStop(false).IgnoreInput(hidden).Label(func() string {
		what := say.Get().play
		if what != "重看" {
			what = "播放" + what
		}
		return what + "，" + it.Get().title.Card.Series.Title
	}).OnClick(func() { p.desk.play(app.PlayRequest{SeriesID: key.series}, key) })
	b.Style(s.Position(s.Absolute), s.Left(func() s.Length { return s.Px((it.Get().size.w - wide()) / 2) }), s.Top(func() s.Length { return s.Px(it.Get().size.h*0.42 - 20) }),
		s.Width(func() s.Length { return s.Px(wide()) }), s.Height(40), s.Gap(6), s.Radius(20), s.Background(white), s.TextColor(onWhite), s.FontSize(13), s.FontWeight(s.Semibold), s.Shadow(lift),
		opacity, fadeColors, s.Hover(s.Background(s.Hex("#E6E6E6"))))
	b.Children(func() {
		glyph(iconPlay, 15)
		ui.Text(func() string { return say.Get().play }).Style(cut)
	})
}

// move takes keyboard focus through the entire wall, even when a mouse
// scroll has carried the current selection out of the mounted rows.
func (p *wallPage) move(id domain.SeriesID, e ui.KeyEvent) bool {
	current := p.cells[id]
	layout := p.layout.Peek()
	if len(layout.sections) == 0 {
		return false
	}
	var to domain.SeriesID
	switch {
	case e.Key == ui.KeyHome || e.Mods == ui.Cmd && e.Key == ui.KeyUp:
		to = layout.sections[0].items[0].id
	case e.Key == ui.KeyEnd || e.Mods == ui.Cmd && e.Key == ui.KeyDown:
		last := layout.sections[len(layout.sections)-1].items
		to = last[len(last)-1].id
	case e.Key == ui.KeyLeft:
		to = layout.beside(id, -1, 0)
	case e.Key == ui.KeyRight:
		to = layout.beside(id, 1, 0)
	case e.Key == ui.KeyUp:
		to = layout.beside(id, 0, -1)
	case e.Key == ui.KeyDown:
		to = layout.beside(id, 0, 1)
	default:
		return false
	}
	if to == 0 || to == id {
		current.ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true})
	} else if next, ok := p.cells[to]; ok {
		next.Focus()
	} else {
		// Mount just the destination, then let its focus reveal it. Never
		// take focus back from a control the user has moved to meanwhile.
		p.want.Set(to)
		p.c.Post(func() {
			if p.want.Peek() != to {
				return
			}
			if next, ok := p.cells[to]; ok && current.Focused() {
				next.Focus()
			}
			p.want.Set(0)
		})
	}
	return true
}

// year is the one that the mark of the strip stands at.
func (p *wallPage) year() int {
	y, end := p.scroll.Y(), p.scroll.MaxY()
	if g := p.goal.Get(); g != nil {
		if _, _, going := p.scroll.Target(); going || p.scroll.Scrolling() || math.Abs(float64(y-min(g.y, end))) < 1 {
			return g.year
		}
	}
	return p.layout.Get().yearAt(y, end)
}

func (p *wallPage) years() {
	years := ui.NewMemoFunc(func() []int { return p.layout.Get().years() }, slices.Equal)
	now := ui.NewMemo(p.year)
	at := func() int { return max(0, slices.Index(years.Get(), now.Get())) }
	ui.DynamicOn(func() bool { return p.layout.Get().compact }, func(compact bool) {
		look := p.layout.Peek().wallLook
		pitch, high, wide := look.pitch, look.button, look.strip-8
		size := float32(13)
		if compact {
			size = 12
		}
		mark := ui.AnimateTo(func() float32 { return float32(at()) * pitch }, slide)
		list := ui.NewScrollState()
		// Many years do not fit, so the strip follows its mark.
		ui.Watch(at, func(i, _ int) {
			if list.MaxY() > 0 {
				list.ScrollTo(0, max(0, min(float32(i)*pitch-3*pitch, list.MaxY())), slide)
			}
		})
		ui.Column().Label("年份").TrackScroll(list).ScrollbarAxes(false, false).Style(s.Position(s.Absolute), s.Top(16), s.Bottom(16), s.Right(edge), s.Width(wide), s.Overflow(s.Scroll), fade).Children(func() {
			ui.Box().Style(s.NoShrink(true), s.Height(func() s.Length { return s.Px(float32(len(years.Get())) * pitch) })).Children(func() {
				ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(func() s.Length { return s.Px(mark.Get()) }), s.Height(high), s.Radius(8), s.Background(picked))
				ui.For(years.Get, func(y int) int { return y }, func(y int) {
					on := func() bool { return now.Get() == y }
					text, label := strconv.Itoa(y), "跳到 "+strconv.Itoa(y)+" 年"
					if y == 0 {
						text, label = "其他", "跳到没有首播日期的番剧"
					}
					b := ui.ButtonBase().Label(label).OnClick(func() { p.jump(y) })
					ui.Watch(on, func(on, _ bool) {
						if on {
							b.Current(ui.CurrentLocation)
						} else {
							b.Current(ui.CurrentNone)
						}
					})
					b.Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Height(high), s.Radius(8), center, fadeColors, s.Hover(s.TextColor(ink)),
						s.Top(func() s.Length { return s.Px(float32(slices.Index(years.Get(), y)) * pitch) }),
						s.TextColor(func() s.Color {
							if on() {
								return ink
							}
							return muted
						})).Children(func() {
						ui.Text(text).Style(s.FontSize(size), s.FontFeatures("tnum"), s.FontWeight(func() s.Weight {
							if on() {
								return s.Semibold
							}
							return s.Regular
						}))
					})
				})
			})
		})
	})
}

func (p *wallPage) jump(year int) {
	y := p.layout.Peek().yearTop(year)
	p.scroll.ScrollTo(0, y, ui.Animation{Duration: openTime, Ease: glide})
	p.goal.Set(&yearGoal{year, y})
}

// openTitle leads to the page of a title, taking the cover along.
func (d *desk) openTitle(t app.Title, shelf string) {
	if t.Card.Series.ID != 0 {
		d.openSeries(t.Card.Series.ID, shelf)
		return
	}
	sub := t.Subject()
	if sub.ID <= 0 {
		return
	}
	e := schedule.Entry{ID: sub.ID, Weekday: noWeekday, Title: sub.Title, Original: sub.Original, URL: sub.URL, Cover: sub.CoverURL, Score: sub.Score, Votes: sub.Votes}
	if at, err := time.Parse(time.DateOnly, sub.AirDate); err == nil {
		e.AirDate = at
	}
	d.open(route{page: pageSeries, series: listed(sub.ID), entry: e, shelf: shelf, fromLibrary: true})
}

// Each mounted cell owns its request. Scrolling away cancels even a request
// still waiting for the core's cover limit.
func (p *wallPage) wallCover(it *ui.Store[wallItem]) {
	type need struct {
		address string
		online  bool
	}
	ui.Watch(func() need {
		v := p.prefs.Get()
		return need{it.Get().title.Subject().CoverURL, v.Schedule || v.Metadata}
	}, func(n, _ need) {
		if n.address == "" {
			return
		}
		cover := p.calendarCover(n.address)
		if cover.Peek().file != "" {
			return
		}
		ctx, cancel := context.WithCancel(p.ctx)
		ui.OnCleanup(cancel)
		p.run(func(context.Context) func() {
			file := p.App.CachedCover(n.address)
			if file == "" && n.online && ctx.Err() == nil {
				var err error
				file, err = p.App.SubjectCover(ctx, domain.Subject{CoverURL: n.address})
				if err != nil && ctx.Err() == nil {
					p.Logger.Warn("library cover", "code", domain.CodeOf(err))
				}
			}
			return func() {
				if ctx.Err() == nil && file != "" {
					cover.Set(calendarCover{file: file})
				}
			}
		})
	})
}

// wallTools holds what sets the page up, which is seldom needed.
func (d *desk) wallTools() {
	open := ui.NewSignal(false)
	b := roundButton("海报大小、排序、媒体库文件夹", iconMore, 32, dressing{dress: glassy, open: open.Get}, nil)
	b.Menu(func(m *ui.Menu) {
		m.Item("显示搁置和抛弃").Checked(d.showHidden.Peek()).OnClick(func() { d.showHidden.Set(!d.showHidden.Peek()) })
		m.Item("海报大小…").OnClick(func() { open.Set(true) })
		m.Separator()
		m.Item("同一季按").Disabled(true)
		for _, v := range []struct {
			name string
			sort domain.SeriesSort
		}{{"最近观看", domain.SortRecentWatch}, {"最近添加", domain.SortRecentAdded}, {"番名", domain.SortTitle}} {
			m.Item(v.name).Radio(d.sort.Peek() == v.sort).OnClick(func() { d.sort.Set(v.sort) })
		}
		m.Separator()
		m.Item("媒体库文件夹").OnClick(func() { d.open(route{page: pageFolders}) })
	})
	floating(b, open, ui.Placement{Align: s.End}, 240, func() {
		heading("海报大小")
		size := ui.NewSignal(float64(d.prefs.Peek().PosterWidth))
		ui.Row().Style(s.Height(36), s.NoShrink(true), s.Padding(0, 10), s.Gap(10)).Children(func() {
			glyph(iconGrid, 13)
			slider(size, 160, 280, ui.SliderOptions{Step: 10}).Label("海报大小").AutoFocus().Style(s.Grow(1)).OnChange(func() {
				v := int(size.Peek())
				d.set(func(p *settings.Settings) { p.PosterWidth = v })
			})
			glyph(iconGrid, 18)
		})
	})
}
