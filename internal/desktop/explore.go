package desktop

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
	"utsuri/internal/schedule"
	"utsuri/internal/settings"
)

// ranking is an order of what there is to explore.
type ranking uint8

const (
	byWatchers ranking = iota
	byScore
)

const enoughVotes = 50 // a score of fewer says little

// rank puts a week in order. By score it leaves out what has too few votes.
func rank(w schedule.Week, by ranking) []schedule.Entry {
	var out []schedule.Entry
	seen := map[int]bool{}
	for _, day := range w.Days {
		for _, e := range day {
			if !seen[e.ID] && (by == byWatchers || e.Score > 0 && e.Votes >= enoughVotes) {
				seen[e.ID] = true
				out = append(out, e)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b schedule.Entry) int {
		if by == byScore {
			return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(b.Votes, a.Votes))
		}
		return cmp.Or(cmp.Compare(b.Doing, a.Doing), cmp.Compare(b.Votes, a.Votes))
	})
	return out
}

// tagSet holds which of tagNames are chosen, one bit for each.
type tagSet uint16

// tagNames are tags people give on Bangumi. A series comes from one source, so
// of those only one can be chosen.
var tagNames = [...]string{"原创", "漫画改", "小说改", "游戏改", "日常", "奇幻", "科幻", "悬疑", "恋爱", "校园", "战斗", "搞笑", "美食", "音乐", "运动"}

const (
	sourceTags = 4
	sources    = tagSet(1<<sourceTags - 1)
)

func (t tagSet) has(i int) bool { return t&(1<<i) != 0 }

func (t tagSet) toggle(i int) tagSet {
	if !t.has(i) && i < sourceTags {
		t &^= sources
	}
	return t ^ 1<<i
}

func (t tagSet) names() []string {
	var out []string
	for i, name := range tagNames {
		if t.has(i) {
			out = append(out, name)
		}
	}
	return out
}

// ask is what the page shows. Words are looked for in every season, so with
// them the season is zero.
type ask struct {
	season quarter
	tags   tagSet
	by     ranking
	text   string
}

func (a ask) query() domain.SubjectQuery {
	q := domain.SubjectQuery{Text: a.text, Tags: a.tags.names(), ByScore: a.by == byScore}
	if a.season.known() {
		q.From, q.Until = a.season.start().Format(time.DateOnly), a.season.add(1).start().Format(time.DateOnly)
	}
	if q.ByScore {
		q.MinVotes = enoughVotes
	}
	return q
}

const (
	seasonsShown  = 5
	firstYear     = 2000
	currentStep   = 40 // how much of the current season comes in at a time
	findWait      = 300 * time.Millisecond
	scrollExplore = "explore"
)

// explorer is what the page remembers while others show.
type explorer struct {
	now         quarter
	season      *ui.Signal[quarter]
	first       *ui.Signal[quarter] // of those on offer, the newest
	tags        *ui.Signal[tagSet]
	text, asked *ui.Signal[string] // as typed, and as looked for
	again       *ui.Signal[int]    // bumped to ask anew
	handled     int                // the value of again that was seen to
	busy        *ui.Signal[bool]
	current     *ui.Signal[int]                     // how much of the current season shows
	mine        *ui.Signal[map[int]domain.SeriesID] // what the library has of the lists
	lists       map[ask]domain.SubjectList
	entered     bool // it has come in once with all its motion
}

func newExplorer() *explorer {
	now := quarterAt(time.Now())
	return &explorer{
		now: now, season: ui.NewSignal(now), first: ui.NewSignal(now), tags: ui.NewSignal(tagSet(0)), text: ui.NewSignal(""), asked: ui.NewSignal(""),
		again: ui.NewSignal(0), busy: ui.NewSignal(false), current: ui.NewSignal(currentStep), lists: map[ask]domain.SubjectList{},
		mine: ui.NewSignalFunc(map[int]domain.SeriesID{}, maps.Equal[map[int]domain.SeriesID, map[int]domain.SeriesID]),
	}
}

// seek looks for text at once, "" for none.
func (x *explorer) seek(text string) {
	x.text.Set(text)
	x.asked.Set(strings.TrimSpace(text))
}

// exploring says that the user agreed to what the page sends. The calendar
// alone sends nothing, so agreeing to that is not enough.
func (d *desk) exploring() bool { v := d.prefs.Get(); return v.Schedule && v.Explore }

