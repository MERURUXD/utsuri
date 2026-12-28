package follow

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"utsuri/internal/domain"
)

func midnight() time.Time { return time.Date(2026, 4, 1, 15, 0, 0, 0, time.UTC) } // April 2 in Japan
func waiting(n float64) domain.FollowEpisode {
	return domain.FollowEpisode{Number: n, State: domain.FollowWaiting}
}
func followOne() domain.Follow {
	return domain.Follow{Rule: domain.FollowRule{Group: "A"}, Auto: true, CreatedAt: midnight(), Episodes: []domain.FollowEpisode{waiting(5)}}
}
func torrent(hash, title string) domain.TorrentRelease {
	return domain.TorrentRelease{Group: "A", Title: title, Published: midnight(), Hash: hash}
}

func TestPublishedTitles(t *testing.T) {
	for _, tc := range []struct {
		title, res, lang string
		version          int
	}{
		{"【喵萌奶茶屋】★04月新番★[星海 / Hoshiumi][05v2][1080p][简日双语][招募翻译]", "1080p", "zh-Hans", 2},
		{"[桜都字幕组] 星海 / Hoshiumi [05][1080p][繁日雙語][HEVC-10bit AAC].mkv", "1080p", "zh-Hant", 0},
		{"[LoliHouse] 星海 / Hoshiumi - 05 [WebRip 2160p HEVC-10bit AAC][简繁内封]", "2160p", "zh-Hans", 0},
		{"【北宇治字幕组】 星海 第05话 [WebRip][1080P][简日双语].mp4", "1080p", "zh-Hans", 0},
		{"[ANi] Hoshiumi 星海 - 05 [1080P][Baha][WEB-DL][AAC AVC][CHT][MP4]", "1080p", "zh-Hant", 0},
		{"[SweetSub] 星海 - S02E05 [WebRip][1080P][AVC 8bit][CHS].mp4", "1080p", "zh-Hans", 0},
		{"[Lilith-Raws] 星海 / Hoshiumi - 28 [Baha][WebDL 1080p AVC AAC][CHT].mp4", "1080p", "zh-Hant", 0},
		{"【豌豆字幕组】[星海][05][GB][1920x1080][MP4]", "1080p", "zh-Hans", 0},
		{"[动漫国字幕组][4月新番][星海][05][BIG5][1080P][HEVC_AAC].mkv", "1080p", "zh-Hant", 0},
		{"[A] Hoshiumi S02 - 05 [简繁内封][2160p]", "2160p", "zh-Hant", 0},
		{"[A] 星海 [05 END][1080p][CHS]", "1080p", "zh-Hans", 0},
		{"[A] 星海 第05話v2 [1080p][CHT]", "1080p", "zh-Hant", 2},
	} {
		t.Run(tc.title, func(t *testing.T) {
			f := followOne()
			f.Episodes[0].Sort = 28
			f.Rule.Resolution, f.Rule.Language = tc.res, tc.lang
			got := Match(&f, []domain.TorrentRelease{torrent("x", tc.title)}, midnight())
			if len(got) != 1 || got[0].Episode != 5 || got[0].Version != tc.version {
				t.Fatalf("got %+v, title read as %+v", got, readTitle(tc.title))
			}
		})
	}
}

func TestExcluded(t *testing.T) {
	for _, s := range []string{"[01-05]", "第01话至第05话", "[05+06]", "[05&06]", "[05][06]", "[01~1000]", "S02E05E06", "第05话 合集", "[Batch] [05]", "OVA05", "OAD 05", "剧场版 [05]", "Movie 05", "SP05", "NCOP 05", "特典 [05]", "总集篇 [05]", "[全集]", "[05-06 END]", "[05] + [06]"} {
		f := followOne()
		r := []domain.TorrentRelease{torrent("x", "[A] 星海 "+s+" [1080p]")}
		if got := Match(&f, r, midnight()); len(got)+len(f.Unsure)+len(f.Episodes[0].Candidates)+len(Options(r, domain.Metadata{}, midnight()).Groups) != 0 {
			t.Errorf("%s not excluded", s)
		}
	}
}

