package desktop

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

// leadMax is how many series the home page offers to go on with.
const leadMax = 20

type leadKind uint8

const (
	leadStarted leadKind = iota // half watched
	leadNext                    // the next episode, there for a while
	leadNew                     // the next episode, in since the last one was watched
	leadAdded                   // a series not started
	leadWaiting                 // all watched, until the next broadcast
	leadSeen                    // all watched
)

// leadKey tells leads apart: by the series, or by the file when it belongs to
// none.
type leadKey struct {
	series domain.SeriesID
	asset  domain.AssetID
}

// lead is what the home page can show large. Two are equal when they look the
// same, so that a reload does not disturb the page.
type lead struct {
	key      leadKey
	kind     leadKind
	title    string
	cover    string
	episode  domain.EpisodeID
	asset    domain.AssetID
	path     string
	away     bool    // its file cannot be reached
	progress float64 // from 0 to 1

	canResume bool
	name, sub string // the episode and its title, large
	note      string // below its picture in the row
}

func (v lead) tone() tone { return toneOf(v.key.series) }

// origin is what the picture is known by when it grows into the player.
func (v lead) origin() any {
	if v.key.series == 0 {
		return stillKey{v.asset, tone(0)}
	}
	return sceneKey{v.key.series}
}

func (v lead) plays() bool { return v.kind <= leadAdded && !v.away }

// The preference changes where playback starts. The card still represents
// the same viewing, with its saved progress, episode and file.
func (v lead) resumes(enabled bool) bool { return v.canResume && enabled }

func (v lead) playLabel(resume bool) string {
	switch {
	case v.resumes(resume):
		return "继续播放"
	case v.canResume:
		return "从头播放"
	case v.kind == leadNext || v.kind == leadNew:
		return "播放下一集"
	default:
		return "开始播放"
	}
}

func (v lead) request() app.PlayRequest {
	switch {
	case v.episode != 0:
		return app.PlayRequest{EpisodeID: v.episode, AssetID: v.asset}
	case v.key.series != 0:
		return app.PlayRequest{SeriesID: v.key.series}
	}
	return app.PlayRequest{Path: v.path}
}

// front is what the home page keeps while others show.
type front struct {
	at     *ui.Signal[leadKey] // the one on show
	order  []leadKey           // of the row, when at was set
	night  *ui.Signal[bool]    // a dark picture lies under the bar of a light window
	ahead  *ui.Signal[*ahead]  // nil while not known
	looks  map[domain.SeriesID]*sceneLook
	opened bool // it has come in once with all its motion
	back   bool // from the page of a series
}

func newFront() front {
	return front{at: ui.NewSignal(leadKey{}), night: ui.NewSignal(false), ahead: ui.NewSignal[*ahead](nil), looks: map[domain.SeriesID]*sceneLook{}}
}

// ahead is what the next seven days bring for the library.
type ahead struct {
	week    *week
	airing  map[int]app.SeasonEpisode // by subject
	waiting []waiting
}

type waiting struct {
	series domain.SeriesID
	app.Coming
}

// The lead may already show everything in the weekly shelf. Publish
// them together, retaining the last pair during a refresh.
func (d *desk) homeWeek() *week {
	if a := d.front.ahead.Get(); a != nil && d.prefs.Get().Schedule {
		return a.week
	}
	return nil
}

// followAhead reads the coming days again as the library or the week changes.
func (d *desk) followAhead() {
	type source struct {
		week  *week
		shelf *shelf
	}
	ui.Watch(func() source { return source{d.week.Get(), d.shelf.Get()} }, func(v, _ source) {
		if v.week == nil || v.shelf == nil || v.week.provisional || v.week.FetchedAt.IsZero() {
			d.front.ahead.Set(nil)
			return
		}
		if v.week.busy && d.front.ahead.Peek() != nil {
			return
		}
		d.run(func(ctx context.Context) func() {
			out := d.readAhead(ctx, v.week, v.shelf)
			return func() {
				if d.week.Peek() == v.week && d.shelf.Peek() == v.shelf {
					d.front.ahead.Set(out)
				}
			}
		})
	})
}

