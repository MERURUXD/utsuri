package desktop

import (
	"fmt"
	"slices"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/schedule"
	"utsuri/internal/settings"
)

func hasBroadcasts(w schedule.Week) bool {
	return slices.ContainsFunc(w.Days[:], func(v []schedule.Entry) bool { return len(v) > 0 })
}

func (d *desk) schedulePage() {
	type state uint8
	const (
		off state = iota
		failed
		empty
		shown // also while it loads, so that the days stay as the rest comes
	)
	ui.DynamicOn(func() state {
		w := d.week.Get()
		switch {
		case !d.prefs.Get().Schedule:
			return off
		case w == nil || w.busy && w.FetchedAt.IsZero():
			return shown
		case w.FetchedAt.IsZero():
			return failed
		case !hasBroadcasts(w.Week):
			return empty
		}
		return shown
	}, func(st state) {
		switch st {
		case off:
			d.blankPage(blank{wireWeek, "放送日历未开启", "从 Bangumi 获取放送数据，不会上传媒体库和观看记录", func() {
				accentButton("开启", iconCalendar, func() {
					d.set(func(v *settings.Settings) { v.Schedule = true })
					d.loadWeek(false)
				})
			}})
		case failed:
			d.blankPage(blank{duo(duoAlert, 48), "加载失败", "请检查网络", func() {
				plainButton("重试", iconRefresh, func() { d.loadWeek(true) })
			}})
		case empty:
			d.blankPage(blank{duo(duoCalendar, 48), "本周暂无放送", "", nil})
		default:
			ui.DynamicOn(func() bool { return d.room() < smallRoom }, func(small bool) {
				g := wideDays
				if small {
					g = smallDays
				}
				(&calendar{desk: d, daySizes: g}).view()
			})
		}
	})
}

// smallRoom is where the calendar changes to its smaller sizes.
const smallRoom = 820

// A quiet week needs only a weekday and a date. On other weeks the strip
// also leaves room for the small covers, or the selected day's larger date.
type daySizes struct {
	top, strip, quiet             float32
	name, nameLine, number, line  float32
	miniY, miniW, miniH, step     float32
	coverW, coverH, inset, insetY float32
	heading, headLine, sub        float32
	least, gapX, gapY             float32
	above, gap                    float32
}

var (
	wideDays = daySizes{
		top: pageTop, strip: 120, quiet: 68, name: 13, nameLine: 20, number: 28, line: 32,
		miniY: 64, miniW: 32, miniH: 48, step: 24, coverW: 128, coverH: 192, inset: 20, insetY: 24,
		heading: 20, headLine: 28, sub: 14, least: 352, gapX: 32, gapY: 24, above: 28, gap: 32,
	}
	smallDays = daySizes{
		top: pageTop - 4, strip: 92, quiet: 48, name: 12, nameLine: 16, number: 22, line: 24,
		miniY: 48, miniW: 24, miniH: 36, step: 16, coverW: 88, coverH: 132, inset: 12, insetY: 4,
		heading: 16, headLine: 20, sub: 13, least: 272, gapX: 16, gapY: 16, above: 16, gap: 16,
	}
)

func fits(room, least, gap float32) int { return max(1, int((room+gap)/(least+gap))) }

// calendar is a week of which one day is open.
type calendar struct {
	*desk
	daySizes
	table *ui.Memo[timetable]
	tint  *ui.Memo[s.Color]
	// folded holds everything in the days until it unfolds from there, which
	// happens once. With whole, the days come in first.
	folded *ui.Signal[bool]
	whole  bool
}

func (d *calendar) ready() bool { w := d.week.Get(); return w != nil && !w.FetchedAt.IsZero() }

// open is the day whose covers are large, -1 for none.
func (d *calendar) open() int {
	if d.folded.Get() || !d.ready() {
		return -1
	}
	return d.day.Get()
}

func (d *calendar) quietWeek() bool { return d.ready() && d.table.Get().quiet() }