func TestNumberOrSort(t *testing.T) {
	for _, tc := range []struct {
		title string
		when  time.Duration
		want  float64
	}{
		{"[05]", 0, 1}, {"[05]", 36 * time.Hour, 0}, {"[05]", 36*time.Hour - time.Second, 1}, {"[05]", 3 * day, 0},
		{"S02E05", 3 * day, 5}, {"第二季 第05话", 3 * day, 5}, {"S02E05", 0, 0}, {"第二季 [09]", 3 * day, 5}, {"第二季 [05]", 0, 1}, {"S02E09", 3 * day, 0}, {"[09]", 3 * day, 5}, {"[15]", 3 * day, 0}, {"[05.5]", 3 * day, 0}, {"[12.5]", 3 * day, 0}, {"未知", 3 * day, 0},
	} {
		f := followOne()
		f.Episodes = []domain.FollowEpisode{waiting(1), waiting(5), waiting(12)}
		f.Episodes[0].Sort = 5
		f.Episodes[1].Sort = 9
		f.Episodes[1].AirDate = "2026-04-05"
		r := torrent("x", "星海 "+tc.title)
		r.Published = r.Published.Add(tc.when)
		got := Match(&f, []domain.TorrentRelease{r}, r.Published)
		if tc.want == 0 {
			if len(got) != 0 || len(f.Unsure) != 1 {
				t.Errorf("%s at %v: picks %v unsure %v", tc.title, tc.when, got, f.Unsure)
			}
		} else if len(got) != 1 || got[0].Episode != tc.want {
			t.Errorf("%s at %v: got %v want %v", tc.title, tc.when, got, tc.want)
		}
	}
}

func TestRules(t *testing.T) {
	for _, tc := range []struct {
		group, tags string
		pick, offer bool
	}{
		{"ａ　＆ B", "[1080p][CHS]", true, false}, {"A", "[1080p][CHS]", false, false}, {"AB", "[1080p][CHS]", false, false},
		{"A&B", "[720p][CHS]", false, false}, {"A&B", "[1080p][CHT]", false, false}, {"A&B", "[1080p][简繁内封]", true, false},
		{"A&B", "[1080p]", false, true}, {"A&B", "[CHS]", false, true}, {"A&B", "", false, true}, {"A&B", "[1080p][中文字幕]", false, true},
	} {
		f := followOne()
		f.Rule = domain.FollowRule{Group: "A&B", Resolution: "1080p", Language: "zh-Hans"}
		r := torrent("hash", "[A] 星海 [05]"+tc.tags)
		r.Group = tc.group
		got := Match(&f, []domain.TorrentRelease{r}, midnight())
		e := f.Episodes[0]
		if (len(got) == 1) != tc.pick || (e.State == domain.FollowOffered) != tc.offer || (len(e.Candidates) == 1) != tc.offer || len(f.Unsure) != 0 {
			t.Errorf("%+v: %v %+v", tc, got, e)
		}
	}
}

func TestChoices(t *testing.T) {
	f := followOne()
	f.Rule.Language = "zh-Hans"
	f.Auto = false
	rs := []domain.TorrentRelease{torrent("z", "星海 [05v9]"), torrent("d", "星海 [05][GB]"), torrent("c", "星海 [05v2][GB]"), torrent("b", "星海 [05v2][GB]"), torrent("a", "星海 [05v2][GB]")}
	rs[2].Published = midnight().Add(-time.Hour)
	rs = append(rs, rs[4])
	before := f.Episodes
	if p := Match(&f, rs, midnight()); len(p) != 0 || f.Episodes[0].State != domain.FollowOffered {
		t.Fatal(p, f.Episodes)
	}
	if before[0].State != domain.FollowWaiting {
		t.Fatal("modified input")
	}
	for i, h := range []string{"a", "b", "c", "d", "z"} {
		cs := f.Episodes[0].Candidates
		if len(cs) != 5 || cs[i].Hash != h {
			t.Fatal(cs)
		}
	}
	rs[4].Title = "changed"
	if f.Episodes[0].Candidates[0].Title == "changed" {
		t.Fatal("aliases input")
	}
	slices.Reverse(rs)
	f.Auto = true
	if p := Match(&f, rs, midnight()); len(p) != 1 || p[0].Release.Hash != "a" || p[0].Version != 2 || f.Episodes[0].State != domain.FollowOffered {
		t.Fatal(p, f.Episodes)
	}
	Match(&f, nil, midnight())
	if f.Episodes[0].State != domain.FollowWaiting || len(f.Episodes[0].Candidates) != 0 {
		t.Fatal(f.Episodes)
	}
}

