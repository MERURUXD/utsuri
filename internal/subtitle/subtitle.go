// Package subtitle finds and ranks external subtitle files without reading media.
package subtitle

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"

	"utsuri/internal/domain"
)

func fold(s string) string { return norm.NFC.String(cases.Fold().String(s)) }

func Discover(videoPath string) ([]domain.SubtitleTrack, error) {
	dir, name := filepath.Dir(videoPath), filepath.Base(videoPath)
	base := fold(strings.TrimSuffix(name, filepath.Ext(name)))
	dirs := []string{dir}
	var matches []domain.SubtitleTrack
	var sole domain.SubtitleTrack
	videos, subs := 0, 0
	found, conflict := false, false
	for i := 0; i < len(dirs); i++ {
		entries, err := os.ReadDir(dirs[i])
		if err != nil {
			return nil, domain.E(domain.CodeUnavailable, "subtitle: read directory", err)
		}
		for _, e := range entries {
			if e.IsDir() && i == 0 {
				switch fold(e.Name()) {
				case "subs", "subtitles", "sub", "字幕":
					dirs = append(dirs, filepath.Join(dir, e.Name()))
				}
			}
			if !e.Type().IsRegular() {
				continue
			}
			ext := filepath.Ext(e.Name())
			format := strings.TrimPrefix(strings.ToLower(ext), ".")
			switch format {
			case "mkv", "mp4", "m4v", "avi", "webm", "mov", "ts", "mts", "m2ts", "wmv", "flv", "mpg", "mpeg", "ogm", "rmvb", "vob", "asf", "3gp":
				if i == 0 {
					videos++
					found = found || fold(e.Name()) == fold(name)
				}
				continue
			case "ass", "ssa", "srt", "vtt":
			default:
				continue
			}
			subs++
			stem := fold(strings.TrimSuffix(e.Name(), ext))
			suffix, ok := strings.CutPrefix(stem, base)
			match := ok && (suffix == "" || strings.IndexAny(suffix, ". _-[(") == 0)
			if !match {
				suffix = stem
				conflict = differentEpisode(base, stem)
			}
			lang, title := tags(suffix)
			sole = domain.SubtitleTrack{Path: filepath.Join(dirs[i], e.Name()), Format: format, Language: lang, Title: title}
			if match {
				matches = append(matches, sole)
			}
		}
	}
	if len(matches) == 0 && videos == 1 && found && subs == 1 && !conflict {
		matches = append(matches, sole)
	}
	return matches, nil
}

// The single-file fallback must not turn episode 1 into episode 10.
func differentEpisode(a, b string) bool {
	i := len(strings.TrimRight(a, "0123456789"))
	if i == len(a) || !strings.HasPrefix(b, a[:i]) {
		return false
	}
	j := i
	for j < len(b) && b[j] >= '0' && b[j] <= '9' {
		j++
	}
	return j > i && b[i:j] != a[i:]
}

func tags(s string) (string, string) {
	s = strings.NewReplacer("_", "-").Replace(s)
	s = strings.NewReplacer("zh-hans", "chs", "zh-cn", "chs", "zh-hant", "cht", "zh-tw", "cht", "zh-hk", "cht").Replace(s)
	var hans, hant, zh, ja, en bool
	for _, token := range strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(". _-[]()+&", r) }) {
		switch token {
		case "sc", "chs", "gb", "简", "简体", "简中":
			hans = true
		case "tc", "cht", "big5", "繁", "繁体", "繁體", "繁中":
			hant = true
		case "jp", "ja", "jpn", "日", "日语", "日本語":
			ja = true
		case "en", "eng":
			en = true
		case "zh", "chi", "zho", "中文":
			zh = true
		case "jpsc", "scjp", "简日":
			hans, ja = true, true
		case "jptc", "tcjp", "繁日":
			hant, ja = true, true
		}
	}
	// A bilingual file is listed under the language that is harder to find.
	var lang string
	switch {
	case hans:
		lang = "zh-Hans"
	case hant:
		lang = "zh-Hant"
	case zh:
		lang = "zh"
	case ja:
		return "ja", ""
	case en:
		return "en", ""
	}
	if lang != "" && ja {
		return lang, lang + "+ja"
	}
	return lang, ""
}

// Choose prefers compatible scripts in preference order, then a different
// script of a requested language, then any track. Ties keep discovery order.
func Choose(tracks []domain.SubtitleTrack, preferred []string) int {
	best := -1
	var rank [3]int
	prefs := make([]language.Tag, 0, len(preferred))
	for _, s := range preferred {
		if tag, err := language.Parse(s); err == nil && tag != language.Und {
			prefs = append(prefs, tag)
		}
	}
	for i, tr := range tracks {
		r := [3]int{2, len(prefs), 3}
		switch strings.ToLower(tr.Format) {
		case "ass", "ssa":
			r[2] = 0
		case "srt":
			r[2] = 1
		case "vtt":
			r[2] = 2
		}
		if tag, err := language.Parse(tr.Language); err == nil && tag != language.Und {
			base, _, _ := tag.Raw()
			script, _ := tag.Script()
			for j, want := range prefs {
				b, _, _ := want.Raw()
				if b != base {
					continue
				}
				ws, _ := want.Script()
				if want.String() == b.String() || tag.String() == base.String() || ws == script {
					r[0], r[1] = 0, j
					break
				}
				if r[0] > 1 {
					r[0], r[1] = 1, j
				}
			}
		}
		if best < 0 || slices.Compare(r[:], rank[:]) < 0 {
			best, rank = i, r
		}
	}
	return best
}
