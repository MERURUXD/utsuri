package parser

import (
	"slices"
	"testing"

	"utsuri/internal/domain"
)

func TestNumberVariants(t *testing.T) {
	for _, c := range []struct {
		name, title        string
		season             int
		episodes, absolute []float64
	}{
		{"Wind.12X08.1080p.mkv", "Wind", 12, []float64{8}, nil},
		{"Wind 1x103 [720p]", "Wind", 1, []float64{103}, nil},
		{"3x3 Eyes - 05", "3x3 Eyes", -1, []float64{5}, nil},
		{"Wind S04E08 - 102", "Wind", 4, []float64{8}, []float64{102}},
		{"Wind S5E9 [#117]", "Wind", 5, []float64{9}, []float64{117}},
		{"Wind S02E03-E05", "Wind", 2, []float64{3, 4, 5}, nil},
		{"Wind S02E03E05E08", "Wind", 2, []float64{3, 5, 8}, nil},
		{"Wind [03+07]", "Wind", -1, []float64{3, 7}, nil},
		{"Wind - 01 + 02 + 04", "Wind", -1, []float64{1, 2, 4}, nil},
		{"[Team]_Wind_-_11_(BD_1280x720_x265).mkv", "Wind", -1, []float64{11}, nil},
		{"星空－１２（７２０ｐ）.mp4", "星空", -1, []float64{12}, nil},
	} {
		r := Parse(c.name, nil)
		if r.Title != c.title || r.Confidence < MinConfidence || !slices.Equal(r.Episodes, c.episodes) || !slices.Equal(r.Absolute, c.absolute) || (c.season < 0) != (r.Season == nil) || r.Season != nil && *r.Season != c.season {
			t.Errorf("%+v", r)
		}
	}
	for _, name := range []string{"Wind S01E03E02", "Wind [04+04]", "Wind EP04 [#22]"} {
		if r := Parse(name, nil); len(r.Episodes) > 0 || r.Confidence >= MinConfidence {
			t.Error(r)
		}
	}
}

func TestKindVariants(t *testing.T) {
	for _, c := range []struct {
		name string
		dirs []string
		kind domain.EpisodeKind
	}{
		{"Wind S00E09", nil, domain.EpisodeSpecial},
		{"02.mkv", []string{"Wind", "Season 0"}, domain.EpisodeSpecial},
		{"Wind 特别篇", nil, domain.EpisodeSpecial},
		{"Wind 特別編02", nil, domain.EpisodeSpecial},
		{"Wind 特别版", nil, domain.EpisodeSpecial},
		{"Gekijou-ban Wind", nil, domain.EpisodeMovie},
		{"Gekijouban Wind", nil, domain.EpisodeMovie},
		{"02.mkv", []string{"Wind", "OVA"}, domain.EpisodeOVA},
		{"03.mkv", []string{"Wind", "OAD"}, domain.EpisodeOAD},
		{"01.mkv", []string{"Wind", "Movie"}, domain.EpisodeMovie},
		{"Wind (2001).mkv", []string{"Movies"}, domain.EpisodeMovie},
		{"Wind.2001.BluRay.x265-GLASS.mkv", []string{"Movies", "Wind (2001)"}, domain.EpisodeMovie},
		{"Wind NCED1", []string{"Movies"}, domain.EpisodeEnding},
	} {
		if r := Parse(c.name, c.dirs); r.Title != "Wind" || r.Kind != c.kind || r.Confidence < MinConfidence {
			t.Errorf("%+v", r)
		}
	}
}

func TestNonTitleFoldersAndCameras(t *testing.T) {
	for _, dir := range []string{"Autumn", "Summer", "春季", "夏季", "2025年1月", "2023-07", "未分类", "其他", "Unsorted", "New", "Complete"} {
		if r := Parse("08.mkv", []string{"Anime", dir}); r.Title != "" || r.Confidence >= MinConfidence {
			t.Errorf("%s: %+v", dir, r)
		}
		if r := Parse("08.mkv", []string{"Wind", dir}); r.Title != "Wind" || r.Confidence < MinConfidence {
			t.Errorf("%s: %+v", dir, r)
		}
	}
	for _, name := range []string{"DJI_0123.mp4", "GOPR0088.MP4", "GX010007.mp4", "MVI_0029.MOV", "mmexport1701031502123.mp4", "WeChat_20250313_102300.mp4", "OBS 2025-01-21 16-22-03.mkv", "2025-03-11 01-02-03.mp4"} {
		if r := Parse(name, []string{"Wind"}); r.Confidence >= MinConfidence || len(r.Episodes) > 0 {
			t.Error(r)
		}
	}
}

func TestReleaseVariants(t *testing.T) {
	for _, c := range []struct {
		name, group, lang string
		bits              int
	}{
		{"Wind.S02E04-TEAM.mkv", "TEAM", "", 0},
		{"Wind.S02E04-E06.mkv", "", "", 0},
		{"Wind.S01E12.720p.WEB-DL.x265-Blue9.mkv", "Blue9", "", 0},
		{"Wind - 01 [HEVC-YUV420P10LE] [EngSub]", "", "en", 10},
		{"Wind - 02 (YUV420P10) [日文字幕]", "", "ja", 10},
		{"Wind - 03 [中文字幕]", "", "zh", 0},
		{"Wind - 04 HEVC-10bit", "", "", 10},
	} {
		r := Parse(c.name, nil)
		a := r.Release
		var langs []string
		if c.lang != "" {
			langs = []string{c.lang}
		}
		if a.Group != c.group || !slices.Equal(a.SubtitleLangs, langs) || a.BitDepth != c.bits || r.Title != "Wind" {
			t.Errorf("%+v", r)
		}
	}
}
