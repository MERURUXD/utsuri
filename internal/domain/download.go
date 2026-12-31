package domain

import "time"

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

// Download is one torrent on its way into the library.
type Download struct {
	Instance uint64 `json:"-"` // unique within a download manager, even when a hash is reused
	Hash     string
	Title    string   // of the release
	Subject  int      // on Bangumi, 0 when unknown
	Series   string   // what Subject is called
	Folder   string   // absolute; holds the content
	Files    []string // paths of this system, relative to Folder; empty until known
	Size     int64    // 0 until known
	Done     int64
	State    DownloadState
	Code     Code // why it failed
	Imported bool // the library has it
	AddedAt  time.Time
	DoneAt   time.Time
	RetryAt  time.Time // nonzero while awaiting retry, including a free slot

	// Only while it runs.
	Down, Up int64 // bytes per second
	Peers    int
}

// DownloadRequest needs Torrent or Magnet; Torrent, the content of a torrent
// file, wins.
type DownloadRequest struct {
	Torrent []byte
	Magnet  string
	Title   string
	Subject int
	Series  string
	Folder  string // absolute
}

type DownloadLimits struct {
	Active int   // how many run at once
	Upload int64 // bytes per second for all, 0 for no limit
	Seed   bool  // go on giving after a download is done
}