// explorePage finds series by season, by tag and by name.
func (d *desk) explorePage() {
	ui.DynamicOn(d.exploring, func(on bool) {
		if on {
			(&explorePage{desk: d, explorer: d.explore}).view()
			return
		}
		d.blankPage(blank{duo(duoCompass, 48), "探索未开启", "从 Bangumi 获取番剧数据，只发送搜索的番名和筛选条件，不会上传媒体库和观看记录", func() {
			accentButton("开启", iconExplore, func() {
				d.set(func(v *settings.Settings) { v.Schedule, v.Explore = true, true })
				if w := d.week.Peek(); w == nil || w.FetchedAt.IsZero() {
					d.loadWeek(false)
				}
			})
		}})
	})
}

type phase uint8

const (
	phaseWaiting phase = iota // nothing to show yet
	phaseShape                // and that for long enough to say so
	phaseFailed
	phaseShown
)

// findings is what the page has for an ask. It is replaced, never changed.
type findings struct {
	ask     ask
	current bool // the season on air, which the schedule tells
	phase   phase
	list    domain.SubjectList
	turn    int     // another one comes in as a whole, else only what differs moves
	way     float32 // from which side it does
	cascade bool    // one series after the other
	stuck   bool    // the next page failed
}

type explorePage struct {
	*desk
	*explorer
	on    *ui.Signal[*findings]
	items *ui.Memo[[]show]
	ctx   context.Context // of the answer on show; it ends when another is asked for
	more  bool            // the next page is on its way
}

func (p *explorePage) ask() ask {
	a := ask{season: p.season.Get(), tags: p.tags.Get(), by: p.rank.Get(), text: p.asked.Get()}
	if a.text != "" {
		a.season = quarter{}
	}
	return a
}

func (p *explorePage) view() {
	if now := quarterAt(time.Now()); now != p.now {
		p.now = now
		p.season.Set(now)
		p.first.Set(now)
	}
	p.on = ui.NewSignal[*findings](nil)
	c := ui.Current()
	type key struct {
		ask
		again int
	}
	ui.Watch(func() key { return key{p.ask(), p.again.Get()} }, func(k, _ key) {
		force := k.again != p.handled
		p.handled = k.again
		p.load(c, k.ask, force)
	})
	ui.Watch(func() string { return strings.TrimSpace(p.text.Get()) }, func(text, _ string) {
		if text == "" {
			p.asked.Set("")
		} else if text != p.asked.Peek() {
			ui.OnCleanup(c.After(findWait, func() { p.asked.Set(text) }))
		}
	})
	p.items = ui.NewMemoFunc(p.found, slices.Equal[[]show])
	p.followOwned()
	p.followCovers()
	p.followEnd(c)
	p.page()
	p.entered = true
}

// load shows what is known for a, and asks when that is nothing, or old. The
// page calls it for each ask, which ends the one before it.
func (p *explorePage) load(c *ui.Context, a ask, force bool) {
	ctx, cancel := context.WithCancel(p.desk.ctx)
	p.ctx, p.more = ctx, false
	ui.OnCleanup(func() {
		cancel()
		p.busy.Set(false)
	})
	old := p.on.Peek()
	next := findings{ask: a, phase: phaseShown, cascade: old == nil && !p.entered}
	stays := old != nil && old.ask.season == a.season && old.ask.text == a.text
	if old != nil {
		next.turn = old.turn
		if !stays {
			next.turn = old.turn + 1
			if old.ask.season.known() && a.season.known() {
				next.way = 16
				if old.ask.season.before(a.season) {
					next.way = -16
				}
			}
		}
	}
	if a == (ask{season: p.now, by: a.by}) {
		if force {
			p.loadWeek(true)
		}
		// Only this choice follows the shared calendar. Leaving it cancels
		// the wait, not the calendar request.
		ui.Watch(p.weekPhase, func(state, _ phase) {
			p.busy.Set(state == phaseWaiting)
			if state == phaseWaiting {
				p.waitFor(c, next, stays)
				return
			}
			v := next
			v.current, v.phase = true, state
			p.replace(v)
		})
		return
	}
	put := func(list domain.SubjectList) {
		v := next
		v.list = list
		p.lists[a] = list
		p.replace(v)
	}
	list, known := p.lists[a]
	late := func() {}
	if known {
		put(list)
	} else {
		late = p.waitFor(c, next, stays)
	}
	q := a.query()
	p.busy.Set(true)
	p.run(func(context.Context) func() {
		if !known {
			if list, known = p.App.Browsed(q); known {
				p.c.Post(func() {
					if ctx.Err() == nil {
						late()
						put(list)
					}
				})
			}
		}
		done := func(then func()) func() {
			return func() {
				if ctx.Err() == nil {
					late()
					p.busy.Set(false)
					then()
				}
			}
		}
		if known && !force && !p.App.BrowseDue(q, list) {
			return done(func() {})
		}
		fresh, err := p.App.Browse(ctx, q, len(list.Items))
		if err == nil {
			return done(func() { put(fresh) })
		}
		if ctx.Err() == nil {
			p.Logger.Warn("explore", "code", domain.CodeOf(err))
		}
		return done(func() {
			if known {
				p.failAgain("刷新失败，请检查网络", func() { p.again.Set(p.again.Peek() + 1) })
				return
			}
			next.phase = phaseFailed
			p.replace(next)
		})
	})
}

