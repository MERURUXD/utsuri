package desktop

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

const (
	historyPart = 300 // plays read at once
	// historySaid is said of a deleted card, with the way back.
	historySaid = "已删除观看记录"
)

// historyView is what the page shows, kept between visits. Its fields belong to
// the main thread, except part, which only the jobs touch. They run one after
// another, so that what is read never misses a change made before it.
type historyView struct {
	list   *ui.Signal[*historyList] // nil until it is read
	failed *ui.Signal[bool]         // while there is no list
	tints  map[string]*ui.Signal[coverLook]
	gone   map[domain.HistoryID]bool // deleted, also while the store is still at it

	last    chan struct{} // closed when the last job is over
	waiting atomic.Bool   // a job will read everything again
	older   bool          // one is reading on
	stuck   bool          // reading on failed: only the user tries again
	clears  int           // confirmed clears, including ones still waiting for the store
	covered bool          // by a player that a card opened: the page does not enter as it goes

	part *app.HistoryPart
}

// historyList is one reading. It is replaced, never changed.
type historyList struct {
	plays []domain.Play // the newest first
	more  bool
}

func newHistoryView() *historyView {
	return &historyView{
		list: ui.NewSignal[*historyList](nil), failed: ui.NewSignal(false),
		tints: map[string]*ui.Signal[coverLook]{}, gone: map[domain.HistoryID]bool{},
	}
}

// historyJob runs work after the jobs before it, and then what it returns on
// the main thread.
func (d *desk) historyJob(work func(context.Context) func()) {
	before, over := d.history.last, make(chan struct{})
	d.history.last = over
	d.run(func(ctx context.Context) func() {
		if before != nil {
			<-before
		}
		done := func() {}
		if ctx.Err() == nil {
			if v := work(ctx); v != nil {
				done = v
			}
		}
		// Posted here and not by run, for the next job may start at once.
		d.c.Post(done)
		close(over)
		return nil
	})
}

// showHistory gives the page what a job has read. Only jobs call it.
func (d *desk) showHistory(part app.HistoryPart) func() {
	d.history.part = &part
	return func() {
		h := d.history
		h.failed.Set(false)
		h.stuck = false
		plays := part.Plays
		if len(h.gone) > 0 {
			plays = slices.DeleteFunc(slices.Clone(plays), func(p domain.Play) bool { return h.gone[p.History.ID] })
		}
		h.list.Set(&historyList{plays, !part.Since.IsZero()})
	}
}

// readHistory reads again what the page has, or its first part.
func (d *desk) readHistory() {
	if !d.history.waiting.CompareAndSwap(false, true) {
		return
	}
	d.historyJob(func(ctx context.Context) func() {
		d.history.waiting.Store(false)
		return d.rereadHistory(ctx)
	})
}

func (d *desk) rereadHistory(ctx context.Context) func() {
	var part app.HistoryPart
	var err error
	if old := d.history.part; old == nil {
		part, err = d.App.HistoryBefore(ctx, time.Time{}, historyPart)
	} else {
		part, err = d.App.HistorySince(ctx, old.Since)
	}
	if err != nil {
		if ctx.Err() == nil {
			d.Logger.Error("read history", "error", err)
		}
		return func() {
			if d.history.list.Peek() == nil {
				d.history.failed.Set(true)
			} else {
				d.failAgain("无法读取观看历史", d.readHistory)
			}
		}
	}
	return d.showHistory(part)
}

// readOlder reads the part that follows.
func (d *desk) readOlder() {
	h := d.history
	if h.older {
		return
	}
	h.older, h.stuck = true, false
	d.historyJob(func(ctx context.Context) func() {
		done := func() {}
		if old := h.part; old != nil && !old.Since.IsZero() {
			part, err := d.App.HistoryBefore(ctx, old.Since, historyPart)
			if err != nil {
				if ctx.Err() == nil {
					d.Logger.Error("read older history", "error", err)
				}
				return func() {
					h.older, h.stuck = false, true
					d.failAgain("无法读取更早的记录", d.readOlder)
				}
			}
			part.Plays = slices.Concat(old.Plays, part.Plays)
			done = d.showHistory(part)
		}
		return func() { h.older = false; done() }
	})
}

// forget deletes the plays behind a card. They leave the page at once and the
// store right after: what waits for its undo to run out would be back after a
// crash, and any other reader would still see it.
func (d *desk) forget(ids []domain.HistoryID) {
	h := d.history
	old := h.list.Peek()
	if len(ids) == 0 || old == nil {
		return
	}
	clears := h.clears
	for _, id := range ids {
		h.gone[id] = true
	}
	h.list.Set(&historyList{slices.DeleteFunc(slices.Clone(old.plays), func(p domain.Play) bool { return h.gone[p.History.ID] }), old.more})
	back := func() {
		for _, id := range ids {
			delete(h.gone, id)
		}
	}
	d.historyJob(func(ctx context.Context) func() {
		rows, err := d.App.DeleteHistory(ctx, ids)
		if err != nil {
			d.Logger.Error("delete history", "error", err)
			return func() {
				back()
				d.fail(failure(err))
				d.readHistory()
			}
		}
		// Later plays of the same episode may no longer be repeats.
		show := d.rereadHistory(ctx)
		return func() {
			show()
			// A late undo would run after the clear already in the queue.
			if h.clears != clears || len(rows) == 0 {
				return
			}
			d.undo(historySaid, func() {
				d.historyJob(func(ctx context.Context) func() {
					if err := d.App.RestoreHistory(ctx, rows); err != nil {
						d.Logger.Error("restore history", "error", err)
						return func() { d.fail(failure(err)) }
					}
					show := d.rereadHistory(ctx)
					return func() { back(); show() }
				})
			})
		}
	})
}

