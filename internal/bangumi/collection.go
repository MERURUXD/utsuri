package bangumi

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"utsuri/internal/domain"
)

// The API can omit the slim subject (in particular on a single lookup).
// Its score, rank and short summary are flat, unlike /v0/subjects/{id}.
type collectionRow struct {
	SubjectID   int `json:"subject_id"`
	SubjectType int `json:"subject_type"`
	Type        domain.CollectionType
	Rate        *int
	Private     *bool
	UpdatedAt   time.Time `json:"updated_at"`
	Subject     *struct {
		subject
		Type         int
		Score        float64
		Rank         int
		ShortSummary string `json:"short_summary"`
	}
}

func (r collectionRow) value() (domain.Collection, int) {
	if r.SubjectID <= 0 || r.SubjectType != 2 || r.Type < domain.Wish || r.Type > domain.Dropped ||
		r.Rate == nil || *r.Rate < 0 || *r.Rate > 10 || r.Private == nil || r.UpdatedAt.IsZero() {
		return domain.Collection{}, 0
	}
	s := subject{ID: r.SubjectID}
	if slim := r.Subject; slim != nil {
		if slim.ID != r.SubjectID || slim.Type != 2 {
			return domain.Collection{}, 0
		}
		s = slim.subject
		s.Summary, s.Rating.Score, s.Rating.Rank = slim.ShortSummary, slim.Score, slim.Rank
	}
	return domain.Collection{Subject: s.value(), Type: r.Type, Rate: *r.Rate, Private: *r.Private, UpdatedAt: r.UpdatedAt}, r.SubjectID
}

type episodeStateRow struct {
	Episode   episode
	Type      *int
	UpdatedAt int64 `json:"updated_at"`
}

// Offsets count wire rows, but only distinct IDs count toward completeness.
// A moving or truncated list must never look like a successful partial sync.
// decode returns ID zero for an invalid row.
func collectionPages[Row, Value any](ctx context.Context, o OAuth, access, path string, limit int, decode func(Row) (Value, int)) ([]Value, error) {
	var out []Value
	seen := make(map[int]bool)
	if strings.Contains(path, "?") {
		path += "&"
	} else {
		path += "?"
	}
	total := -1
	for offset := 0; ; {
		var page struct {
			Total, Offset *int
			Data          []Row
		}
		endpoint := fmt.Sprintf("%slimit=%d&offset=%d", path, limit, offset)
		if err := o.collectionRequest(ctx, access, http.MethodGet, endpoint, nil, &page); err != nil {
			return nil, err
		}
		if page.Total == nil || *page.Total < 0 || total >= 0 && total != *page.Total ||
			page.Offset != nil && *page.Offset != offset || page.Data == nil || len(page.Data) > limit {
			break
		}
		total = *page.Total
		before := len(out)
		for _, row := range page.Data {
			item, id := decode(row)
			if id == 0 {
				return nil, domain.E(domain.CodeUnavailable, "invalid bangumi collection item", nil)
			}
			if !seen[id] {
				seen[id] = true
				out = append(out, item)
			}
		}
		offset += len(page.Data)
		if len(out) == total {
			return out, nil
		}
		if len(out) == before || offset >= total {
			break
		}
	}
	return nil, domain.E(domain.CodeUnavailable, "incomplete bangumi collection", nil)
}

// Collections reads all anime states, including private entries visible to access.
func (o OAuth) Collections(ctx context.Context, access, username string) ([]domain.Collection, error) {
	if !validUsername(username) {
		return nil, domain.E(domain.CodeInvalidArgument, "collections", nil)
	}
	path := url.PathEscape(username) + "/collections?subject_type=2"
	return collectionPages(ctx, o, access, path, 50, collectionRow.value)
}

func (o OAuth) Collection(ctx context.Context, access, username string, subject int) (domain.Collection, error) {
	if !validUsername(username) || subject <= 0 {
		return domain.Collection{}, domain.E(domain.CodeInvalidArgument, "collection", nil)
	}
	path := fmt.Sprintf("%s/collections/%d", url.PathEscape(username), subject)
	var row collectionRow
	if err := o.collectionRequest(ctx, access, http.MethodGet, path, nil, &row); err != nil {
		return domain.Collection{}, err
	}
	item, id := row.value()
	if id != subject {
		return domain.Collection{}, domain.E(domain.CodeUnavailable, "invalid bangumi collection", nil)
	}
	return item, nil
}

func (o OAuth) EpisodeStates(ctx context.Context, access string, subject int) ([]domain.EpisodeState, error) {
	if subject <= 0 {
		return nil, domain.E(domain.CodeInvalidArgument, "episode states", nil)
	}
	path := fmt.Sprintf("-/collections/%d/episodes", subject)
	return collectionPages(ctx, o, access, path, 100, func(r episodeStateRow) (domain.EpisodeState, int) {
		e := r.Episode
		if e.ID <= 0 || e.SubjectID != 0 && e.SubjectID != subject || e.Type == nil ||
			r.Type == nil || *r.Type < 0 || *r.Type > 3 || r.UpdatedAt < 0 {
			return domain.EpisodeState{}, 0
		}
		item := domain.EpisodeState{Episode: e.value(), Type: *r.Type}
		if r.UpdatedAt != 0 {
			item.UpdatedAt = time.Unix(r.UpdatedAt, 0).UTC()
		}
		return item, e.ID
	})
}

// SetCollection leaves privacy untouched unless creation is explicitly requested.
func (o OAuth) SetCollection(ctx context.Context, access string, subject int, kind domain.CollectionType, createPrivate *bool) error {
	if subject <= 0 || kind < domain.Wish || kind > domain.Dropped {
		return domain.E(domain.CodeInvalidArgument, "set collection", nil)
	}
	method := http.MethodPatch
	if createPrivate != nil {
		method = http.MethodPost
	}
	body := struct {
		Type    domain.CollectionType `json:"type"`
		Private *bool                 `json:"private,omitempty"`
	}{kind, createPrivate}
	return o.collectionRequest(ctx, access, method, fmt.Sprintf("-/collections/%d", subject), body, nil)
}

func (o OAuth) SetEpisodeStates(ctx context.Context, access string, subject int, ids []int, kind int) error {
	if subject <= 0 || len(ids) == 0 || kind < 0 || kind > 3 {
		return domain.E(domain.CodeInvalidArgument, "set episode states", nil)
	}
	for _, id := range ids {
		if id <= 0 {
			return domain.E(domain.CodeInvalidArgument, "episode id", nil)
		}
	}
	body := struct {
		IDs  []int `json:"episode_id"`
		Type int   `json:"type"`
	}{ids, kind}
	return o.collectionRequest(ctx, access, http.MethodPatch, fmt.Sprintf("-/collections/%d/episodes", subject), body, nil)
}
