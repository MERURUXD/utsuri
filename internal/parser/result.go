// Package parser extracts anime metadata from file and folder names. It is
// pure: no I/O, and it never fails; what it cannot decide stays unknown.
package parser

import "utsuri/internal/domain"

// Ambiguity codes explain why a result has lowered confidence.
const (
	AmbiguousNoTitle        = "no_title"
	AmbiguousNoEpisode      = "no_episode"
	AmbiguousNumberInTitle  = "number_in_title"      // a number may be title or episode
	AmbiguousAbsoluteNumber = "absolute_or_season"   // number does not fit the season
	AmbiguousFolderConflict = "folder_file_conflict" // folder and file disagree
)

// Result is the outcome of parsing one path. Zero values mean unknown.
type Result struct {
	Raw        string // the original base name, untouched
	Title      string // display title without tags
	AltTitles  []string
	Season     *int
	Kind       domain.EpisodeKind // EpisodeRegular when not marked otherwise
	Episodes   []float64          // several for multi-episode files, ascending
	Absolute   []float64          // absolute numbers when explicitly given beside a season number
	Year       int
	Release    domain.Release
	Confidence float64  // 0..1; below MinConfidence the match must be reviewed
	Reasons    []string // Ambiguity codes
}

// MinConfidence is the threshold for automatic matching.
const MinConfidence = 0.6
