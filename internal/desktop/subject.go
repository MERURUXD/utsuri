package desktop

import (
	"cmp"
	"context"
	"maps"
	"reflect"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
	"utsuri/internal/schedule"
)

func (d *desk) matchWeek() {
	w, library := d.week.Peek(), d.shelf.Peek()
	if w == nil || w.FetchedAt.IsZero() {
		return
	}
	open := d.at.Peek()
	d.run(func(ctx context.Context) func() {
		owned := d.owned(ctx, w.Week)
		airing := d.airings(ctx, w.Week, owned)
		return func() {
			if d.shelf.Peek() != library {
				return
			}
			current := d.week.Peek() == w
			if current && !(maps.Equal(w.owned, owned) && reflect.DeepEqual(w.airing, airing)) {
				next := *w
				next.owned, next.airing = owned, airing
				d.week.Set(&next)
			}
			// The current week also covers a card opened during the lookup.
			// A replaced week can only complete the original open subject.
			if current || d.at.Peek() == open {
				d.matchListed(owned)
			}
		}
	})
}

func (d *desk) matchListed(owned map[int]domain.SeriesID) {
	if r := d.at.Peek(); r.page == pageSeries && r.series < 0 && owned[r.entry.ID] != 0 {
		d.at.Set(route{page: pageSeries, series: owned[r.entry.ID]})
	}
}

func (d *desk) visitSubject(url string) {
	if ui.SafeToOpen(url) {
		d.c.OpenURL(url)
	}
}

func entrySubject(e schedule.Entry) domain.Subject {
	sub := domain.Subject{ID: e.ID, CoverURL: e.Cover, Title: e.Title, Original: e.Original, Score: e.Score, Votes: e.Votes, URL: e.URL}
	if !e.AirDate.IsZero() {
		sub.AirDate = e.AirDate.Format(time.DateOnly)
	}
	return sub
}

// listedDetail is all that the calendar tells of e.
func (d *desk) listedDetail(e schedule.Entry) *detail {
	sub := entrySubject(e)
	v := &detail{entry: &e, waiting: true}
	d.describe(v, sub)
	v.card.Series.CoverPath = d.calendarCover(e.Cover).Peek().file
	return v
}

// describe takes from sub what is newer and keeps the rest.
func (d *desk) describe(v *detail, sub domain.Subject) {
	old := v.meta.Subject
	sub.Title = cmp.Or(sub.Title, old.Title)
	sub.Original = cmp.Or(sub.Original, old.Original)
	sub.AirDate = cmp.Or(sub.AirDate, old.AirDate)
	sub.URL = cmp.Or(sub.URL, old.URL)
	sub.CoverURL = cmp.Or(sub.CoverURL, old.CoverURL)
	if sub.Score == 0 {
		sub.Score, sub.Votes = old.Score, old.Votes
	}
	v.meta.Subject = sub
	v.card.Series.ID = listed(sub.ID)
	v.card.Series.Title, v.card.Series.OriginalTitle = sub.Title, sub.Original
	v.seasons = d.calls.seasons(nil, v.meta)
}

// listAge is how old a list of episodes may be. Those of a season on air get
// their titles from week to week.
const listAge = 24 * time.Hour

// loadListed fills the page of a series that is not in the library, first with
// what was there the last time. What comes first shows first: the list of
// episodes can take most of a minute.
func (d *desk) loadListed(r route, view *ui.Signal[*detail], art *ui.Signal[*domain.Artwork], alive func() bool) {
	e := r.entry
	again := ui.NewSignal(1)
	// Who follows it has asked for it, with the calendar or without.
	_, followed := d.follows.list.Peek().byID[e.ID]
	ui.Watch(func() int {
		prefs := d.prefs.Get()
		if !prefs.Schedule && !followed && !r.fromLibrary {
			return 0
		}
		if r.fromLibrary && !followed && !prefs.Schedule && !prefs.Metadata {
			return -1
		}
		return again.Get()
	}, func(n, _ int) {
		if n == 0 {
			d.goBack()
			return
		}
		ctx, cancel := context.WithCancel(d.ctx)
		ui.OnCleanup(cancel)
		update := func(change func(*detail)) {
			if ctx.Err() != nil || !alive() {
				return
			}
			next := *view.Peek()
			next.art = *art.Peek()
			change(&next)
			d.details[r.series] = &next
			view.Set(&next)
			d.backdrops.Set(d.backdrops.Peek() + 1) // for the accent
		}
		update(func(v *detail) {
			v.failed, v.waiting = false, v.meta.CheckedAt.IsZero()
			v.retry = func() { again.Set(again.Peek() + 1) }
		})
		trouble := func(what string, err error) {
			if ctx.Err() == nil {
				d.Logger.Warn(what, "subject", e.ID, "code", domain.CodeOf(err))
			}
		}
		// Each request can add a reason to retry. Only a new attempt
		// clears the failures of the previous one.
		fail := func() {
			update(func(v *detail) {
				v.failed = v.failed || v.meta.CheckedAt.IsZero()
				v.waiting = false
			})
		}
		d.run(func(context.Context) func() {
			ids, err := d.App.SeriesOfSubjects(ctx, []int{e.ID})
			if id := ids[e.ID]; id != 0 {
				return func() {
					if ctx.Err() == nil && alive() {
						// Replace this page so Back leads straight to the calendar.
						d.at.Set(route{page: pageSeries, series: id})
					}
				}
			}
			if err != nil {
				trouble("find series", err)
			}
			seen, cover, err := d.App.SeenSubject(ctx, e.ID)
			if err != nil {
				trouble("read seen subject", err)
			} else if seen.Subject.ID == e.ID {
				pictures, err := d.calls.subjectArtwork(ctx, seen)
				if err != nil {
					trouble("read artwork", err)
				}
				d.c.Post(func() {
					if ctx.Err() != nil || !alive() || !view.Peek().meta.CheckedAt.IsZero() {
						return
					}
					if art.Peek().Backdrop == "" {
						art.Set(&pictures)
					}
					update(func(v *detail) {
						v.meta.Episodes, v.meta.CheckedAt = seen.Episodes, seen.CheckedAt
						v.waiting = seen.CheckedAt.IsZero()
						v.card.Series.CoverPath = cmp.Or(cover, v.card.Series.CoverPath)
						d.describe(v, seen.Subject)
					})
				})
			}
			if n < 0 {
				return func() { update(func(v *detail) { v.waiting = false }) }
			}
			sub, err := d.App.SubjectInfo(ctx, e.ID)
			if err != nil {
				trouble("read subject", err)
				return fail
			}
			return func() {
				update(func(v *detail) { d.describe(v, sub) })
				if ctx.Err() != nil {
					return
				}
				d.run(func(context.Context) func() {
					path, err := d.App.SubjectCover(ctx, sub)
					if err != nil {
						trouble("subject cover", err)
						return func() {
							update(func(v *detail) { v.failed = v.failed || v.card.Series.CoverPath == "" })
						}
					}
					return func() { update(func(v *detail) { v.card.Series.CoverPath = path }) }
				})
				if time.Since(view.Peek().meta.CheckedAt) < listAge {
					return
				}
				d.run(func(context.Context) func() {
					eps, err := d.App.SubjectEpisodes(ctx, e.ID)
					if err != nil {
						trouble("subject episodes", err)
						return fail
					}
					return func() {
						update(func(v *detail) {
							v.waiting = false
							v.meta.Episodes, v.meta.CheckedAt = eps, time.Now()
							v.seasons = d.calls.seasons(nil, v.meta)
						})
					}
				})
			}
		})
	})
}