// clearHistory leaves nothing to undo: a card deleted before must not come back
// into an empty history.
func (d *desk) clearHistory() {
	d.history.clears++
	d.c.CloseToast(historySaid)
	d.historyJob(func(ctx context.Context) func() {
		if err := d.App.ClearHistory(ctx); err != nil {
			d.Logger.Error("clear history", "error", err)
			return func() { d.fail(failure(err)) }
		}
		show := d.showHistory(app.HistoryPart{})
		return func() {
			d.c.CloseToast(historySaid)
			clear(d.history.gone)
			show()
		}
	})
}

func (d *desk) historyTools() {
	ask := ui.NewSignal(false)
	ui.Show(func() bool { v := d.history.list.Get(); return v != nil && len(v.plays) > 0 }, func() {
		iconButton("更多", iconMore, barHeight, nil).PopoverMenuButton(func(m *ui.Menu) {
			m.Item("清空观看历史…").Danger().OnClick(func() { ask.Set(true) })
		}, ui.PopoverMenuButtonOptions{Placement: ui.Placement{Align: s.End}})
	})
	ui.AlertDialog(ask, "清空观看历史？", "不影响观看进度，清空后无法恢复",
		ui.AlertButton{Label: "取消"},
		ui.AlertButton{Label: "清空", Destructive: true, OnClick: d.clearHistory})
}

func (d *desk) historyPage() {
	type state uint8
	const (
		waiting state = iota
		failed
		empty
		shown
	)
	// Whatever changes the library can change what a play is called, or whether
	// its file is there. A player reloads it as it closes.
	ui.Watch(func() int {
		if v := d.shelf.Get(); v != nil {
			return v.revision
		}
		return -1
	}, func(int, int) { d.readHistory() })
	ui.DynamicOn(func() state {
		v := d.history.list.Get()
		switch {
		case v == nil && d.history.failed.Get():
			return failed
		case v == nil:
			return waiting
		case len(v.plays) == 0 && !v.more:
			return empty
		}
		return shown
	}, func(st state) {
		if st == waiting {
			d.waiting(func() { newDiary(d).shape() })
			return
		}
		ui.Box().Style(cover, clearing).Children(func() {
			switch st {
			case failed:
				d.blankPage(blank{duo(duoAlert, 48), "无法读取观看历史", "", func() {
					plainButton("重试", iconRefresh, func() {
						d.history.failed.Set(false)
						d.readHistory()
					})
				}})
			case empty:
				d.blankPage(blank{duo(duoClock, 48), "没有观看记录", "", nil})
			default:
				newDiary(d).view()
			}
		})
	})
}

// diarySizes are the sizes of the page.
type diarySizes struct {
	top                    float32
	month                  float32 // below the name of a month
	label                  float32 // width of the date
	number, line, name     float32
	card, picture, gap     float32
	title                  float32
	below                  float32 // a day
	strip, tick, step, max float32
}

var (
	wideDiary = diarySizes{
		top: pageTop, month: 20, label: 104, number: 44, line: 48, name: 14,
		card: 184, picture: 104, gap: gridGap, title: 16, below: 40, strip: 56, tick: 8, step: 5, max: 48,
	}
	smallDiary = diarySizes{
		top: pageTop, month: 16, label: 68, number: 32, line: 36, name: 13,
		card: 164, picture: 92, gap: 12, title: 15, below: 32, strip: 40, tick: 8, step: 4, max: 36,
	}
)

const (
	diaryNameH  = 20 // below the number of a day
	diaryMonthH = 28
	diaryMonths = 16 // more room above a month that is not the first
	diaryTitleH = 24 + 8
	diaryTextH  = 8 + 20 + 20 // below a picture
	diaryRadius = 12
	diaryRow    = 16 // between rows of the same series
	diaryRun    = 24 // between rows of several
	diaryStrip  = 8  // beside the strip of days
	diaryFew    = 3  // days that need no strip
)

func (g diarySizes) cardHeight() float32 { return g.picture + diaryTextH }

// playedKey is what plays of one day share when they are one card: an episode in
// any version, or else a file.
type playedKey struct {
	day     int
	episode domain.EpisodeID
	asset   domain.AssetID
}

// cardKey is the identity of the picture of a card. The same file can show on
// several days, so a stillKey would not do.
type cardKey struct {
	playedKey
	tone tone
}

// diaryCard is a card. The last play of the day decides what it says.
type diaryCard struct {
	key     playedKey
	series  domain.SeriesID
	asset   domain.AssetID
	title   string // of the series, or the name of the file
	name    string
	number  string
	about   string // the title of the episode
	cover   string
	at      string
	done    bool
	stopped time.Duration
	part    float32 // of the length, up to there
	again   bool
	seen    bool
	file    domain.FileState
	x, y    float32
}

func (c diaryCard) tone() tone {
	if c.series == 0 {
		return 0
	}
	return toneOf(c.series)
}

func (c diaryCard) picture() cardKey { return cardKey{c.key, c.tone()} }

type runKey struct {
	series domain.SeriesID
	asset  domain.AssetID
	nth    int
}

