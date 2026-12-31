package numbering

import "utsuri/internal/domain"

type target struct{ subject, episode int }

type syncEntry struct {
	series           domain.SeriesID
	season           int
	number, absolute float64
	target           target
}

// SyncTarget returns the Bangumi IDs only for a unique regular episode in
// the library snapshot passed to New. Pass the full series to New and rebuild
// after corrections. Whether an asset spans episodes is up to the caller.
func (m Map) SyncTarget(v domain.EpisodeView) (subject, episode int, ok bool) {
	row, found := m.targets[v.Episode.ID]
	n, abs := numbers(v.Episode)
	if !found || !validEpisode(v) || row.series != v.Episode.SeriesID ||
		row.season != SeasonOf(v) || row.number != n || row.absolute != abs {
		return 0, 0, false
	}
	return row.target.subject, row.target.episode, true
}

// A missing season is allowed for continuous numbering. A broken season
// reference or an explicit season zero is not an unseasoned episode.
func validEpisode(v domain.EpisodeView) bool {
	if v.Episode.Kind != domain.EpisodeRegular || v.Episode.ID <= 0 {
		return false
	}
	if v.Season == nil {
		return v.Episode.SeasonID == nil
	}
	return SeasonOf(v) > 0 && (v.Episode.SeasonID == nil || *v.Episode.SeasonID == v.Season.ID)
}

func (m Map) syncTargets(meta domain.Metadata, eps []domain.EpisodeView) map[domain.EpisodeID]syncEntry {
	if len(eps) == 0 || len(m.entries) == 0 {
		return nil
	}
	// Unlike titles, a write cannot tolerate two local episodes claiming
	// the same target, even if one uses continuing numbers. Zero blocks it.
	owner := map[target]domain.EpisodeID{}
	rows := make(map[domain.EpisodeID]syncEntry, len(eps))
	for _, v := range eps {
		if v.Episode.Kind != domain.EpisodeRegular {
			continue
		}
		id, season := v.Episode.ID, SeasonOf(v)
		n, abs := numbers(v.Episode)
		i, _, doubt, ok := m.find(season, n, abs)
		if !ok || doubt {
			// Either reading might belong to this file.
			for _, hits := range [][]int{m.local(season, n), m.whole(season, n), m.whole(season, abs)} {
				for _, j := range hits {
					p := m.entries[j].place
					owner[target{p.Subject, p.Episode.ID}] = 0
				}
			}
			continue
		}
		p := m.entries[i].place
		k := target{p.Subject, p.Episode.ID}
		if other, claimed := owner[k]; claimed && other != id {
			owner[k] = 0
			continue
		}
		owner[k] = id
		if !validEpisode(v) || k.subject <= 0 || k.episode <= 0 || m.byID[k] < 0 || m.entries[i].season == 0 ||
			season > 0 && season != p.Season ||
			meta.SeriesID > 0 && v.Episode.SeriesID > 0 && v.Episode.SeriesID != meta.SeriesID ||
			p.Subject == meta.Subject.ID && meta.Season > 0 && meta.Season != p.Season {
			continue
		}
		row := syncEntry{v.Episode.SeriesID, season, n, abs, k}
		if old, seen := rows[id]; seen && old != row {
			owner[old.target], owner[k] = 0, 0
		}
		rows[id] = row
	}
	for id, row := range rows {
		if owner[row.target] != id {
			delete(rows, id)
		}
	}
	return rows
}
