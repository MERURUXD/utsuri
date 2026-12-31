// Package playback owns playback sessions and the contract every playback
// engine implements. No engine-specific type may appear here.
package playback

import (
	"context"
	"time"
)

// Generation identifies one Open call. Events of older generations are stale
// and must be ignored by the session.
type Generation uint64

// OpenRequest describes media to load.
type OpenRequest struct {
	Generation Generation
	Path       string
	Start      time.Duration
	Paused     bool
}

// SeekMode selects precision.
type SeekMode int

const (
	SeekExact SeekMode = iota
	SeekKeyframe
)

// Chapter marks the start of a section in the current file. Titles are optional.
type Chapter struct {
	Title string
	Start time.Duration
}

// TrackKind is the kind of an elementary stream.
type TrackKind string

const (
	TrackVideo    TrackKind = "video"
	TrackAudio    TrackKind = "audio"
	TrackSubtitle TrackKind = "subtitle"
)

// TrackID is opaque to callers and valid only within one generation.
type TrackID string

// Track is a selectable stream.
type Track struct {
	ID       TrackID
	Kind     TrackKind
	Title    string
	Language string
	Codec    string
	External bool
	Default  bool
	Selected bool
}

// Capabilities reports what an engine can do on this machine.
type Capabilities struct {
	Engine             string
	EngineVersion      string
	HardwareDecoding   bool
	ExternalSubtitles  bool
	Shaders            bool
	RenderSurfaceKinds []string // e.g. "window", "opengl", "software"
}

// Stats is a point-in-time measurement. Zero means unknown.
type Stats struct {
	Width, Height   int
	FPS             float64
	VideoCodec      string
	AudioCodec      string
	HardwareDecoder string
	DroppedFrames   int64
	DecoderDrops    int64
	AVSync          time.Duration
	CacheDuration   time.Duration
}

// Backend is a playback engine. Methods are safe for concurrent use and honor
// context cancellation. Open only starts loading; the outcome arrives as
// EventLoaded or EventEnded. Close is idempotent, releases every resource and
// closes the Events channel. Video output is configured on the concrete engine
// at construction and is deliberately absent from this interface.
type Backend interface {
	Open(ctx context.Context, req OpenRequest) error
	Stop(ctx context.Context) error
	SetPaused(ctx context.Context, paused bool) error
	Paused(ctx context.Context) (bool, error)
	Seek(ctx context.Context, to time.Duration, mode SeekMode) error
	SetVolume(ctx context.Context, percent float64) error
	SetMuted(ctx context.Context, muted bool) error
	SetSpeed(ctx context.Context, speed float64) error
	Chapters(ctx context.Context) ([]Chapter, error)
	Tracks(ctx context.Context) ([]Track, error)
	// SelectTrack selects id, or disables the kind when id is "".
	SelectTrack(ctx context.Context, kind TrackKind, id TrackID) error
	AddSubtitle(ctx context.Context, path, title, language string, selected bool) error
	SetSubtitleDelay(ctx context.Context, delay time.Duration) error
	// SetUpscale outlives the current file. Engines without shaders accept only UpscaleOff.
	SetUpscale(ctx context.Context, tier Upscale) error
	Stats(ctx context.Context) (Stats, error)
	Capabilities() Capabilities
	Events() <-chan Event
	Close() error
}

// EventKind enumerates backend events.
type EventKind int

const (
	EventLoaded EventKind = iota + 1 // Duration is set
	EventPosition
	EventPaused
	EventBuffering
	EventSeeked
	EventJumped // the engine seeks by itself, for example from its own window
	EventTracksChanged
	EventEnded    // Outcome is set, Err when Outcome is OutcomeError
	EventShutdown // the engine is gone
)

// Outcome tells why a generation ended.
type Outcome int

const (
	OutcomeNone Outcome = iota
	OutcomeEOF
	OutcomeStopped // stopped or replaced
	OutcomeError
)

// Event is a backend notification. Only fields named by its Kind are set.
// EventSeeked carries a negative Position when the engine cannot tell it.
type Event struct {
	Generation Generation
	Kind       EventKind
	Position   time.Duration
	Duration   time.Duration
	Flag       bool // EventPaused, EventBuffering
	Outcome    Outcome
	Err        error
}