func (d *desk) readAhead(ctx context.Context, w *week, v *shelf) *ahead {
	out := &ahead{week: w, airing: map[int]app.SeasonEpisode{}}
	upToDate := map[domain.SeriesID]bool{}
	for _, c := range v.cards {
		upToDate[c.Series.ID] = c.Episodes > 0 && c.Watched >= c.Episodes
	}
	now := time.Now()
	warn := func(subject int, err error) {
		if err != nil && ctx.Err() == nil {
			d.Logger.Warn("coming episode", "subject", subject, "code", domain.CodeOf(err))
		}
	}
	for i := range 7 {
		day := now.AddDate(0, 0, i)
		for _, e := range w.Days[day.Weekday()] {
			id := w.owned[e.ID]
			if id == 0 {
				continue
			}
			if ep, ok, err := d.App.Airing(ctx, id, e.ID, day); err != nil {
				warn(e.ID, err)
			} else if ok {
				out.airing[e.ID] = ep
			}
			if !upToDate[id] {
				continue
			}
			upToDate[id] = false // two entries can belong to one series
			if next, ok, err := d.App.Coming(ctx, id, e.ID, day.Weekday()); err != nil {
				warn(e.ID, err)
			} else if ok {
				if next.Number == 0 {
					next.Number = d.followedNumber(ctx, e.ID, next.Day)
				}
				out.waiting = append(out.waiting, waiting{id, next})
			}
		}
	}
	slices.SortStableFunc(out.waiting, func(a, b waiting) int { return a.Day.Compare(b.Day) })
	return out
}

// followedNumber asks the followed series, whose dates can be known before
// those of the library.
func (d *desk) followedNumber(ctx context.Context, subject int, day time.Time) float64 {
	if !d.App.FollowsAvailable() {
		return 0
	}
	list, err := d.App.Follows(ctx)
	if err != nil {
		return 0
	}
	if i := slices.IndexFunc(list, func(f domain.Follow) bool { return f.Subject.ID == subject }); i >= 0 {
		if e, ok := d.App.FollowAiring(list[i], day); ok {
			return e.Number
		}
	}
	return 0
}

