package domain

import "time"

// CollectionType follows Bangumi's subject states. Uncollected is local only.
type CollectionType int

const (
	Uncollected CollectionType = iota
	Wish
	Done
	Doing
	OnHold
	Dropped
)

type Collection struct {
	Subject   Subject
	Type      CollectionType
	Rate      int
	Private   bool
	UpdatedAt time.Time // Bangumi may leave this unchanged after rating or progress edits.
}

type EpisodeState struct {
	Episode   SubjectEpisode
	Type      int       // 0 none, 1 wish, 2 done, 3 dropped
	UpdatedAt time.Time // zero when Bangumi has no record of the time
}