// diaryTitle stands over the cards of a series that follow each other.
type diaryTitle struct {
	key     runKey
	text    string
	series  domain.SeriesID
	x, y, w float32
}

type diaryDay struct {
	day    int // as 20261210
	date   time.Time
	name   string
	today  bool
	cards  []diaryCard // from the first one watched to the last
	ids    map[playedKey][]domain.HistoryID
	titles []diaryTitle
	y, h   float32
	head   float32 // where to scroll for it: at the name of its month, if it is under it
}

type diaryMonth struct {
	key  int // as 202612
	text string
	y    float32
}

// diaryPlan is where everything goes. All heights are known, so that days out
// of sight need no elements to be scrolled to.
type diaryPlan struct {
	days   []diaryDay // the last one first
	months []diaryMonth
	height float32
}

func dayNumber(t time.Time) int { return t.Year()*10000 + int(t.Month())*100 + t.Day() }

func monthName(now, t time.Time) string {
	if t.Year() == now.Year() {
		return fmt.Sprintf("%d 月", t.Month())
	}
	return fmt.Sprintf("%d 年 %d 月", t.Year(), t.Month())
}

// diaryDays sorts plays, the newest first, into days and cards. A card keeps the
// place of its first play, so that it does not move when it is watched again.
func diaryDays(plays []domain.Play, now time.Time) []diaryDay {
	var out []diaryDay
	for start := 0; start < len(plays); {
		date := plays[start].History.StartedAt.In(now.Location())
		v := diaryDay{day: dayNumber(date), date: date, ids: map[playedKey][]domain.HistoryID{}}
		end := start
		for end < len(plays) && dayNumber(plays[end].History.StartedAt.In(now.Location())) == v.day {
			end++
		}
		switch n := days(now, date); n {
		case 0, 1, 2:
			v.name, v.today = dayName(now, date), n == 0
		default:
			v.name = weekdays[date.Weekday()]
		}
		at := map[playedKey]int{}
		for i := end - 1; i >= start; i-- {
			c := cardOf(plays[i], v.day, now.Location())
			v.ids[c.key] = append(v.ids[c.key], plays[i].History.ID)
			if n, ok := at[c.key]; ok {
				v.cards[n] = c
				continue
			}
			at[c.key] = len(v.cards)
			v.cards = append(v.cards, c)
		}
		out = append(out, v)
		start = end
	}
	return out
}

func cardOf(p domain.Play, day int, where *time.Location) diaryCard {
	c := diaryCard{
		key: playedKey{day: day, asset: p.History.AssetID}, asset: p.History.AssetID, title: p.Name, name: "待确认",
		at: p.History.StartedAt.In(where).Format("15:04"), again: p.Again, seen: p.Seen, file: p.File,
	}
	if e := p.Episode; e != nil && p.Series != nil {
		c.key = playedKey{day: day, episode: e.ID}
		c.series, c.title, c.cover = p.Series.ID, p.Series.Title, p.Series.CoverPath
		c.name, c.about = episodeName(*e), e.Title
		if e.Number != nil && !e.Kind.Extra() && e.Kind != domain.EpisodeMovie {
			c.number = number(*e.Number)
		}
	}
	if c.done = p.Finished; !c.done {
		c.stopped = p.History.EndPos
		if p.Length > 0 {
			c.part = float32(min(c.stopped.Seconds()/p.Length.Seconds(), 1))
		}
	}
	return c
}

// diaryPlanOf places the days in a page of the given width.
func diaryPlanOf(list []diaryDay, g diarySizes, width float32, now time.Time) *diaryPlan {
	v := &diaryPlan{days: list}
	area := width - g.label
	per := fits(area, g.card, g.gap)
	wide := func(n int) float32 { return float32(n)*(g.card+g.gap) - g.gap }
	y := float32(4)
	for i := range v.days {
		d := &v.days[i]
		d.head = y
		if i == 0 || d.day/100 != v.days[i-1].day/100 {
			if i > 0 {
				y += diaryMonths
			}
			d.head = y
			v.months = append(v.months, diaryMonth{d.day / 100, monthName(now, d.date), y})
			y += diaryMonthH + g.month
		}
		d.y = y
		var x, top, bottom float32
		nth := map[runKey]int{}
		for from := 0; from < len(d.cards); {
			first := d.cards[from]
			k := runKey{series: first.series}
			if k.series == 0 {
				k.asset = first.asset
			}
			to := from + 1
			for to < len(d.cards) && k.series != 0 && d.cards[to].series == k.series {
				to++
			}
			n := to - from
			w := wide(min(n, per))
			if x > 0 && x+w > wide(per)+0.5 {
				x, top = 0, bottom+diaryRun
			}
			// A name can run over unused columns until another title joins the row.
			if x > 0 {
				prev := &d.titles[len(d.titles)-1]
				prev.w = x - g.gap - prev.x
			}
			key := k
			key.nth = nth[k]
			nth[k]++
			d.titles = append(d.titles, diaryTitle{key, first.title, first.series, x, top, area - x})
			for j := range n {
				c := &d.cards[from+j]
				c.x = x + float32(j%per)*(g.card+g.gap)
				c.y = top + diaryTitleH + float32(j/per)*(g.cardHeight()+diaryRow)
				bottom = max(bottom, c.y+g.cardHeight())
			}
			x += w + g.gap
			from = to
		}
		d.h = max(bottom, g.line+diaryNameH)
		y += d.h + g.below
	}
	v.height = y
	return v
}

