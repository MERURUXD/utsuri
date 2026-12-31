package numbering

import (
	"testing"

	"utsuri/internal/domain"
)

func list(n int, sort float64) (out []domain.SubjectEpisode) {
	for i := range n {
		out = append(out, domain.SubjectEpisode{ID: i + 1, Kind: domain.EpisodeRegular, Number: float64(i + 1), Sort: sort + float64(i)})
	}
	return out
}

func link(season, id, n int, sort float64, date string) domain.SeasonSubject {
	return domain.SeasonSubject{Season: season, Subject: domain.Subject{ID: id, Episodes: n, AirDate: date}, Episodes: list(n, sort)}
}

func series(first int, more ...domain.SeasonSubject) domain.Metadata {
	return domain.Metadata{Season: 1, Subject: domain.Subject{ID: 1, Episodes: first, AirDate: "2020-01-01"}, Episodes: list(first, 1), More: more}
}

func episode(id domain.EpisodeID, season int, n float64) domain.EpisodeView {
	v := domain.EpisodeView{Episode: domain.Episode{ID: id, Kind: domain.EpisodeRegular, Number: &n}}
	if season > 0 {
		v.Season = &domain.Season{Number: &season}
	}
	return v
}

func TestFind(t *testing.T) {
	continuing := series(28, link(2, 2, 10, 29, "2021-01-01"))
	restarting := series(28, link(2, 2, 10, 1, "2021-01-01"))
	split := series(12, link(2, 3, 12, 13, "2022-07-01"), link(2, 2, 12, 1, "2022-01-01"), link(3, 4, 6, 1, "2023-01-01"))
	unsure := series(12, link(2, 2, 10, 1, ""))
	unsure.Episodes = unsure.Episodes[:5]
	apart := series(12, link(3, 3, 10, 1, ""))
	short := series(12, link(2, 2, 24, 13, ""))
	// A second part of the first season that has no link leaves a gap in Sort.
	parted := series(12, link(2, 2, 12, 26, ""))
	numberedOn := series(12, link(2, 2, 12, 13, ""))
	for i := range numberedOn.More[0].Episodes {
		numberedOn.More[0].Episodes[i].Number = 0 // only Sort is filled in
	}
	for _, tc := range []struct {
		name             string
		m                domain.Metadata
		season           int
		number, absolute float64
		subject          int // 0 for none
		want             float64
		doubt            bool
	}{
		{"local", continuing, 2, 1, 0, 2, 1, false},
		{"continuing in its season", continuing, 2, 29, 0, 2, 1, false},
		{"continuing without season", continuing, 0, 30, 0, 2, 2, false},
		{"first season without season", continuing, 0, 28, 0, 1, 28, false},
		{"counted", restarting, 0, 29, 0, 2, 1, false},
		{"counted in its season", restarting, 2, 38, 0, 2, 10, false},
		{"beyond", restarting, 0, 39, 0, 0, 0, false},
		{"not of this season", continuing, 1, 29, 0, 0, 0, false},
		{"first part", split, 2, 12, 0, 2, 12, false},
		{"second part", split, 2, 13, 0, 3, 1, true}, // or the first after twelve,
		{"after the parts", split, 0, 37, 0, 4, 1, false},
		{"second part from the first", split, 0, 25, 0, 3, 1, false},
		{"unsure count", unsure, 0, 13, 0, 0, 0, false},
		{"unsure count, local", unsure, 2, 3, 0, 2, 3, false},
		{"gap", apart, 0, 13, 0, 0, 0, false},
		{"either", short, 2, 13, 0, 2, 13, true},
		{"either, told apart", short, 2, 13, 25, 2, 13, false},
		{"contradiction", short, 2, 13, 14, 0, 0, false},
		{"only absolute", continuing, 0, 0, 29, 2, 1, false},
		{"season without subject", continuing, 3, 1, 0, 0, 0, false},
		{"season without subject, absolute", continuing, 3, 1, 29, 2, 1, false},
		{"unlinked part", parted, 0, 13, 0, 0, 0, false},
		{"after an unlinked part", parted, 0, 26, 0, 2, 1, false},
		{"list numbered on", numberedOn, 2, 1, 0, 2, 13, false},
		{"list numbered on, alike", numberedOn, 0, 14, 0, 2, 14, false},
	} {
		p, ok := New(tc.m, nil).Find(tc.season, tc.number, tc.absolute)
		if ok != (tc.subject != 0) || p.Subject != tc.subject || p.Number != tc.want || p.Doubt != tc.doubt {
			t.Errorf("%s: %+v %v", tc.name, p, ok)
		}
	}
}

