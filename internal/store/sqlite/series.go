package sqlite

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/watch"
)

const seriesCols = `s.id,s.title,s.original_title,s.kind,s.year,s.air_date,s.cover_path,s.favorite,s.origin,s.created_at,s.updated_at,
 (SELECT json_group_array(alias ORDER BY alias) FROM series_aliases WHERE series_id=s.id)`

func readSeries(r row) (domain.Series, error) {
	var v domain.Series
	var created, updated int64
	var aliases string
	err := r.Scan(&v.ID, &v.Title, &v.OriginalTitle, &v.Kind, &v.Year, &v.AirDate, &v.CoverPath, &v.Favorite, &v.Origin, &created, &updated, &aliases)
	if err != nil {
		return v, err
	}
	v.CreatedAt = instant(created)
	v.UpdatedAt = instant(updated)
	return v, json.Unmarshal([]byte(aliases), &v.Aliases)
}

func (s *Store) matches(v domain.Series, text, key string) bool {
	match := func(title string) bool {
		return strings.Contains(strings.ToLower(title), text) || key != "" && strings.Contains(s.key(title), key)
	}
	return text == "" || match(v.Title) || match(v.OriginalTitle) || slices.ContainsFunc(v.Aliases, match)
}

type summary struct {
	domain.SeriesCard
	first *domain.Episode
}

func (c *summary) add(e domain.Episode, watched, playable, resume bool, at *int64) {
	c.Started = c.Started || resume
	if e.Kind.Extra() {
		return
	}
	c.Episodes++
	if playable {
		c.Playable++
	}
	if watched {
		c.Watched++
		if at != nil && (c.LastWatchedAt == nil || *at >= c.LastWatchedAt.UnixMilli()) {
			c.LastWatchedAt = optional(at)
			c.Next = nil
		}
	} else {
		if c.first == nil {
			c.first = &e
		}
		if c.Next == nil {
			c.Next = &e
		}
	}
}

func (c *summary) include(filter domain.SeriesFilter) bool {
	switch filter {
	case domain.FilterFavorite:
		return c.Series.Favorite
	case domain.FilterWatching:
		return c.Started || c.Watched > 0 && c.Watched < c.Episodes
	case domain.FilterWatched:
		return c.Watched > 0 && c.Watched == c.Episodes
	case domain.FilterUnwatched:
		return c.Watched == 0 && !c.Started
	}
	return true
}

func (s *Store) cards(ctx context.Context, q domain.SeriesQuery, id *domain.SeriesID) ([]domain.SeriesCard, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fail(err)
	}
	defer tx.Rollback()
	where, episodes := "", ""
	var args []any
	if id != nil {
		where = " WHERE s.id=?"
		episodes = " WHERE e.series_id=?"
		args = []any{*id}
	}
	list, err := collect(ctx, tx, readSeries, "SELECT "+seriesCols+" FROM series s"+where, args...)
	if err != nil {
		return nil, err
	}
	index := map[domain.SeriesID]*summary{}
	// Literal substring matching also handles wildcard characters and original titles without stored keys.
	text, key := strings.ToLower(q.Text), s.key(q.Text)
	for _, v := range list {
		if s.matches(v, text, key) {
			index[v.ID] = &summary{SeriesCard: domain.SeriesCard{Series: v}}
		}
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+episodeCols+`,coalesce(b.watched,w.watched,0),`+watchTimeSQL+`,
 EXISTS(SELECT 1 FROM episode_assets l JOIN sources x ON x.asset_id=l.asset_id JOIN library_roots r ON r.id=x.root_id WHERE l.episode_id=e.id AND x.available AND r.online),
 EXISTS(SELECT 1 FROM episode_assets l JOIN progress p ON p.asset_id=l.asset_id WHERE l.episode_id=e.id AND p.position>0 AND NOT p.completed)`+episodeFrom+episodes+episodeOrder, append([]any{s.owner.Load()}, args...)...)
	if err != nil {
		return nil, fail(err)
	}
	defer rows.Close()
	for rows.Next() {
		var e domain.Episode
		var watched, playable, resume bool
		var at *int64
		if err = rows.Scan(append(episodeFields(&e), &watched, &at, &playable, &resume)...); err != nil {
			return nil, fail(err)
		}
		if c := index[e.SeriesID]; c != nil {
			c.add(e, watched, playable, resume, at)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, fail(err)
	}
	var out []domain.SeriesCard
	for _, c := range index {
		if c.include(q.Filter) {
			if c.Next == nil {
				c.Next = c.first
			}
			out = append(out, c.SeriesCard)
		}
	}
	slices.SortFunc(out, func(a, b domain.SeriesCard) int {
		var d int
		switch q.Sort {
		case domain.SortRecentAdded:
			d = b.Series.CreatedAt.Compare(a.Series.CreatedAt)
		case domain.SortRecentWatch:
			d = watchTime(b.LastWatchedAt).Compare(watchTime(a.LastWatchedAt))
		case domain.SortYear:
			d = cmp.Compare(b.Series.Year, a.Series.Year)
		}
		return cmp.Or(d, strings.Compare(strings.ToLower(a.Series.Title), strings.ToLower(b.Series.Title)), cmp.Compare(a.Series.ID, b.Series.ID))
	})
	out = out[min(len(out), max(0, q.Offset)):]
	if q.Limit > 0 && q.Limit < len(out) {
		out = out[:q.Limit]
	}
	return out, nil
}

