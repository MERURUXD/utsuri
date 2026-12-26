package parser

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"utsuri/internal/domain"
)

// MatchKey folds spelling and typography without interpreting title numbers.
func MatchKey(title string) string {
	s := strings.ToLower(norm.NFKC.String(title))
	key := strings.Map(func(c rune) rune {
		if unicode.IsLetter(c) || unicode.IsNumber(c) {
			return c
		}
		return -1
	}, s)
	if key == "" {
		return s
	}
	return key
}

var (
	ext      = regexp.MustCompile(`(?i)\.(?:mkv|mp4|avi|mov|m4v|flv|wmv|ts|m2ts|webm|mpg|mpeg|ogm|vob|iso|ass|srt)$`)
	personal = regexp.MustCompile(`(?i)^(?:(?:img|vid|dsc|pxl|mvimg|video|screen[ ._-]*recording|screenshot|录屏)(?:[ ._(-]|\d|$)|\d{8}[ _-]?\d{6})`)
	checksum = regexp.MustCompile(`(?i)\[\s*[a-f0-9]{8}\s*\]`)
	finish   = regexp.MustCompile(`(?i)(?:\b(?:end|fin|final)|完[结結]?)\s*$`)
	brackets = regexp.MustCompile(`\[([^\[\]]*)\]`)

	year    = regexp.MustCompile(`\b(?:19|20)\d\d\b`)
	season  = regexp.MustCompile(`(?i)\b(?:(?:s|season[ ._-]*)(\d{1,2})|([0-9]{1,2})(?:st|nd|rd|th)[ ._-]*season)(?:\b|(e\d))|第\s*([零〇一二两兩三四五六七八九十0-9]{1,3})\s*[季期]`)
	kind    = regexp.MustCompile(`(?i)\b(creditless(?:[ ._-]*(?:opening|ending|op|ed))?|ncop|nced|specials?|sp|ova|oad|movie|pv|cm|menu|trailer)[ ._-]*(?:(\d{1,3})[a-z]?)?\b|(特典|番外篇?|剧场版|劇場版)\s*(\d{1,3})?`)
	aliases = regexp.MustCompile(`\s+/\s+|_+|\]\s*\[`)
	dots    = regexp.MustCompile(`\.+`)
	generic = regexp.MustCompile(`(?i)^(?:downloads?|anime|videos?|tv shows?|tv|movies?|新番|动画|動畫|动漫|動漫|番剧|bdmv|stream|extras?|sps?|specials?|\d{4}年?)$`)
)

func normalize(s string) string {
	return strings.NewReplacer("【", "[", "】", "]", "「", "[", "」", "]", "–", "-", "—", "-", "〜", "~").Replace(norm.NFKC.String(strings.ToValidUTF8(s, "�")))
}

func (r *Result) doubt(code string) {
	if !slices.Contains(r.Reasons, code) {
		r.Reasons = append(r.Reasons, code)
	}
}

func (r *Result) clean(s string) string {
	s = strings.TrimSpace(checksum.ReplaceAllString(s, " "))
	// A leading block is a group only if there is another plausible title.
	if loc := brackets.FindStringSubmatchIndex(s); loc != nil && loc[0] == 0 {
		first, rest := s[loc[2]:loc[3]], strings.TrimSpace(s[loc[1]:])
		probe := trim(stripTags(rest, &domain.Release{}))
		probe = trim(season.ReplaceAllString(" "+probe, " $3"))
		probe = trim(kind.ReplaceAllString(probe, " "))
		probe = trim(year.ReplaceAllString(probe, " "))
		tag := trim(stripTags("["+first+"]", &domain.Release{})) == "" || year.MatchString(first) || episodeOnly(first) || season.MatchString(first) || kind.MatchString(first)
		if !tag && probe != "" && (!episodeOnly(probe) || strings.Contains(probe, " - ")) {
			r.Release.Group = strings.TrimSpace(first)
			s = rest
		}
	}
	s = strings.ReplaceAll(s, "_", " _ ")
	s = stripTags(s, &r.Release)
	s = brackets.ReplaceAllStringFunc(s, func(b string) string {
		v := strings.TrimSpace(b[1 : len(b)-1])
		if trim(v) == "" {
			return " "
		}
		if m := finish.FindStringIndex(v); m != nil && episodeOnly(v[:m[0]]) {
			v = trim(v[:m[0]])
		}
		return " [" + stripFinish(v) + "] "
	})
	s = stripFinish(strings.TrimSpace(s))
	s = year.ReplaceAllStringFunc(s, func(w string) string { r.Year, _ = strconv.Atoi(w); return " " })
	s = season.ReplaceAllStringFunc(s, func(w string) string {
		m := season.FindStringSubmatch(w)
		n := seasonNumber(m[1] + m[2] + m[4])
		if n < 0 {
			return w
		}
		if r.Season != nil && *r.Season != n {
			r.doubt(AmbiguousNumberInTitle)
		}
		r.Season = &n
		return " " + m[3]
	})
	return strings.TrimSpace(s)
}

func stripFinish(s string) string {
	end := strings.TrimSuffix(s, "]")
	if m := finish.FindStringIndex(end); m != nil {
		before := strings.TrimSuffix(end[:m[0]], "[")
		if marked.MatchString(before) || enclosed.MatchString(before) || dashed.MatchString(before) || paddedEpisode.MatchString(before) {
			return before
		}
		if loc := tail.FindStringIndex(before); loc != nil && trim(before[:loc[0]]) != "" && !year.MatchString(before[loc[0]:]) {
			return before
		}
	}
	return s
}

