package domain

import (
	"path/filepath"
	"strings"
	"time"
)

// VideoFile is the set of files a library scan can import.
func VideoFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mkv", ".mp4", ".m4v", ".avi", ".mov", ".webm", ".ts", ".m2ts", ".flv", ".wmv", ".rmvb", ".ogm":
		return true
	}
	return false
}

// TorrentRelease is one published torrent, of an episode or of several.
type TorrentRelease struct {
	Hash      string // v1 info hash, 40 lower-case hex digits
	Title     string // as published
	Group     string // who made it, "" when unknown
	Size      int64  // bytes, 0 when unknown
	Published time.Time
	Torrent   string // URL of the torrent file, "" when only Magnet is known
	Magnet    string
	Page      string // for people
	Ambiguous bool   // conflicting episode labels for the same hash
}

// DownloadVersion identifies a publication line across episodes of one
// subject. A v2 correction of an episode still belongs to the same line.
type DownloadVersion struct {
	Group      string `json:"group"`
	Resolution string `json:"resolution,omitempty"`
	Languages  string `json:"languages,omitempty"` // comma-separated BCP 47 tags
	Subtitles  string `json:"subtitles,omitempty"` // soft, hard or external
	VideoCodec string `json:"video_codec,omitempty"`
	Source     string `json:"source,omitempty"`    // normalized release source, e.g. WEB-DL or BDRip
	BitDepth   int    `json:"bit_depth,omitempty"` // video bits per component, zero if unspecified
}

type DownloadState string

const (
	DownloadQueued   DownloadState = "queued"
	DownloadFetching DownloadState = "fetching" // asks others what the torrent holds
	DownloadChecking DownloadState = "checking" // reads what is on disk already
	DownloadRunning  DownloadState = "running"
	DownloadPaused   DownloadState = "paused"
	DownloadFailed   DownloadState = "failed"
	DownloadDone     DownloadState = "done"
)

// DownloadTarget records the numbering at handoff. A later part may start
// at Number 1 on its subject, Episode 7 in its season and Whole 19 overall.
// The zero value is for unassigned downloads and older records.
type DownloadTarget struct {
	Season  int
	Episode float64
	Number  float64
	Whole   float64 // zero if the continuing number is unknown
}

// Download is one torrent on its way into the library.
type Download struct {
	Instance  uint64 `json:"-"` // unique within a download manager, even when a hash is reused
	Hash      string
	Title     string         // of the release
	Subject   int            // on Bangumi, 0 when unknown
	EpisodeID int            `json:"EpisodeID,omitempty"` // Bangumi ID for a confirmed single episode
	Target    DownloadTarget `json:",omitzero"`
	Series    string         // what Subject is called
	Folder    string         // absolute; holds the content
	Files     []string       // paths of this system, relative to Folder; empty until known
	Size      int64          // 0 until known
	Done      int64
	State     DownloadState
	Code      Code // why it failed
	Imported  bool // the library has it
	AddedAt   time.Time
	DoneAt    time.Time
	RetryAt   time.Time // nonzero while awaiting retry, including a free slot

	// Only while it runs.
	Down, Up int64 // bytes per second
	Peers    int
}

// DownloadRequest needs Torrent or Magnet; Torrent, the content of a torrent
// file, wins.
type DownloadRequest struct {
	Torrent      []byte
	Magnet       string
	Title        string
	Subject      int
	EpisodeID    int
	Target       DownloadTarget
	ExpectedHash string // a single-episode choice must receive the advertised torrent
	Series       string
	Folder       string // absolute
}

// FailedTransfer excludes scheduled retries and failures while seeding a
// completed download. Only a terminal failure opens a gap in a season.
func (d Download) FailedTransfer() bool {
	return d.State == DownloadFailed && d.DoneAt.IsZero() && d.RetryAt.IsZero()
}

type DownloadLimits struct {
	Active int   // how many run at once
	Upload int64 // bytes per second for all, 0 for no limit
	Seed   bool  // go on giving after a download is done
}
