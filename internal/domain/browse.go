package domain

import "time"

// SubjectQuery chooses among all anime on Bangumi. With Text the best matches
// come first, whatever the order.
type SubjectQuery struct {
	Text        string
	From, Until string // ISO dates, Until not included, "" for any
	Tags        []string
	ByScore     bool // else by how many people collect it
	MinVotes    int
}

// SubjectBrief is what a list tells of a subject.
type SubjectBrief struct {
	ID       int     `json:"id"`
	Title    string  `json:"title"` // Chinese when there is one, else Original
	Original string  `json:"original"`
	AirDate  string  `json:"air_date"`  // ISO date, "" when unknown
	CoverURL string  `json:"cover_url"` // about 400 pixels wide
	URL      string  `json:"url"`
	Score    float64 `json:"score"`
	Votes    int     `json:"votes"`
	Doing    int     `json:"doing"` // how many people watch it now
}

// SubjectList is the answer to a SubjectQuery as far as it was read.
type SubjectList struct {
	Items     []SubjectBrief `json:"items"`
	Next      int            `json:"next"` // where the rest starts, 0 when there is none
	Total     int            `json:"total"`
	FetchedAt time.Time      `json:"fetched_at"`
}
