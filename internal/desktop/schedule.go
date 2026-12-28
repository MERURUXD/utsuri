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
		case !slices.ContainsFunc(w.Days[:], func(v []schedule.Entry) bool { return len(v) > 0 }):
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

// daySizes are the sizes of the calendar. Positions count from the corner of a
// day, or of an article.
type daySizes struct {
	strip, quiet    float32 // height of the days, and in a week without anything of one's own
	x, y            float32 // the number
	number, line    float32
	name            float32
	beside          [2]float32 // the name after a number of one and of two digits
	besideY, underY float32    // the name beside a number, and below a large one
	grown, lower    float32    // the number of the chosen day

	miniY, miniW, miniH, step  float32
	coverW, coverH, text       float32
	heading, headLine, episode float32
	sub                        float32
	least, gapX, gapY          float32 // of an article
	above, gap                 float32 // of the page below the days
	vacant                     float32 // room above an empty day
}

var (
	wideDays = daySizes{
		strip: 138, quiet: 66, x: 18, y: 14, number: 32, line: 38, name: 14, beside: [2]float32{29, 50}, besideY: 11, underY: 75, grown: 1.5, lower: 12,
		miniY: 64, miniW: 38, miniH: 57, step: 28, coverW: 150, coverH: 225, text: 170, heading: 19, headLine: 27, episode: 14, sub: 13,
		least: 340, gapX: 28, gapY: 24, above: 28, gap: 28, vacant: 168,
	}
	smallDays = daySizes{
		strip: 96, quiet: 48, x: 12, y: 10, number: 24, line: 28, name: 12, beside: [2]float32{21, 37}, besideY: 5, underY: 48, grown: 1.4, lower: 7,
		miniY: 46, miniW: 24, miniH: 36, step: 16, coverW: 96, coverH: 144, text: 110, heading: 15, headLine: 21, episode: 13, sub: 12,
		least: 230, gapX: 16, gapY: 16, above: 20, gap: 20, vacant: 90,
	}
)

const (
	tileMin   = 130
	tileGap   = 16
	cardMin   = 270
	cardGap   = 14
	tileText  = 64  // below the cover of a tile
	coverSide = 240 // the longer side covers are read at, small ones too: they grow into large ones
)

func fits(room, least, gap float32) int { return max(1, int((room+gap)/(least+gap))) }

// calendar is a week of which one day is open.
type calendar struct {
	*desk
	daySizes
	table *ui.Memo[timetable]
	tint  *ui.Signal[s.Color]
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
	d.table = ui.NewMemoFunc(d.timetable, timetable.equal)
	d.tint = ui.NewSignal(raised)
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
	d.followTint()
	ui.ScrollView().TrackScroll(d.scroll("schedule")).Style(cover).Children(func() {
		ui.Box().PassThrough(true).AccessHidden(true).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(func() s.Length { return s.Px(c.Size().Get().Height * 0.52) }),
			s.Background(d.tint.Get), blend).Children(func() {
			ui.Box().Style(cover, ui.GradientFill(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{{Color: groundUp, At: 0}, {Color: ground, At: 1}}}))
		})
		ui.Column().Style(s.PaddingLeft(d.left), s.X(d.drift), s.PaddingTop(func() float32 {
			if d.miniY < 60 {
				return pageTop - 6
			}
			return pageTop
		}), s.PaddingBottom(48)).Children(func() {
			ui.Column().Style(s.Width(func() s.Length { return s.Px(d.room()) })).Children(func() {
				d.strip()
				d.below()
			})
		})
	})
}

