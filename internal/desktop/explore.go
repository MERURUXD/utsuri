package desktop

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/schedule"
	"utsuri/internal/settings"
)

// ranking is an order of what is on air.
type ranking uint8

const (
	byWatchers ranking = iota
	byScore
)

const (
	enoughVotes = 50 // a score of fewer says little
	rankedMax   = 60
)

// ranked reports whether there is anything to put in order.
func (d *desk) ranked() bool {
	w := d.week.Get()
	return d.prefs.Get().Schedule && w != nil && w.Complete() && len(rank(w.Week, byWatchers)) > 0
}

func rank(w schedule.Week, by ranking) []schedule.Entry {
	var out []schedule.Entry
	seen := map[int]bool{}
	for _, day := range w.Days {
		for _, e := range day {
			ok := e.Doing > 0
			if by == byScore {
				ok = e.Score > 0 && e.Votes >= enoughVotes
			}
			if ok && !seen[e.ID] {
				seen[e.ID] = true
				out = append(out, e)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b schedule.Entry) int {
		if by == byScore {
			return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(b.Votes, a.Votes))
		}
		return cmp.Compare(b.Doing, a.Doing)
	})
	return out[:min(len(out), rankedMax)]
}

func (d *desk) rankChoice() {
	chosen := ui.NewSignal(int(d.rank.Peek()))
	segments(chosen, "排序", segment{name: "热度"}, segment{name: "评分"})
	ui.Watch(chosen.Get, func(i, _ int) { d.rank.Set(ranking(i)) })
}

// explorePage shows what is on air this season, by how many people follow it
// or by its score. It reads the same download as the calendar.
func (d *desk) explorePage() {
	type state struct{ on, ready, busy, failed bool }
	ui.DynamicOn(func() state {
		w := d.week.Get()
		return state{d.prefs.Get().Schedule, d.ranked(), w != nil && w.busy, w != nil && w.failed != nil}
	}, func(st state) {
		switch {
		case !st.on:
			d.blankPage(blank{duo(duoCompass, 48), "探索未开启", "从 Bangumi 获取放送数据，不会上传媒体库和观看记录", func() {
				accentButton("开启", iconExplore, func() {
					d.set(func(v *settings.Settings) { v.Schedule = true })
					d.loadWeek(false)
				})
			}})
		case st.ready:
			d.rankedList()
		case st.busy:
			d.waiting(d.rankedShape)
		case st.failed:
			d.blankPage(blank{duo(duoAlert, 48), "加载失败", "请检查网络", func() {
				plainButton("重试", iconRefresh, func() { d.loadWeek(true) })
			}})
		default:
			d.blankPage(blank{duo(duoCompass, 48), "暂无榜单", "", nil})
		}
	})
}

const (
	rankedW   = 330
	rankedH   = 84
	rankedGap = 14
)

// columns is how many cards fit beside each other, and their width.
type columns struct {
	n int
	w float32
}

func (d *desk) columns() columns {
	n := max(1, int((d.room()+rankedGap)/(rankedW+rankedGap)))
	return columns{n, float32(int((d.room() - rankedGap*float32(n-1)) / float32(n)))}
}

func (d *desk) rankedList() {
	way := float32(0)
	ui.DynamicOn(d.rank.Get, func(by ranking) {
		in := fade
		if way != 0 {
			in = from(way*(2*float32(by)-1), 0)
		}
		way = 16
		ui.ScrollView().TrackScroll(d.scroll("explore/"+strconv.Itoa(int(by)))).Style(cover, in).Children(func() {
			type layout struct {
				columns
				v *week
			}
			ui.DynamicOn(func() layout { return layout{d.columns(), d.week.Get()} }, func(l layout) {
				if l.v == nil {
					return
				}
				ui.Row().Style(s.Wrap(true), s.Gap(rankedGap), s.Align(s.Start), s.PaddingTop(pageTop+choicesH+4), s.PaddingBottom(48), s.PaddingRight(edge-1), s.PaddingLeft(d.edge)).Children(func() {
					for i, e := range rank(l.v.Week, by) {
						d.rankedCard(l.v, e, i+1, l.w, by)
					}
				})
			})
		})
	})
}

func (d *desk) rankedCard(v *week, e schedule.Entry, place int, w float32, by ranking) {
	id := v.owned[e.ID]
	facts := []string{weekdays[e.Weekday] + "播出"}
	watchers, score := people(e.Doing)+"在看", fmt.Sprintf("%.1f 分", e.Score)
	if by == byScore {
		facts = append([]string{fmt.Sprintf("%s人评过", tenThousands(e.Votes))}, facts...)
	} else if e.Score > 0 && e.Votes >= enoughVotes {
		facts = append([]string{score}, facts...)
	}
	main := watchers
	if by == byScore {
		main = score
	}
	card := ui.ButtonBase().Label(fmt.Sprintf("第 %d，%s，%s", place, e.Title, main)).OnClick(func() { d.openEntry(v, e) })
	over := hovering(card)
	card.Style(s.Width(w), s.Height(rankedH), s.Radius(16), s.Padding(0, 16, 0, 0), s.NoShrink(true), s.Justify(s.Start), s.Background(surface), s.Shadow(rest),
		raise, s.Hover(s.Shadow(lift), s.Y(-2)), s.Pressed(s.Y(0)), s.When(id != 0, s.Background(toneOf(id).color()))).Children(func() {
		tint := muted
		if place <= 3 {
			tint = accent
		}
		ui.Text(strconv.Itoa(place)).Style(s.Width(58), s.NoShrink(true), s.TextAlign(s.Center), s.FontSize(24), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.TextColor(tint))
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(2), s.Align(s.Start)).Children(func() {
			ui.Text(e.Title).Style(strong, cut)
			ui.Row().Style(s.Gap(10), s.FontSize(12), s.FixedLineHeight(18)).Children(func() {
				ui.Text(main).Style(s.FontWeight(s.Semibold), s.TextColor(ink), s.NoShrink(true))
				for _, f := range facts {
					ui.Text(f).Style(s.TextColor(muted), cut)
				}
			})
		})
		lead := iconExternal
		if id != 0 {
			lead = iconFollowed
		}
		glyph(lead, 15, over).Style(s.TextColor(muted), s.When(id != 0, s.TextColor(accent)))
	})
}

// rankedShape is the list before its entries are there.
func (d *desk) rankedShape() {
	ui.DynamicOn(d.columns, func(c columns) {
		ui.Row().AccessHidden(true).Style(cover, s.Overflow(s.Clip), s.Wrap(true), s.Gap(rankedGap), s.AlignContent(s.Start), s.PaddingTop(pageTop+choicesH+4), s.PaddingRight(edge-1), s.PaddingLeft(d.edge), fade).Children(func() {
			for range c.n * 5 {
				ui.Box().Style(s.Width(c.w), s.Height(rankedH), s.Radius(16), s.NoShrink(true), s.Background(wash))
			}
		})
	})
}

func people(n int) string { return tenThousands(n) + "人" }

// tenThousands writes a number the way it is read: 12,345 is 1.2 万.
func tenThousands(n int) string {
	if n < 10000 {
		return strconv.Itoa(n) + " "
	}
	return strconv.FormatFloat(float64(n/1000)/10, 'f', -1, 64) + " 万"
}
