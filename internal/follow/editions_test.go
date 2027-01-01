package follow

import (
	"slices"
	"testing"

	"utsuri/internal/domain"
)

func TestPickerGroupFallback(t *testing.T) {
	for title, want := range map[string]string{
		"[青空字幕组] 星海 / Hoshiumi [12][WebRip][1080p][简繁日内封]": "青空字幕组",
		"【月铃字幕社】[星海][12][1080p HEVC][CHT_JP][繁日内嵌]":        "月铃字幕社",
		"[水色&海风字幕组][10月新番][星海][12][1080p][GB]":             "水色&海风字幕组",
		"[10月新番][星海][12][1080p]":                           "",
		"[10月新番][风铃字幕组] 星海 [10]":                           "风铃字幕组",
		"[Moon-Sub] 星海 - 10 [1080p][CHS]":                  "Moon-Sub",
		"[1080p] 星海 - 10":                                  "",
		"[星海] [12][1080p]":                                 "",
		"[星海] - 12 [1080p]":                                "",
		"星海 - 01":                                          "",
	} {
		if got := ReleaseGroup(domain.TorrentRelease{Title: title}); got != want {
			t.Errorf("ReleaseGroup(%q) = %q, want %q", title, got, want)
		}
	}
	r := domain.TorrentRelease{Title: "[风铃字幕组] 星海 [05]", Group: "  青风 & 风铃  "}
	if got := ReleaseGroup(r); got != "青风 & 风铃" {
		t.Error(got)
	}
	r.Group = ""
	f := followOne()
	f.Rule.Group = "风铃字幕组"
	r.Hash = "a"
	if len(Match(&f, []domain.TorrentRelease{r}, midnight())) != 0 {
		t.Fatal("inferred publisher entered automatic follows")
	}
}

func TestPickerEditions(t *testing.T) {
	eps := []domain.FollowEpisode{{ID: 101, Number: 1, Sort: 5}, {ID: 105, Number: 5, Sort: 9, AirDate: "2026-04-05"}}
	var rs []domain.TorrentRelease
	for _, suffix := range []string{"[05]", "[05] [09]", "[1] [5]", "[1–5]", "[1] + [5]", "第1话至第5话", "第1话 全5话", "[01] 全集", "[01] 打包", "[01] OVA", "[01] [SP]", "[01] [01-12]", "剧场版 [01]", "[01][720p][1080p]", "[01][简体内封][繁体内嵌]", "S01E01", "S02E01 (09)", "S02E05E06", "[03]", "第二季 [05]"} {
		rs = append(rs, torrent(suffix, "星海 "+suffix))
	}
	if got := Editions(eps, 2, rs); len(got) > 0 {
		t.Fatalf("ambiguous editions: %+v", got)
	}
	rs = []domain.TorrentRelease{
		torrent("1", "[A] 星海 [01][1080p][简繁内封]"),
		torrent("2", "[A] 星海 [01v2][1080p][簡繁內封]"),
		torrent("3", "[A] 星海 S02E01 [1080p][CHS_JP][简日内嵌]"),
		torrent("4", "[A] 星海 [09][720p][CHT]"),
		torrent("conflict", "星海 [01]"),
		torrent("conflict", "星海 [09]"),
	}
	rs[3].Published = midnight().Add(4 * day)
	rs[5].Published = rs[3].Published
	rs[1].Group = "ａ"
	got := Editions(eps, 2, rs)
	var hashes []string
	for _, e := range got {
		hashes = append(hashes, e.Release.Hash)
	}
	if !slices.Equal(hashes, []string{"2", "4", "1", "3"}) {
		t.Fatalf("%v: %+v", hashes, got)
	}
	if got[0].Version != got[2].Version || got[0].Version.Languages != "zh-Hans,zh-Hant" || got[0].Version.Subtitles != "soft" ||
		got[3].Version.Subtitles != "hard" || got[3].Version.Languages != "ja,zh-Hans" || got[1].Episode != 105 {
		t.Fatalf("wrong edition: %+v", got)
	}
}

func TestPickerPublishedNames(t *testing.T) {
	eps := []domain.FollowEpisode{{ID: 102, Number: 2, Sort: 2}, {ID: 112, Number: 12, Sort: 12}}
	for title, want := range map[string]int{
		"[青空字幕组] 星海 / Hoshi Umi [12][WebRip][1080p][简繁日内封]":     112,
		"[风铃字幕组] 星海 / Hoshi Umi [12][1080p][繁体内嵌]":              112,
		"【夜空字幕社】[星海 / Hoshi Umi][12][1080p HEVC][CHT_JP][繁日内嵌]": 112,
		"[海风&风铃字幕组][10月新番][星海][12][1080p][MP4][GB][简中]":         112,
		"[青空字幕组] 星海 - 02v2 [1080p][简繁内封]":                       102,
		"[青空字幕组] 星海 [02] & [12]":                                0,
		"[青空字幕组] 星海 [02] + SP01":                                0,
		"[青空字幕组] 星海 02 + 03 END":                                0,
		"[青空字幕组] 星海 [02] 全12":                                   0,
		"[青空字幕组] 星海 [02] 双集连播":                                  0,
		"[青空字幕组] 星海 [02] 第12话":                                  0,
		"[青空字幕组] 星海 第2集 [1080p] 第12集":                           0,
		"[青空字幕组] 星海 [02] [1080p] [12]":                          0,
		"[青空字幕组] 星海 [02] / 第12集":                                0,
		"[青空字幕组] 星海 2-12 [1080p]":                               0,
		"[青空字幕组] 星海 02～12 [1080p]":                              0,
		"[青空字幕组] 星海 [02] [NCOP+NCED]":                           0,
		"[青空字幕组] 星海 [02] [01-12 Fin]":                           0,
	} {
		r := domain.TorrentRelease{Hash: "row", Title: title}
		r.Group = ReleaseGroup(r)
		var got int
		if choices := Editions(eps, 1, []domain.TorrentRelease{r}); len(choices) > 0 {
			got = choices[0].Episode
		}
		if got != want {
			t.Errorf("%q: episode %d, want %d (group %q)", title, got, want, r.Group)
		}
	}
}