func TestEpisodes(t *testing.T) {
	m := series(12, link(2, 2, 13, 13, ""))
	// "13" is the first of the second season here: 14 and later cannot be local.
	eps := []domain.EpisodeView{episode(1, 2, 13), episode(2, 2, 14), episode(3, 2, 25)}
	got := New(m, eps).Episodes(eps)
	for id, want := range map[domain.EpisodeID]float64{1: 1, 2: 2, 3: 13} {
		if p := got[id]; p.Subject != 2 || p.Number != want || p.Doubt {
			t.Errorf("episode %d: %+v", id, p)
		}
	}
	// Two groups, two ways to number: both files are that episode.
	eps = []domain.EpisodeView{episode(1, 2, 2), episode(2, 0, 14), episode(3, 0, 3), episode(4, 1, 3)}
	got = New(m, eps).Episodes(eps)
	if len(got) != 2 || got[1].Number != 2 || got[2].Number != 2 {
		t.Error(got)
	}
	eps[0].Episode.Kind = domain.EpisodeSpecial
	if _, ok := New(m, eps).Episodes(eps)[1]; ok {
		t.Error("placed a special")
	}
}

func TestSeason(t *testing.T) {
	one, two, none := episode(1, 1, 1), episode(2, 2, 1), episode(3, 0, 1)
	named := domain.Metadata{Subject: domain.Subject{ID: 2, Title: "Sky 第二季"}}
	plain := domain.Metadata{Subject: domain.Subject{ID: 2, Title: "Sky"}}
	recorded := domain.Metadata{Season: 2, Subject: plain.Subject}
	covered := domain.Metadata{Season: 1, Subject: plain.Subject, More: []domain.SeasonSubject{link(2, 3, 1, 1, "")}}
	for i, tc := range []struct {
		m    domain.Metadata
		eps  []domain.EpisodeView
		want int
	}{
		{named, []domain.EpisodeView{one, two}, 2},
		{named, []domain.EpisodeView{none}, 1},
		{plain, []domain.EpisodeView{one, two}, 1},
		{plain, []domain.EpisodeView{two}, 2},
		{recorded, []domain.EpisodeView{one, two}, 2},
		{recorded, []domain.EpisodeView{one}, 1}, // moved by hand
		{recorded, nil, 2},
		{covered, []domain.EpisodeView{two}, 1},
	} {
		if got := Season(tc.m, tc.eps); got != tc.want {
			t.Errorf("%d: %d", i, got)
		}
	}
}

func TestMissing(t *testing.T) {
	m := series(12)
	none := domain.SeasonSubject{Season: 2}
	for i, tc := range []struct {
		m    domain.Metadata
		eps  []domain.EpisodeView
		want int
	}{
		{m, []domain.EpisodeView{episode(1, 1, 1), episode(2, 3, 1), episode(3, 2, 1)}, 2},
		{m, []domain.EpisodeView{episode(1, 0, 12)}, 0},
		{m, []domain.EpisodeView{episode(1, 0, 13)}, 2},
		{series(12, none), []domain.EpisodeView{episode(1, 0, 13), episode(2, 2, 1)}, 0},
		{series(12, link(2, 2, 12, 1, "")), []domain.EpisodeView{episode(1, 0, 24)}, 0},
		{series(12, link(2, 2, 12, 1, "")), []domain.EpisodeView{episode(1, 0, 25)}, 3},
		{domain.Metadata{}, []domain.EpisodeView{episode(1, 0, 30)}, 0},
		{domain.Metadata{}, []domain.EpisodeView{episode(1, 1, 1), episode(2, 2, 1)}, 2},
	} {
		if got := Missing(tc.m, tc.eps); got != tc.want {
			t.Errorf("%d: %d", i, got)
		}
	}
}

