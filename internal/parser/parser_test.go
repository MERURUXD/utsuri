package parser

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"utsuri/internal/domain"
)

func TestParse(t *testing.T) {
	// Paths use > so that a slash may occur inside a title. A question mark
	// means review is required. A dash in the title column skips that check.
	cases := []struct{ path, title, episodes string }{
		{"[G] 86 - 01.mkv", "86", "1"},
		{"Name EP03 EP04", "Name", "?"},
		{"Name [03][05]", "Name", "?"},
		{"Name - 02 [03]", "Name", "?"},
		{"[G] Show [03] [A1B2C3D4]", "Show", "3"},
		{"Final Fantasy - 03", "Final Fantasy", "3"},
		{"[G][星][Star][02]", "星", "2"},
		{"Mob Psycho 100 S2", "Mob Psycho 100", "?"},
		{"Star Episode - 03", "Star", "3"},
		{"[Fansubs] Frieren - 03.mkv", "Frieren", "3"},
		{"【字幕组】葬送的芙莉莲[03].mp4", "葬送的芙莉莲", "3"},
		{"「Team」空 第３話.ts", "空", "3"},
		{"[日常][04].avi", "日常", "4"},
		{"[Y&Z][犬夜叉][111][GB].mkv", "犬夜叉", "111"},
		{"夜 / Night / Yoru - 04", "夜", "4"},
		{"日常_Nichijou_05.mkv", "日常", "5"},
		{"[G] K - 01 [A1B2C3D4].mkv", "K", "1"},
		{"[G] 86 S01E03.mkv", "86", "3"},
		{"Mob Psycho 100 - 05", "Mob Psycho 100", "5"},
		{"3-gatsu no Lion [01]", "3-gatsu no Lion", "1"},
		{"Kaguya-sama Love Is War 2 - 06", "Kaguya-sama Love Is War 2", "6"},
		{"91 Days EP09", "91 Days", "9"},
		{"22/7 #10", "22/7", "10"},
		{"Room 303 - 3", "Room 303", "3"},
		{"2.43 第2集", "2.43", "2"},
		{"86.mkv", "86", "?"},
		{"Mob Psycho 100.mkv", "Mob Psycho 100", "?"},
		{"Room 303", "Room 303", "?"},
		{"91 Days", "91 Days", "?"},
		{"K", "K", "?"},
		{"22/7", "22/7", "?"},
		{"2.43.mkv", "2.43", "?"},
		{"3-gatsu no Lion", "3-gatsu no Lion", "?"},
		{"Kaguya-sama 2", "Kaguya-sama 2", "?"},
		{"Blue 9.mp4", "Blue 9", "?"},
		{"One Piece - 1104.mkv", "One Piece", "1104"},
		{"Naruto - 28 [720p]", "Naruto", "28"},
		{"Bleach 007.mkv", "Bleach", "7"},
		{"A - 00", "A", "0"},
		{"B [02v3]", "B", "2"},
		{"C 03v2", "C", "3"},
		{"D - 12.5v2", "D", "12.5"},
		{"Eureka 12.5.mkv", "Eureka", "12.5"},
		{"X [6.5]", "X", "6.5"},
		{"星第03话", "星", "3"},
		{"月 第 4 話", "月", "4"},
		{"雪 第12集 完", "雪", "12"},
		{"花 第11回", "花", "11"},
		{"风 第二季 第3集", "风", "3"},
		{"風 第2期 [04]", "風", "4"},
		{"火第三季- 6", "火", "6"},
		{"Forest 2nd Season - 5", "Forest", "5"},
		{"Grass Season 3 Episode 7", "Grass", "7"},
		{"Planet.S02E09.1080p.WEB-DL.mkv", "Planet", "9"},
		{"Two.Words.S01E03-E04.Title.mkv", "Two Words", "3 4"},
		{"Castle S01E01-03", "Castle", "1 2 3"},
		{"Ocean EP01-EP02", "Ocean", "1 2"},
		{"山 第1-4话", "山", "1 2 3 4"},
		{"River [04~05]", "River", "4 5"},
		{"Fate 01-02", "Fate", "1 2"},
		{"Fate - 02 - 03", "Fate", "2 3"},
		{"Fate [01-12]", "Fate", "?1 2 3 4 5 6 7 8 9 10 11 12"},
		{"Fate [12-01]", "Fate", "?"},
		{"Fate S2 - 15(40)", "Fate", "15"},
		{"Fate [15(40)]", "Fate", "15"},
		{"Zero EP.04 - Dawn", "Zero", "4"},
		{"Zero #03 [Fin]", "Zero", "3"},
		{"Zero - 12 END", "Zero", "12"},
		{"Zero [12 END]", "Zero", "12"},
		{"Zero (2023) - 01", "Zero", "1"},
		{"Zero (2023)", "Zero", "?"},
		{"Zero [1920x1080]", "Zero", "?"},
		{"Zero [4K] [HEVC]", "Zero", "?"},
		{"Zero [A1B2C3D4]", "Zero", "?"},
		{"Zero [12345678]", "Zero", "?"},
		{"Zero S02", "Zero", "?"},
		{"Zero S02E40", "Zero", "?40"},
		{"Zero Season 2 - 3", "Zero", "3"},
		{"Zero - 03 - The Arrival", "Zero", "3"},
		{"Zero_03v2_[CHS_JP]", "Zero", "3"},
		{"Zero.EP03.720p.x264", "Zero", "3"},
		{"Downloads>anime>One>Season 2>03.mkv", "One", "3"},
		{"番剧>无名>第二季>1.mp4", "无名", "1"},
		{"One>S02>S02E01", "One", "1"},
		{"One>Extras>02", "One", "2"},
		{"One>SPs>03", "One", "3"},
		{"One>Specials>4", "One", "4"},
		{"One>BDMV>STREAM>01.m2ts", "One", "1"},
		{"One (2022)>[03]", "One", "3"},
		{"One S2>EP05", "One", "5"},
		{"86>03", "86", "3"},
		{"One>One 3", "One", "3"},
		{"One>Other - 03", "Other", "?3"},
		{"One>Season 2>One S3E03", "One", "?3"},
		{"One>One - 03", "One", "3"},
		{"Downloads>03", "", "?3"},
		{"anime>04", "", "?4"},
		{"新番>05", "", "?5"},
		{"2024>06", "", "?6"},
		{"BDMV>07", "", "?7"},
		{"SPs>08", "", "?8"},
		{"Extras>09", "", "?9"},
		{"Season 2>10", "", "?10"},
		{"03.mkv", "", "?3"},
		{"[02]", "", "?2"},
		{"EP10", "", "?10"},
		{"S1E1", "", "?1"},
		{"[01-02]", "", "?1 2"},
		{"One>01-02", "One", "1 2"},
		{"One>12.5", "One", "12.5"},
		{"One>One 2 - 01", "One 2", "?1"},
		{"IMG_1234.MOV", "", "?"},
		{"20230101_120000.mp4", "", "?"},
		{"Screen Recording 2023-01-02.mov", "", "?"},
		{"video (1).mp4", "", "?"},
		{"One>VID_20241231_03.mp4", "", "?"},
		{"DSC-03.avi", "", "?"},
		{"", "", "?"},
		{".mkv", "", "?"},
		{"[[]]", "", "?"},
		{"[1080p][CHS]", "", "?"},
		{"---", "", "?"},
		{"One [EP]", "-", "?"},
		{"One S01E", "-", "?"},
		{"One [99-00]", "One", "?"},
		{"One [01-9999]", "One", "?"},
		{"One - 12345678", "-", "?"},
		{"One (1)", "-", "?"},
		{"One 1920x1080", "One", "?"},
		{"One [10bit][x265]", "One", "?"},
		{"One #", "-", "?"},
		{"One - ０３ [简繁日]", "One", "3"},
		{"One [03] [BDRip 1080p]", "One", "3"},
		{"名 [01] [简体中文]", "名", "1"},
		{"[Team] [名] [第1話] [WebRip]", "名", "1"},
		{"名 第2季 第03话 [END]", "名", "3"},
		{"名 - 03v2 (BD 1080p)", "名", "3"},
	}
	for _, c := range cases {
		t.Run(c.path, func(t *testing.T) {
			p := strings.Split(c.path, ">")
			r := Parse(p[len(p)-1], p[:len(p)-1])
			ep, review := strings.CutPrefix(c.episodes, "?")
			if c.title != "-" && r.Title != c.title || strings.Trim(fmt.Sprint(r.Episodes), "[]") != ep || (r.Confidence < MinConfidence) != review || review && len(r.Reasons) == 0 {
				t.Errorf("want %q %q, got %+v", c.title, c.episodes, r)
			}
		})
	}
}