func TestConflictingHashCannotPickAnEpisode(t *testing.T) {
	r := torrent("conflict", "[A] 星海 [05][1080p][简繁内封]")
	f := followOne()
	f.Episodes[0].ID, f.Episodes[0].Sort = 105, 5
	for _, conflict := range []bool{false, true} {
		r.Ambiguous = conflict
		rs := []domain.TorrentRelease{r}
		trial := f
		for method, accepted := range map[string]bool{
			"options": len(Options(rs, domain.Metadata{}, midnight()).Groups) != 0,
			"follow":  len(Match(&trial, rs, midnight())) != 0,
			"picker":  len(Editions(f.Episodes, 1, rs)) != 0,
			"queue":   ReleaseEpisode(r, f.Episodes, 1) == 105,
			"receipt": Season{Number: 1}.Targets(Pick{Episode: 5, Release: r}, f.Episodes),
		} {
			if accepted == conflict {
				t.Errorf("%s: accepted = %v with conflict = %v", method, accepted, conflict)
			}
		}
	}
}

func TestEditionVersionTags(t *testing.T) {
	eps := []domain.FollowEpisode{{ID: 1, Number: 1}}
	for _, tc := range []struct {
		suffix, subs, source string
		depth                int
	}{
		{"[SoftSub][WebRip][8bit]", "soft", "WebRip", 8},
		{"[HardSub][WebRip][8bit]", "hard", "WebRip", 8},
		{"[SOFT-SUBS][BDRip][10-bit]", "soft", "BDRip", 10},
		{"[hard_sub][WEB-DL][8 bit]", "hard", "WEB-DL", 8},
		{"[简体内封][softsub]", "soft", "", 0},
		{"[MyHardSubGroup]", "", "", 0},
	} {
		r := torrent("x", "Sky [01] "+tc.suffix)
		got := Editions(eps, 1, []domain.TorrentRelease{r})
		if len(got) != 1 || got[0].Version.Subtitles != tc.subs || got[0].Version.Source != tc.source || got[0].Version.BitDepth != tc.depth {
			t.Errorf("%s: %+v", tc.suffix, got)
		}
	}
	for _, tags := range []string{"[SoftSub][HardSub]", "[内封][hard subs]", "[外挂][SoftSub]"} {
		if got := Editions(eps, 1, []domain.TorrentRelease{torrent("x", "Sky [01] "+tags)}); len(got) != 0 {
			t.Errorf("conflicting subtitle forms: %s", tags)
		}
	}
}

func TestEpisodeFragments(t *testing.T) {
	f := followOne()
	f.Episodes[0].ID = 5
	for _, title := range []string{
		"Sky [05] 上篇", "Sky [05] 下篇", "Sky 第05话（上）", "Sky S02E05 [後編]", "Sky [05] Part 2", "Sky [05][1080p]【下篇】",
		"Sky [05] [预告]", "Sky [05]【預告】", "Sky [05] 次回予告", "Sky [05] [Preview]",
	} {
		rs := []domain.TorrentRelease{torrent("x", title)}
		if len(Editions(f.Episodes, 2, rs)) != 0 || len(Match(&f, rs, midnight()))+len(f.Unsure)+len(Options(rs, domain.Metadata{}, midnight()).Groups) != 0 {
			t.Errorf("partial episode accepted: %s", title)
		}
	}
	if got := Editions(f.Episodes, 2, []domain.TorrentRelease{torrent("x", "Sky Part 2 [05]")}); len(got) != 1 {
		t.Error("excluded a part of the series")
	}
}

func TestSeasonFiltersBeforeRanking(t *testing.T) {
	f := followOne()
	f.Subject = domain.Subject{ID: 2, Title: "星海 第二季"}
	wrong, right := torrent("bad", "星海 S01E05v2 [720p]"), torrent("good", "星海 S02E05 [1080p]")
	rows := []domain.TorrentRelease{wrong, right}
	if got := Match(&f, rows, midnight()); len(got) != 1 || got[0].Release.Hash != right.Hash || len(f.Unsure) != 0 {
		t.Fatal(got, f.Unsure)
	}
	if got := Options(rows, domain.Metadata{Subject: f.Subject}, midnight()); len(got.Groups) != 1 || !slices.Equal(got.Groups[0].Resolutions, []string{"1080p"}) {
		t.Fatal(got)
	}
	f.Episodes[0].Sort = 17
	if got := Match(&f, []domain.TorrentRelease{torrent("other", "星海 S02E05 (18)")}, midnight()); len(got) != 0 {
		t.Fatal("contradictory continuing number", got)
	}
}
