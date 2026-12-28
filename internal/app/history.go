package app

import (
	"context"
	"time"

	"utsuri/internal/domain"
)

// HistoryPart is a run of whole days of the history, the newest play first.
// Since is where it ends: what follows is before it. It is zero at the end of
// the history.
type HistoryPart struct {
	Plays []domain.Play
	Since time.Time
}

// HistoryBefore reads on from where a part ended, or from the newest play for
// the zero time: at least n plays while there are as many. A part ends between
// two days and names a time, not a count of rows, so that plays which come and
// go meanwhile leave no gap and repeat nothing.
func (a *App) HistoryBefore(ctx context.Context, before time.Time, n int) (HistoryPart, error) {
	n = max(n, 1)
	plays, err := a.Plays(ctx, time.Time{}, before, n+1)
	if err != nil || len(plays) <= n {
		return HistoryPart{Plays: plays}, err
	}
	day := a.dayOf(plays[n-1].History.StartedAt)
	if plays[n].History.StartedAt.Before(day) {
		return HistoryPart{Plays: plays[:n], Since: day}, nil
	}
	return a.historyPart(ctx, day, before)
}

// HistorySince reads again what one or several parts gave down to since.
func (a *App) HistorySince(ctx context.Context, since time.Time) (HistoryPart, error) {
	return a.historyPart(ctx, since, time.Time{})
}

func (a *App) historyPart(ctx context.Context, since, before time.Time) (HistoryPart, error) {
	plays, err := a.Plays(ctx, since, before, 0)
	if err != nil {
		return HistoryPart{}, err
	}
	if !since.IsZero() {
		older, err := a.Plays(ctx, time.Time{}, since, 1)
		if err != nil {
			return HistoryPart{}, err
		}
		if len(older) == 0 {
			since = time.Time{}
		}
	}
	return HistoryPart{plays, since}, nil
}

// dayOf is when the day of t began where the user is.
func (a *App) dayOf(t time.Time) time.Time {
	t = t.In(a.d.Clock().Location())
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}
