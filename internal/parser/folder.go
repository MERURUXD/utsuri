package parser

import (
	"strings"

	"utsuri/internal/domain"
)

type suffix struct {
	fullTitle string
	inferred  bool
}

type runKey struct {
	title, group string
	season       int
	kind         domain.EpisodeKind
}

func keyFor(r Result) runKey {
	season := -1
	if r.Season != nil {
		season = *r.Season
	}
	return runKey{MatchKey(r.Title), strings.ToLower(r.Release.Group), season, r.Kind}
}

type run struct {
	numbers map[float64]bool
	dated   bool
	plain   int
}

func (g *run) supported() bool {
	if len(g.numbers) != 2 {
		return len(g.numbers) >= 3
	}
	for n := range g.numbers {
		if g.numbers[n+1] {
			return true
		}
	}
	return false
}

// ParseFolder parses video base names from one directory in input order.
// Each distinct number votes once, regardless of versions and encodes.
func ParseFolder(names []string, dirs []string) []Result {
	results := make([]Result, len(names))
	guesses := make([]suffix, len(names))
	runs := make(map[runKey]*run)
	for i, name := range names {
		r := parse(name, dirs, &guesses[i])
		results[i] = r
		if r.Title == "" || len(r.Episodes) != 1 {
			continue
		}
		key := keyFor(r)
		g := runs[key]
		if g == nil {
			g = &run{numbers: make(map[float64]bool)}
			runs[key] = g
		}
		g.numbers[r.Episodes[0]] = true
		if guesses[i].fullTitle != "" {
			g.plain++
		}
		g.dated = g.dated || r.Year != 0
	}
	for i, guess := range guesses {
		r := &results[i]
		if len(r.Episodes) != 1 || (guess.fullTitle == "" && r.Kind != domain.EpisodeMovie) {
			continue
		}
		g := runs[keyFor(*r)]
		if g != nil && len(g.numbers) == 1 && g.plain > 1 && !guess.inferred && r.Kind == domain.EpisodeRegular {
			// A constant suffix shared by several encodes is title evidence.
			r.Title, r.AltTitles, r.Episodes = "", nil, nil
			r.titles(guess.fullTitle)
			r.doubt(AmbiguousNumberInTitle)
			r.doubt(AmbiguousNoEpisode)
			r.Confidence = .35
			continue
		}
		if g == nil || !g.supported() || g.dated || r.Kind == domain.EpisodeMovie {
			// Reapply the single-file rule if the tentative interpretation
			// lacks support. This also restores the original title and aliases.
			if guess.inferred {
				*r = Parse(names[i], dirs)
			}
			if g != nil && len(g.numbers) > 1 && (g.dated || r.Kind == domain.EpisodeMovie) {
				r.doubt(AmbiguousNumberInTitle)
				r.Confidence = .35
			}
			continue
		}
		if len(r.Reasons) == 0 {
			r.Confidence = .75
		}
	}
	return results
}
