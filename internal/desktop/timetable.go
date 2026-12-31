package desktop

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/schedule"
)

// show is one entry of the calendar next to what the library knows of it.
type show struct {
	entry    schedule.Entry
	id       domain.SeriesID // 0 when the library does not have it
	followed bool
	file     string // the library's own cover
}

// mine reports whether the user watches it: these stand in front, with covers.
func (v show) mine() bool { return v.id != 0 || v.followed }

func (v show) series() domain.SeriesID { return cmp.Or(v.id, listed(v.entry.ID)) }
func (v show) tone() tone              { return toneOf(v.series()) }

// key names the cover on all the ways it shows. Two entries can belong to one
// series of the library, so the shelf tells them apart.
func (v show) key() coverKey {
	return coverKey{v.series(), "calendar/" + strconv.Itoa(v.entry.ID)}
}

// timetable is the current week from Monday to Sunday.
type timetable struct {
	monday       time.Time
	today        int
	mine, others [7][]show
}

func (t timetable) date(day int) time.Time { return t.monday.AddDate(0, 0, day) }
func (t timetable) shows(day int) int      { return len(t.mine[day]) + len(t.others[day]) }
func (t timetable) quiet() bool {
	return !slices.ContainsFunc(t.mine[:], func(v []show) bool { return len(v) > 0 })
}
func (t timetable) weekday(day int) time.Weekday { return time.Weekday((day + 1) % 7) }

func (t timetable) equal(o timetable) bool {
	same := func(a, b [7][]show) bool { return slices.EqualFunc(a[:], b[:], slices.Equal[[]show]) }
	return t.monday.Equal(o.monday) && t.today == o.today && same(t.mine, o.mine) && same(t.others, o.others)
}

// weekOf returns the Monday of the week t is in, and which day of it t is.
func weekOf(t time.Time) (monday time.Time, day int) {
	day = (int(t.Weekday()) + 6) % 7
	y, m, d := t.Date()
	return time.Date(y, m, d-day, 0, 0, 0, 0, t.Location()), day
}

func (d *desk) timetableFor(w *week) timetable {
	var t timetable
	t.monday, t.today = weekOf(time.Now())
	if w == nil {
		return t
	}
	covers := map[domain.SeriesID]string{}
	if v := d.shelf.Get(); v != nil {
		for _, c := range v.cards {
			covers[c.Series.ID] = c.Series.CoverPath
		}
	}
	follows := d.follows.list.Get().byID
	for day := range 7 {
		for _, e := range w.Days[t.weekday(day)] {
			v := show{entry: e, id: w.owned[e.ID]}
			v.file = covers[v.id]
			_, v.followed = follows[e.ID]
			if v.mine() {
				t.mine[day] = append(t.mine[day], v)
			} else {
				t.others[day] = append(t.others[day], v)
			}
		}
		for _, list := range [][]show{t.mine[day], t.others[day]} {
			slices.SortStableFunc(list, func(a, b show) int { return cmp.Compare(b.entry.Doing, a.entry.Doing) })
		}
	}
	return t
}

// debut reports whether the series starts this week.
func (t timetable) debut(e schedule.Entry) bool {
	if e.AirDate.IsZero() {
		return false
	}
	date := e.AirDate.Format(time.DateOnly)
	return date >= t.date(0).Format(time.DateOnly) && date <= t.date(6).Format(time.DateOnly)
}

// airings finds the episode of this week for what the library has.
func (d *desk) airings(ctx context.Context, w schedule.Week, owned map[int]domain.SeriesID) map[int]app.SeasonEpisode {
	monday, _ := weekOf(time.Now())
	out := map[int]app.SeasonEpisode{}
	for wd, list := range w.Days {
		for _, e := range list {
			id := owned[e.ID]
			if id == 0 {
				continue
			}
			v, ok, err := d.App.Airing(ctx, id, e.ID, monday.AddDate(0, 0, (wd+6)%7))
			if err != nil {
				if ctx.Err() == nil {
					d.Logger.Warn("episode of the week", "subject", e.ID, "code", domain.CodeOf(err))
				}
			} else if ok {
				out[e.ID] = v
			}
		}
	}
	return out
}

type airState uint8

const (
	airUnknown airState = iota
	airReady            // plays
	airSeen
	airMissing // in the library, but its file cannot be reached
	airOffered // releases wait for a choice
	airLoading
	airAwaited // aired, and not released yet
)

// weekly is the episode of a show that is on this week.
type weekly struct {
	number  float64
	title   string
	state   airState
	episode domain.EpisodeID
	missing string
}

func (d *desk) weekly(v show, day time.Time) weekly {
	w := d.week.Get()
	if w == nil {
		return weekly{}
	}
	e, known := w.airing[v.entry.ID]
	return d.airingOn(v, day, e, known)
}

