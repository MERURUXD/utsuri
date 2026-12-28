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
	p := &wallPage{desk: d, scroll: scroll, dlg: dlg, cells: map[domain.SeriesID]ui.Element{}, goal: ui.NewSignal[*yearGoal](nil)}
	p.layout = ui.NewMemoFunc(func() wallLayout {
		look := wallLookOf(d.room(), d.prefs.Get().PosterWidth)
		return layWall(list.Get().in(filter.Get()), d.captionOf, look, quarterAt(time.Now()), filter.Get())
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
		ui.ScrollView().TrackScroll(scroll).Style(cover).Children(func() {
			ui.Box().Label("番剧").Style(s.NoShrink(true), s.MarginLeft(d.left), s.MarginRight(edge), s.X(d.drift), s.Height(func() s.Length { return s.Px(p.layout.Get().height + wallBottom) })).Children(func() {
				ui.ForStore(func() []wallSection { return p.layout.Get().sections }, func(v wallSection) quarter { return v.quarter }, p.section)
			})
		})
		ui.Show(func() bool { return len(p.layout.Get().years()) > 1 }, p.years)
	})
}

// section is one season. Its name holds to the top until the next one pushes
// it away.
func (p *wallPage) section(row *ui.Store[wallSection]) {
	q := row.Peek().quarter
	label, year, name := "没有首播日期", "日期不明", "其他"
	if q.known() {
		name, year = q.season(), strconv.Itoa(q.year)+" 年"
		label = year[:len(year)-len(" 年")] + " 年" + name + "季"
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
		ui.Column().Style(s.Position(s.Sticky), s.Top(0), s.Width(func() s.Length { return s.Px(p.layout.Get().gutter - 8) }), s.PaddingTop(func() float32 { return p.layout.Get().above - 4 }), s.Align(s.Start)).Children(func() {
			ui.DynamicOn(compact, func(tight bool) {
				large, high, mid, line, gap := float32(34), float32(42), float32(14), float32(20), float32(8)
				if tight {
					large, high, mid, line, gap = 24, 30, 12, 17, 3
				}
				ui.Text(name).Role(ui.RoleHeading).Style(s.FontSize(large), s.FixedLineHeight(high), s.FontWeight(s.Medium), s.TextColor(color))
				ui.Text(year).Style(s.FontSize(mid), s.FixedLineHeight(line), s.TextColor(color), s.FontFeatures("tnum"))
				ui.Text(func() string { return row.Get().summary }).Style(small, s.MarginTop(gap), s.FontFeatures("tnum"))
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
			at := seen.Get()
			lo, hi := float32(at[0]*200), float32(at[1]*200)
			return slices.DeleteFunc(slices.Clone(row.Get().items), func(v wallItem) bool { return v.y+v.size.h+wallText < lo || v.y > hi })
		}, func(v wallItem) domain.SeriesID { return v.id }, p.cell)
	})
}

// cell is a cover with the name and the one line under it.
func (p *wallPage) cell(it *ui.Store[wallItem]) {
	d, id := p.desk, it.Peek().id
	key := coverKey{id, "library"}
	card := func() domain.SeriesCard { return it.Get().title.Card }
	missing := func() bool { c := card(); return c.Playable == 0 && c.Episodes > 0 }
	say := ui.NewMemo(func() caption { return it.Get().caption })
	b := ui.ButtonBase().Group().Label(func() string {
		out := card().Series.Title + "，" + say.Get().text
		if missing() {
			out += "，" + d.missingWord()
		}
		return out
	}).OnClick(func() { d.openTitle(it.Peek().title, "library") })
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
		s.Direction(s.Vertical), s.Align(s.Stretch), s.Justify(s.Start), s.Radius(10), settle)
	b.ContextMenu(func(m *ui.Menu) { d.titleMenu(it.Peek().title, p.dlg)(m) }).Children(func() {
		ui.Box().Style(s.Height(px(func(v wallItem) float32 { return v.size.h })), s.NoShrink(true), s.Radius(10), s.Shadow(rest), raise, s.GroupHover(s.Shadow(lift), s.Y(-3))).Children(func() {
			p.picture(it, key, missing)
			ui.Show(func() bool { return say.Get().play != "" && !missing() }, func() { p.play(it, key, say) })
		})
		ui.Row().Style(s.MarginTop(9), s.Gap(6), s.NoShrink(true)).Children(func() {
			ui.Text(func() string { return card().Series.Title }).TooltipTruncated().Style(cut, s.Shrink(1), s.MinWidth(0), s.FontWeight(s.Semibold), s.TextColor(ink), s.FixedLineHeight(18), s.TextAlign(s.Start),
				s.FontSize(func() float32 {
					size := float32(14)
					if !it.Get().current {
						size--
					}
					if p.layout.Get().compact {
						size--
					}
					return size
				}))
			ui.Show(func() bool { return card().Series.Favorite }, func() { glyph(iconHeartFull, 12).Style(s.TextColor(muted), s.NoShrink(true)) })
		})
		ui.Text(func() string { return say.Get().text }).ContentTransition(ui.ContentTransition{Animation: ui.Animation{Duration: enterTime, Ease: arrive}}).Style(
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
	type look struct {
		file string
		side float32
		size float32 // of the box, for the mark that stands in
	}
	ui.DynamicOn(func() look {
		v := it.Get()
		file := v.title.Card.Series.CoverPath
		if v.id < 0 {
			file = p.calendarCover(v.title.Follow.Subject.CoverURL).Get().file
		}
		// In steps, so that a window being resized does not read them anew all
		// the time.
		return look{file, float32(math.Ceil(float64(v.size.h)/24) * 24), float32(math.Round(float64(v.size.w)/8) * 8)}
	}, func(v look) {
		p.artAt(toneOf(key.series), v.file, v.size, v.size*1.5, v.side).Style(cover, s.Radius(10), carry(key, true))
	})
	ui.Box().PassThrough(true).Style(cover, s.Radius(10), s.BorderWidth(1), s.BorderColor(hairline))
	ui.Show(missing, func() {
		ui.Box().PassThrough(true).Style(cover, s.Radius(10), s.Background(s.RGBA(12, 12, 12, 0.62)))
		ui.Row().Style(s.Position(s.Absolute), s.Left(8), s.Top(8), s.Width(24), s.Height(24), s.Radius(6), center, s.Background(s.RGBA(10, 10, 10, 0.9)), s.TextColor(white)).Children(func() {
			glyph(iconUnplugged, 14)
		})
	})
}

func (p *wallPage) play(it *ui.Store[wallItem], key coverKey, say *ui.Memo[caption]) {
	wide := func() float32 { return min(100, it.Get().size.w-14) }
	b := ui.ButtonBase().TabStop(false).Label(func() string {
		what := say.Get().play
		if what != "重看" {
			what = "播放" + what
		}
		return what + "，" + it.Get().title.Card.Series.Title
	}).OnClick(func() { p.desk.play(app.PlayRequest{SeriesID: key.series}, key) })
	b.Style(s.Position(s.Absolute), s.Left(func() s.Length { return s.Px((it.Get().size.w - wide()) / 2) }), s.Top(func() s.Length { return s.Px(it.Get().size.h*0.42 - 20) }),
		s.Width(func() s.Length { return s.Px(wide()) }), s.Height(40), s.Gap(6), s.Radius(12), s.Background(white), s.TextColor(onWhite), s.FontSize(13), s.FontWeight(s.Semibold), s.Shadow(lift),
		s.Opacity(0), s.GroupHover(s.Opacity(1)), s.Hover(s.Background(s.Hex("#E6E6E6"))), ui.Animate(&ui.Transition{Opacity: true, Colors: true, Animation: ui.Animation{Duration: hoverTime}}))
	b.Children(func() {
		glyph(iconPlay, 15)
		ui.Text(func() string { return say.Get().play }).Style(cut)
	})
}

// move takes the focus to the cover beside or above.
func (p *wallPage) move(id domain.SeriesID, e ui.KeyEvent) bool {
	dx, dy := 0, 0
	switch e.Key {
	case ui.KeyLeft:
		dx = -1
	case ui.KeyRight:
		dx = 1
	case ui.KeyUp:
		dy = -1
	case ui.KeyDown:
		dy = 1
	default:
		return false
	}
	if next, ok := p.cells[p.layout.Peek().beside(id, dx, dy)]; ok {
		next.Focus()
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
	if t.Card.Series.ID != 0 || t.Follow == nil {
		d.openSeries(t.Card.Series.ID, shelf)
		return
	}
	sub := t.Follow.Subject
	e := schedule.Entry{ID: sub.ID, Title: sub.Title, Original: sub.Original, URL: sub.URL, Cover: sub.CoverURL, Score: sub.Score, Votes: sub.Votes}
	if at, err := time.Parse(time.DateOnly, sub.AirDate); err == nil {
		e.AirDate = at
	}
	d.open(route{page: pageSeries, series: listed(sub.ID), entry: e, shelf: shelf})
}

// wallCovers finds the covers of what has no file yet: those fetched before,
// and the others if the user lets the app ask Bangumi.
func (d *desk) wallCovers(list *ui.Signal[*collected]) {
	type need struct {
		addresses []string
		online    bool
	}
	ctx, cancel := context.WithCancel(d.ctx)
	ui.OnCleanup(func() { cancel() })
	ui.WatchFunc(func() need {
		p := d.prefs.Get()
		n := need{online: p.Schedule || p.Metadata}
		if v := list.Get(); v != nil {
			for _, t := range v.titles {
				if t.Card.Series.ID == 0 && t.Follow != nil && t.Follow.Subject.CoverURL != "" {
					n.addresses = append(n.addresses, t.Follow.Subject.CoverURL)
				}
			}
		}
		return n
	}, func(n, _ need) {
		cancel()
		ctx, cancel = context.WithCancel(d.ctx)
		mine := ctx
		wanted := slices.DeleteFunc(slices.Clone(n.addresses), func(a string) bool { return d.calendarCover(a).Peek().file != "" })
		if len(wanted) == 0 {
			return
		}
		d.run(func(context.Context) func() {
			found := map[string]string{}
			for _, a := range wanted {
				found[a] = d.App.CachedCover(a)
			}
			return func() {
				var rest []string
				for _, a := range wanted {
					if file := found[a]; file != "" {
						d.calendarCover(a).Set(calendarCover{file: file})
					} else {
						rest = append(rest, a)
					}
				}
				if n.online && mine.Err() == nil {
					d.fetchCovers(mine, rest)
				}
			}
		})
	}, func(a, b need) bool { return a.online == b.online && slices.Equal(a.addresses, b.addresses) })
}

// wallTools holds what sets the page up, which is seldom needed.
func (d *desk) wallTools() {
	open := ui.NewSignal(false)
	b := roundButton("海报大小、排序、媒体库文件夹", iconMore, barHeight, dressing{dress: glassy, open: open.Get}, func() { open.Set(!open.Peek()) }).HasPopup(ui.PopupMenu)
	floating(b, open, ui.Placement{Align: s.End}, 240, func() {
		heading("海报大小")
		size := ui.NewSignal(float64(d.prefs.Peek().PosterWidth))
		ui.Row().Style(s.Height(36), s.NoShrink(true), s.Padding(0, 10), s.Gap(10)).Children(func() {
			glyph(iconGrid, 13)
			slider(size, 160, 280, ui.SliderOptions{Step: 10}).Label("海报大小").Style(s.Grow(1)).OnChange(func() {
				v := int(size.Peek())
				d.set(func(p *settings.Settings) { p.PosterWidth = v })
			})
			glyph(iconGrid, 18)
		})
		heading("同一季按")
		for _, v := range []struct {
			name string
			sort domain.SeriesSort
		}{{"最近观看", domain.SortRecentWatch}, {"最近添加", domain.SortRecentAdded}, {"番名", domain.SortTitle}} {
			option(v.name, func() bool { return d.sort.Get() == v.sort }, func() { d.sort.Set(v.sort) }, nil)
		}
		ui.Box().Style(s.Height(1), s.NoShrink(true), s.Margin(6, 10), s.Background(hairline))
		ui.ButtonBase().OnClick(func() { open.Set(false); d.open(route{page: pageFolders}) }).Style(
			s.Height(36), s.Padding(0, 10), s.Gap(10), s.Radius(10), s.Justify(s.Start), s.NoShrink(true), s.Width(s.Fill), fadeColors, s.Hover(s.Background(wash))).Children(func() {
			glyph(iconFolders, 18)
			ui.Text("媒体库文件夹").Style(s.FontWeight(s.Medium), cut)
		})
	})
}