func (d *calendar) view() {
	c := ui.Current()
	d.table = ui.NewMemoFunc(func() timetable { return d.timetableFor(d.week.Get()) }, timetable.equal)
	still := d.unfolded || ui.Untrack(c.Preferences).ReduceMotion
	d.folded = ui.NewSignal(!still)
	if still {
		d.unfolded = d.unfolded || ui.Untrack(d.ready)
	} else {
		d.whole = ui.Untrack(d.ready)
		wait := frameTime
		if d.whole {
			wait = unfoldWait
		}
		ui.Watch(d.ready, func(on, _ bool) {
			if on {
				d.unfolded = true
				ui.OnCleanup(c.After(wait, func() { d.folded.Set(false) }))
			}
		})
	}
	d.matchWeek() // the week may have turned since
	d.followCovers(d.table.Get)
	d.tint = d.showTint(pageSchedule, func() (show, bool) {
		t, day := d.table.Get(), d.day.Get()
		for _, list := range [][]show{t.mine[day], t.others[day]} {
			if len(list) > 0 {
				return list[0], true
			}
		}
		return show{}, false
	})
	ui.ScrollView().TrackScroll(d.scroll("schedule")).Style(cover).Children(func() {
		d.showBackdrop(d.tint)
		ui.Column().Style(s.PaddingLeft(d.left), s.X(d.drift), s.PaddingTop(d.daySizes.top), s.PaddingBottom(48)).Children(func() {
			ui.Column().Style(s.Width(func() s.Length { return s.Px(d.room()) })).Children(func() {
				d.strip()
				ui.Column().Busy(func() bool { return !d.ready() }).Children(d.below)
			})
		})
	})
}

func (d *calendar) cell() float32 { return d.room() / 7 }

// strip is the row of days.
func (d *calendar) strip() {
	high := func() s.Length {
		if d.quietWeek() {
			return s.Px(d.quiet)
		}
		return s.Px(d.daySizes.strip)
	}
	at := ui.AnimateTo(func() float32 { return float32(d.day.Get()) }, slide)
	ui.Row().Role(ui.RoleRadioGroup).Label("选一天").FocusGroup(ui.Horizontal).Style(s.Height(high), s.NoShrink(true)).Children(func() {
		ui.Box().PassThrough(true).AccessHidden(true).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Width(func() s.Length { return s.Px(d.cell()) }), s.Height(high),
			d.stripSelection(), s.X(func() float32 { return at.Get() * d.cell() }))
		for day := range 7 {
			d.dayCell(day, high)
		}
	})
}

func (d *calendar) dayCell(day int, high func() s.Length) {
	on := func() bool { return d.day.Get() == day }
	today := func() bool { return d.table.Get().today == day }
	name := func() string {
		if today() {
			return "今天"
		}
		return weekdays[d.table.Get().weekday(day)]
	}
	date := func() time.Time { return d.table.Get().date(day) }
	// Only the selected date grows into the space left by its small covers.
	k := ui.AnimateTo(func() float32 { return number01(on() && !d.quietWeek() && !(d.whole && d.folded.Get())) }, ui.Animation{Duration: openTime, Ease: glide})
	first := s.Of()
	if d.whole {
		n := day - ui.Untrack(d.table.Get).today
		first = arriving(0, 8, time.Duration(max(n, -n))*30*time.Millisecond)
	}
	b := ui.ButtonBase().Role(ui.RoleRadio).Checked(on).Label(func() string {
		return fmt.Sprintf("%d 月 %d 日，%s", date().Month(), date().Day(), name())
	}).OnClick(func() { d.day.Set(day) })
	over := hovering(b)
	b.Style(s.Width(func() s.Length { return s.Px(d.cell()) }), s.Height(high), s.NoShrink(true), s.Radius(stripRadius)).Children(func() {
		underlay(over, on, stripRadius)
		ui.Box().PassThrough(true).Style(cover, first).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.PaddingTop((d.quiet-d.nameLine-d.line)/2),
				s.Y(func() float32 { return k.Get() * (d.daySizes.strip - d.quiet - d.line/2) / 2 })).Children(func() {
				ui.Text(name).Style(s.NoWrap(true), s.FontSize(d.name), s.FixedLineHeight(d.nameLine), s.FontWeight(s.Medium), s.TextColor(func() s.Color {
					if today() {
						return accent
					}
					if on() {
						return ink
					}
					return muted
				}))
				ui.Text(func() string { return strconv.Itoa(date().Day()) }).Style(s.FontSize(d.number), s.FixedLineHeight(d.line), s.FontWeight(s.Semibold),
					s.FontFeatures("tnum"), s.Origin(0.5, 0), s.Scale(func() float32 { return 1 + 0.5*k.Get() }), s.TextColor(func() s.Color {
						if today() {
							return accent
						}
						if !on() && d.ready() && d.table.Get().shows(day) == 0 {
							return muted
						}
						return ink
					}))
			})
			d.minis(day)
		})
	})
}