func TestUnsure(t *testing.T) {
	f := followOne()
	f.Episodes = append(f.Episodes, domain.FollowEpisode{Number: 1, State: domain.FollowTaken, Hash: "taken"})
	rs := []domain.TorrentRelease{torrent("taken", "星海 [99]"), torrent("other", "星海 [99]"), torrent("old", "星海 [99]")}
	rs[1].Group = "B"
	rs[2].Published = f.CreatedAt.Add(-7 * day)
	Match(&f, rs, midnight())
	if len(f.Unsure) != 0 {
		t.Fatal(f.Unsure)
	}
	for i := range 14 {
		r := torrent(fmt.Sprint(i), "星海 [99]")
		r.Published = r.Published.Add(-time.Duration(i) * time.Minute)
		rs = append(rs, r, r)
	}
	slices.Reverse(rs)
	Match(&f, rs, midnight())
	if len(f.Unsure) != 10 {
		t.Fatal(f.Unsure)
	}
	for i, r := range f.Unsure {
		if r.Hash != fmt.Sprint(i) {
			t.Fatal(f.Unsure)
		}
	}
}

func TestTakenAndIgnored(t *testing.T) {
	for _, state := range []domain.FollowState{domain.FollowOwned, domain.FollowSkipped, domain.FollowTaken} {
		f := followOne()
		f.Rule.Language = "zh-Hans"
		f.Episodes[0].State = state
		f.Episodes[0].Version = 2
		f.Episodes[0].Hash = "taken"
		rs := []domain.TorrentRelease{
			torrent("lower", "星海 [05][CHS]"), torrent("equal", "星海 [05v2][CHS]"), torrent("higher", "星海 [05v3][CHS]"), torrent("wrong", "星海 [05v4][CHT]"), torrent("taken", "星海 [05v5][CHS]"),
		}
		got := Match(&f, rs, midnight())
		e := f.Episodes[0]
		if len(got) != 0 || len(f.Unsure) != 0 || e.State != state || e.Hash != "taken" || e.Version != 2 {
			t.Fatal(got, f)
		}
		if state == domain.FollowTaken {
			if len(e.Candidates) != 1 || e.Candidates[0].Hash != "higher" {
				t.Fatal(e)
			}
		} else if len(e.Candidates) != 0 {
			t.Fatal(e)
		}
	}
}

func TestShortTitles(t *testing.T) {
	for _, s := range []string{"[05v2]", "第05话", "S02E05", "星海 [05][简][1080p]", "[A] 星海 [05][简日双语][1080p][MP4]"} {
		f := followOne()
		if s == "星海 [05][简][1080p]" {
			f.Rule.Language = "zh-Hans"
		}
		if got := Match(&f, []domain.TorrentRelease{torrent("x", s)}, midnight()); len(got) != 1 {
			t.Errorf("%s: %+v", s, readTitle(s))
		}
	}
}

func TestUncertaintyNeverBreaksATie(t *testing.T) {
	f := followOne()
	f.Episodes = append(f.Episodes, domain.FollowEpisode{Number: 1, Sort: 5, State: domain.FollowOwned})
	if got := Match(&f, []domain.TorrentRelease{torrent("x", "星海 [05]")}, midnight()); len(got) != 0 || len(f.Unsure) != 1 {
		t.Fatal(got, f)
	}

	f = followOne()
	f.Rule.Resolution = "1080p"
	rs := []domain.TorrentRelease{torrent("x", "星海 [05v2] [720p][1080p]")}
	if got := Match(&f, rs, midnight()); len(got) != 0 || len(f.Episodes[0].Candidates) != 1 {
		t.Fatal(got, f)
	}
	rs = append(rs, torrent("y", "星海 [05] [1080p]"))
	if got := Match(&f, rs, midnight()); len(got) != 1 || got[0].Release.Hash != "y" || f.Episodes[0].State != domain.FollowOffered || len(f.Episodes[0].Candidates) == 0 {
		t.Fatal(got, f)
	}
}