// dayAt is the day at y, the first one when y is above them all.
func (v *diaryPlan) dayAt(y float32) int {
	day := 0
	for i, d := range v.days {
		if i > 0 && d.y > y {
			break
		}
		day = d.day
	}
	return day
}

func (v *diaryPlan) find(day int) *diaryDay {
	if i := slices.IndexFunc(v.days, func(d diaryDay) bool { return d.day == day }); i >= 0 {
		return &v.days[i]
	}
	return nil
}

// diaryMark is a day, or the name of a month, in the strip.
type diaryMark struct {
	key   int // a day, or a month
	day   int
	text  string // of a month
	label string
	cards int
	y, h  float32
}

func (v *diaryPlan) marks(g diarySizes, now time.Time) []diaryMark {
	var out []diaryMark
	y, year := float32(0), now.Year()
	for i, d := range v.days {
		if i == 0 || d.day/100 != v.days[i-1].day/100 {
			// The strip is too narrow for a year on the same line.
			if d.date.Year() != year {
				year = d.date.Year()
				out = append(out, diaryMark{key: year, day: d.day, text: strconv.Itoa(year), label: fmt.Sprintf("%d 年", year), y: y, h: 29})
				y += 29
				out = append(out, diaryMark{key: d.day / 100, day: d.day, text: fmt.Sprintf("%d 月", d.date.Month()), y: y, h: 21})
				y += 21
			} else {
				out = append(out, diaryMark{key: d.day / 100, day: d.day, text: fmt.Sprintf("%d 月", d.date.Month()), y: y, h: 33})
				y += 33
			}
		}
		out = append(out, diaryMark{key: d.day, day: d.day, label: fmt.Sprintf("%d 月 %d 日，%d 集", d.date.Month(), d.date.Day(), len(d.cards)), cards: len(d.cards), y: y, h: g.tick})
		y += g.tick
	}
	return out
}

// diary is the page with something to show.
type diary struct {
	*desk
	diarySizes func() diarySizes
	scroll     *ui.ScrollState
	plan       *ui.Memo[*diaryPlan]
	top        *ui.Memo[int]   // the day at the top
	aim        *ui.Signal[int] // the day that was chosen in the strip, until the user scrolls on
	turned     *ui.Animated    // the page comes in anew after a long jump
	way        float32         // from there
	pages      *ui.Memo[diarySpan]
}

// diarySpan is the part of the page that has elements.
type diarySpan struct{ from, to float32 }

func newDiary(d *desk) *diary {
	v := &diary{desk: d, scroll: d.scroll("history"), aim: ui.NewSignal(0), turned: ui.NewAnimated(1, ui.Animation{Duration: enterTime, Ease: arrive})}
	v.diarySizes = func() diarySizes {
		if d.room() < smallRoom {
			return smallDiary
		}
		return wideDiary
	}
	return v
}

func (d *diary) width() float32 {
	return d.room() - d.diarySizes().strip - diaryStrip
}

// height is that of the window below the bar.
func (d *diary) height() float32 { return d.c.Size().Get().Height - d.diarySizes().top }

func (d *diary) view() {
	d.plan = ui.NewMemo(func() *diaryPlan {
		v := d.history.list.Get()
		if v == nil {
			return &diaryPlan{}
		}
		now := time.Now()
		return diaryPlanOf(diaryDays(v.plays, now), d.diarySizes(), d.width(), now)
	})
	// Steps keep the days from waking up with every point scrolled.
	d.pages = ui.NewMemo(func() diarySpan {
		h := d.height()
		step := max(h/4, 1)
		at := float32(math.Floor(float64(d.scroll.Y()/step))) * step
		return diarySpan{at - h/2, at + step + h*3/2}
	})
	d.followTop()
	d.followPictures()
	d.followEnd()
	ui.ScrollView().TrackScroll(d.scroll).Style(cover).Children(func() {
		ui.Box().Style(
			s.MarginLeft(d.left), s.X(d.drift), s.MarginTop(func() float32 { return d.diarySizes().top }), s.Width(func() s.Length { return s.Px(d.width()) }), s.NoShrink(true),
			s.Height(func() s.Length {
				// The last day can come to the top as well.
				v := d.plan.Get()
				below := float32(24)
				if n := len(v.days); n > diaryFew {
					below = max(below, d.height()-(v.height-v.days[n-1].head))
				}
				return s.Px(v.height + below)
			}),
			ui.LiveOpacity(d.turned), ui.LivePose(func() s.Transform { return s.Transform{Y: d.way * (1 - d.turned.Get())} }),
		).Children(func() {
			ui.ForStore(func() []diaryMonth { return d.plan.Get().months }, func(m diaryMonth) int { return m.key }, func(m *ui.Store[diaryMonth]) {
				ui.Row().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(func() float32 { return m.Get().y }), s.Height(diaryMonthH), s.Gap(16), settle).Children(func() {
					ui.Text(func() string { return m.Get().text }).Role(ui.RoleHeading).Style(h2, s.FontFeatures("tnum"))
					ui.Box().AccessHidden(true).Style(s.Grow(1), s.Height(1), s.Background(hairline))
				})
			})
			ui.ForStore(func() []diaryDay { return d.plan.Get().days }, func(v diaryDay) int { return v.day }, d.dayRow)
		})
	})
	ui.Show(func() bool { return len(d.plan.Get().days) > diaryFew }, d.strip)
}

