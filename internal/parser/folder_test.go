package parser

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"utsuri/internal/domain"
)

func TestParseFolder(t *testing.T) {
	explicit := Parse("Show - 12.mkv", nil).Confidence
	for _, c := range []struct {
		names    string
		title    string
		episodes []float64
	}{
		{"[G] Show 12 [1080p]|[G] Show 09|[G] Show 11 [720p]|[G] Show 10", "show", []float64{12, 9, 11, 10}},
		{"Show 10|Show 09", "show", []float64{10, 9}},
		{"Show 1|Show 5|Show 9", "show", []float64{1, 5, 9}},
		{"Show 11v2|Show 11 [BDRip]|Show 12 [WEB-DL]|Show 12v3", "show", []float64{11, 11, 12, 12}},
		{"[G] The.Show 12|[g] THE SHOW 13", "theshow", []float64{12, 13}},
		{"86 01|86 02", "86", []float64{1, 2}},
		{"Mob Psycho 100 11|Mob Psycho 100 12", "mobpsycho100", []float64{11, 12}},
		{"星 第二季 11|星 S02 12", "星", []float64{11, 12}},
		{"Dual! Parallel Trouble Adventure 10|Dual! Parallel Trouble Adventure 11", "dualparalleltroubleadventure", []float64{10, 11}},
	} {
		t.Run(c.names, func(t *testing.T) {
			names := strings.Split(c.names, "|")
			for i := range names {
				names[i] += ".mkv"
			}
			results := ParseFolder(names, nil)
			if len(results) != len(names) {
				t.Fatal(len(results))
			}
			for i, r := range results {
				if r.Raw != names[i] || MatchKey(r.Title) != c.title || !slices.Equal(r.Episodes, []float64{c.episodes[i]}) || len(r.Reasons) != 0 || r.Confidence < MinConfidence || r.Confidence >= explicit {
					t.Errorf("%+v", r)
				}
			}
		})
	}
}

func TestNoSiblingBoost(t *testing.T) {
	for _, names := range []string{
		"[G] Show 12 [1080p]",
		"Show 10|Show 13",
		"Show 10 [1080p]|Show 10 [720p]|Show 13",
		"Mob Psycho 100 [720p]|Mob Psycho 100 [1080p]",
		"Red 10|Blue 11|Green 12",
		"[G] Show 10|[H] Show 11",
		"Show S2 10|Show S3 11",
		"Show 10|Show SP11",
		"Show S1|Show S2|Show S3",
		"Show 1 (2020)|Show 2 (2021)|Show 3 (2022)",
		"Show (2023) 1|Show (2023) 2|Show (2023) 3",
		"IMG_1234|IMG_1235|IMG_1236",
		"screen recording 1|screen recording 2",
		"video 1|video 2|video 3",
		"20230101_120000|20230101_120001",
		"Mob Psycho 100 - 01|Mob Psycho 100 - 02|Mob Psycho 100 - 03",
	} {
		t.Run(names, func(t *testing.T) {
			files := strings.Split(names, "|")
			for i, r := range ParseFolder(files, nil) {
				if want := Parse(files[i], nil); !reflect.DeepEqual(want, r) {
					t.Errorf("got %+v, want %+v", r, want)
				}
			}
		})
	}
}

func TestConstantSuffix(t *testing.T) {
	for _, title := range []string{"Room 303", "Studio 01", "Mob Psycho 100"} {
		for _, r := range ParseFolder([]string{title + " [720p].mkv", title + "v2 [1080p].mkv"}, nil) {
			if r.Title != title || r.Episodes != nil || r.Confidence >= MinConfidence {
				t.Error(r)
			}
		}
	}
}

func TestFolderReview(t *testing.T) {
	for _, c := range []struct{ names, dir, reason string }{
		{"Show Movie 1|Show Movie 2|Show Movie 3", "", AmbiguousNumberInTitle},
		{"Show (2020) 1|Show (2021) 2|Show (2022) 3", "Show", AmbiguousNumberInTitle},
		{"Show 10|Show 11", "Other", AmbiguousFolderConflict},
		{"Show S2 30|Show S2 31", "", AmbiguousAbsoluteNumber},
		{"Show S1 S2 10|Show S1 S2 11", "", AmbiguousNumberInTitle},
	} {
		for _, r := range ParseFolder(strings.Split(c.names, "|"), []string{c.dir}) {
			if r.Confidence >= MinConfidence || !slices.Contains(r.Reasons, c.reason) {
				t.Errorf("%s: %+v", c.names, r)
			}
		}
	}
}

func TestContextualTags(t *testing.T) {
	for _, title := range []string{"Seitokai Yakuindomo Final", "The END", "Fin", "Dual! Parallel Trouble Adventure", "En Route", "SC", "CR", "NF", "GB", "Web of Lies", "TC", "BD", "Multi Audio Sub", "86 Final"} {
		for _, suffix := range []string{".mkv", " - 03.mkv"} {
			r := Parse(title+suffix, nil)
			if r.Title != title || !reflect.DeepEqual(r.Release, domain.Release{}) {
				t.Errorf("%s: %+v", title, r)
			}
		}
	}
	for _, c := range []struct{ name, source, lang string }{
		{"Show - 03 CR En", "WEB-DL", "en"},
		{"Show [BD GB]", "BDRip", "zh-Hans"},
		{"Show S2 Web TC", "WEB-DL", "zh-Hant"},
		{"Show (2023) NF SC", "WEB-DL", "zh-Hans"},
		{"Show 1080p BD En", "BDRip", "en"},
		{"Show [1080p] CR GB", "WEB-DL", "zh-Hans"},
		{"Show 03 Dual Audio Sub BD TC", "BDRip", "zh-Hant"},
	} {
		r := Parse(c.name, nil)
		if r.Title != "Show" || r.Release.Source != c.source || !slices.Equal(r.Release.SubtitleLangs, []string{c.lang}) {
			t.Errorf("%+v", r)
		}
	}
}

func BenchmarkParseFolder5000(b *testing.B) {
	names := make([]string, 5000)
	for i := range names {
		names[i] = fmt.Sprintf("[G] Show %d %d [1080p].mkv", i/50, i%50+1)
	}
	for b.Loop() {
		results := ParseFolder(names, []string{"Anime"})
		if len(results) != 5000 || results[4999].Confidence < MinConfidence {
			b.Fatal(results[4999])
		}
	}
}