func TestKinds(t *testing.T) {
	for _, c := range []struct {
		name string
		k    domain.EpisodeKind
		num  string
	}{
		{"SP", domain.EpisodeSpecial, ""}, {"SP01", domain.EpisodeSpecial, "1"}, {"OVA 2", domain.EpisodeOVA, "2"}, {"OAD", domain.EpisodeOAD, ""},
		{"NCOP1", domain.EpisodeOpening, "1"}, {"NCED2a", domain.EpisodeEnding, "2"}, {"Creditless OP 3", domain.EpisodeOpening, "3"},
		{"Creditless ED", domain.EpisodeEnding, ""}, {"Creditless", domain.EpisodeOther, ""}, {"特典", domain.EpisodeSpecial, ""}, {"番外篇2", domain.EpisodeSpecial, "2"},
		{"剧场版", domain.EpisodeMovie, ""}, {"Movie (2023)", domain.EpisodeMovie, ""}, {"PV1", domain.EpisodeOther, "1"}, {"CM", domain.EpisodeOther, ""}, {"Menu", domain.EpisodeOther, ""}, {"Trailer 2", domain.EpisodeOther, "2"},
	} {
		r := Parse("Show "+c.name+".mkv", nil)
		if r.Title != "Show" || r.Kind != c.k || strings.Trim(fmt.Sprint(r.Episodes), "[]") != c.num {
			t.Errorf("%s: %+v", c.name, r)
		}
	}
}

