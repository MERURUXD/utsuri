package domain

// SeasonTracks contains portable defaults only. Stream IDs, subtitle files
// and their timing belong to a particular version of a single episode.
type SeasonTracks struct {
	AudioLang        string
	SubtitleLang     string
	SubtitleOff      bool
	SubtitleExternal bool
}
