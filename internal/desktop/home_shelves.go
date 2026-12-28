package desktop

import (
	"context"
	"slices"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

const (
	posterMin = 125 // of a shelf that fills the width
	posterGap = 16
)

func (d *desk) homeShelves(leads *ui.Memo[[]lead], row func() bool) {
	table := ui.NewMemoFunc(d.timetable, timetable.equal)
	columns := func() int { return fits(d.room(), posterMin, posterGap) }
	kind := func() leadKind {
		if v := leads.Get(); len(v) > 0 {
			return v[0].kind
		}
		return leadStarted
	}
	popular := ui.NewMemoFunc(func() []show {
		w := d.week.Get()
		if w == nil || !d.prefs.Get().Schedule {
			return nil
		}
		mine := map[int]bool{}
		for _, day := range table.Get().mine {
			for _, v := range day {
				mine[v.entry.ID] = true
			}
		}
		var out []show
		for _, e := range rank(w.Week, byWatchers) {
			if !mine[e.ID] && len(out) < columns() {
				out = append(out, show{entry: e})
			}
		}
		return out
	}, slices.Equal[[]show])
	d.followShelfCovers(table.Get, popular.Get)

	// The row already says when each of them comes.
	ui.Show(func() bool {
		return kind() != leadWaiting && d.prefs.Get().Schedule && (d.weekComing() || !table.Get().quiet())
	}, func() {
		ui.Column().Style(settle).Children(func() {
			shelfHead("本周更新", "放送日历", func() { d.open(route{page: pageSchedule}) })
			ui.DynamicOn(d.weekComing, func(coming bool) {
				if coming {
					d.waiting(d.weekShape)
				} else {
					d.comingWeek(table.Get)
				}
			})
		})
	})
	// Of a library that nobody has begun, the row shows what came last.
	ui.Show(func() bool { return len(d.shelf.Get().added) > 0 && !(kind() == leadAdded && row()) }, func() {
		ui.Column().Style(settle).Children(func() {
			const shelf = "最近添加"
			shelfHead(shelf, "全部", func() { d.open(route{page: pageLibrary}) })
			dlg := d.newEditDialog()
			posterShelf(columns, func() []domain.SeriesCard {
				list := d.shelf.Get().added
				return list[:min(len(list), columns())]
			}, func(c domain.SeriesCard) domain.SeriesID { return c.Series.ID }, func(v *ui.Store[domain.SeriesCard]) {
				ui.DynamicOnFunc(v.Get, func(c domain.SeriesCard) {
					id, sub := c.Series.ID, plural(c.Episodes, "集")
					if c.Playable == 0 && c.Episodes > 0 {
						sub = d.missingWord()
					}
					posterTile(c.Series.Title+"，"+status(c), c.Series.Title, sub, func() {
						d.artAt(toneOf(id), c.Series.CoverPath, 133, 200, coverSide).Style(cover, s.Radius(12), carry(coverKey{id, shelf}, true))
					}, func() { d.openSeries(id, shelf) }).ContextMenu(d.seriesMenu(c, dlg))
				}, sameCard)
			})
		})
	})
	ui.Show(func() bool { return len(popular.Get()) > 0 }, func() {
		ui.Column().Style(settle).Children(func() {
			shelfHead("当季热门", "探索", func() { d.open(route{page: pageExplore}) })
			posterShelf(columns, popular.Get, func(v show) int { return v.entry.ID }, func(v *ui.Store[show]) {
				ui.DynamicOn(v.Get, func(v show) {
					posterTile(v.entry.Title, v.entry.Title, people(v.entry.Doing)+"在看", func() { d.showCover(v, 133, 200, 12) }, func() { (&calendar{desk: d}).openShow(v) })
				})
			})
		})
	})
}

func sameCard(a, b domain.SeriesCard) bool {
	return a.Series.ID == b.Series.ID && a.Series.Title == b.Series.Title && a.Series.CoverPath == b.Series.CoverPath && a.Series.Favorite == b.Series.Favorite &&
		a.Episodes == b.Episodes && a.Playable == b.Playable && status(a) == status(b)
}

func shelfHead(title, more string, do func()) {
	ui.Row().Style(s.Height(32), s.NoShrink(true)).Children(func() {
		ui.Text(title).Role(ui.RoleHeading).Style(h2, s.Grow(1))
		button(more, dressing{dress: link, trail: iconChevronRight}, do)
	})
}

// posterShelf is a single line of covers as wide as the page.
func posterShelf[T any, K comparable](columns func() int, items func() []T, key func(T) K, tile func(*ui.Store[T])) {
	ui.Box().Style(s.Columns(func() s.TrackList { return s.Repeat(columns(), s.Fr(1)) }), s.GapX(posterGap), s.PaddingTop(8), s.PaddingBottom(12)).Children(func() {
		ui.ForStore(items, key, func(v *ui.Store[T]) {
			ui.Box().Style(s.MinWidth(0), settle).Children(func() { tile(v) })
		})
	})
}

func posterTile(label, title, sub string, picture func(), do func()) ui.Element {
	return ui.ButtonBase().Group().Label(label).OnClick(do).Style(
		s.Direction(s.Vertical), s.Align(s.Stretch), s.Justify(s.Start), s.Width(s.Fill), s.Radius(12),
	).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.AspectRatio(2.0/3), s.NoShrink(true), s.Radius(12), raise, s.GroupHover(s.Shadow(lift), s.Y(-3))).Children(picture)
		ui.Text(title).Style(strong, cut, s.MarginTop(9), s.TextAlign(s.Start)).TooltipTruncated()
		ui.Text(sub).Style(small, cut, s.TextAlign(s.Start))
	})
}