func TestTrimSeason(t *testing.T) {
	for name, want := range map[string]string{"海边 第二季": "海边", "Sky II": "Sky", "海边 Ⅱ": "海边", "Sky": "Sky", "第二季": "第二季", "Sky S02": "Sky"} {
		if got := TrimSeason(name); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// Names as they are on Bangumi.
func TestSplitPart(t *testing.T) {
	for _, v := range []struct {
		name, rest string
		part       int
	}{
		{"Sky Part-I", "Sky", 1}, {"Sky 前半クール", "Sky", 1}, {"Sky 上半部分", "Sky", 1},
		{"间谍过家家 第2部分", "间谍过家家", 2}, {"SPY×FAMILY 第2クール", "SPY×FAMILY", 2},
		{"Re：从零开始的异世界生活 第二季 后半部分", "Re：从零开始的异世界生活 第二季", 2},
		{"Re:ゼロから始める異世界生活 2nd season 後半クール", "Re:ゼロから始める異世界生活 2nd season", 2},
		{"進撃の巨人 Season 3 Part.2", "進撃の巨人 Season 3", 2}, {"进击的巨人 最终季", "进击的巨人 最终季", 0},
		{"転生したらスライムだった件 第4期 第3・4クール", "転生したらスライムだった件 第4期 第3・4クール", 0},
		{"ジョジョの奇妙な冒険 第2部", "ジョジョの奇妙な冒険 第2部", 0}, {"Counterpart 2", "Counterpart 2", 0},
	} {
		want, _ := SplitPart(v.rest)
		if key, n := SplitPart(v.name); key != want || n != v.part {
			t.Errorf("%s: %q %d", v.name, key, n)
		}
	}
}

func TestExplicitNumbersAndEvidence(t *testing.T) {
	m := series(2, link(2, 2, 4, 3, ""))
	local, overlap, last := episode(1, 2, 3), episode(2, 2, 4), episode(3, 2, 6)
	local.Episode.Absolute = new(5.0)
	places := New(m, []domain.EpisodeView{local, overlap, last})
	if p, ok := places.FindEpisode(local); !ok || p.Doubt || p.Number != 3 {
		t.Fatalf("explicit local and absolute: %+v %t", p, ok)
	}
	if p, ok := places.FindEpisode(overlap); !ok || !p.Doubt || p.Number != 4 {
		t.Fatalf("counterexample to continuous numbering: %+v %t", p, ok)
	}
	if _, ok := places.Find(2, 99, 3); ok {
		t.Fatal("contradictory number ignored")
	}
	last.Episode.Absolute = new(7.0)
	if p, ok := New(m, []domain.EpisodeView{overlap, last}).FindEpisode(overlap); !ok || !p.Doubt {
		t.Fatalf("contradiction used to settle another episode: %+v", p)
	}
}

func TestUncertainOffsets(t *testing.T) {
	for _, tc := range []struct {
		name  string
		first []domain.SubjectEpisode
	}{
		{"hole", []domain.SubjectEpisode{{Kind: domain.EpisodeRegular, Number: 1}, {Kind: domain.EpisodeRegular, Number: 3}}},
		{"duplicate", []domain.SubjectEpisode{list(1, 1)[0], list(1, 1)[0]}},
	} {
		m := series(2, link(2, 2, 2, 1, ""))
		m.Episodes = tc.first
		if got := New(m, nil).Whole(2, 1); got != 0 {
			t.Errorf("%s: inferred %g", tc.name, got)
		}
	}
	m := series(2, link(2, 2, 2, 7, ""), link(3, 3, 2, 1, ""))
	if p, ok := New(m, nil).Find(0, 5, 0); ok {
		t.Fatalf("counted across a gap in Sort: %+v", p)
	}
}

func TestSplitOrderAndExtras(t *testing.T) {
	m := series(2, link(1, 2, 2, 1, ""))
	m.More[0].Episodes[0].Sort, m.More[0].Episodes[1].Sort = 0, 0
	if p, ok := New(m, nil).Find(1, 3, 0); ok {
		t.Fatalf("missing sort was treated as latest: %+v", p)
	}
	m.More[0].Subject.AirDate = "2021-01-01"
	m.Episodes = append(m.Episodes, domain.SubjectEpisode{ID: 100, Kind: domain.EpisodeSpecial, Sort: 3, Number: 3})
	if p, ok := New(m, nil).Find(1, 3, 0); !ok || p.Subject != 2 || p.Number != 1 {
		t.Fatalf("split with special: %+v", p)
	}
	extra := episode(1, 3, 1)
	extra.Episode.Kind = domain.EpisodeOVA
	if got := LocalSeason([]domain.EpisodeView{extra}); got != 1 {
		t.Fatalf("extra determined the main season: %d", got)
	}
}

func TestManualSeasonStaysPut(t *testing.T) {
	m := series(2)
	m.Origin = domain.OriginManual
	eps := []domain.EpisodeView{episode(1, 2, 1)}
	if s := Season(m, eps); s != 1 || Missing(m, eps) != 2 {
		t.Fatalf("moved manual subject to %d", s)
	}
	m.Origin = domain.OriginAuto
	m.More = []domain.SeasonSubject{{Season: 2, Origin: domain.OriginManual}}
	if s := Season(m, eps); s != 1 {
		t.Fatalf("moved subject onto a refused season: %d", s)
	}
}

func TestPartialSortOnlyList(t *testing.T) {
	m := series(12, link(2, 2, 24, 13, ""))
	m.More[0].Episodes = m.More[0].Episodes[:2]
	for i := range m.More[0].Episodes {
		m.More[0].Episodes[i].Number = 0
	}
	places := New(m, nil)
	if got := places.Whole(2, 13); got != 13 {
		t.Fatalf("explicit Sort counted twice: %g", got)
	}
	if p, ok := places.Find(0, 13, 0); !ok || p.Subject != 2 || p.Episode.ID != 1 {
		t.Fatalf("lost explicit continuous number: %+v", p)
	}
	if got := places.SeasonNumber(2, 1); got != 0 {
		t.Fatalf("guessed an offset from a partial list: %g", got)
	}
}

func TestPartIsNotASeason(t *testing.T) {
	if _, n := SplitSeason("Sky Part II"); n != 0 {
		t.Fatalf("read a part as season %d", n)
	}
	for _, name := range []string{"Sky 第二季 前半部分", "Sky Season 2 Part I"} {
		key, season := SplitSeason(name)
		if season != 2 || key != "sky" || TrimSeason(name) != "Sky" {
			t.Errorf("%s: %s, %d, %s", name, key, season, TrimSeason(name))
		}
	}
}
