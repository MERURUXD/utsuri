package desktop

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/schedule"
	"utsuri/internal/settings"
)

func (d *desk) schedulePage() {
	type state struct{ on, ready, busy bool }
	ui.DynamicOn(func() state {
		w := d.week.Get()
		return state{d.prefs.Get().Schedule, w != nil && !w.FetchedAt.IsZero(), w != nil && w.busy}
	}, func(st state) {
		switch {
		case !st.on:
			d.blankPage(blank{wireWeek, "放送日历未开启", "从 Bangumi 获取放送数据，不会上传媒体库和观看记录", func() {
				accentButton("开启", iconCalendar, func() {
					d.set(func(v *settings.Settings) { v.Schedule = true })
					d.loadWeek(false)
				})
			}})
		case st.ready:
			d.calendar()
		case st.busy:
			d.waiting(d.calendarShape)
		default:
			d.blankPage(blank{duo(duoAlert, 48), "加载失败", "请检查网络", func() {
				plainButton("重试", iconRefresh, func() { d.loadWeek(true) })
			}})
		}
	})
}

func (d *desk) calendar() {
	ui.DynamicOn(func() float32 {
		n := max(140, (d.room()-6*16)/7)
		return float32(int(n/4) * 4)
	}, func(w float32) {
		ui.ScrollView().TrackScroll(d.scroll("schedule")).Style(cover).Children(func() {
			ui.Row().TrackScroll(d.scroll("schedule/days")).ScrollbarAxes(false, false).Style(s.Overflow(s.ScrollX), s.Width(s.Fill), s.Align(s.Start), s.Gap(16), s.PaddingTop(pageTop+4), s.PaddingBottom(40), s.PaddingRight(edge), s.PaddingLeft(d.edge)).Children(func() {
				ui.DynamicOn(d.week.Get, func(v *week) {
					if v == nil {
						return
					}
					today := time.Now().Weekday()
					for i := range 7 {
						day := time.Weekday((i + 1) % 7)
						ui.Column().Style(s.Width(w), s.NoShrink(true), s.Gap(12)).Children(func() {
							name := weekdays[day]
							tint := muted
							if day == today {
								name, tint = "今天，"+name, accent
							}
							ui.Text(name).Role(ui.RoleHeading).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(tint), s.FixedLineHeight(24))
							for _, e := range ownedFirst(v, day) {
								d.airing(v, e, w)
							}
						})
					}
				})
			})
		})
	})
}

const airingH = 64

func (d *desk) airing(v *week, e schedule.Entry, w float32) {
	id := v.owned[e.ID]
	ui.ButtonBase().Label(e.Title).Tooltip(e.Title).OnClick(func() { d.openEntry(v, e) }).Style(
		s.Width(w), s.Height(airingH), s.Radius(12), s.Padding(0, 12), s.Gap(8), s.NoShrink(true), s.Justify(s.Start), s.Background(surface), s.Shadow(rest),
		raise, s.Hover(s.Shadow(lift), s.Y(-2)), s.Pressed(s.Y(0)), s.When(id != 0, s.Background(toneOf(id).color())),
	).Children(func() {
		ui.Text(e.Title).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.TextColor(ink), s.FontSize(13), s.FontWeight(s.Semibold), s.LineHeight(1.4), s.MaxLines(2), s.TextAlign(s.Start))
		if id != 0 {
			glyph(iconFollowed, 15).Style(s.TextColor(accent))
		}
	})
}

// calendarShape is the calendar before its entries are there.
func (d *desk) calendarShape() {
	ui.Row().AccessHidden(true).Style(cover, s.Overflow(s.Clip), s.Align(s.Start), s.Gap(16), s.PaddingTop(pageTop+4), s.PaddingRight(edge), s.PaddingLeft(d.edge), fade).Children(func() {
		for i := range 7 {
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(140), s.Gap(12)).Children(func() {
				ui.Row().Style(s.Height(24)).Children(func() { ui.Box().Style(s.Width(36), s.Height(12), s.Radius(6), s.Background(wash)) })
				for range 3 + i*5%4 {
					ui.Box().Style(s.Height(airingH), s.Radius(12), s.Background(wash))
				}
			})
		}
	})
}

func plural(n int, unit string) string { return strconv.Itoa(n) + " " + unit }