// Keep the old cards until the answer or the placeholders replace them.
// Another choice made over placeholders keeps them in place too.
func (p *explorePage) waitFor(c *ui.Context, next findings, stays bool) func() {
	old := p.on.Peek()
	if old != nil && old.phase == phaseShape {
		return func() {}
	}
	if old == nil || old.phase != phaseShown || !stays && len(p.items.Peek()) == 0 {
		next.phase = phaseWaiting
		p.replace(next)
	}
	cancel := c.After(findWait, func() {
		next.phase = phaseShape
		p.replace(next)
	})
	ui.OnCleanup(cancel)
	return cancel
}

func (p *explorePage) replace(v findings) {
	if old := p.on.Peek(); old != nil {
		// The scroll offset and page count belong to the visible wall.
		if old.ask != v.ask {
			p.scroll(scrollExplore).ScrollTo(0, 0)
			p.current.Set(currentStep)
		}
		if old.phase == phaseShape && v.phase == phaseShown {
			v.turn, v.way, v.cascade = old.turn+1, 0, true
		}
	}
	p.on.Set(&v)
}

func (p *explorePage) phase() phase {
	if v := p.on.Get(); v != nil {
		return v.phase
	}
	return phaseWaiting
}

func (p *explorePage) weekPhase() phase {
	switch w := p.week.Get(); {
	case w == nil || w.busy && w.FetchedAt.IsZero():
		return phaseWaiting
	case w.FetchedAt.IsZero():
		return phaseFailed
	}
	return phaseShown
}

// found is what shows, next to what the library knows of it.
func (p *explorePage) found() []show {
	v, w := p.on.Get(), p.week.Get()
	if v == nil {
		return nil
	}
	var out []show
	if v.current {
		if w != nil {
			list := rank(w.Week, v.ask.by)
			for _, e := range list[:min(len(list), p.current.Get())] {
				out = append(out, show{entry: e, id: w.owned[e.ID]})
			}
		}
	} else {
		owned := p.mine.Get()
		for _, b := range v.list.Items {
			out = append(out, show{entry: entryOf(b), id: owned[b.ID]})
		}
	}
	covers := map[domain.SeriesID]string{}
	if v := p.shelf.Get(); v != nil {
		for _, c := range v.cards {
			covers[c.Series.ID] = c.Series.CoverPath
		}
	}
	for i := range out {
		out[i].file = covers[out[i].id]
	}
	return out
}

// noWeekday marks an entry that is not from the schedule: the day a series
// began does not tell when it is on.
const noWeekday time.Weekday = -1

func entryOf(v domain.SubjectBrief) schedule.Entry {
	e := schedule.Entry{ID: v.ID, Title: v.Title, Original: v.Original, Weekday: noWeekday, URL: v.URL, Cover: v.CoverURL, Score: v.Score, Votes: v.Votes, Doing: v.Doing}
	if t, err := time.Parse(time.DateOnly, v.AirDate); err == nil {
		e.AirDate = t
	}
	return e
}

// followOwned finds what the library has of the list on show.
func (p *explorePage) followOwned() {
	type key struct {
		on    *findings
		shelf *shelf
	}
	ui.Watch(func() key { return key{p.on.Get(), p.shelf.Get()} }, func(k, _ key) {
		if k.on == nil || len(k.on.list.Items) == 0 {
			return
		}
		ctx, cancel := context.WithCancel(p.desk.ctx)
		ui.OnCleanup(cancel)
		var w schedule.Week
		for _, v := range k.on.list.Items {
			w.Days[0] = append(w.Days[0], entryOf(v))
		}
		p.run(func(context.Context) func() {
			owned := p.desk.owned(ctx, w)
			return func() {
				if ctx.Err() == nil {
					p.mine.Set(owned)
				}
			}
		})
	})
}