func seasonNumber(s string) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	s = strings.NewReplacer("〇", "零", "两", "二", "兩", "二").Replace(s)
	digit := func(v string) int {
		if len([]rune(v)) != 1 {
			return -1
		}
		pos := strings.Index("零一二三四五六七八九", v)
		if pos < 0 {
			return -1
		}
		return pos / 3
	}
	if a, b, ok := strings.Cut(s, "十"); ok {
		x, y := 1, 0
		if a != "" {
			x = digit(a)
		}
		if b != "" {
			y = digit(b)
		}
		if x < 0 || y < 0 {
			return -1
		}
		return x*10 + y
	}
	return digit(s)
}

func (r *Result) extractKind(s string) string {
	return kind.ReplaceAllStringFunc(s, func(w string) string {
		m := kind.FindStringSubmatch(w)
		k := MatchKey(m[1] + m[3])
		switch k {
		case "sp", "special", "specials", "特典", "番外", "番外篇":
			r.Kind = domain.EpisodeSpecial
		case "ova":
			r.Kind = domain.EpisodeOVA
		case "oad":
			r.Kind = domain.EpisodeOAD
		case "movie", "剧场版", "劇場版":
			r.Kind = domain.EpisodeMovie
		case "ncop", "creditlessop", "creditlessopening":
			r.Kind = domain.EpisodeOpening
		case "nced", "creditlessed", "creditlessending":
			r.Kind = domain.EpisodeEnding
		default:
			r.Kind = domain.EpisodeOther
		}
		if n := m[2] + m[4]; n != "" {
			return " EP" + n + " "
		}
		return " "
	})
}

func trim(s string) string { return strings.Trim(s, " \t\n\r.[]()_-+&") }

func (r *Result) titles(s string) {
	for _, part := range aliases.Split(trim(s), -1) {
		part = trim(part)
		if strings.Contains(part, ".") && !decimal.MatchString(part) {
			part = dots.ReplaceAllString(part, " ")
		}
		part = strings.Join(strings.Fields(part), " ")
		if part == "" || !strings.ContainsFunc(part, func(c rune) bool { return unicode.IsLetter(c) || unicode.IsNumber(c) }) {
			continue
		}
		if r.Title == "" {
			r.Title = part
		} else if part != r.Title {
			r.AltTitles = append(r.AltTitles, part)
		}
	}
}

func folders(dirs []string) (f Result, extra bool) {
	for i := len(dirs) - 1; i >= 0 && f.Title == ""; i-- {
		d := strings.TrimSpace(normalize(dirs[i]))
		switch strings.ToLower(d) {
		case "sps", "extras", "specials", "sp", "特典":
			extra = true
			continue
		}
		if generic.MatchString(d) {
			continue
		}
		var part Result
		title := trim(part.clean(d))
		if f.Season == nil {
			f.Season = part.Season
		}
		if generic.MatchString(title) {
			continue
		}
		f.titles(title)
		f.Year = part.Year
	}
	return
}

// Parse reads a base name and its parent folders, ordered from root to leaf.
func Parse(name string, dirs []string) Result {
	return parse(name, dirs, nil)
}

func parse(name string, dirs []string, guess *suffix) Result {
	r := Result{Raw: name, Kind: domain.EpisodeRegular}
	// Bound work even for synthetic paths many times longer than filesystem limits.
	if len(dirs) > 128 {
		r.doubt(AmbiguousNoTitle)
		return r
	}
	size := len(name)
	for _, d := range dirs {
		size += len(d)
	}
	if size > 8192 {
		r.doubt(AmbiguousNoTitle)
		return r
	}
	s := strings.TrimSpace(normalize(ext.ReplaceAllString(name, "")))
	if personal.MatchString(s) {
		r.doubt(AmbiguousNoEpisode)
		return r
	}
	f, extra := folders(dirs)
	if strings.Count(s, "[") != strings.Count(s, "]") || strings.Count(s, "(") != strings.Count(s, ")") {
		r.doubt(AmbiguousNumberInTitle)
	}
	s = r.extractKind(r.clean(s))
	if r.Season == nil {
		r.Season = f.Season
	} else if f.Season != nil && *r.Season != *f.Season {
		r.doubt(AmbiguousFolderConflict)
	}
	s = r.number(s, f.Title, guess)
	r.titles(s)
	folderKey := MatchKey(f.Title)
	if r.Title == "" {
		if extra && r.Kind == domain.EpisodeRegular && len(r.Episodes) > 0 {
			r.Kind = domain.EpisodeSpecial
		}
		r.Title, r.AltTitles = f.Title, f.AltTitles
	} else if f.Title != "" && folderKey != MatchKey(r.Title) && !slices.ContainsFunc(r.AltTitles, func(t string) bool { return MatchKey(t) == folderKey }) {
		r.doubt(AmbiguousFolderConflict)
	} else if f.Title != "" {
		r.Confidence = .1
	}
	if r.Year == 0 && !slices.Contains(r.Reasons, AmbiguousFolderConflict) {
		r.Year = f.Year
	}
	if r.Title == "" {
		r.doubt(AmbiguousNoTitle)
	}
	if len(r.Episodes) == 0 && r.Kind == domain.EpisodeRegular {
		r.doubt(AmbiguousNoEpisode)
	}
	if len(r.Reasons) > 0 {
		r.Confidence = .35
	} else {
		r.Confidence += .85
	}
	return r
}