// leads are what there is to go on with; without anything, what is waited for;
// without that, what was added and not begun; and at last what was watched.
func (d *desk) leads() []lead {
	v := d.shelf.Get()
	if v == nil {
		return nil
	}
	now := time.Now()
	var out []lead
	for _, it := range v.next {
		out = append(out, d.leadOf(now, it))
	}
	if len(out) > 0 {
		return out
	}
	cards := map[domain.SeriesID]domain.SeriesCard{}
	for _, c := range v.cards {
		if !v.hidden[c.Series.ID] {
			cards[c.Series.ID] = c
		}
	}
	of := func(c domain.SeriesCard, kind leadKind) lead {
		return lead{key: leadKey{series: c.Series.ID}, kind: kind, title: c.Series.Title, cover: c.Series.CoverPath}
	}
	var waits []waiting
	if a := d.front.ahead.Get(); a != nil {
		waits = a.waiting
	}
	for _, w := range waits {
		if c, ok := cards[w.series]; ok && len(out) < leadMax {
			l := of(c, leadWaiting)
			on := comingOn(now, w.Day)
			l.name, l.note = on, on
			if w.Number > 0 {
				n := "第 " + number(w.Number) + " 集"
				day := strings.TrimSuffix(strings.TrimSuffix(on, "更新"), "已")
				l.name, l.sub, l.note = n, on, day+"，"+n
			}
			out = append(out, l)
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, away := range []bool{false, true} {
		for _, c := range v.added {
			if c.Watched > 0 || c.LastWatchedAt != nil || c.Episodes == 0 || (c.Playable == 0) != away || len(out) == leadMax {
				continue
			}
			l := of(c, leadAdded)
			l.name, l.sub, l.away = "新添加", plural(c.Episodes, "集"), away
			if away {
				l.sub = v.missingSeries(c.Series.ID)
			}
			l.note = l.sub
			out = append(out, l)
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, c := range v.cards {
		if len(out) == leadMax {
			break
		}
		if v.hidden[c.Series.ID] {
			continue
		}
		l := of(c, leadSeen)
		l.name, l.sub = seen(c.Watched, c.Episodes), plural(c.Episodes, "集")
		l.note = l.name
		out = append(out, l)
	}
	return out
}

func (d *desk) leadOf(now time.Time, it domain.ContinueItem) lead {
	v := lead{asset: it.Asset.Asset.ID, path: it.Asset.Path, away: it.Away(), title: it.Asset.Asset.OriginalName, name: "待确认"}
	if it.Series != nil {
		v.key.series, v.title, v.cover = it.Series.ID, it.Series.Title, it.Series.CoverPath
	} else {
		v.key.asset = v.asset
	}
	if it.Episode != nil {
		v.episode, v.name, v.sub = it.Episode.ID, episodeName(*it.Episode), it.Episode.Title
	}
	// A next-up episode is unwatched, but its file can have a checkpoint
	// older than the last completed episode. Keep the catalog's grouping.
	v.canResume = it.Resume > 0 || d.App.ResumePosition(it.Asset.Progress, domain.EpisodeWatch{}) > 0
	total := duration(it.Asset)
	switch {
	case it.Resume > 0:
		v.note = "看到 " + clock(it.Resume)
		if total > it.Resume {
			v.progress = it.Resume.Seconds() / total.Seconds()
			v.note = "还剩" + spaced(total-it.Resume)
		}
		if v.sub == "" && it.Series == nil {
			v.sub = v.note
		}
	case it.New():
		v.kind, v.note = leadNew, arrivedOn(now, it.Arrived)+"新到"
	default:
		v.kind, v.note = leadNext, v.name
	}
	if v.away {
		v.sub = d.shelf.Get().assetProblem(v.asset)
		v.note = v.sub
	}
	return v
}

// weeksApart counts calendar weeks, which start on Monday, from a to b.
func weeksApart(a, b time.Time) int {
	a, _ = weekOf(a)
	b, _ = weekOf(b.In(a.Location()))
	return days(b, a) / 7
}

// arrivedOn names a day that is past.
func arrivedOn(now, t time.Time) string {
	t = t.In(now.Location())
	switch n := days(now, t); {
	case n <= 1:
		return dayName(now, t)
	case weeksApart(t, now) == 0:
		return weekdays[t.Weekday()]
	case weeksApart(t, now) == 1:
		return "上" + weekdays[t.Weekday()]
	case t.Year() == now.Year():
		return fmt.Sprintf("%d 月 %d 日", t.Month(), t.Day())
	}
	return dayName(now, t)
}

// comingOn says when an episode is out. Only the day is known, never the hour.
func comingOn(now, t time.Time) string {
	t = t.In(now.Location())
	name := weekdays[t.Weekday()]
	switch n := -days(now, t); {
	case n < 0:
		return arrivedOn(now, t) + "已更新"
	case n == 0:
		name = "今天"
	case n == 1:
		name = "明天"
	case weeksApart(now, t) == 1:
		name = "下" + name
	}
	return name + "更新"
}

// chosenLead finds at in list. When it has left, a neighbor from the order it
// stood in takes its place: the one after it, else the one before.
func chosenLead(list []lead, order []leadKey, at leadKey) (lead, bool) {
	if len(list) == 0 {
		return lead{}, false
	}
	find := func(k leadKey) int { return slices.IndexFunc(list, func(v lead) bool { return v.key == k }) }
	if i := find(at); i >= 0 {
		return list[i], true
	}
	if was := slices.Index(order, at); was >= 0 {
		for _, k := range order[was+1:] {
			if i := find(k); i >= 0 {
				return list[i], true
			}
		}
		for _, k := range slices.Backward(order[:was]) {
			if i := find(k); i >= 0 {
				return list[i], true
			}
		}
	}
	return list[0], true
}

func leadKeys(list []lead) []leadKey {
	out := make([]leadKey, len(list))
	for i, v := range list {
		out[i] = v.key
	}
	return out
}

func duration(a domain.AssetView) time.Duration {
	if a.Progress != nil && a.Progress.Duration > 0 {
		return a.Progress.Duration
	}
	return a.Asset.Info.Duration
}
