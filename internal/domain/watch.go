package domain

import "time"

// Span is a half-open interval [Start, End) of media time.
type Span struct {
	Start time.Duration `json:"s"`
	End   time.Duration `json:"e"`
}

// PlaybackProgress is the exact position in one asset. Coverage is the union
// of media time actually played since the current viewing began, so watching in
// several sittings counts while seeking does not.
type PlaybackProgress struct {
	AssetID   AssetID
	Position  time.Duration
	Duration  time.Duration
	Coverage  []Span
	Completed bool
	UpdatedAt time.Time
}

// EndReason tells why a playback ended.
type EndReason string

const (
	EndNone        EndReason = ""        // still open, or the process died
	EndEOF         EndReason = "eof"     // reached the natural end
	EndStopped     EndReason = "stopped" // user stopped, switched or closed
	EndError       EndReason = "error"
	EndInterrupted EndReason = "interrupted" // recovered after a crash
)

// WatchHistory is one playback of an asset.
type WatchHistory struct {
	ID        HistoryID
	AssetID   AssetID
	EpisodeID *EpisodeID // nil for unidentified videos
	StartedAt time.Time
	EndedAt   *time.Time
	StartPos  time.Duration
	EndPos    time.Duration
	Played    time.Duration
	Reason    EndReason
}

// AssetPrefs stores per-version playback choices.
type AssetPrefs struct {
	AssetID       AssetID
	AudioLang     string
	SubtitleLang  string
	SubtitlePath  string
	SubtitleOff   bool
	SubtitleDelay time.Duration
	SubtitleIndex int // One-based embedded track position for an untagged subtitle, zero if unset.
}
