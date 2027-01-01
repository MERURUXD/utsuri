package domain

import "time"

// SeriesKind is the broad format of a series.
type SeriesKind string

const (
	SeriesUnknown SeriesKind = "unknown"
	SeriesTV      SeriesKind = "tv"
	SeriesMovie   SeriesKind = "movie"
	SeriesOVA     SeriesKind = "ova"
)

// Origin records who decided a value. Manual values are never overwritten by a
// scan or by automatic metadata matching.
type Origin string

const (
	OriginAuto   Origin = "auto"
	OriginManual Origin = "manual"
)

// Series is what a user collects.
type Series struct {
	ID            SeriesID
	Title         string
	OriginalTitle string
	Aliases       []string
	Kind          SeriesKind
	Year          int    // 0 when unknown
	AirDate       string // ISO date, "" when unknown
	CoverPath     string // local image, "" when none
	Favorite      bool
	Origin        Origin
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// Season is an optional grouping. An episode may belong to a series without a
// season, because absolute numbering often makes the season undecidable.
type Season struct {
	ID       SeasonID
	SeriesID SeriesID
	Number   *int
	Title    string
}

// EpisodeKind separates regular episodes from extras, whose numbers live in
// their own sequences.
type EpisodeKind string

const (
	EpisodeRegular EpisodeKind = "regular"
	EpisodeSpecial EpisodeKind = "special"
	EpisodeOVA     EpisodeKind = "ova"
	EpisodeOAD     EpisodeKind = "oad"
	EpisodeMovie   EpisodeKind = "movie"
	EpisodeOpening EpisodeKind = "ncop"
	EpisodeEnding  EpisodeKind = "nced"
	EpisodeOther   EpisodeKind = "other"
)

// Extra reports whether k is excluded from progress counts and from automatic
// "next episode" selection.
func (k EpisodeKind) Extra() bool {
	return k == EpisodeOpening || k == EpisodeEnding || k == EpisodeOther
}

// Episode is what a user watches. It may exist without any local file.
type Episode struct {
	ID       EpisodeID
	SeriesID SeriesID
	SeasonID *SeasonID
	Kind     EpisodeKind
	Number   *float64 // supports 12.5; nil when unknown
	Absolute *float64 // absolute number when it differs or is all we know
	Title    string
	AirDate  string
	Origin   Origin
}

// EpisodeWatch is the watched state. It belongs to the episode, not to a file.
type EpisodeWatch struct {
	EpisodeID EpisodeID
	Watched   bool
	Count     int // completed viewings
	Origin    Origin
	WatchedAt *time.Time
	UpdatedAt time.Time
}

// MatchState tells how an asset was assigned to episodes.
type MatchState string

const (
	MatchPending MatchState = "pending" // uncertain: playable, waits for review
	MatchAuto    MatchState = "auto"
	MatchManual  MatchState = "manual" // locked against rescans
)

// Release holds descriptive tags parsed from a name. Empty means unknown.
type Release struct {
	Group         string
	Resolution    string // e.g. 1080p
	Source        string // e.g. BDRip, WEB-DL
	VideoCodec    string // h264, hevc, av1
	AudioCodec    string
	BitDepth      int
	SubtitleLangs []string // BCP 47: zh-Hans, zh-Hant, ja, en
	Version       int      // v2 -> 2; 0 when unmarked
}

// MediaInfo holds technical facts read from the file itself.
type MediaInfo struct {
	Duration   time.Duration
	Width      int
	Height     int
	VideoCodec string
	AudioCodec string
	BitDepth   int
	Container  string
	ProbedAt   *time.Time // nil when never probed
}

// Fingerprint identifies content cheaply: size plus a hash of sampled blocks.
type Fingerprint struct {
	Size int64
	Hash string
}

// MediaAsset is one concrete version of a video. Identical copies share it.
type MediaAsset struct {
	ID           AssetID
	Fingerprint  Fingerprint
	OriginalName string // file name when first seen, never rewritten
	Release      Release
	Info         MediaInfo
	Match        MatchState
	Confidence   float64
	CreatedAt    time.Time
}

// MediaSource is one location of an asset.
type MediaSource struct {
	ID        SourceID
	AssetID   AssetID
	RootID    RootID
	RelPath   string // slash separated, relative to the root
	Size      int64
	ModTime   time.Time
	Available bool
	LastSeen  time.Time
}

// LibraryRoot is a folder the user added.
type LibraryRoot struct {
	ID         RootID
	Path       string
	Online     bool
	AddedAt    time.Time
	LastScanAt *time.Time
}

// EntityKind names the target of an ExternalID.
type EntityKind string

const (
	EntitySeries  EntityKind = "series"
	EntitySeason  EntityKind = "season"
	EntityEpisode EntityKind = "episode"
)

// ExternalID maps an internal entity to an external service.
type ExternalID struct {
	Entity   EntityKind
	EntityID int64
	Provider string
	Value    string
}

// SubtitleTrack is an external subtitle file associated with an asset.
type SubtitleTrack struct {
	AssetID  AssetID
	Path     string
	Language string // BCP 47, "" when unknown
	Format   string // ass, srt, vtt
	Title    string
}

// DanmakuService is where online comments come from. Each numbers its libraries
// in its own way.
type DanmakuService string

const (
	Dandanplay DanmakuService = "dandanplay"
	Bilibili   DanmakuService = "bilibili"
)

// DanmakuLink ties an asset to a comment library of a danmaku service. It
// belongs to the asset because versions differ in length. A manual link is
// never replaced by an automatic one.
type DanmakuLink struct {
	AssetID   AssetID
	Service   DanmakuService
	EpisodeID int64 // on the service, 0 when there is no link
	WorkID    int64 // on the service, 0 for older or unknown choices
	Title     string
	Shift     time.Duration // positive values delay the comments
	Origin    Origin
	// Automatic links remember which Bangumi episode and choice they were
	// made for. Zero for manual links and links saved before season choices.
	LocalEpisode    EpisodeID // zero for files without a single episode
	Subject         int
	SubjectEpisode  int
	SeasonRevision  int64
	MappingRevision int64
	MatchNumber     int64 // regular dandanplay number used for a lookup, 0 for a file match
	SharedWork      bool  // the number was chosen across multiple subjects
}

// DanmakuSeason is the user's choice of dandanplay work for one Bangumi
// subject. A season split into several subjects can have different choices.
type DanmakuSeason struct {
	Subject  int
	WorkID   int64 // zero resumes automatic matching
	Title    string
	Revision int64 // increases even when returning to automatic matching
	// Refreshes must not make an open picker's manual edit stale.
	MappingRevision int64
	RefreshRevision int64  // also orders successful refreshes that confirm the prior mapping
	MappedWorkID    int64  // last work returned for this subject, not a manual binding
	MappingKey      string // regular episode numbers, feed IDs and service seasons
}
