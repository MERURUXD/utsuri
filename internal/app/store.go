// Package app orchestrates use cases. It is the only entry point for user
// interfaces, including the command line.
package app

import (
	"context"
	"time"

	"utsuri/internal/domain"
)

// Catalog is what use cases need from the media library. Single lookups fail
// with domain.CodeNotFound when the row does not exist.
type Catalog interface {
	Roots(ctx context.Context) ([]domain.LibraryRoot, error)
	AddRoot(ctx context.Context, path string, at time.Time) (domain.LibraryRoot, error) // idempotent
	RemoveRoot(ctx context.Context, id domain.RootID) error                             // never touches files

	Series(ctx context.Context, q domain.SeriesQuery) ([]domain.SeriesCard, error)
	SeriesByID(ctx context.Context, id domain.SeriesID) (domain.SeriesCard, error)
	Episodes(ctx context.Context, id domain.SeriesID) ([]domain.EpisodeView, error) // seasons, then regular before extras, then number
	EpisodeByID(ctx context.Context, id domain.EpisodeID) (domain.EpisodeView, error)
	AssetByID(ctx context.Context, id domain.AssetID) (domain.AssetView, error)
	AssetByPath(ctx context.Context, path string) (domain.AssetView, error)
	Pending(ctx context.Context) ([]domain.AssetView, error)

	Continue(ctx context.Context, limit int) ([]domain.ContinueItem, error)
	// UpNext is Continue in the order of the home page: what the user is
	// watching by the time it was last seen, then new episodes by the time they
	// came in, then what lies on a disconnected disk, which Continue leaves out.
	UpNext(ctx context.Context, limit int) ([]domain.ContinueItem, error)
	History(ctx context.Context, limit, offset int) ([]domain.HistoryItem, error)
	// Plays are the history rows that started from since until before, the newest
	// first. A zero time leaves that side open.
	Plays(ctx context.Context, since, before time.Time, limit int) ([]domain.Play, error)
	// DeleteHistory returns what it deleted, for RestoreHistory. Like ClearHistory
	// both keep watched state and progress.
	DeleteHistory(ctx context.Context, ids []domain.HistoryID) ([]domain.WatchHistory, error)
	RestoreHistory(ctx context.Context, rows []domain.WatchHistory) error
	ClearHistory(ctx context.Context) error

	SetFavorite(ctx context.Context, id domain.SeriesID, favorite bool) error
	RenameSeries(ctx context.Context, id domain.SeriesID, title string) error // becomes manual, the old title an alias
	MergeSeries(ctx context.Context, into, from domain.SeriesID) error
	// AssignAsset replaces an asset's episodes by hand; the match becomes manual.
	AssignAsset(ctx context.Context, id domain.AssetID, episodes []domain.EpisodeID) error
	// PlaceDownloadEpisode reconciles a single-file download with a linked
	// subject. Only an unlinked subject needs title-based import.
	PlaceDownloadEpisode(ctx context.Context, path string, subject, episode int) (handled bool, err error)
	// EnsureEpisode finds or creates a slot; used by manual correction.
	EnsureEpisode(ctx context.Context, e domain.Episode, season *int) (domain.EpisodeID, error)
	CreateSeries(ctx context.Context, title string, kind domain.SeriesKind) (domain.SeriesID, error)

	Metadata(ctx context.Context, id domain.SeriesID) (domain.Metadata, error)
	SaveMetadata(ctx context.Context, m domain.Metadata, cover string, expected *domain.Metadata) (bool, error)
	SaveSeasons(ctx context.Context, m, expected domain.Metadata) (bool, error) // only m.Season and m.More
	SeriesOfSubjects(ctx context.Context, ids []int) (map[int]domain.SeriesID, error)

	LoadArtwork(ctx context.Context, id domain.SeriesID) (domain.ArtworkRecord, error)
	SaveArtwork(ctx context.Context, id domain.SeriesID, record domain.ArtworkRecord, expected domain.Metadata) (bool, error)
	// What is known of subjects that the user looked at outside the library.
	SeenSubject(ctx context.Context, id int) (domain.Metadata, domain.ArtworkRecord, error)
	SaveSeenSubject(ctx context.Context, sub domain.Subject, now time.Time) error
	SaveSeenEpisodes(ctx context.Context, id int, eps []domain.SubjectEpisode, at time.Time) error
	SaveSeenArtwork(ctx context.Context, id int, r domain.ArtworkRecord) error
	RatingSeries(ctx context.Context, subject int) ([]domain.SeriesID, error)
	SetSyncOwner(int)
	DueSync(ctx context.Context, owner int, active, old time.Time, limit int) ([]domain.SyncRecord, error)
	SyncState(ctx context.Context, owner int) (domain.SyncStatus, error)
	SaveSyncState(ctx context.Context, owner int, v domain.SyncStatus) error
	SyncRecord(ctx context.Context, owner, subject int) (domain.SyncRecord, error)
	SyncRecords(ctx context.Context, owner int, pending bool) ([]domain.SyncRecord, error)
	EditSync(ctx context.Context, owner int, ids []int, receipt int64, edit func(*domain.SyncRecord)) error
	EditMappedSync(ctx context.Context, owner, subject int, targets map[int]domain.EpisodeID, edit func(*domain.SyncRecord)) error
	WatchChanges(ctx context.Context, owner int) ([]domain.WatchChange, error)

	Prefs(ctx context.Context, id domain.AssetID) (domain.AssetPrefs, error) // zero value when absent
	SavePrefs(ctx context.Context, p domain.AssetPrefs) error
	DanmakuLink(ctx context.Context, id domain.AssetID) (domain.DanmakuLink, error) // zero value when absent
	SaveDanmakuLink(ctx context.Context, l domain.DanmakuLink) error                // an automatic link never replaces a manual one
	// SaveAutoDanmakuLink writes only if the entire link still equals expected
	// (zero means absent). A changed or manual link returns false without error.
	// EpisodeID zero retires the expected link under the same checks.
	SaveAutoDanmakuLink(ctx context.Context, link, expected domain.DanmakuLink) (bool, error)
	DeleteDanmakuLink(ctx context.Context, id domain.AssetID) error
	DanmakuSeason(ctx context.Context, subject int) (domain.DanmakuSeason, error)
	// SaveDanmakuSeason compares and advances the revision in the same
	// transaction that invalidates automatic links for this subject.
	SaveDanmakuSeason(ctx context.Context, choice domain.DanmakuSeason) (bool, error)
	// RecordDanmakuMapping invalidates dandanplay's automatic links only if
	// neither the binding nor the observed mapping has changed in the meantime.
	RecordDanmakuMapping(ctx context.Context, before, next domain.DanmakuSeason, expected domain.DanmakuLink) (bool, error)
	// DanmakuParts returns works and feeds already used by other subjects in this series.
	DanmakuParts(ctx context.Context, local domain.Episode, subject int) (works map[int]int64, claimed map[int64]bool, err error)
	ExternalIDs(ctx context.Context, kind domain.EntityKind, id int64) ([]domain.ExternalID, error)
	SetExternalID(ctx context.Context, x domain.ExternalID) error
}
