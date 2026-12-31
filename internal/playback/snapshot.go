package playback

import "time"

// State is the session state.
type State string

const (
	StateIdle    State = "idle"
	StateOpening State = "opening"
	StatePlaying State = "playing"
	StatePaused  State = "paused"
	StateEnded   State = "ended"  // natural end
	StateFailed  State = "failed" // open or decode failure
	StateClosed  State = "closed"
)

// Item is a playlist entry. Key is the caller's identity for it and is never
// interpreted here.
type Item struct {
	Key   string
	Path  string
	Title string
	Start time.Duration
}

// Snapshot is an immutable view of a session.
type Snapshot struct {
	Generation Generation
	State      State
	Owner      int // account at first play, zero before playback or when signed out
	Item       Item
	Index      int // -1 when nothing is selected
	Position   time.Duration
	Duration   time.Duration
	Buffering  bool
	Seeking    bool
	Volume     float64
	Muted      bool
	Speed      float64
	Upscale    Upscale // chosen
	// UpscaleActive is below Upscale after the computer could not keep up.
	UpscaleActive Upscale
	Err           error // why the item failed, or, on one update only, why a control did
}

// UpdateKind enumerates session updates.
type UpdateKind int

const (
	UpdateState UpdateKind = iota + 1
	UpdatePosition
	UpdateSeekStarted
	UpdateSeeked
	UpdateSettings // volume, mute, speed, upscale
	UpdateTracks
	// UpdateItemEnded is sent exactly once per opened generation, before any
	// update of the next one. Snapshot describes the generation that ended.
	UpdateItemEnded
	UpdateClosed // last update; the channel is closed afterwards
)

// Update is delivered in order to every subscriber. Only UpdatePosition may be
// coalesced for slow subscribers; nothing else is ever dropped.
type Update struct {
	Kind     UpdateKind
	Snapshot Snapshot
	Outcome  Outcome // UpdateItemEnded only
	// At is when the session published the update. Measure playback with it,
	// since a busy subscriber receives updates late and in bursts.
	At time.Time
}