func TestMetadata(t *testing.T) {
	r := Parse("[A@B & C] 空 / Sky_Sora 第二季 (2023) - 15(40)v2 [1920x1080 WEB-DL H.265 Ma10p FLAC CHS_JP ENG][A1B2C3D4].mkv", nil)
	a := r.Release
	if r.Title != "空" || !slices.Equal(r.AltTitles, []string{"Sky", "Sora"}) || r.Season == nil || *r.Season != 2 || r.Year != 2023 || !slices.Equal(r.Absolute, []float64{40}) || a.Group != "A@B & C" || a.Source != "WEB-DL" || a.Resolution != "1080p" || a.VideoCodec != "hevc" || a.AudioCodec != "flac" || a.BitDepth != 10 || a.Version != 2 || !slices.Equal(a.SubtitleLangs, []string{"zh-Hans", "ja", "en"}) {
		t.Fatalf("%+v", r)
	}
}

func TestMatchKey(t *testing.T) {
	for in, want := range map[string]string{"": "", "Ｍｏｂ　Ｐｓｙｃｈｏ １００": "mobpsycho100", "Ⅳ": "iv", "III": "iii", "Ａ★Ｂ - ２": "ab2", "空 / そら": "空そら", "École": "école", "Ёж": "ёж", "22/7": "227", "가 나": "가나", "!!!": "!!!"} {
		if got := MatchKey(in); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
}

func TestRelease(t *testing.T) {
	for _, c := range []struct {
		tags, source, res, video, audio string
		depth                           int
		langs                           string
	}{
		{"BDRip 1080p x264 8bit AAC GB", "BDRip", "1080p", "h264", "aac", 8, "zh-Hans"},
		{"Blu-Ray 4K x265 10bit DTS BIG5", "BluRay", "2160p", "hevc", "dts", 10, "zh-Hant"},
		{"BDRemux 2160p HEVC FLAC 简繁日", "BDRemux", "2160p", "hevc", "flac", 0, "zh-Hans zh-Hant ja"},
		{"WEB-DL 1280x720 AV1 Opus ENG", "WEB-DL", "720p", "av1", "opus", 0, "en"},
		{"WebRip 720p AVC Hi10P AC3 简中", "WebRip", "720p", "h264", "ac3", 10, "zh-Hans"},
		{"TVRip H.264 EAC3 JPTC", "TVRip", "", "h264", "eac3", 0, "zh-Hant ja"},
		{"DVDRip H265 JPSC", "DVDRip", "", "hevc", "", 0, "zh-Hans ja"},
		{"AMZN H.265 简日", "WEB-DL", "", "hevc", "", 0, "zh-Hans ja"},
		{"NF CHT", "WEB-DL", "", "", "", 0, "zh-Hant"},
		{"CR 简体", "WEB-DL", "", "", "", 0, "zh-Hans"},
		{"DSNP 繁體", "WEB-DL", "", "", "", 0, "zh-Hant"},
		{"BluRay 繁体", "BluRay", "", "", "", 0, "zh-Hant"},
	} {
		r := Parse("Show ["+c.tags+"] - 03.mkv", nil)
		a := r.Release
		if r.Title != "Show" || a.Source != c.source || a.Resolution != c.res || a.VideoCodec != c.video || a.AudioCodec != c.audio || a.BitDepth != c.depth || strings.Join(a.SubtitleLangs, " ") != c.langs {
			t.Errorf("%s: %+v", c.tags, r)
		}
	}
}

func TestFolderEvidence(t *testing.T) {
	base := Parse("Show - 03.mkv", nil)
	match := Parse(base.Raw, []string{"SHOW", "Season 2"})
	conflict := Parse(base.Raw, []string{"Another Show"})
	if match.Confidence <= base.Confidence || match.Season == nil || *match.Season != 2 || conflict.Title != base.Title || !slices.Contains(conflict.Reasons, AmbiguousFolderConflict) {
		t.Fatal(base, match, conflict)
	}
	for _, d := range []string{"SPs", "Extras", "Specials"} {
		if r := Parse("03.mkv", []string{"Show", d}); r.Kind != domain.EpisodeSpecial {
			t.Error(r)
		}
	}
	for _, s := range []string{"第二季", "第2期", "2nd Season", "S2", "Season 02"} {
		if r := Parse("Show "+s+" - 05.mkv", nil); r.Season == nil || *r.Season != 2 {
			t.Error(r)
		}
	}
}