// followTint takes the color behind the page from the first cover of the day.
func (d *calendar) followTint() {
	type source struct {
		calendarCover
		tone tone
		none bool
	}
	look := ui.NewSignal(coverLook{})
	turn := 0
	ui.Watch(func() source {
		t, day := d.table.Get(), d.day.Get()
		for _, list := range [][]show{t.mine[day], t.others[day]} {
			if len(list) > 0 {
				return source{d.coverOf(list[0]), list[0].tone(), false}
			}
		}
		return source{none: true}
	}, func(v, _ source) {
		turn++
		mine := turn
		look.Set(coverLook{}) // so that the same look as before counts as new
		switch {
		case v.none:
			d.tint.Set(raised)
		case v.missing:
			d.tint.Set(v.tone.color())
		case v.file != "":
			d.resolveCoverLook(v.file, v.tone, look, func() bool { return mine == turn })
		}
	})
	ui.Watch(look.Get, func(v, _ coverLook) {
		if v != (coverLook{}) {
			sat := min(max(v.sat*0.5, 0.07), 0.40)
			d.tint.Set(s.LightDark(hsl(v.hue, sat, 0.89), hsl(v.hue, sat, 0.23)))
		}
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
			s.Radius(16), s.Background(surface), s.Shadow(rest), s.X(func() float32 { return at.Get() * d.cell() }))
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
	// The number of the chosen day is large, but not where there would be
	// nothing beside it.
	k := ui.AnimateTo(func() float32 { return number01(on() && !d.quietWeek() && !(d.whole && d.folded.Get())) }, ui.Animation{Duration: openTime, Ease: glide})
	between := func(a, b float32) float32 { return a + (b-a)*k.Get() }
	first := s.Of()
	if d.whole {
		n := day - ui.Untrack(d.table.Get).today
		first = arriving(0, 8, time.Duration(max(n, -n))*30*time.Millisecond)
	}
	b := ui.ButtonBase().Role(ui.RoleRadio).Checked(on).Label(func() string {
		return fmt.Sprintf("%d 月 %d 日，%s", date().Month(), date().Day(), name())
	}).OnClick(func() { d.day.Set(day) })
	over := hovering(b)
	b.Style(s.Width(func() s.Length { return s.Px(d.cell()) }), s.Height(high), s.NoShrink(true), s.Radius(16)).Children(func() {
		underlay(over, on, 16)
		ui.Box().PassThrough(true).Style(cover, first).Children(func() {
			color := func(rest s.Color) func() s.Color {
				return func() s.Color {
					if today() {
						return accent
					}
					return rest
				}
			}
			ui.Text(func() string { return strconv.Itoa(date().Day()) }).Style(s.Position(s.Absolute), s.Left(d.x), s.Top(d.y), s.Origin(0, 0),
				s.Y(func() float32 { return between(0, d.lower) }), s.Scale(func() float32 { return between(1, d.grown) }),
				s.FontSize(d.number), s.FixedLineHeight(d.line), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.TextColor(color(ink)))
			ui.Text(name).Style(s.Position(s.Absolute), s.Left(d.x), s.Top(d.y), s.NoWrap(true),
				s.X(func() float32 { return between(d.beside[min(1, date().Day()/10)], 0) }), s.Y(func() float32 { return between(d.besideY, d.underY) }),
				s.FontSize(d.name), s.FixedLineHeight(20), s.FontWeight(func() s.Weight {
					if today() {
						return s.Semibold
					}
					return s.Regular
				}), s.TextColor(color(muted)))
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
		return list[:min(len(list), 1+int(max(0, d.cell()-d.x-d.miniW-6)/d.step))]
	}, func(list []show) {
		for i, v := range list {
			d.picture(func() show { return v }, d.miniW, d.miniH, 6, func() {
				ui.Text(string([]rune(v.entry.Title)[:1])).Style(s.FontSize(d.miniW*0.47), s.FontWeight(s.Semibold), s.TextColor(soft), s.MarginTop(d.miniH*0.16))
			}, s.Of(s.Left(d.x+float32(i)*d.step), s.Top(d.miniY), s.Width(d.miniW), s.Height(d.miniH), s.Shadow(func() s.BoxShadow {
				return s.BoxShadow{Spread: 2, Color: d.tint.Get().Mix(ground, 0.21)}
			})))
		}
	}, slices.Equal[[]show])
}

// picture is a cover that flies to wherever else the same one shows next. A nil
// mark is the icon of a film.
func (d *calendar) picture(v func() show, w, h, radius float32, mark func(), place s.Attr) {
	type look struct {
		calendarCover
		tone tone
		key  coverKey
	}
	ui.DynamicOn(func() look { v := v(); return look{d.coverOf(v), v.tone(), v.key()} }, func(l look) {
		var el ui.Element
		switch {
		case l.file != "":
			el = d.artAt(l.tone, l.file, w, h, coverSide)
		case l.missing:
			el = sleeve(l.tone, w, h, mark)
		default:
			el = sleeve(l.tone, w, h, func() {})
		}
		el.Style(s.Position(s.Absolute), s.Radius(radius), carry(l.key, true), place)
	})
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
			ui.Column().Style(s.PaddingTop(d.vacant), s.Align(s.Center), arriving(way, 0, 0)).Children(func() {
				ui.Box().AccessHidden(true).Style(s.MarginBottom(18)).Children(duo(duoCalendar, 48))
				ui.Text("这一天没有放送").Role(ui.RoleHeading).Style(h2, s.TextAlign(s.Center))
			})
			return
		}
		in := func(delay time.Duration, y float32) s.Attr {
			if unfolding {
				return arriving(0, y, delay)
			}
			return arriving(way, 0, 0)
		}
		if !unfolding && way == 0 {
			in = func(time.Duration, float32) s.Attr { return s.Of() }
		}
		d.dayView(p.day, in)
		unfolding = false
	})
}