// followTop keeps the day that was chosen in the strip lit on the way there,
// and also where the end of the page keeps it from the top.
func (d *diary) followTop() {
	held := func() bool {
		_, _, moving := d.scroll.Target()
		return moving || d.scroll.Y() >= d.scroll.MaxY()-1
	}
	d.top = ui.NewMemo(func() int {
		v := d.plan.Get()
		if aim := d.aim.Get(); aim != 0 && held() && v.find(aim) != nil {
			return aim
		}
		return v.dayAt(d.scroll.Y() + 60)
	})
	ui.Watch(func() bool { return d.aim.Get() != 0 && !held() }, func(over, _ bool) {
		if over {
			d.aim.Set(0)
		}
	})
}

// followEnd reads on before the user gets to the end.
func (d *diary) followEnd() {
	type need struct {
		more  bool
		plays int
	}
	ui.Watch(func() need {
		v := d.history.list.Get()
		if v == nil || !v.more || d.scroll.Y()+3*d.height() < d.plan.Get().height {
			return need{}
		}
		return need{true, len(v.plays)}
	}, func(v, _ need) {
		if v.more && !d.history.stuck {
			d.readOlder()
		}
	})
}

// followPictures asks for the stills around what shows, once the page rests.
func (d *diary) followPictures() {
	needs := ui.NewSignalFunc([]artNeed(nil), slices.Equal[[]artNeed])
	look := func() {
		var near, far []artNeed
		at, h := d.scroll.Y(), d.height()
		for _, v := range d.plan.Get().days {
			if v.y > at+2*h || v.y+v.h < at-h {
				continue
			}
			for _, c := range v.cards {
				n := artNeed{c.series, c.key.episode}
				switch y := v.y + c.y; {
				case n.episode == 0:
				case y < at+h && y+h > at:
					near = append(near, n)
				default:
					far = append(far, n)
				}
			}
		}
		needs.Set(append(near, far...))
	}
	c := ui.Current()
	first := true
	type place struct {
		plan *diaryPlan
		span diarySpan
	}
	ui.Watch(func() place { return place{d.plan.Get(), d.pages.Get()} }, func(place, place) {
		if first {
			first = false
			look()
			return
		}
		ui.OnCleanup(c.After(restTime, look))
	})
	d.followArt(needs.Get)
}

// jump goes to a day of the strip.
func (d *diary) jump(day int) {
	v := d.plan.Peek().find(day)
	if v == nil {
		return
	}
	from, to := ui.Untrack(d.scroll.Y), v.head
	if ui.Untrack(d.c.Preferences).ReduceMotion {
		d.scroll.ScrollTo(0, to)
	} else if far := to - from; max(far, -far) > 2*ui.Untrack(d.height) {
		d.way = 20
		if far < 0 {
			d.way = -20
		}
		d.scroll.ScrollTo(0, to)
		d.turned.Jump(0)
		d.turned.Set(1)
	} else {
		d.scroll.ScrollTo(0, to, ui.Animation{Duration: foldTime, Ease: glide})
	}
	d.aim.Set(day)
}

func (d *diary) dayRow(v *ui.Store[diaryDay]) {
	size := func(f func(diarySizes) float32) func() float32 {
		return func() float32 { return f(d.diarySizes()) }
	}
	row := ui.Box().Role(ui.RoleGroup).Label(func() string { t := v.Get().date; return fmt.Sprintf("%d 月 %d 日", t.Month(), t.Day()) }).Style(
		s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(func() float32 { return v.Get().y }), s.Height(func() s.Length { return s.Px(v.Get().h) }), settle,
	)
	row.Children(func() {
		ui.Show(func() bool {
			v, p := v.Get(), d.pages.Get()
			// Keep the focused day's controls alive until focus leaves or the day is removed.
			return v.y < p.to && v.y+v.h > p.from || row.FocusWithin()
		}, func() {
			// A box of its own, or what it holds would come in as the page scrolls.
			ui.Box().Style(cover).Children(func() {
				color := func(rest s.Color) func() s.Color {
					return func() s.Color {
						if v.Get().today {
							return accent
						}
						return rest
					}
				}
				ui.Text(func() string { return strconv.Itoa(v.Get().date.Day()) }).Style(s.Position(s.Absolute), s.Left(0), s.Top(0),
					s.FontSize(size(func(g diarySizes) float32 { return g.number })), s.FixedLineHeight(size(func(g diarySizes) float32 { return g.line })), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.LetterSpacing(-1), s.TextColor(color(ink)))
				ui.Text(func() string { return v.Get().name }).Style(s.Position(s.Absolute), s.Left(0), s.Top(size(func(g diarySizes) float32 { return g.line })),
					s.FontSize(size(func(g diarySizes) float32 { return g.name })), s.FixedLineHeight(diaryNameH), s.FontWeight(func() s.Weight {
						if v.Get().today {
							return s.Semibold
						}
						return s.Regular
					}), s.TextColor(color(muted)))
				ui.Box().Style(s.Position(s.Absolute), s.Left(size(func(g diarySizes) float32 { return g.label })), s.Right(0), s.Top(0), s.Bottom(0)).Children(func() {
					ui.ForStore(func() []diaryTitle { return v.Get().titles }, func(t diaryTitle) runKey { return t.key }, func(t *ui.Store[diaryTitle]) {
						d.runTitle(v, t)
					})
					ui.ForStore(func() []diaryCard { return v.Get().cards }, func(c diaryCard) playedKey { return c.key }, func(c *ui.Store[diaryCard]) {
						d.card(v, c, func() { d.forget(v.Peek().ids[c.Peek().key]) })
					})
				})
			})
		})
	})
}

