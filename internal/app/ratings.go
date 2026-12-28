package app

import (
	"cmp"
	"context"
	"strconv"

	"utsuri/internal/domain"
	"utsuri/internal/numbering"
)

// Rating returns a zero Score where the user has not rated the subject.
func (a *App) Rating(ctx context.Context, subject int) (domain.Rating, error) {
	if subject <= 0 {
		return domain.Rating{}, domain.E(domain.CodeInvalidArgument, "rating", nil)
	}
	return a.LoadRating(ctx, subject)
}

// Rate saves a score locally, including while signed out.
func (a *App) Rate(ctx context.Context, subject, score int) error {
	if subject <= 0 || score < 0 || score > 10 {
		return domain.E(domain.CodeInvalidArgument, "rate", nil)
	}
	return a.SaveRating(ctx, domain.Rating{Subject: subject, Score: score, At: a.d.Clock(), Pending: true})
}

func (a *App) ratingSession(ctx context.Context) (domain.Account, string, error) {
	me, ok, err := a.Account(ctx)
	if err != nil || !ok || !a.AccountAvailable() {
		return me, "", err
	}
	token, err := a.Token(ctx)
	if err != nil {
		return me, "", err
	}
	current, ok, err := a.Account(ctx)
	if !ok || current.ID != me.ID {
		return me, "", err
	}
	return current, token, err
}

func (a *App) collectionType(ctx context.Context, subject int) (int, error) {
	ids, err := a.RatingSeries(ctx, subject)
	if err != nil {
		return 0, err
	}
	seen := false
	for _, id := range ids {
		m, err := a.Metadata(ctx, id)
		if err != nil {
			return 0, err
		}
		eps, err := a.Episodes(ctx, id)
		if err != nil {
			return 0, err
		}
		places := numbering.New(m, eps)
		for _, v := range eps {
			p, ok := places.FindEpisode(v)
			if !ok || p.Subject != subject {
				continue
			}
			if p.Doubt || !v.Watch.Watched {
				return 3, nil
			}
			seen = true
		}
	}
	if seen {
		return 2, nil
	}
	return 3, nil
}

// SyncRatings serializes account traffic, leaving local edits free to proceed.
func (a *App) SyncRatings(ctx context.Context) error {
	if !a.AccountAvailable() {
		return nil
	}
	select {
	case a.ratingGate <- struct{}{}:
		defer func() { <-a.ratingGate }()
	case <-ctx.Done():
		return domain.E(domain.CodeCanceled, "sync ratings", ctx.Err())
	}
	pending, err := a.PendingRatings(ctx)
	if err != nil || len(pending) == 0 {
		return err
	}
	me, token, err := a.ratingSession(ctx)
	if err != nil || token == "" {
		return err
	}
	var refused error
	for _, r := range pending {
		current, ok, err := a.Account(ctx)
		if err != nil || !ok || current.ID != me.ID {
			return err
		}
		started, err := a.BeginRating(ctx, r)
		if err != nil {
			return err
		}
		if !started {
			continue
		}
		err = a.d.OAuth.SetRating(ctx, token, r.Subject, r.Score, 0)
		if domain.CodeOf(err) == domain.CodeNotFound {
			err = nil
			if r.Score != 0 {
				kind, e := a.collectionType(ctx, r.Subject)
				if e != nil {
					return e
				}
				// A clear during PATCH must not create a collection.
				latest, e := a.Rating(ctx, r.Subject)
				if e != nil {
					return e
				}
				if !latest.Pending || !latest.At.Equal(r.At) {
					continue
				}
				err = a.d.OAuth.SetRating(ctx, token, r.Subject, r.Score, kind)
			}
		}
		// A subject that Bangumi refuses must not hold up the others.
		if code := domain.CodeOf(err); code == domain.CodeNotFound || code == domain.CodeInvalidArgument {
			refused = cmp.Or(refused, err)
			continue
		}
		if err != nil {
			return err
		}
		current, ok, err = a.Account(ctx)
		if err != nil || !ok || current.ID != me.ID {
			return err
		}
		if err = a.FinishRating(ctx, r); err != nil {
			return err
		}
	}
	return refused
}

// PullRating never replaces an edit made while the request was away.
func (a *App) PullRating(ctx context.Context, subject int) (bool, error) {
	if !a.AccountAvailable() {
		return false, nil
	}
	select {
	case a.ratingGate <- struct{}{}:
		defer func() { <-a.ratingGate }()
	case <-ctx.Done():
		return false, domain.E(domain.CodeCanceled, "pull rating", ctx.Err())
	}
	old, err := a.Rating(ctx, subject)
	if err != nil || old.Pending {
		return false, err
	}
	me, token, err := a.ratingSession(ctx)
	if err != nil || token == "" {
		return false, err
	}
	// Token refresh can take long enough for a new edit.
	latest, err := a.Rating(ctx, subject)
	if err != nil || latest.Pending || !latest.At.Equal(old.At) {
		return false, err
	}
	score, err := a.d.OAuth.Rating(ctx, token, cmp.Or(me.Name, strconv.Itoa(me.ID)), subject)
	if err != nil || old.Score == score {
		return false, err
	}
	current, ok, err := a.Account(ctx)
	if err != nil || !ok || current.ID != me.ID {
		return false, err
	}
	return a.ImportRating(ctx, domain.Rating{Subject: subject, Score: score, At: a.d.Clock()}, old.At)
}
