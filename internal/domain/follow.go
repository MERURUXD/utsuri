package domain

import "time"

// Follow is a subject whose new episodes the user wants as they come out. A
// season is a subject of its own, so it is followed on its own.
type Follow struct {
	Subject        Subject // as it was when last refreshed; ID identifies the follow
	Rule           FollowRule
	Auto           bool // legacy default when Strategy is empty
	Strategy       FollowStrategy
	Paused         bool   // by the user
	SyncPaused     bool   `json:"-"` // active account only
	Root           string // library folder that downloads go below
	Episodes       []FollowEpisode
	Unsure         []TorrentRelease // recent ones by the group that could not be told apart, for the user to judge
	CreatedAt      time.Time
	CheckRequested bool // a rule or strategy edit is waiting for its first check
	// RefreshedAt is when the episode list was read, CheckedAt when releases
	// were last looked for with an answer, TriedAt also without one.
	RefreshedAt, CheckedAt, TriedAt time.Time
	Code                            Code // why the last try failed, "" when it did not
}

type FollowStrategy string

const (
	FollowNormal  FollowStrategy = "normal"  // automatically fetch unwatched episodes
	FollowCollect FollowStrategy = "collect" // also fill gaps already watched
	FollowNotify  FollowStrategy = "notify"  // only offer releases
)

// Mode keeps the choice made by older clients that only set Auto.
func (f Follow) Mode() FollowStrategy {
	if f.Strategy != "" {
		return f.Strategy
	}
	if f.Auto {
		return FollowNormal
	}
	return FollowNotify
}

// FollowRule says which releases fit. An empty Resolution or Language takes any.
type FollowRule struct {
	Group      string  // as TorrentRelease.Group, never empty
	Resolution string  // as Release.Resolution
	Language   string  // zh-Hans or zh-Hant
	From       float64 // the first episode wanted, as FollowEpisode.Number, or FollowUpcoming
}

// FollowUpcoming, as FollowRule.From, stands for the first episode to air after
// the follow began. It gives way to its number once the episodes are known.
const FollowUpcoming = -1

type FollowState string

const (
	FollowWaiting FollowState = "waiting" // not aired, or not released by the group
	FollowOffered FollowState = "offered" // Candidates wait for the user
	FollowTaken   FollowState = "taken"   // download receipt; normal follows remember explicit deletions
	FollowOwned   FollowState = "owned"   // present in the library or the download queue
	FollowEarly   FollowState = "early"   // before Rule.From, and wanted again when that moves
	FollowSkipped FollowState = "skipped" // the user does not want it
)

// FollowEpisode is one regular episode of the subject.
type FollowEpisode struct {
	ID              int     // Bangumi episode ID; zero when unknown or ambiguous
	RemoteWatched   bool    `json:"-"` // active account only
	NotifiedVersion int     // highest correction already offered for a taken release
	Number          float64 // within the subject
	Sort            float64 // continues across seasons, also where Bangumi's own starts over, once the library knows the earlier ones
	Title           string
	AirDate         string // ISO date in Japan, "" when unknown
	State           FollowState
	Hash            string           // of the release taken
	Version         int              // of the release taken, 0 when unmarked
	Candidates      []TorrentRelease // the best first; beside FollowTaken they are corrected versions
}

type FollowEventKind string

const (
	FollowChanged    FollowEventKind = "changed"    // read the list again
	FollowDownloaded FollowEventKind = "downloaded" // an episode was handed to the downloads
	FollowOffers     FollowEventKind = "offers"     // an episode waits for the user's choice
)

// FollowEvent is told while follows are run.
type FollowEvent struct {
	Kind    FollowEventKind
	Subject int
	Title   string
	Episode float64 // 0 for FollowChanged
}

// FollowOptions is what the releases of a subject offer to choose from.
type FollowOptions struct {
	Groups []FollowGroup // the most active first
	Next   float64       // the first episode that has not aired, 0 when all have or the dates are unknown
	Aired  float64       // the last episode that has aired, 0 when none or unknown
}

type FollowGroup struct {
	Name        string
	Resolutions []string // the best first
	Languages   []string // zh-Hans, zh-Hant
	Latest      float64  // the last episode released, 0 when unknown
	LatestAt    time.Time
}