// airingOn is what e, the episode of day if known, comes to.
func (d *desk) airingOn(v show, day time.Time, e app.SeasonEpisode, known bool) weekly {
	var out weekly
	if known {
		out.number, out.title = e.Number, cmp.Or(e.Online.Title, e.Online.Original)
	}
	if local := e.Local; local != nil {
		out.episode = local.Episode.ID
		switch {
		case local.Watch.Watched:
			out.state = airSeen
		case slices.ContainsFunc(local.Assets, func(a domain.AssetView) bool { return a.Path != "" }):
			out.state = airReady
		default:
			out.state = airMissing
			out.missing = d.shelf.Get().missingEpisode(local)
		}
		return out
	}
	f, ok := d.follows.list.Get().byID[v.entry.ID]
	if !ok {
		return out
	}
	next, ok := d.App.FollowAiring(f, day)
	if !ok {
		return out
	}
	out.number, out.title = cmp.Or(out.number, next.Number), cmp.Or(out.title, next.Title)
	switch {
	case next.State == domain.FollowOffered && len(next.Candidates) > 0:
		out.state = airOffered
	case next.State == domain.FollowTaken:
		if d.fetching(next.Hash) {
			out.state = airLoading
		}
	case next.State == domain.FollowWaiting && d.App.FollowAired(next):
		out.state = airAwaited
	}
	return out
}

func (d *desk) fetching(hash string) bool {
	return slices.ContainsFunc(d.downloads.list.Get().items, func(v domain.Download) bool {
		return v.Hash == hash && v.State != domain.DownloadDone && v.State != domain.DownloadFailed
	})
}

// choose asks which release of the episode to take.
func (d *desk) choose(v show, day time.Time) {
	f := d.follows.list.Peek().byID[v.entry.ID]
	if e, ok := d.App.FollowAiring(f, day); ok && len(e.Candidates) > 0 {
		d.showFollowOffer(f, followOffer{episode: e.Number, candidates: e.Candidates})
	}
}

// calendarCover is the picture of an entry: neither a file nor missing while it
// is on its way.
type calendarCover struct {
	file    string
	missing bool
}

func (d *desk) calendarCover(address string) *ui.Signal[calendarCover] {
	v := d.covers[address]
	if v == nil {
		v = ui.NewSignal(calendarCover{missing: address == ""})
		d.covers[address] = v
	}
	return v
}

func (d *desk) coverOf(v show) calendarCover {
	if v.file != "" {
		return calendarCover{file: v.file}
	}
	return d.calendarCover(v.entry.Cover).Get()
}

// cachedCovers finds the pictures fetched before, so that they are there at
// once.
func (d *desk) cachedCovers(w schedule.Week) map[string]string {
	out := map[string]string{}
	for _, day := range w.Days {
		for _, e := range day {
			if file := d.App.CachedCover(e.Cover); file != "" {
				out[e.Cover] = file
			}
		}
	}
	return out
}

// takeCovers puts them on show. With again, what failed is worth another try.
func (d *desk) takeCovers(files map[string]string, again bool) {
	for address, file := range files {
		d.calendarCover(address).Set(calendarCover{file: file})
	}
	if again {
		for address, v := range d.covers {
			if address != "" && v.Peek().missing {
				v.Set(calendarCover{})
			}
		}
	}
}

// followCovers fetches the pictures the page needs while it shows: the chosen
// day first, then what stands small on the other days.
func (d *desk) followCovers(table func() timetable) {
	type need struct {
		addresses []string
		week      time.Time // a new week is a new try
	}
	ui.WatchFunc(func() need {
		t, day := table(), d.day.Get()
		n := need{}
		if w := d.week.Get(); w != nil {
			n.week = w.FetchedAt
		}
		for _, list := range append([][]show{t.mine[day], t.others[day]}, t.mine[:]...) {
			for _, v := range list {
				if v.file == "" && v.entry.Cover != "" && !slices.Contains(n.addresses, v.entry.Cover) {
					n.addresses = append(n.addresses, v.entry.Cover)
				}
			}
		}
		return n
	}, func(n, _ need) {
		list := slices.DeleteFunc(slices.Clone(n.addresses), func(address string) bool {
			return d.calendarCover(address).Peek() != calendarCover{}
		})
		ctx, cancel := context.WithCancel(d.ctx)
		ui.OnCleanup(cancel)
		d.fetchCovers(ctx, list)
	}, func(a, b need) bool { return a.week.Equal(b.week) && slices.Equal(a.addresses, b.addresses) })
}

func (d *desk) fetchCovers(ctx context.Context, addresses []string) {
	var next atomic.Int32
	for range min(4, len(addresses)) {
		d.run(func(context.Context) func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= len(addresses) {
					return nil
				}
				file, err := d.App.SubjectCover(ctx, domain.Subject{CoverURL: addresses[i]})
				if ctx.Err() != nil {
					return nil
				}
				if err != nil {
					d.Logger.Warn("calendar cover", "code", domain.CodeOf(err))
				}
				d.c.Post(func() { d.calendarCover(addresses[i]).Set(calendarCover{file: file, missing: err != nil}) })
			}
		})
	}
}
