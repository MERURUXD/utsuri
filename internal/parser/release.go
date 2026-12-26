package parser

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"utsuri/internal/domain"
)

// Keep compound tags together, but leave separators and unknown words intact
// for the title and episode grammars.
var words = regexp.MustCompile(`(?i)\b(?:web[ ._-]?dl|blu[ ._-]?ray|bd[ ._-]?remux|[hx]\.26[45]|e?ac-3|\d{1,2}[ -]bit|\d{3,4}[×x]\d{3,4}|dts-hd)\b|[a-zA-Z0-9]+|[简簡繁体體中日文双雙语語字幕内內封嵌外挂掛]+`)

// Short release codes are also common title words. Track context in
// source order so a later technical tag cannot erase an earlier title.
func stripTags(s string, r *domain.Release) string {
	boundary := len(s)
	for _, pattern := range []*regexp.Regexp{year, season, marked, enclosed, dashed, paddedEpisode} {
		if m := pattern.FindStringIndex(s); m != nil {
			boundary = min(boundary, m[1])
		}
	}
	var out strings.Builder
	last, depth := 0, 0
	for _, loc := range words.FindAllStringIndex(s, -1) {
		gap := s[last:loc[0]]
		out.WriteString(gap)
		depth += strings.Count(gap, "[") - strings.Count(gap, "]") + strings.Count(gap, "(") - strings.Count(gap, ")")
		w := s[loc[0]:loc[1]]
		last = loc[1]
		key := strings.ToLower(w)
		if depth <= 0 && loc[0] < boundary {
			switch key {
			case "en", "sc", "cr", "nf", "gb", "web", "tc", "bd", "dual", "multi", "audio", "sub", "subs", "ja", "jp", "amazon", "opus":
				out.WriteString(w)
				continue
			}
		}
		tag := releaseTag(key, r)
		if tag {
			boundary = min(boundary, last)
			out.WriteByte(' ')
		} else {
			out.WriteString(w)
		}
		// A tight scene suffix can follow a technical tag or SxxExx.
		// Preserve episode endpoints and compound release tags.
		if depth == 0 && r.Group == "" && last < len(s) && s[last] == '-' && (tag || sceneEpisode.MatchString(w)) {
			group := s[last+1:]
			if sceneGroup.MatchString(group) && !episodeOnly(group) && !finish.MatchString(group) && !releaseTag(strings.ToLower(group), &domain.Release{}) {
				r.Group = group
				return out.String()
			}
		}
	}
	out.WriteString(s[last:])
	return out.String()
}

var sceneEpisode = regexp.MustCompile(`(?i)^s\d{1,2}e\d{1,4}$`)
var sceneGroup = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{1,31}$`)
var paddedEpisode = regexp.MustCompile(`(?i)(?:^|[ ._-])(?:0[0-9]{1,3}|[0-9]{1,4}v[0-9]{1,2})\b`)

func releaseTag(key string, r *domain.Release) bool {
	switch key {
	case "bdrip", "bd":
		r.Source = "BDRip"
	case "web", "webdl", "web-dl", "web.dl", "web dl", "web_dl", "nf", "netflix", "amzn", "amazon", "cr", "crunchyroll", "dsnp", "hulu", "baha", "bglobal", "bilibili", "atvp", "abema", "dmm", "hidive":
		r.Source = "WEB-DL"
	case "webrip":
		r.Source = "WebRip"
	case "tvrip":
		r.Source = "TVRip"
	case "dvdrip":
		r.Source = "DVDRip"
	case "bluray", "blu-ray", "blu ray", "blu_ray", "blu.ray":
		r.Source = "BluRay"
	case "bdremux", "bd-remux", "bd remux", "bd_remux", "bd.remux":
		r.Source = "BDRemux"
	case "h264", "h.264", "x264", "x.264", "avc":
		r.VideoCodec = "h264"
	case "h265", "h.265", "x265", "x.265", "hevc":
		r.VideoCodec = "hevc"
	case "av1":
		r.VideoCodec = "av1"
	case "8bit", "8 bit", "8-bit":
		r.BitDepth = 8
	case "yuv420p10", "yuv420p10le", "yuv422p10", "yuv444p10", "10bit", "10 bit", "10-bit", "hi10p", "ma10p", "main10":
		r.BitDepth = 10
	case "flac", "aac", "ac3", "eac3", "ac-3", "eac-3", "opus", "dts", "dts-hd":
		if r.AudioCodec == "" {
			r.AudioCodec = strings.TrimSuffix(strings.ReplaceAll(key, "-", ""), "hd")
		}
	case "4k", "uhd":
		r.Resolution = "2160p"
	case "完", "完结", "完結", "remux", "hdr", "hdr10", "sdr", "dual", "multi", "subs", "sub", "audio", "mkv", "mp4", "内封", "内嵌", "字幕", "外挂":
	default:
		if m := resolution.FindStringSubmatch(key); m != nil {
			r.Resolution = m[1] + m[2] + "p"
		} else if version.MatchString(key) {
			r.Version, _ = strconv.Atoi(key[1:])
		} else if !languages(key, r) {
			return false
		}
	}
	return true
}

var resolution = regexp.MustCompile(`^(?:\d{3,4}[x×])?(360|480|540|576|720|900|1080|1440|2160|4320)(?:p|i|p60)$|^\d{3,4}[x×](\d{3,4})$`)
var version = regexp.MustCompile(`^v\d{1,2}$`)

func languages(key string, r *domain.Release) bool {
	add := func(lang string) {
		if !slices.Contains(r.SubtitleLangs, lang) {
			r.SubtitleLangs = append(r.SubtitleLangs, lang)
		}
	}
	switch key {
	case "chs", "gb", "gb2312", "sc", "zhcn":
		add("zh-Hans")
	case "cht", "big5", "tc", "zhtw":
		add("zh-Hant")
	case "jpsc", "jpchs", "chsjp", "scjp":
		add("zh-Hans")
		add("ja")
	case "jptc", "jpcht", "chtjp", "tcjp":
		add("zh-Hant")
		add("ja")
	case "中文字幕":
		add("zh")
	case "jp", "ja", "jpn", "日文字幕":
		add("ja")
	case "eng", "en", "engsub", "engsubs":
		add("en")
	default:
		if len(key) < 6 || !strings.ContainsAny(key, "简簡繁") {
			return false
		}
		if strings.ContainsAny(key, "简簡") {
			add("zh-Hans")
		}
		if strings.Contains(key, "繁") {
			add("zh-Hant")
		}
		if strings.Contains(key, "日") {
			add("ja")
		}
	}
	return true
}