// minis are one's own series of a day that is not open.
func (d *calendar) minis(day int) {
	ui.DynamicOnFunc(func() []show {
		if d.open() == day {
			return nil
		}
		list := d.table.Get().mine[day]
		return list[:min(len(list), 1+int(max(0, d.cell()-d.miniW-16)/d.step))]
	}, func(list []show) {
		for i, v := range list {
			d.showPicture(func() show { return v }, show.key, d.miniW, d.miniH, 8, func() {
				for _, initial := range v.entry.Title {
					ui.Text(string(initial)).Style(s.FontSize(d.miniW*0.47), s.FontWeight(s.Semibold), s.TextColor(soft), s.MarginTop(d.miniH*0.16))
					break
				}
			}, s.Of(s.Left(func() s.Length {
				width := d.miniW + float32(len(list)-1)*d.step
				return s.Px((d.cell()-width)/2 + float32(i)*d.step)
			}), s.Top(d.miniY), s.Width(d.miniW), s.Height(d.miniH), s.Shadow(func() s.BoxShadow {
				return s.BoxShadow{Spread: 2, Color: d.tint.Get().Mix(d.c.Theme().Resolve(ground), 0.32)}
			})))
		}
	}, slices.Equal[[]show])
}

// below is what the open day has.
func (d *calendar) below() {
	type part struct {
		loading, folded, vacant bool
		day                     int
	}
	last, unfolding := d.day.Peek(), false
	ui.DynamicOn(func() part {
		switch {
		case !d.ready():
			return part{loading: true}
		case d.folded.Get():
			return part{folded: true}
		}
		day := d.day.Get()
		return part{day: day, vacant: d.table.Get().shows(day) == 0}
	}, func(p part) {
		switch {
		case p.loading:
			d.waiting(d.shape)
			return
		case p.folded:
			unfolding = true
			return
		}
		way := float32(0)
		if p.day != last {
			way = 16
			if p.day < last {
				way = -way
			}
		}
		last = p.day
		if p.vacant {
			// An empty day completes the opening too. Picking a day with
			// shows afterward should not replay the staggered entrance.
			unfolding = false
			ui.Column().Style(s.PaddingTop(func() float32 { return max(48, (d.c.Size().Get().Height-400)*0.32) }), s.Align(s.Center), arriving(way, 0, 0)).Children(func() {
				ui.Box().AccessHidden(true).Style(s.MarginBottom(16)).Children(duo(duoCalendar, 48))
				ui.Text("这一天没有放送").Role(ui.RoleHeading).Style(h2, s.TextAlign(s.Center))
			})
			return
		}
		in := func(delay time.Duration, y float32) entrance {
			if unfolding {
				return arrival(0, y, delay)
			}
			if way == 0 {
				return entrance{style: s.Of()}
			}
			return entrance{style: arriving(way, 0, 0)}
		}
		d.dayView(p.day, in)
		unfolding = false
	})
}

