package domain

import "time"

// Subject is a work as Bangumi describes it. A season is usually a subject of
// its own there, unlike a Series here.
type Subject struct {
	ID       int
	Title    string // Chinese when there is one, else Original
	Original string
	Aliases  []string
	Kind     SeriesKind
	Summary  string
	AirDate  string // ISO date, "" when unknown
	Episodes int    // regular ones, 0 when unknown
	Score    float64
	Votes    int
	Rank     int     // 0 when unranked
	Counts   [10]int // votes for each score, from 1 to 10
	Tags     []string
	CoverURL string
	URL      string // its page for people
}

// SubjectEpisode is one episode of a Subject.
type SubjectEpisode struct {
	ID       int
	Kind     EpisodeKind
	Sort     float64 // continues across seasons, as in "episode 28"
	Number   float64 // within the subject, 0 for extras
	Title    string  // Chinese when there is one, else Original
	Original string
	AirDate  string
}

// Metadata is what was learned online about a series. Subject describes the
// series as a whole and covers one season of it; More covers the others.
type Metadata struct {
	SeriesID  SeriesID
	Subject   Subject // ID 0 when none fits, or when the user wants none
	Season    int     // the one Subject covers, 0 while undecided; see numbering.Season
	Episodes  []SubjectEpisode
	Origin    Origin // OriginManual when the user chose, also when they chose none
	CheckedAt time.Time
	More      []SeasonSubject // by season
}

// SeasonSubject is a further subject of a series: another season, or another
// part of a season that Bangumi splits.
type SeasonSubject struct {
	Season    int     // from 1
	Subject   Subject // ID 0 when none fits, or when the user wants none
	Episodes  []SubjectEpisode
	Origin    Origin
	CheckedAt time.Time
}
