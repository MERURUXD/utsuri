package app

import (
	"context"

	"utsuri/internal/domain"
)

func (a *App) Rating(ctx context.Context, subject int) (domain.Rating, error) {
	if subject <= 0 {
		return domain.Rating{}, domain.E(domain.CodeInvalidArgument, "rating", nil)
	}
	me, _, err := a.Account(ctx)
	if err != nil {
		return domain.Rating{}, err
	}
	r, err := a.SyncRecord(ctx, me.ID, subject)
	return domain.Rating{Subject: subject, Score: r.Score.Value, At: r.Score.Changed, Pending: r.Score.Dirty}, err
}

func (a *App) Rate(ctx context.Context, subject, score int) error {
	if subject <= 0 || score < 0 || score > 10 {
		return domain.E(domain.CodeInvalidArgument, "rate", nil)
	}
	return a.editCollection(ctx, subject, func(r *domain.SyncRecord) {
		if score > 0 && r.Missing && r.Status.Base == 0 {
			r.Missing = false
		}
		setValue(&r.Score, score, false, a.d.Clock())
		if score == 0 && !r.Score.Known && r.Score.Sent == nil {
			r.Score.Dirty = false
		}
	})
}

// Ratings share the collection queue. Creating a missing collection, updating a
// score, and marking episodes must not race one another.
func (a *App) SyncRatings(ctx context.Context) error {
	_, err := a.syncCollections(ctx, syncPending, 0)
	return err
}

func (a *App) PullRating(ctx context.Context, subject int) (bool, error) {
	old, err := a.Rating(ctx, subject)
	if err != nil || old.Pending || !a.AccountAvailable() {
		return false, err
	}
	if _, err = a.syncCollections(ctx, syncDetail, subject); err != nil {
		return false, err
	}
	current, err := a.Rating(ctx, subject)
	return !current.Pending && current.Score != old.Score, err
}
