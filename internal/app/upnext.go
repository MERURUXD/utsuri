package app

import (
	"cmp"
	"context"

	"utsuri/internal/domain"
)

// UpNext is what to go on with, as the catalog orders it, with the titles of
// Bangumi for episodes whose files do not name them.
func (a *App) UpNext(ctx context.Context, limit int) ([]domain.ContinueItem, error) {
	items, err := a.Catalog.UpNext(ctx, limit)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		if it.Series == nil || it.Episode == nil || it.Episode.Title != "" {
			continue
		}
		m, err := a.Metadata(ctx, it.Series.ID)
		if err != nil {
			return nil, err
		}
		if m.Subject.ID == 0 {
			continue
		}
		eps, err := a.Episodes(ctx, it.Series.ID)
		if err != nil {
			return nil, err
		}
		for _, season := range a.Seasons(eps, m) {
			for _, e := range season.Episodes {
				if e.Local != nil && e.Local.Episode.ID == it.Episode.ID {
					it.Episode.Title = cmp.Or(e.Online.Title, e.Online.Original)
				}
			}
		}
	}
	return items, nil
}
