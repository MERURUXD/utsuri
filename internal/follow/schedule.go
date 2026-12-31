package follow

import (
	"time"

	"utsuri/internal/domain"
)

const day = 24 * time.Hour

func air(e domain.FollowEpisode) time.Time {
	t, err := time.ParseInLocation(time.DateOnly, e.AirDate, time.FixedZone("JST", 9*3600))
	if err != nil {
		return time.Time{}
	}
	return t
}

// Next says when f is due, zero when never: it is paused or complete.
func Next(f domain.Follow, now time.Time) time.Time {
	if f.Paused || f.SyncPaused || Complete(f, now) {
		return time.Time{}
	}
	offset := time.Duration(uint(f.Subject.ID)*73%181) * time.Second
	var due time.Time
	var nextNumber float64
	var unknown bool
	for _, e := range f.Episodes {
		if !pending(e) || Watched(f, e) {
			continue
		}
		start := air(e)
		if start.IsZero() || start.After(now) {
			if nextNumber == 0 || e.Number < nextNumber {
				nextNumber = e.Number
				unknown = start.IsZero()
			}
			if start.IsZero() {
				continue
			}
		}
		// Base the interval on the last answer. Crossing a cadence boundary
		// while the app was closed must not postpone an already due check.
		at := start
		if !f.CheckedAt.Before(start) {
			interval := day
			switch age := f.CheckedAt.Sub(start); {
			case age < 2*day:
				interval = 30 * time.Minute
			case age < 14*day:
				interval = 4 * time.Hour
			}
			at = f.CheckedAt.Add(interval)
		}
		if due.IsZero() || at.Before(due) {
			due = at
		}
	}
	if due.IsZero() {
		due = f.CheckedAt.Add(day)
	}
	if at := f.CheckedAt.Add(4 * time.Hour); unknown && at.Before(due) {
		due = at
	}
	if at := f.CheckedAt.Add(time.Hour); f.RefreshedAt.IsZero() && at.Before(due) {
		due = at // nothing can be told apart without the episode list
	}
	due = due.Add(offset)
	// The lookup can succeed and the handoff still fail. In that case
	// CheckedAt equals TriedAt and an old episode would wait an entire day.
	if f.TriedAt.After(f.CheckedAt) || f.Code != "" && !f.TriedAt.IsZero() {
		due = f.TriedAt.Add(30*time.Minute + offset)
	}
	if due.Before(now) {
		return now
	}
	return due
}

// StaleList says whether the episode list should be read again first.
func StaleList(f domain.Follow, now time.Time) bool {
	return f.RefreshedAt.IsZero() || now.Sub(f.RefreshedAt) > day
}

// Complete says that every regular episode is known, has aired and was dealt with.
func Complete(f domain.Follow, now time.Time) bool {
	if f.Subject.Episodes <= 0 || len(f.Episodes) < f.Subject.Episodes {
		return false
	}
	for _, e := range f.Episodes {
		if !Aired(e, now) {
			return false
		}
		switch e.State {
		case domain.FollowOwned, domain.FollowTaken, domain.FollowEarly, domain.FollowSkipped:
		default:
			if !Watched(f, e) {
				return false
			}
		}
	}
	return true
}

// Late says that the episode aired more than a week ago and still waits.
func Late(e domain.FollowEpisode, now time.Time) bool {
	start := air(e)
	return e.State == domain.FollowWaiting && !start.IsZero() && now.Sub(start) > 7*day
}

// Aired says whether e has aired. An unknown date has not.
func Aired(e domain.FollowEpisode, now time.Time) bool {
	start := air(e)
	return !start.IsZero() && !start.After(now)
}