// dayView shows one's own series with their episodes, then everything else that
// is on. Each part comes in as in says: later ones wait longer.
func (d *calendar) dayView(day int, in func(delay time.Duration, y float32) s.Attr) {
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
			ui.Column().Style(s.Gap(14)).Children(func() {
				ui.Show(func() bool { return len(mine()) > 0 }, func() {
					ui.Text(func() string { return "其他 " + plural(len(others()), "部") }).Role(ui.RoleHeading).
						Style(s.FontSize(18), s.FontWeight(s.Semibold), s.FixedLineHeight(26), in(80*time.Millisecond, 20))
				})
				// Without any picture they would be a wall of the same icon.
				bare := func() bool {
					return !slices.ContainsFunc(others(), func(v show) bool { return !d.coverOf(v).missing })
				}
				ui.DynamicOn(bare, func(bare bool) {
					least, gapX, gapY := float32(tileMin), float32(tileGap), float32(22)
					if bare {
						least, gapX, gapY = cardMin, cardGap, cardGap
					}
					ui.Box().Style(s.Columns(func() s.TrackList { return s.Repeat(fits(d.room(), least, gapX), s.Fr(1)) }), s.GapX(gapX), s.GapY(gapY)).Children(func() {
						ui.ForStore(others, id, func(v *ui.Store[show]) {
							come := in(100*time.Millisecond+25*time.Millisecond*place(others, v.Peek(), 8), 20)
							if bare {
								d.card(v, come)
							} else {
								d.tile(v, come)
							}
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

func (d *calendar) article(v *ui.Store[show], day int, in s.Attr) {
	week := func() weekly { return d.weekly(v.Get(), d.table.Get().date(day)) }
	line := func(text func() string, style ...s.Attr) {
		ui.Show(func() bool { return text() != "" }, func() { ui.Text(text).Style(style...).Style(cut) })
	}
	ui.Box().Style(s.Height(d.coverH), s.MinWidth(0), settle).Children(func() {
		ui.ButtonBase().Label(func() string { return v.Get().entry.Title }).OnClick(func() { d.openShow(v.Peek()) }).Style(
			s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(d.coverW), s.Height(d.coverH), s.Radius(12), raise, s.Hover(s.Y(-3)), s.Pressed(s.Y(-1)),
		).Children(func() { d.picture(v.Get, d.coverW, d.coverH, 12, nil, s.Insets(0)) })
		ui.Column().Style(s.PaddingLeft(d.text), s.Height(s.Fill), s.Justify(s.Center), s.Align(s.Start), in).Children(func() {
			ui.Text(func() string { return v.Get().entry.Title }).Role(ui.RoleHeading).Style(s.FontSize(d.heading), s.FixedLineHeight(d.headLine), s.FontWeight(s.Bold), s.MaxLines(3)).TooltipTruncated()
			ui.Box().Style(s.Height(8), s.NoShrink(true))
			line(func() string {
				if n := week().number; n > 0 {
					return "第 " + number(n) + " 集"
				}
				return ""
			}, s.FontSize(d.episode), s.FixedLineHeight(21), s.FontWeight(s.Semibold), s.TextColor(soft))
			line(func() string {
				if w := week(); w.number > 0 {
					return w.title
				}
				return d.facts(v.Get())
			}, s.FontSize(d.sub), s.FixedLineHeight(19), s.TextColor(muted))
			ui.DynamicOn(func() weekly { return weekly{state: week().state, episode: week().episode} }, func(w weekly) { d.standing(v, day, w) })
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
	ui.Row().Style(s.Height(32), s.MarginTop(6), s.Gap(7), s.FontSize(14), s.TextColor(muted), s.NoShrink(true)).Children(func() {
		switch w.state {
		case airReady:
			// The label lines up with the text above, not the shape around it.
			button("播放", dressing{dress: link, icon: iconPlay}, func() { d.play(app.PlayRequest{EpisodeID: w.episode}, v.Peek().key()) }).
				Label(func() string { return "播放《" + v.Get().entry.Title + "》" }).Style(s.MarginLeft(-7))
		case airOffered:
			button("待选择", dressing{dress: link, trail: iconChevronRight}, func() { d.choose(v.Peek(), d.table.Peek().date(day)) }).Style(s.MarginLeft(-10))
		case airSeen:
			note(iconChecked, "看过")
		case airMissing:
			note(iconUnplugged, d.missingWord())
		case airLoading:
			note(nil, "正在下载")
		case airAwaited:
			note(nil, "等待发布")
		}
	})
}

func (d *calendar) tile(v *ui.Store[show], in s.Attr) {
	ui.Box().Style(s.MinWidth(0), settle).Children(func() {
		ui.ButtonBase().Group().Label(func() string { return v.Get().entry.Title }).OnClick(func() { d.openShow(v.Peek()) }).Style(
			s.Direction(s.Vertical), s.Align(s.Stretch), s.Justify(s.Start), s.Width(s.Fill), s.Radius(10), in,
		).Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.AspectRatio(2.0/3), s.NoShrink(true), raise, s.GroupHover(s.Y(-3))).Children(func() {
				d.picture(v.Get, 133, 200, 10, nil, s.Insets(0))
			})
			ui.Column().Style(s.Height(tileText), s.PaddingTop(9), s.Gap(2), s.NoShrink(true)).Children(func() {
				ui.Text(func() string { return v.Get().entry.Title }).Style(s.FontSize(13), s.FixedLineHeight(18), s.FontWeight(s.Semibold), s.MaxLines(2), s.TextAlign(s.Start)).TooltipTruncated()
				ui.Text(func() string { return d.facts(v.Get()) }).Style(small, cut, s.TextAlign(s.Start))
			})
		})
	})
}

func (d *calendar) card(v *ui.Store[show], in s.Attr) {
	ui.Box().Style(s.MinWidth(0), settle).Children(func() {
		ui.Box().Style(in).Children(func() {
			ui.ButtonBase().Label(func() string { return v.Get().entry.Title }).OnClick(func() { d.openShow(v.Peek()) }).Style(
				s.Direction(s.Vertical), s.Align(s.Stretch), s.Justify(s.Center), s.Width(s.Fill), s.Height(76), s.Padding(0, 16), s.Gap(2), s.Radius(14),
				s.Background(surface), s.Shadow(rest), raise, s.Hover(s.Shadow(lift), s.Y(-2)), s.Pressed(s.Y(0)),
			).Children(func() {
				ui.Text(func() string { return v.Get().entry.Title }).Style(strong, cut, s.TextAlign(s.Start)).TooltipTruncated()
				ui.Text(func() string { return d.facts(v.Get()) }).Style(small, cut, s.TextAlign(s.Start))
			})
		})
	})
}

// shape is a day before its entries are there.
func (d *calendar) shape() {
	bar := func(w s.Length, h float32) {
		ui.Box().Style(s.Width(w), s.Height(h), s.Radius(h/2), s.Background(wash))
	}
	ui.Column().AccessHidden(true).Style(s.PaddingTop(d.above), s.Gap(d.gap), fade).Children(func() {
		ui.Box().Style(s.Columns(func() s.TrackList { return s.Repeat(fits(d.room(), d.least, d.gapX), s.Fr(1)) }), s.GapX(d.gapX), s.GapY(d.gapY)).Children(func() {
			for range fits(ui.Untrack(d.room), d.least, d.gapX) {
				ui.Row().Style(s.Gap(d.text - d.coverW)).Children(func() {
					ui.Box().Style(s.Width(d.coverW), s.Height(d.coverH), s.Radius(12), s.NoShrink(true), s.Background(wash))
					ui.Column().Style(s.Gap(12)).Children(func() { bar(s.Px(120), 18); bar(s.Px(56), 12); bar(s.Px(88), 12) })
				})
			}
		})
		ui.Column().Style(s.Gap(14)).Children(func() {
			ui.Row().Style(s.Height(26)).Children(func() { bar(s.Px(84), 16) })
			ui.DynamicOn(func() int { return fits(d.room(), tileMin, tileGap) }, func(n int) {
				ui.Box().Style(s.Columns(s.Repeat(n, s.Fr(1))), s.GapX(tileGap)).Children(func() {
					for range n {
						ui.Column().Style(s.Gap(10)).Children(func() {
							ui.Box().Style(s.Width(s.Fill), s.AspectRatio(2.0/3), s.Radius(10), s.Background(wash))
							bar(s.Percent(84), 12)
							bar(s.Percent(60), 10)
						})
					}
				})
			})
		})
	})
}

const airingH = 64

// airing is an entry in the row of the home page.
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

func plural(n int, unit string) string { return strconv.Itoa(n) + " " + unit }