// followCovers fetches the pictures of what shows. A new answer is a new try.
func (p *explorePage) followCovers() {
	type need struct {
		addresses []string
		at        time.Time
	}
	ui.WatchFunc(func() need {
		n := need{}
		if v := p.on.Get(); v != nil {
			n.at = v.list.FetchedAt
			if w := p.week.Get(); v.current && w != nil {
				n.at = w.FetchedAt
			}
		}
		for _, v := range p.items.Get() {
			if v.file == "" && v.entry.Cover != "" {
				n.addresses = append(n.addresses, v.entry.Cover)
			}
		}
		return n
	}, func(n, old need) {
		again := !old.at.IsZero() && !old.at.Equal(n.at)
		list := slices.DeleteFunc(slices.Clone(n.addresses), func(address string) bool {
			v := p.calendarCover(address)
			if again && v.Peek().missing {
				v.Set(calendarCover{})
			}
			return v.Peek() != calendarCover{}
		})
		ctx, cancel := context.WithCancel(p.desk.ctx)
		ui.OnCleanup(cancel)
		p.fetchCovers(ctx, list)
	}, func(a, b need) bool { return a.at.Equal(b.at) && slices.Equal(a.addresses, b.addresses) })
}

// followEnd brings in more before the user gets to the end.
func (p *explorePage) followEnd(c *ui.Context) {
	type end struct {
		near    bool
		n, next int // a page can hold nothing new
	}
	ui.Watch(func() end {
		v, n := p.on.Get(), len(p.items.Get())
		if v == nil || p.phase() != phaseShown || p.busy.Get() || v.stuck {
			return end{}
		}
		g := p.grid()
		rows := float32((n + g.cols - 1) / g.cols)
		high := c.Size().Get().Height
		return end{rows*(g.h+g.gapY)-p.scroll(scrollExplore).Y() < 2*high, n, v.list.Next}
	}, func(e, _ end) {
		if e.near {
			p.next()
		}
	})
}

// next adds what follows the list on show.
func (p *explorePage) next() {
	v, ctx := p.on.Peek(), p.ctx
	if v.current {
		if w := p.week.Peek(); w != nil && len(rank(w.Week, v.ask.by)) > p.current.Peek() {
			p.current.Set(p.current.Peek() + currentStep)
		}
		return
	}
	if p.more || v.list.Next == 0 {
		return
	}
	p.more = true
	p.run(func(context.Context) func() {
		list, err := p.App.BrowseMore(ctx, v.ask.query(), v.list)
		return func() {
			if ctx.Err() != nil {
				return
			}
			p.more = false
			now := *p.on.Peek()
			now.list, now.stuck = list, err != nil
			if err != nil {
				p.Logger.Warn("explore further", "code", domain.CodeOf(err))
			} else {
				p.lists[v.ask] = list
			}
			p.on.Set(&now)
		}
	})
}

func (p *explorePage) nextAgain() {
	v := *p.on.Peek()
	v.stuck = false
	p.on.Set(&v)
}

// matchOpen turns the open page of a series that is not on the schedule into
// the one of the library once that has it. matchWeek does it for the others.
func (d *desk) matchOpen() {
	r := d.at.Peek()
	if r.page != pageSeries || r.series >= 0 || r.entry.Weekday != noWeekday {
		return
	}
	d.run(func(ctx context.Context) func() {
		id := d.owned(ctx, schedule.Week{Days: [7][]schedule.Entry{{r.entry}}})[r.entry.ID]
		return func() {
			if id != 0 && d.at.Peek() == r {
				d.at.Set(route{page: pageSeries, series: id})
			}
		}
	})
}

// exploreFacts say what people make of a series.
func exploreFacts(e schedule.Entry, a ask, current bool) string {
	var out []string
	if e.Score > 0 && e.Votes >= enoughVotes {
		out = append(out, fmt.Sprintf("%.1f 分", e.Score))
	}
	switch {
	case a.text != "":
		if !e.AirDate.IsZero() {
			q := quarterAt(e.AirDate)
			out = append(out, fmt.Sprintf("%d 年%s", q.year, q.season()))
		}
	case current:
		if e.Doing > 0 {
			out = append(out, people(e.Doing)+"在看")
		}
	case e.Votes > 0:
		out = append(out, people(e.Votes)+"评过")
	}
	return strings.Join(out, "　")
}

func people(n int) string { return tenThousands(n) + "人" }

// tenThousands writes a number the way it is read: 12,345 is 1.2 万.
func tenThousands(n int) string {
	if n < 10000 {
		return strconv.Itoa(n) + " "
	}
	return strconv.FormatFloat(float64(n/1000)/10, 'f', -1, 64) + " 万"
}