// showCover is the cover of an entry, which flies to its page.
func (d *desk) showCover(v show, w, h, radius float32) {
	ui.DynamicOn(func() calendarCover { return d.coverOf(v) }, func(c calendarCover) {
		var el ui.Element
		switch {
		case c.file != "":
			el = d.artAt(v.tone(), c.file, w, h, coverSide)
		case c.missing:
			el = sleeve(v.tone(), w, h, nil)
		default:
			el = sleeve(v.tone(), w, h, func() {})
		}
		el.Style(cover, s.Radius(radius), carry(v.key(), true))
	})
}

// followShelfCovers fetches the covers of what the library does not have.
func (d *desk) followShelfCovers(table func() timetable, popular func() []show) {
	type need struct {
		addresses []string
		week      time.Time // a new week is a new try
	}
	ui.WatchFunc(func() need {
		var n need
		if w := d.week.Get(); w != nil {
			n.week = w.FetchedAt
		}
		mine := table().mine
		for _, list := range append(mine[:], popular()) {
			for _, v := range list {
				if v.file == "" && v.entry.Cover != "" && !slices.Contains(n.addresses, v.entry.Cover) {
					n.addresses = append(n.addresses, v.entry.Cover)
				}
			}
		}
		return n
	}, func(n, _ need) {
		ctx, cancel := context.WithCancel(d.ctx)
		ui.OnCleanup(cancel)
		d.fetchCovers(ctx, slices.DeleteFunc(slices.Clone(n.addresses), func(address string) bool {
			return d.calendarCover(address).Peek() != calendarCover{}
		}))
	}, func(a, b need) bool { return a.week.Equal(b.week) && slices.Equal(a.addresses, b.addresses) })
}

// weekComing reports whether the first download of the calendar is on its way.
func (d *desk) weekComing() bool {
	w := d.week.Get()
	return w != nil && w.busy && w.FetchedAt.IsZero()
}

type weekSizes struct{ w, h, gap float32 }

func (d *desk) weekSizes() weekSizes {
	if d.room() < smallRoom {
		return weekSizes{72, 108, 20}
	}
	return weekSizes{97, 146, 30}
}

const weekInner = 12 // between the covers of a day

func (d *desk) weekDays(dates []time.Time, count func(i int) int, covers func(i int, z weekSizes)) {
	ui.DynamicOn(d.weekSizes, func(z weekSizes) {
		// What scrolls away passes under the sidebar.
		ui.Row().Label("本周更新").TrackScroll(d.scroll("home/week")).ScrollbarAxes(false, false).Style(
			s.Overflow(s.ScrollX), s.Gap(z.gap), s.Align(s.Start), s.MarginLeft(func() float32 { return -d.left() }), s.MarginRight(-edge),
			s.PaddingLeft(d.left), s.PaddingRight(edge), s.PaddingTop(4), s.PaddingBottom(12),
		).Children(func() {
			for i, day := range dates {
				n := count(i)
				if n == 0 {
					continue
				}
				name, tint, side, weight := weekdays[day.Weekday()], ink, muted, s.Regular
				if days(time.Now(), day) == 0 {
					name, tint, side, weight = "今天", accent, accent, s.Semibold
				}
				ui.Column().Label(name).Style(s.NoShrink(true), s.Width(float32(n)*(z.w+weekInner)-weekInner)).Children(func() {
					ui.Row().Style(s.Gap(8), s.Height(40), s.NoShrink(true)).Children(func() {
						ui.Text(strconv.Itoa(day.Day())).Style(s.FontSize(32), s.FixedLineHeight(38), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.TextColor(tint))
						ui.Text(name).Style(s.FontSize(14), s.FixedLineHeight(20), s.FontWeight(weight), s.TextColor(side), s.MarginTop(10))
					})
					ui.Row().Style(s.Gap(weekInner), s.MarginTop(8), s.Align(s.Start)).Children(func() { covers(i, z) })
				})
			}
		})
	})
}