func watchTime(t *time.Time) time.Time {
	if t != nil {
		return *t
	}
	return time.Time{}
}

func (s *Store) Series(ctx context.Context, q domain.SeriesQuery) ([]domain.SeriesCard, error) {
	return s.cards(ctx, q, nil)
}

func (s *Store) SeriesByID(ctx context.Context, id domain.SeriesID) (domain.SeriesCard, error) {
	list, err := s.cards(ctx, domain.SeriesQuery{}, &id)
	if err != nil {
		return domain.SeriesCard{}, err
	}
	if len(list) == 0 {
		return domain.SeriesCard{}, fail(sql.ErrNoRows)
	}
	return list[0], nil
}

func (s *Store) Continue(ctx context.Context, limit int) ([]domain.ContinueItem, error) {
	out, err := s.unfinished(ctx, false)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, lastSeenFirst)
	return head(out, limit), nil
}

func (s *Store) UpNext(ctx context.Context, limit int) ([]domain.ContinueItem, error) {
	out, err := s.unfinished(ctx, true)
	if err != nil {
		return nil, err
	}
	group := func(v domain.ContinueItem) int {
		switch {
		case v.Away():
			return 2
		case v.New():
			return 1
		}
		return 0
	}
	slices.SortFunc(out, func(a, b domain.ContinueItem) int {
		g := group(a)
		if d := cmp.Compare(g, group(b)); d != 0 {
			return d
		}
		if g == 1 {
			return cmp.Or(b.Arrived.Compare(a.Arrived), lastSeenFirst(a, b))
		}
		return lastSeenFirst(a, b)
	})
	return head(out, limit), nil
}

func lastSeenFirst(a, b domain.ContinueItem) int {
	return cmp.Or(b.LastSeen.Compare(a.LastSeen), cmp.Compare(a.Asset.Asset.ID, b.Asset.Asset.ID))
}

func head(list []domain.ContinueItem, limit int) []domain.ContinueItem {
	if limit > 0 && limit < len(list) {
		return list[:limit]
	}
	return list
}