// dayView shows one's own series with their episodes, then everything else that
// is on. Each part comes in as in says: later ones wait longer.
func (d *calendar) dayView(day int, in func(delay time.Duration, y float32) entrance) {
	mine := func() []show { return d.table.Get().mine[day] }
	others := func() []show { return d.table.Get().others[day] }
	id := func(v show) int { return v.entry.ID }
	// Not every row of the first time waits longer than the one before it.
	place := func(list func() []show, v show, most int) time.Duration {
		i := slices.IndexFunc(ui.Untrack(list), func(o show) bool { return id(o) == id(v) })
		return time.Duration(min(max(i, 0), most))
	}
	ui.Column().Style(s.PaddingTop(d.above), s.Gap(d.gap)).Children(func() {
		ui.Show(func() bool { return len(mine()) > 0 }, func() {
			ui.Box().Style(s.Columns(func() s.TrackList { return s.Repeat(fits(d.room(), d.least, d.gapX), s.Fr(1)) }), s.GapX(d.gapX), s.GapY(d.gapY)).Children(func() {
				ui.ForStore(mine, id, func(v *ui.Store[show]) {
					d.article(v, day, in(200*time.Millisecond+40*time.Millisecond*place(mine, v.Peek(), 5), 8))
				})
			})
		})
		ui.Show(func() bool { return len(others()) > 0 }, func() {
			ui.Column().Style(s.Gap(8)).Children(func() {
				ui.Show(func() bool { return len(mine()) > 0 }, func() {
					ui.RichText(func() {
						ui.Text("其他 ")
						ui.Text(func() string { return plural(len(others()), "部") }).Style(s.TextColor(muted), s.FontSize(14), s.FontWeight(s.Medium), s.FontFeatures("tnum"))
					}).Role(ui.RoleHeading).Style(h3, in(80*time.Millisecond, 20).style)
				})
				// Without any picture they would be a wall of the same icon.
				bare := func() bool {
					return !slices.ContainsFunc(others(), func(v show) bool { return !d.coverOf(v).missing })
				}
				ui.DynamicOn(bare, func(bare bool) {
					wall := showWall{desk: d.desk, key: show.key, facts: d.facts, open: d.openShow}
					d.showColumns(bare).Children(func() {
						ui.ForStore(others, id, func(v *ui.Store[show]) {
							come := in(100*time.Millisecond+25*time.Millisecond*place(others, v.Peek(), 8), 20)
							wall.cell(v, bare, come)
						})
					})
				})
			})
		})
	})
}

// openShow leads to the page of a series, taking the cover along.
func (d *calendar) openShow(v show) {
	if v.id != 0 {
		d.openSeries(v.id, v.key().shelf)
	} else if d.prefs.Peek().Schedule {
		d.desk.open(route{page: pageSeries, series: v.series(), entry: v.entry, shelf: v.key().shelf})
	}
}

// facts say what people make of a series.
func (d *calendar) facts(v show) string {
	if d.table.Get().debut(v.entry) {
		return weekdays[v.entry.Weekday] + "首播"
	}
	out := ""
	if v.entry.Score > 0 && v.entry.Votes >= enoughVotes {
		out = fmt.Sprintf("%.1f 分", v.entry.Score)
	}
	if v.entry.Doing > 0 {
		if out != "" {
			out += "　"
		}
		out += people(v.entry.Doing) + "在看"
	}
	return out
}