func (d *diary) runTitle(day *ui.Store[diaryDay], t *ui.Store[diaryTitle]) {
	place := s.Of(s.Position(s.Absolute), s.Left(func() float32 { return t.Get().x }), s.Top(func() float32 { return t.Get().y }), s.MaxWidth(func() s.Length { return s.Px(t.Get().w) }), s.Height(24), settle)
	text := func() ui.Element {
		return ui.Text(func() string { return t.Get().text }).Style(s.FontSize(func() float32 { return d.diarySizes().title }), s.FixedLineHeight(24), s.FontWeight(s.Semibold), cut, s.MinWidth(0)).TooltipTruncated()
	}
	if id := t.Peek().series; id != 0 {
		b := ui.ButtonBase().Label(func() string { return t.Get().text }).OnClick(func() { d.openSeries(id, "") }).Style(place, s.Radius(4), s.TextColor(ink), s.Hover(s.TextColor(accent)))
		keepCardVisible(b, func() cardSpan {
			return cardSpan{d.scroll, ui.Vertical, day.Get().y + t.Get().y, 24, d.height()}
		})
		b.Children(func() { text() })
		return
	}
	ui.Box().Style(place, s.TextColor(ink)).Children(func() { text() })
}

func (d *diary) card(day *ui.Store[diaryDay], v *ui.Store[diaryCard], forget func()) {
	place := func(f func(diaryCard) float32) func() float32 { return func() float32 { return f(v.Get()) } }
	wide := func() s.Length { return s.Px(d.diarySizes().card) }
	ui.Column().Style(s.Position(s.Absolute), s.Left(place(func(c diaryCard) float32 { return c.x })), s.Top(place(func(c diaryCard) float32 { return c.y })), s.Width(wide), settle).Children(func() {
		d.cardPicture(day, v, wide, forget)
		ui.Row().Style(s.Gap(8), s.MarginTop(8), s.Height(20), s.FontFeatures("tnum")).Children(func() {
			ui.Text(func() string { return v.Get().name }).Style(strong, cut, s.MinWidth(0)).TooltipTruncated()
			ui.Show(func() bool { return v.Get().again }, func() {
				ui.Text("重看").Style(small, s.FontWeight(s.Semibold), s.TextColor(accent), s.NoShrink(true))
			})
			ui.Spacer()
			ui.Text(func() string { return v.Get().at }).Style(small, s.NoShrink(true))
		})
		ui.Text(func() string {
			switch c := v.Get(); {
			case c.file == domain.FileOffline:
				return "硬盘未连接"
			case c.file == domain.FileMissing:
				return "文件缺失"
			case !c.done:
				return "看到 " + clock(c.stopped)
			default:
				return c.about
			}
		}).Style(small, s.Height(20), s.FixedLineHeight(20), s.FontFeatures("tnum"), cut,
			s.When(func() bool { return v.Get().file != domain.FileReady }, s.TextColor(danger))).TooltipTruncated()
	})
}

func (d *diary) cardPicture(day *ui.Store[diaryDay], v *ui.Store[diaryCard], wide func() s.Length, forget func()) {
	// The key is of the day, so it stays while the card does.
	key := v.Peek().picture()
	ready := func() bool { return v.Get().file == domain.FileReady }
	box := ui.Box().Group().Style(s.Width(wide), s.Height(func() s.Length { return s.Px(d.diarySizes().picture) }), s.Radius(diaryRadius), s.Overflow(s.Clip), s.NoShrink(true), carry(key, false))
	box.Children(func() {
		type look struct {
			sizes    diarySizes
			still    domain.Still
			cover    string
			number   string
			unknown  bool
			veil     bool
			disabled bool
		}
		ui.DynamicOn(func() look {
			c := v.Get()
			l := look{sizes: d.diarySizes(), cover: c.cover, number: c.number, unknown: c.series == 0, veil: !c.seen, disabled: c.file != domain.FileReady}
			if c.series != 0 {
				l.still = d.artOf(c.series).Stills[c.key.episode]
			}
			return l
		}, func(l look) {
			ui.Box().Style(cover, s.When(l.disabled, s.Opacity(0.5))).Children(func() {
				d.picture(key.tone, l.sizes, l.still, l.cover, l.number, l.unknown, l.veil)
			})
		})
		ui.Box().PassThrough(true).AccessHidden(true).Style(cover, s.Radius(diaryRadius), s.BorderWidth(1), s.BorderColor(hairline))
		ui.Show(func() bool { return v.Get().part > 0 }, func() {
			part := ui.AnimateTo(func() float32 { return v.Get().part }, ui.Animation{Duration: enterTime, Ease: arrive})
			pictured := ui.NewMemo(func() bool {
				c := v.Get()
				return c.series != 0 && (c.cover != "" || d.artOf(c.series).Stills[c.key.episode].File != "")
			})
			live(ui.Box().PassThrough(true).AccessHidden(true).Style(s.Position(s.Absolute), s.Left(8), s.Right(8), s.Bottom(8), s.Height(4)), func() { part.Get(); pictured.Get() }, func(p *ui.Painter, r ui.Rect) {
				front, back := accent, washDown
				if pictured.Peek() {
					front, _ = onArt.Lookup(p.Theme())
					back = onWhite.Alpha(0.45)
				}
				fillTo(p, r, float64(part.Peek()), 4, back, front)
			})
		})
		hint := s.Of(s.Opacity(0), s.GroupHover(s.Opacity(1)), s.GroupFocusWithin(s.Opacity(1)), fadeOpacity)
		ui.Show(ready, func() {
			play := ui.ButtonBase().Label(func() string { c := v.Get(); return "播放 " + c.title + " " + c.name }).OnClick(func() {
				if c := v.Peek(); c.key.episode != 0 {
					d.history.covered = true
					d.play(app.PlayRequest{EpisodeID: c.key.episode}, key)
				} else {
					d.playAsset(c.asset, key)
				}
			}).Style(cover, center, s.Radius(diaryRadius), s.Background(onWhite.Alpha(0.32)), hint)
			keepCardVisible(play, func() cardSpan {
				return cardSpan{d.scroll, ui.Vertical, day.Get().y + v.Get().y, d.diarySizes().picture, d.height()}
			})
			play.Children(func() {
				ui.Row().Style(center, s.Size(s.Px(36)), s.Radius(18), s.Background(white), s.TextColor(onWhite)).Children(func() { glyph(iconPlay, 16).Style(s.X(1)) })
			})
		})
		inside := hovering(box)
		opacity, hidden := revealAction(func() bool { return inside() || box.FocusWithin() })
		trash := ui.ButtonBase().PassThrough(hidden).Label("删除记录").Tooltip("删除记录").Description(func() string { c := v.Get(); return c.title + " " + c.name }).OnClick(forget)
		keepCardVisible(trash, func() cardSpan {
			return cardSpan{d.scroll, ui.Vertical, day.Get().y + v.Get().y + 8, 32, d.height()}
		})
		over := hovering(trash)
		trash.Style(s.Position(s.Absolute), s.Right(8), s.Top(8), s.Size(s.Px(32)), center, s.Radius(16),
			s.Background(onWhite.Alpha(0.68)), s.TextColor(white), s.Hover(s.Background(onWhite)), opacity,
		).Children(func() { glyph(iconTrash, 16, over).PassThrough(true) })
	})
}