// unfinished finds the episode to go on with in each series that was started,
// and videos of no series that were. With away it also gives series of which
// nothing can be reached because their disk is disconnected; a file missing on
// a connected one is gone for good.
func (s *Store) unfinished(ctx context.Context, away bool) ([]domain.ContinueItem, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fail(err)
	}
	defer tx.Rollback()
	offline := map[domain.RootID]bool{}
	if away {
		ids, err := collect(ctx, tx, func(r row) (id domain.RootID, err error) { return id, r.Scan(&id) }, "SELECT id FROM library_roots WHERE NOT online")
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			offline[id] = true
		}
	}
	reachable := func(a domain.AssetView) bool { return a.Path != "" }
	disconnected := func(a domain.AssetView) bool {
		return a.Path == "" && slices.ContainsFunc(a.Sources, func(src domain.MediaSource) bool { return offline[src.RootID] })
	}
	owner := s.owner.Load()
	series, err := collect(ctx, tx, readSeries, "SELECT "+seriesCols+` FROM series s WHERE s.id IN (
 SELECT e.series_id FROM episodes e JOIN episode_watch w ON w.episode_id=e.id WHERE w.watched
 UNION SELECT e.series_id FROM episodes e JOIN sync_projection b ON b.episode_id=e.id WHERE b.owner=? AND b.watched
 UNION SELECT e.series_id FROM progress p JOIN episode_assets l ON l.asset_id=p.asset_id JOIN episodes e ON e.id=l.episode_id WHERE p.completed OR p.position>0)`, owner)
	if err != nil {
		return nil, err
	}
	var out []domain.ContinueItem
	for _, v := range series {
		eps, err := views(ctx, tx, owner, "WHERE e.series_id=?", v.ID)
		if err != nil {
			return nil, err
		}
		item := s.continueSeries(eps, reachable)
		if item == nil && len(offline) > 0 {
			item = s.continueSeries(eps, disconnected)
		}
		if item != nil {
			item.Series = &v
			out = append(out, *item)
		}
	}
	pending, err := collect(ctx, tx, readAsset, "SELECT "+assetCols+assetFrom+`WHERE p.position>0 AND NOT p.completed AND NOT EXISTS(SELECT 1 FROM episode_assets l WHERE l.asset_id=a.id)`)
	if err != nil {
		return nil, err
	}
	for _, a := range pending {
		if pos := watch.ResumePosition(a.Progress, s.policy); a.Path != "" && pos > 0 {
			out = append(out, domain.ContinueItem{Asset: a, Resume: pos, LastSeen: a.Progress.UpdatedAt, Arrived: a.Asset.CreatedAt})
		}
	}
	return out, nil
}

// continueSeries goes by the files that open accepts.
func (s *Store) continueSeries(eps []domain.EpisodeView, open func(domain.AssetView) bool) *domain.ContinueItem {
	var resume, first, next *domain.ContinueItem
	var completed time.Time
	for _, v := range eps {
		e := v.Episode
		// Another version of an episode is not a new episode.
		var arrived time.Time
		for i, a := range v.Assets {
			if i == 0 || a.Asset.CreatedAt.Before(arrived) {
				arrived = a.Asset.CreatedAt
			}
		}
		if v.Watch.Watched && !e.Kind.Extra() && v.Watch.WatchedAt != nil && !v.Watch.WatchedAt.Before(completed) {
			completed = *v.Watch.WatchedAt
			next = nil
		}
		for _, a := range v.Assets {
			p := a.Progress
			if p == nil {
				continue
			}
			if p.Completed {
				if !e.Kind.Extra() && !p.UpdatedAt.Before(completed) {
					completed = p.UpdatedAt
					next = nil
				}
			} else if pos := watch.ResumePosition(p, s.policy); open(a) && pos > 0 && (resume == nil || p.UpdatedAt.After(resume.LastSeen)) {
				resume = &domain.ContinueItem{Episode: &e, Asset: a, Resume: pos, LastSeen: p.UpdatedAt, Arrived: arrived}
			}
		}
		if i := slices.IndexFunc(v.Assets, open); i >= 0 && !e.Kind.Extra() && !v.Watch.Watched {
			item := &domain.ContinueItem{Episode: &e, Asset: v.Assets[i], Arrived: arrived}
			if first == nil {
				first = item
			}
			if next == nil {
				next = item
			}
		}
	}
	if resume != nil && !resume.LastSeen.Before(completed) {
		return resume
	}
	if next == nil {
		next = first
	}
	if next != nil && !completed.IsZero() {
		next.LastSeen = completed
		return next
	}
	return nil
}