func (d *calendar) article(v *ui.Store[show], day int, in entrance) {
	week := ui.NewMemo(func() weekly { return d.weekly(v.Get(), d.table.Get().date(day)) })
	title := func() string { return v.Get().entry.Title }
	detail := func() string {
		if w := week.Get(); w.number > 0 {
			return w.title
		}
		return d.facts(v.Get())
	}
	ui.Row().Style(s.Height(d.coverH), s.MinWidth(0), s.Gap(d.inset), settle).Children(func() {
		ui.ButtonBase().Label(title).OnClick(func() { d.openShow(v.Peek()) }).ContextMenu(d.showMenu(v)).Style(
			s.Width(d.coverW), s.Height(d.coverH), s.NoShrink(true), s.Radius(tileRadius), raise,
			s.Hover(s.Shadow(lift), s.Y(-3)), s.Pressed(s.Shadow(s.BoxShadow{}), s.Y(-1)),
		).Children(func() { d.showPicture(v.Get, show.key, d.coverW, d.coverH, tileRadius, nil, s.Insets(0)) })
		in.apply(ui.Column()).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(s.Fill), s.Padding(d.insetY, 0), s.Align(s.Start)).Children(func() {
			ui.Text(title).Role(ui.RoleHeading).Style(s.Width(s.Fill), s.FontSize(d.heading), s.FixedLineHeight(d.headLine), s.FontWeight(s.Bold), s.MaxLines(2), s.Balance(true)).TooltipTruncated()
			ui.Show(func() bool { return week.Get().number > 0 }, func() {
				ui.Text(func() string { return "第 " + number(week.Get().number) + " 集" }).Style(strong, cut, s.MarginTop(8), s.FontFeatures("tnum"), s.TextColor(soft))
			})
			ui.Show(func() bool { return detail() != "" }, func() {
				ui.Text(detail).Style(s.Width(s.Fill), cut, s.MarginTop(4), s.FontSize(d.sub), s.FixedLineHeight(20), s.TextColor(muted)).TooltipTruncated()
			})
			ui.Box().Style(s.Grow(1))
			ui.DynamicOn(func() weekly {
				w := week.Get()
				return weekly{state: w.state, episode: w.episode, missing: w.missing}
			}, func(w weekly) { d.standing(v, day, w) })
		})
	})
}

// standing says where the episode is, with the step there is to take.
func (d *calendar) standing(v *ui.Store[show], day int, w weekly) {
	note := func(icon *mark, text string) {
		if icon != nil {
			glyph(icon, 16)
		}
		ui.Text(text).Style(s.FontWeight(s.Medium))
	}
	if w.state == airUnknown {
		return
	}
	ui.Row().Style(s.Height(32), s.Gap(8), s.FontSize(d.sub), s.TextColor(muted), s.NoShrink(true)).Children(func() {
		switch w.state {
		case airReady:
			button("播放", dressing{dress: secondary, icon: iconPlay}, func() { d.play(app.PlayRequest{EpisodeID: w.episode}, v.Peek().key()) }).
				Label(func() string { return "播放《" + v.Get().entry.Title + "》" }).Style(s.TextColor(accent))
		case airOffered:
			button("待选择", dressing{dress: secondary, trail: iconChevronRight}, func() { d.choose(v.Peek(), d.table.Peek().date(day)) }).
				Description(func() string { return v.Get().entry.Title }).Style(s.TextColor(accent))
		case airSeen:
			note(iconChecked, "看过")
		case airMissing:
			note(iconUnplugged, w.missing)
		case airLoading:
			note(nil, "正在下载")
		case airAwaited:
			note(nil, "等待发布")
		}
	})
}

// shape is a day before its entries are there.
func (d *calendar) shape() {
	ui.Column().AccessHidden(true).Style(s.PaddingTop(d.above), s.Gap(d.gap), fade).Children(func() {
		ui.DynamicOn(func() int { return fits(d.room(), d.least, d.gapX) }, func(n int) {
			ui.Box().Style(s.Columns(s.Repeat(n, s.Fr(1))), s.GapX(d.gapX)).Children(func() {
				for range n {
					ui.Row().Style(s.Gap(d.inset)).Children(func() {
						ui.Box().Style(s.Width(d.coverW), s.Height(d.coverH), s.Radius(tileRadius), s.NoShrink(true), s.Background(wash))
						ui.Column().Style(s.Grow(1), s.Basis(0), s.Height(d.coverH), s.Padding(d.insetY+4, 0), s.Gap(12)).Children(func() {
							showBar(s.Percent(76), 16)
							showBar(s.Px(56), 12)
							showBar(s.Percent(62), 12)
							ui.Box().Style(s.Grow(1))
							showBar(s.Px(76), 28)
						})
					})
				}
			})
		})
		ui.Column().Style(s.Gap(8)).Children(func() {
			ui.Row().Style(s.Height(24)).Children(func() { showBar(s.Px(84), 16) })
			d.wallShape(1)
		})
	})
}

func plural(n int, unit string) string { return strconv.Itoa(n) + " " + unit }
