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
var words = regexp.MustCompile(`(?i)\b(?:web[ ._-]?dl|blu[ ._-]?ray|bd[ ._-]?remux|[hx]\.26[45]|e?ac-3|\d{1,2}[ -]bit|\d{3,4}[×x]\d{3,4}|dts-hd)\b|[a-zA-Z0-9]+|[简簡繁体體中日双雙语語字幕内內封嵌外挂掛]+`)

func stripTags(s string, r *domain.Release) string {
	return words.ReplaceAllStringFunc(s, func(w string) string {
		key := strings.ToLower(w)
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
		case "10bit", "10 bit", "10-bit", "hi10p", "ma10p", "main10":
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
				return w
			}
		}
		return " "
	})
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
	case "jp", "ja", "jpn":
		add("ja")
	case "eng", "en":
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
