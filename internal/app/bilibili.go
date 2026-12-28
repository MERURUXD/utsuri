package app

import (
	"context"
	"slices"
	"strconv"
	"time"

	"utsuri/internal/danmaku"
	"utsuri/internal/domain"
	"utsuri/internal/numbering"
)

const (
	// Every work costs a request or two, so a search opens only the closest.
	searchedWorks = 4
	// Discs and streams of an episode differ by a few seconds. More than this
	// is another cut or another episode, and its comments would come too late.
	lengthSlack = time.Minute
)

// matchBilibili is sure only of an episode whose season is known, from its
// Bangumi subject or from what the user chose for another episode, and which
// is alone there with its number and has about the same length.
func (a *App) matchBilibili(ctx context.Context, v domain.AssetView, refresh bool) (danmakuMatch, error) {
	if v.Asset.ID == 0 {
		return danmakuMatch{}, nil
	}
	t, ok, err := a.danmakuTarget(ctx, v.Asset.ID)
	if err != nil || !ok || t.view.Episode.Kind.Extra() {
		return danmakuMatch{}, err
	}
	works, sure, err := a.bilibiliWorks(ctx, t)
	if err != nil {
		return danmakuMatch{}, err
	}
	out := danmakuMatch{unlisted: true}
	for _, w := range works {
		list, err := a.d.Bilibili.Episodes(ctx, w, refresh)
		if domain.CodeOf(err) == domain.CodeNotFound {
			continue // taken down, or not streamed where the user is
		}
		if err != nil {
			return danmakuMatch{}, err
		}
		out.unlisted = false
		found := t.among(list)
		for _, e := range found {
			out.guesses = append(out.guesses, e.Episode)
		}
		length := v.Asset.Info.Duration
		if sure && t.view.Episode.Kind == domain.EpisodeRegular && len(found) == 1 &&
			length > 0 && found[0].Length > 0 && (length-found[0].Length).Abs() <= lengthSlack {
			return danmakuMatch{chosen: found[0].Episode, sure: true}, nil
		}
	}
	return out, nil
}

// bilibiliWorks finds the season of an episode. When sure is false they are
// seasons of the same title.
func (a *App) bilibiliWorks(ctx context.Context, t danmakuTarget) (works []danmaku.Work, sure bool, err error) {
	chosen, err := a.linkedDanmakuWork(ctx, domain.Bilibili, t)
	if err != nil {
		return nil, false, err
	}
	if id, _ := strconv.ParseInt(chosen, 10, 64); id > 0 {
		return []danmaku.Work{{Season: id}}, true, nil
	}
	var titles []string
	switch season := numbering.SeasonOf(t.view); {
	case t.placed:
		if w, ok := a.d.Bilibili.Subject(t.place.Subject); ok {
			return []danmaku.Work{w}, true, nil
		}
		titles = subjectTitles(t.known, t.place.Subject)
	case season <= 1 && !t.multiSeason:
		if w, ok := a.d.Bilibili.Subject(t.known.Subject.ID); ok {
			return []danmaku.Work{w}, false, nil
		}
		titles = subjectTitles(t.known, t.known.Subject.ID)
		s, err := a.SeriesByID(ctx, t.view.Episode.SeriesID)
		if err != nil {
			return nil, false, err
		}
		titles = append(titles, s.Series.Title)
	}
	for _, title := range titles {
		for _, w := range a.d.Bilibili.Named(title) {
			if !slices.Contains(works, w) && len(works) < searchedWorks {
				works = append(works, w)
			}
		}
	}
	return works, false, nil
}

func subjectTitles(m domain.Metadata, id int) []string {
	subjects := []domain.Subject{m.Subject}
	for _, l := range m.More {
		subjects = append(subjects, l.Subject)
	}
	for _, s := range subjects {
		if id > 0 && s.ID == id {
			return []string{s.Title, s.Original}
		}
	}
	return nil
}

// among finds the episode in a season, which may count its own episodes or
// continue from the season before.
func (t danmakuTarget) among(list []danmaku.SeasonEpisode) []danmaku.SeasonEpisode {
	if t.view.Episode.Kind != domain.EpisodeRegular {
		if len(list) == 1 {
			return list // a film
		}
		return nil
	}
	want, ok := episodeNumber(t.view.Episode)
	if t.placed {
		want, ok = t.place.Number, true
		if !slices.ContainsFunc(list, func(e danmaku.SeasonEpisode) bool { return e.Number == 1 }) {
			// Bangumi may start over where Bilibili counts on.
			if want = t.place.Episode.Sort; want <= t.place.Number {
				want = t.place.Whole
			}
			ok = want > 0
		}
	}
	var out []danmaku.SeasonEpisode
	for _, e := range list {
		if ok && e.Number == want {
			out = append(out, e)
		}
	}
	return out
}

func (a *App) searchBilibili(ctx context.Context, works []danmaku.Work, number string) ([]danmaku.Episode, error) {
	want, err := strconv.ParseFloat(number, 64)
	if number != "" && err != nil {
		return nil, domain.E(domain.CodeInvalidArgument, "episode number", err)
	}
	var out []danmaku.Episode
	var failed error
	for _, w := range works {
		list, err := a.d.Bilibili.Episodes(ctx, w, false)
		if err != nil {
			if ctx.Err() != nil {
				return nil, err
			}
			if domain.CodeOf(err) != domain.CodeNotFound {
				failed = err
			}
			continue
		}
		for _, e := range list {
			if number == "" || e.Number == want {
				out = append(out, e.Episode)
			}
		}
	}
	if len(out) == 0 {
		return nil, failed
	}
	return out, nil
}
