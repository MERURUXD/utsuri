package domain

import "time"

// Owner zero is the offline library. Neither signing in nor changing accounts
// transfers its history to an online account.
type SyncOptions struct {
	Disabled, NoAutoCollect, Public bool
}

type SyncStatus struct {
	Options      SyncOptions
	Imported     bool
	Full, Active time.Time
}

type ImportPreview struct {
	Account, Subjects, Ratings, Episodes, Conflicts int
	Digest                                          [32]byte
}

// SyncValue holds one independently editable field. Sent survives a lost
// response: a second edit may have been made while the first was in flight.
type SyncValue struct {
	Value, Base        int
	Known, Dirty, Auto bool
	Sent, Conflict     *int
	Changed            time.Time
}

type SyncedEpisode struct {
	SyncValue
	Local EpisodeID
	// Project a remote clear only after an actual watch or a local edit.
	Project bool
}

// SyncRecord is the merge unit. Keeping the outbox, last confirmed values and
// conflicts together makes a partial upload recoverable without a second log.
type SyncRecord struct {
	Subject       Subject
	Private       bool
	Status, Score SyncValue
	Episodes      map[int]*SyncedEpisode
	Checked       time.Time
	Missing       bool
	Failure       Code
}

func (r SyncRecord) Pending() bool {
	if r.Status.Dirty || r.Score.Dirty {
		return true
	}
	for _, e := range r.Episodes {
		if e.Dirty {
			return true
		}
	}
	return false
}

func (r SyncRecord) Collection() Collection {
	return Collection{Subject: r.Subject, Type: CollectionType(r.Status.Value), Private: r.Private, Rate: r.Score.Value, UpdatedAt: r.Status.Changed}
}

// WatchChange is committed with a local completion or manual correction,
// even when the metadata needed to identify its online episode is unavailable.
type WatchChange struct {
	ID              int64
	Episode         EpisodeID
	Watched, Manual bool
	At              time.Time
}
