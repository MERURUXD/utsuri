package parser

import (
	"regexp"
	"strconv"
	"strings"

	"utsuri/internal/domain"
)

const sequence = `(\d{1,4}(?:\.\d{1,2})?)(?:\s*[-~]\s*(?:ep?)?(\d{1,4})|\s*\(\s*(\d{1,4})\s*\)|((?:(?:e|\s*\+\s*e?)\d{1,4})+))?(?:v(\d{1,2}))?`

var (
	paired         = regexp.MustCompile(`(?i)\b(e\d{1,4})(?:\s+-\s+(\d{3,4})\b|\s*\[\s*#(\d{1,4})\s*\])`)
	digits         = regexp.MustCompile(`\d+`)
	marked         = regexp.MustCompile(`(?i)(?:\b(?:episode|ep|e)[ ._-]*|#\s*|第\s*)` + sequence + `(?:\s*[话話集回]|$|[^a-z0-9])`)
	enclosed       = regexp.MustCompile(`(?i)\[\s*` + sequence + `\s*\]`)
	dashed         = regexp.MustCompile(`(?i)(?:\s+-\s*|-\s+)` + sequence + `(?:$|[^a-z0-9])`)
	tail           = regexp.MustCompile(`(?i)(?:^|[\s._-])` + sequence + `[\s._+&-]*$`)
	only           = regexp.MustCompile(`(?i)^(?:ep?|#|第)?\s*` + sequence + `[话話集回]?$`)
	decimal        = regexp.MustCompile(`\d\.\d`)
	trailingNumber = regexp.MustCompile(`\d+$`)
)

func episodeOnly(s string) bool { return only.MatchString(trim(s)) }

func (r *Result) number(s, folder string, guess *suffix) string {
	// A separated absolute number is equivalent to the parenthesized form.
	// Tight hyphens and E-prefixed endpoints remain episode ranges.
	if r.Season != nil {
		s = paired.ReplaceAllString(s, "$1($2$3)")
	}
	// Strong markers can precede an episode subtitle. Reject competing
	// markers instead of silently taking the first one.
	var loc []int
	for _, pattern := range []*regexp.Regexp{marked, enclosed, dashed} {
		for _, m := range pattern.FindAllStringSubmatchIndex(s, 2) {
			if loc != nil && loc[2] == m[2] {
				continue
			}
			if loc != nil {
				r.doubt(AmbiguousNumberInTitle)
				return trim(s[:min(m[0], loc[0])])
			}
			loc = m
		}
	}
	weak := loc == nil
	if weak {
		loc = tail.FindStringSubmatchIndex(s)
		if loc == nil {
			if trailingNumber.MatchString(trim(s)) {
				r.doubt(AmbiguousNumberInTitle)
			}
			return s
		}
	}
	field := func(i int) string {
		if loc[2*i] < 0 {
			return ""
		}
		return s[loc[2*i]:loc[2*i+1]]
	}
	n, end, abs, list, v := field(1), field(2), field(3), field(4), field(5)
	title := trim(s[:loc[0]])
	if weak && list == "" && end == "" && abs == "" && title != "" && guess != nil {
		guess.fullTitle = s[:loc[3]]
	}
	if weak && list == "" && end == "" && abs == "" && v == "" && r.Kind == domain.EpisodeRegular {
		// Unpadded suffixes are often part of the work's name. A matching
		// parent or an explicit season can disambiguate them.
		padded := len(n) > 1 && n[0] == '0'
		half := strings.HasSuffix(n, ".5")
		folderKey := MatchKey(folder)
		matchesTitle := folderKey != "" && MatchKey(trim(s)) == folderKey
		supported := folderKey != "" && (title == "" || MatchKey(title) == folderKey)
		if matchesTitle || (!padded && !half && !supported && (r.Season == nil || title != "")) {
			if matchesTitle || guess == nil || guess.fullTitle == "" {
				r.doubt(AmbiguousNumberInTitle)
				return s
			}
			guess.inferred = true
		}
	}
	first, _ := strconv.ParseFloat(n, 64)
	if end != "" {
		last, _ := strconv.Atoi(end)
		if last <= int(first) || first != float64(int(first)) {
			r.doubt(AmbiguousNumberInTitle)
			return title
		}
		if last-int(first) >= 4 {
			r.doubt(AmbiguousNumberInTitle)
		}
		if last-int(first) > 100 {
			return title
		}
		for i := int(first); i <= last; i++ {
			r.Episodes = append(r.Episodes, float64(i))
		}
	} else {
		r.Episodes = []float64{first}
		// Explicit lists can skip episodes. Never fill in the gaps.
		for _, part := range digits.FindAllString(list, -1) {
			next, _ := strconv.ParseFloat(part, 64)
			if next <= r.Episodes[len(r.Episodes)-1] {
				r.Episodes = nil
				r.doubt(AmbiguousNumberInTitle)
				return title
			}
			r.Episodes = append(r.Episodes, next)
		}
		if len(r.Episodes) > 4 {
			r.doubt(AmbiguousNumberInTitle)
		}
	}
	if abs != "" {
		a, _ := strconv.ParseFloat(abs, 64)
		r.Absolute = []float64{a}
	}
	if v != "" {
		r.Release.Version, _ = strconv.Atoi(v)
	}
	if r.Season != nil && *r.Season > 1 && first > 26 && abs == "" && r.Kind == domain.EpisodeRegular {
		r.doubt(AmbiguousAbsoluteNumber)
	}
	return title
}
