package parser

import (
	"math"
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzParse(f *testing.F) {
	for _, s := range []string{"[Group] 86 S01E02-E04 [1080p].mkv", "【字幕】中文名 / Title [15(40)]", "-1", "[01-9999]", "2.43", "\xff", "", strings.Repeat("[", 8000), strings.Repeat("第十季", 2000)} {
		f.Add(s, "Season 2")
	}
	f.Fuzz(func(t *testing.T, name, dir string) {
		r := Parse(name, []string{dir})
		if r.Raw != name || math.IsNaN(r.Confidence) || r.Confidence < 0 || r.Confidence > 1 {
			t.Fatal(r)
		}
		for _, a := range [][]float64{r.Episodes, r.Absolute} {
			for i, v := range a {
				if math.IsInf(v, 0) || math.IsNaN(v) || v < 0 || i > 0 && v <= a[i-1] {
					t.Fatal(r)
				}
			}
		}
		if len(name) > 8192 && (len(r.Episodes) != 0 || r.Confidence >= MinConfidence) {
			t.Fatal("oversized input accepted")
		}
		fields := []string{r.Title, r.Release.Group, r.Release.AudioCodec, r.Release.Source, r.Release.VideoCodec, r.Release.Resolution, string(r.Kind), MatchKey(r.Title)}
		fields = append(fields, r.AltTitles...)
		fields = append(fields, r.Release.SubtitleLangs...)
		fields = append(fields, r.Reasons...)
		for _, s := range fields {
			if !utf8.ValidString(s) {
				t.Fatalf("invalid UTF-8 %q", s)
			}
		}
	})
}
