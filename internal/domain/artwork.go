package domain

import "time"

// Artwork is the pictures of a series beyond its cover, as files on this
// computer. A field is empty while there is no such picture.
type Artwork struct {
	Backdrop string   // wide and without words
	Logos    []string // transparent, the best first
	Stills   map[EpisodeID]Still
	Listed   map[int]Still // by the episode at Bangumi, with or without a file
}

// Still is a picture out of an episode. Veiled is the same one, blurred.
type Still struct{ File, Veiled string }

// Rating is what the user thinks of a subject.
type Rating struct {
	Subject int
	Score   int // 1 to 10, 0 for none
	At      time.Time
	Pending bool // Bangumi does not know it yet
}
