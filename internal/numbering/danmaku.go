package numbering

import "utsuri/internal/domain"

// DanmakuSpan describes the numbers that can still identify this episode
// when a service groups several Bangumi subjects under one work.
type DanmakuSpan struct {
	Shared        bool
	unknown       bool
	season, whole float64
}

// Only an earlier part can make a restart at one unsafe. Do not probe other
// subjects on the network just to discover whether they share this work.
func (m Map) DanmakuSpan(meta domain.Metadata, eps []domain.EpisodeView, p Place, work int64, works map[int]int64) DanmakuSpan {
	var span DanmakuSpan
	if p.Subject <= 0 || len(meta.More) == 0 {
		return span
	}
	span.season = m.SeasonNumber(p.Subject, p.Episode.ID)
	if len(m.whole(0, p.Whole)) == 1 {
		span.whole = p.Whole
	}
	for _, part := range parts(meta, eps) {
		id := part.subject.ID
		if id == p.Subject && !part.unordered {
			break
		}
		if id <= 0 || id == p.Subject || part.season > p.Season {
			continue
		}
		switch {
		case work > 0 && works[id] == work:
			span.Shared = true
			if part.season < p.Season {
				span.season = 0 // only a series-wide number could be unique
			}
		case part.season == p.Season && (work == 0 || works[id] == 0):
			span.unknown = true
		}
	}
	return span
}

// Possible retains all readings for an unresolved work. Safe is stricter:
// the part-local number might already belong to an earlier part.
func (s DanmakuSpan) Possible(n float64) bool {
	return !s.Shared || n == 0 || n == s.season || n == s.whole
}

func (s DanmakuSpan) Safe(n float64) bool {
	return !s.Shared && !s.unknown || n == s.season || n == s.whole
}

// ValidDanmakuNumber checks the same evidence on reuse and under the write
// transaction. Splitting a previously shared work can restore a competing
// part-local reading even if the continuing number itself still exists.
func (m Map) ValidDanmakuNumber(meta domain.Metadata, eps []domain.EpisodeView, p Place, link domain.DanmakuLink, works map[int]int64) bool {
	if link.MatchNumber == 0 {
		return true
	}
	n := float64(link.MatchNumber)
	span := m.DanmakuSpan(meta, eps, p, link.WorkID, works)
	return span.Shared == link.SharedWork && span.Safe(n) && m.UniqueNumber(p, n)
}