// picture is the still, else the cover beside the number, else the number, else
// the icon of a film.
func (d *diary) picture(t tone, g diarySizes, still domain.Still, file, number string, unknown, veil bool) {
	c := ui.Current()
	digits := func(size, left float32) {
		ui.Row().PassThrough(true).AccessHidden(true).Style(s.Position(s.Absolute), s.Left(left), s.Right(0), s.Top(0), s.Bottom(0), center).Children(func() {
			ui.Text(number).Style(s.FontSize(size), s.FontWeight(s.Semibold), s.TextColor(soft), s.FontFeatures("tnum"))
		})
	}
	back := func(color any) ui.Element {
		b := ui.Box().PassThrough(true).AccessHidden(true)
		if v, ok := color.(func() s.Color); ok {
			return b.Style(cover, s.Background(v), blend)
		}
		return b.Style(cover, s.Background(color.(s.Color)))
	}
	switch {
	case still.File != "":
		back(t.color())
		ui.DynamicOn(c.Scale().Get, func(scale float32) {
			px := int(math.Ceil(float64(g.card * scale)))
			show := func(file string, on func() bool) {
				img := d.gallery.hold(picture{file, px})
				ready := img.Peek() != nil
				ui.Show(func() bool { return on() && img.Get() != nil }, func() {
					in := ui.Image(func() ui.ImageSource { return img.Get() }).Fit(ui.Cover).AccessHidden(true).Style(cover, s.Width(s.Fill), s.Height(s.Fill))
					if !ready {
						in.Style(fade)
					}
				})
			}
			show(still.File, func() bool { return true })
			if veil && still.Veiled != "" {
				show(still.Veiled, func() bool { return d.prefs.Get().BlurStills })
			}
		})
	case file != "":
		tint := d.coverTint(file, t)
		back(func() s.Color {
			v := tint.Get()
			if v == (coverLook{}) {
				return t.color()
			}
			sat := min(max(v.sat*0.5, 0.07), 0.40)
			return s.LightDark(hsl(v.hue, sat, 0.89), hsl(v.hue, sat, 0.23))
		})
		w := float32(math.Round(float64(g.picture * 2 / 3)))
		d.art(t, file, w, g.picture).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(w), s.Height(g.picture))
		digits(24, w)
	case unknown || number == "":
		color := t.color()
		if unknown {
			color = raised
		}
		back(color)
		ui.Row().PassThrough(true).AccessHidden(true).Style(cover, center).Children(func() { glyph(iconFilm, 28).Style(s.TextColor(muted)) })
	default:
		back(t.color())
		digits(28, 0)
	}
}

// coverTint is the color a cover gives to what stands beside it. Every card of a
// series shares it.
func (d *desk) coverTint(file string, t tone) *ui.Signal[coverLook] {
	v := d.history.tints[file]
	if v == nil {
		v = ui.NewSignal(coverLook{})
		d.history.tints[file] = v
		d.resolveCoverLook(file, t, v, func() bool { return true })
	}
	return v
}