// comingWeek is one's own series of seven days from today. Days without any
// are left out.
func (d *desk) comingWeek(table func() timetable) {
	type item struct {
		show
		date   string
		day    int
		weekly weekly
	}
	items := func() []item {
		t, now := table(), time.Now()
		var airing map[int]app.SeasonEpisode
		if a := d.front.ahead.Get(); a != nil {
			airing = a.airing
		}
		var out []item
		for i := range 7 {
			date := now.AddDate(0, 0, i)
			for _, v := range t.mine[(t.today+i)%7] {
				e, known := airing[v.entry.ID]
				out = append(out, item{v, date.Format(time.DateOnly), i, d.airingOn(v, date, e, known)})
			}
		}
		return out
	}
	ui.DynamicOnFunc(items, func(list []item) {
		if len(list) == 0 {
			return
		}
		now := time.Now()
		dates, on := make([]time.Time, 7), make([][]item, 7)
		for i := range dates {
			dates[i] = now.AddDate(0, 0, i)
		}
		for _, v := range list {
			on[v.day] = append(on[v.day], v)
		}
		d.weekDays(dates, func(i int) int { return len(on[i]) }, func(i int, z weekSizes) {
			for _, v := range on[i] {
				d.weekTile(v.show, v.weekly, i == 0, z)
			}
		})
	}, slices.Equal[[]item])
}

func (d *desk) weekTile(v show, w weekly, today bool, z weekSizes) {
	word, urgent := d.weekWord(w, today)
	label := v.entry.Title
	if word != "" {
		label += "，" + word
	}
	tint, weight := muted, s.Medium
	if urgent {
		tint, weight = accent, s.Semibold
	}
	ui.ButtonBase().Group().Label(label).OnClick(func() { (&calendar{desk: d}).openShow(v) }).Style(
		s.Direction(s.Vertical), s.Align(s.Stretch), s.Justify(s.Start), s.Width(z.w), s.NoShrink(true), s.Radius(10),
	).Children(func() {
		ui.Box().Style(s.Width(z.w), s.Height(z.h), s.NoShrink(true), s.Radius(10), raise, s.GroupHover(s.Shadow(lift), s.Y(-3))).Children(func() { d.showCover(v, z.w, z.h, 10) })
		ui.Text(v.entry.Title).Style(s.FontSize(13), s.FixedLineHeight(18), s.FontWeight(s.Semibold), s.MarginTop(8), cut, s.TextAlign(s.Start)).TooltipTruncated()
		ui.Text(word).Style(small, s.FontWeight(weight), s.TextColor(tint), cut, s.TextAlign(s.Start))
	})
}

// weekWord says of today's episodes where they are, of later ones their number.
func (d *desk) weekWord(w weekly, today bool) (word string, urgent bool) {
	switch w.state {
	case airReady:
		return "可以播放", true
	case airOffered:
		return "待选择", true
	case airSeen:
		return "看过", false
	case airLoading:
		return "正在下载", false
	case airMissing:
		return d.missingWord(), false
	case airAwaited:
		if today {
			return "等待发布", false
		}
	}
	if w.number > 0 {
		return "第 " + number(w.number) + " 集", false
	}
	return "", false
}

// weekShape is the week before anything of it is known.
func (d *desk) weekShape() {
	now := time.Now()
	dates := make([]time.Time, 5)
	for i := range dates {
		dates[i] = now.AddDate(0, 0, i)
	}
	ui.Box().AccessHidden(true).Style(fade).Children(func() {
		d.weekDays(dates, func(i int) int { return []int{3, 1, 2, 2, 1}[i] }, func(i int, z weekSizes) {
			for range []int{3, 1, 2, 2, 1}[i] {
				ui.Box().Style(s.Width(z.w), s.Height(z.h), s.Radius(10), s.NoShrink(true), s.Background(raised), s.MarginBottom(43))
			}
		})
	})
}