// strip has a line for every day, longer the more was watched. It follows the
// page when it is longer than the window.
func (d *diary) strip() {
	came := ui.NewAnimated(1, ui.Animation{Duration: foldTime, Ease: glide})
	if !d.history.covered {
		came.Jump(0)
		came.Set(1)
	}
	d.history.covered = false
	marks := ui.NewMemoFunc(func() []diaryMark { return d.plan.Get().marks(d.diarySizes(), time.Now()) }, slices.Equal[[]diaryMark])
	at := ui.NewScrollState()
	room := func() float32 { return d.height() - 12 }
	ui.Watch(d.top.Get, func(day, _ int) {
		list := marks.Peek()
		i := slices.IndexFunc(list, func(m diaryMark) bool { return m.day == day && m.key == day })
		if i < 0 {
			return
		}
		y, h := list[i].y, ui.Untrack(room)
		if from := ui.Untrack(at.Y); y < from+40 || y > from+h-40 {
			at.ScrollTo(0, max(0, y-h/2), ui.Animation{Duration: foldTime, Ease: glide})
		}
	})
	ui.ScrollView().TrackScroll(at).ScrollbarAxes(false, false).Role(ui.RoleNavigation).Label("按日期跳转").Style(
		s.Position(s.Absolute), s.Right(edge), s.Top(func() float32 { return d.diarySizes().top }), s.Width(func() s.Length { return s.Px(d.diarySizes().strip) }), s.MaxHeight(func() s.Length { return s.Px(room()) }),
	).Children(func() {
		ui.Column().FocusGroup(ui.Vertical).Style(s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			ui.ForStore(marks.Get, func(m diaryMark) int { return m.key }, func(m *ui.Store[diaryMark]) {
				b := ui.ButtonBase().OnClick(func() { d.jump(m.Peek().day) })
				b.Style(s.Width(s.Fill), s.Height(func() s.Length { return s.Px(m.Get().h) }), s.NoShrink(true), s.Justify(s.End), s.Overflow(s.Clip),
					ui.Animate(&ui.Transition{Height: true, Opacity: true, Animation: ui.Animation{Duration: enterTime, Ease: arrive}}), s.Exit(s.Collapse(true)))
				if m.Peek().text != "" {
					d.stripMonth(b, m)
					return
				}
				b.Label(func() string { return m.Get().label }).Tooltip(func() string { return m.Get().label })
				on := func() bool { return d.top.Get() == m.Get().day }
				over := hovering(b)
				long := ui.AnimateTo(func() float32 {
					g := d.diarySizes()
					return min(g.max, 6+float32(m.Get().cards)*g.step)
				}, ui.Animation{Duration: enterTime, Ease: arrive})
				b.Children(func() {
					ui.Box().Style(s.Height(3), s.Radius(1.5), s.NoShrink(true), s.Width(func() s.Length { return s.Px(long.Get() * came.Get()) }), fadeColors, s.Background(func() s.Color {
						switch {
						case on():
							return accent
						case over():
							return ink
						}
						return muted.Alpha(0.52)
					}))
				})
			})
		})
	})
}

func (d *diary) stripMonth(b ui.Element, m *ui.Store[diaryMark]) {
	b.Label(func() string { v := m.Get(); return cmp.Or(v.label, v.text) }).Style(s.Align(s.End), s.Padding(0, 0, 4, 0)).Children(func() {
		here := func() bool {
			top, v := d.top.Get(), m.Get()
			return top/100 == v.key || top/10000 == v.key
		}
		ui.Text(func() string { return m.Get().text }).Style(s.FontSize(12), s.FixedLineHeight(17), s.NoWrap(true), fadeColors, s.TextColor(func() s.Color {
			if here() {
				return ink
			}
			return muted
		}), s.FontWeight(func() s.Weight {
			if here() {
				return s.Semibold
			}
			return s.Regular
		}))
	})
}

// shape is the page before the plays are there.
func (d *diary) shape() {
	g := ui.Untrack(d.diarySizes)
	bar := func(x, y, w, h, r float32) {
		ui.Box().Style(s.Position(s.Absolute), s.Left(x), s.Top(y), s.Width(w), s.Height(h), s.Radius(r), s.Background(wash))
	}
	ui.Box().AccessHidden(true).Style(cover, s.Overflow(s.Clip), fade).Children(func() {
		ui.Box().Style(s.Position(s.Absolute), s.Left(d.left), s.X(d.drift), s.Top(g.top), s.Right(edge), s.Bottom(0)).Children(func() {
			bar(0, 9, 48, 18, 9)
			y := 4 + diaryMonthH + g.month
			per := fits(ui.Untrack(d.width)-g.label, g.card, g.gap)
			for _, n := range []int{2, 3, 2, 1, 3} {
				bar(0, y+7, g.number*1.14, g.number*0.77, 10)
				bar(0, y+g.line+6, 30, 12, 6)
				for i := range min(n, per) {
					x := g.label + float32(i)*(g.card+g.gap)
					bar(x, y+4, 96, 14, 7)
					bar(x, y+diaryTitleH, g.card, g.picture, diaryRadius)
					bar(x, y+diaryTitleH+g.picture+12, 48, 12, 6)
					bar(x, y+diaryTitleH+g.picture+33, 92, 10, 5)
				}
				y += diaryTitleH + g.cardHeight() + g.below
			}
		})
	})
}

// playAsset plays a file that belongs to no episode.
func (d *desk) playAsset(id domain.AssetID, key any) {
	d.run(func(ctx context.Context) func() {
		a, err := d.App.AssetByID(ctx, id)
		return func() {
			switch {
			case err != nil:
				d.fail(failure(err))
			case a.Path == "":
				d.fail("找不到文件，请检查硬盘是否连接")
			default:
				d.history.covered = true
				d.play(app.PlayRequest{Path: a.Path}, key)
			}
		}
	})
}
