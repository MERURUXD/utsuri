package app

import (
	"net/http"
	"slices"
	"testing"

	"utsuri/internal/danmaku"
	"utsuri/internal/domain"
	"utsuri/internal/numbering"
)

func TestDanmakuFollowsSubjectAliasAndNumber(t *testing.T) {
	ctx := t.Context()
	a, _ := seasonApp(t)
	id := addShow(t, a, "星海", [2]int{1, 1}, [2]int{2, 29}, [2]int{2, 30})
	m := domain.Metadata{
		SeriesID: id, Origin: domain.OriginManual, Season: 2,
		Subject: domain.Subject{ID: 2, Title: "星海 第二季", Aliases: []string{"Star Sea II", "星海"}, Episodes: 2},
		Episodes: []domain.SubjectEpisode{
			{ID: 201, Kind: domain.EpisodeRegular, Number: 1, Sort: 29},
			{ID: 202, Kind: domain.EpisodeRegular, Number: 2, Sort: 30},
		},
		More: []domain.SeasonSubject{{Season: 1, Subject: domain.Subject{ID: 1, Title: "星海", Episodes: 28}, Origin: domain.OriginManual}},
	}
	_, err := a.SaveMetadata(ctx, m, "", nil)
	followOK(t, err)
	eps, err := a.Episodes(ctx, id)
	followOK(t, err)
	prior, first, second := eps[0].Assets[0], eps[1].Assets[0], eps[2].Assets[0]
	followOK(t, a.LinkDanmaku(ctx, first.Path, DanmakuEpisode{ID: 8, Anime: "星海 第二季", Title: "第1话"}))
	var body string
	var asked []string
	client := &danmaku.Client{HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) string {
		if r.URL.Query().Get("anime") != "星海 第二季" {
			t.Fatalf("searched unrelated title %s", r.URL)
		}
		asked = append(asked, r.URL.Query().Get("episode"))
		return body
	})}}
	if _, ok, err := a.followDanmaku(ctx, prior.Asset.ID, client); err != nil || ok || len(asked) != 0 {
		t.Fatalf("first season followed the second: %v %v %v", ok, err, asked)
	}
	for _, tc := range []struct {
		reply string
		want  bool
	}{
		{`[{"animeTitle":"Star Sea II","episodes":[{"episodeId":9,"episodeTitle":"第30话"}]}]`, true},
		{`[{"animeTitle":"星海","episodes":[{"episodeId":9,"episodeTitle":"第2话"}]}]`, false},
		{`[{"animeTitle":"Star Sea II","episodes":[{"episodeId":9,"episodeTitle":"第2话"}]},{"animeTitle":"星海 第二季","episodes":[{"episodeId":10,"episodeTitle":"第2话"}]}]`, false},
		{`[{"animeTitle":"星海 第二季","episodes":[{"episodeId":9,"episodeTitle":"第2话"},{"episodeId":10,"episodeTitle":"第30话"}]}]`, false},
	} {
		asked = nil
		body = `{"animes":` + tc.reply + `}`
		e, ok, err := a.followDanmaku(ctx, second.Asset.ID, client)
		followOK(t, err)
		if ok && !slices.Equal(asked, []string{"2", "30"}) {
			t.Fatalf("linked before checking both numbers: %v", asked)
		}
		if ok != tc.want || ok && e.ID != 9 {
			t.Fatalf("followed %v %v for %s", e, ok, body)
		}
	}
	for _, tc := range []struct {
		name, whole string
		want        bool
	}{
		{"same ID", `{"animes":[{"animeTitle":"Star Sea II","episodes":[{"episodeId":9,"episodeTitle":"第30话"}]}]}`, true},
		{"conflicting IDs", `{"animes":[{"animeTitle":"Star Sea II","episodes":[{"episodeId":10,"episodeTitle":"第30话"}]}]}`, false},
		{"incomplete search", `{`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &danmaku.Client{HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) string {
				switch r.URL.Query().Get("episode") {
				case "2":
					return `{"animes":[{"animeTitle":"星海 第二季","episodes":[{"episodeId":9,"episodeTitle":"第2话"}]}]}`
				case "30":
					return tc.whole
				default:
					t.Fatalf("unexpected search %s", r.URL)
					return ""
				}
			})}}
			e, ok, err := a.followDanmaku(ctx, second.Asset.ID, client)
			followOK(t, err)
			if ok != tc.want || ok && e.ID != 9 {
				t.Fatalf("followed %v %v", e, ok)
			}
		})
	}
	target, ok, err := a.danmakuTarget(ctx, second.Asset.ID)
	followOK(t, err)
	if !ok || !target.placed || !slices.Equal(target.place.Numbers(), []float64{2, 30}) {
		t.Fatal(target.place)
	}
	for _, numbers := range [][]float64{{2}, {30}, {2, 30}} {
		var list []danmaku.SeasonEpisode
		for _, n := range numbers {
			list = append(list, danmaku.SeasonEpisode{Number: n})
		}
		if got := target.among(list); len(got) != len(numbers) {
			t.Fatalf("lost possible numbering: %v -> %v", numbers, got)
		}
	}
	a.d.Bilibili = &danmaku.Bilibili{Table: "11\t0\tStar Sea II\n"}
	works, sure, err := a.bilibiliWorks(ctx, target)
	followOK(t, err)
	if sure || len(works) != 1 || works[0].Media != 11 {
		t.Fatalf("alias should be a candidate only: %v %v", works, sure)
	}
}

func TestBilibiliSeriesAliasOnlySuggests(t *testing.T) {
	ctx := t.Context()
	a, _ := seasonApp(t)
	id := addShow(t, a, "旧名", [2]int{0, 1})
	followOK(t, a.RenameSeries(ctx, id, "新名"))
	eps, err := a.Episodes(ctx, id)
	followOK(t, err)
	target, ok, err := a.danmakuTarget(ctx, eps[0].Assets[0].Asset.ID)
	followOK(t, err)
	if !ok {
		t.Fatal("no target")
	}
	a.d.Bilibili = &danmaku.Bilibili{Table: "10\t0\t旧名\n"}
	works, sure, err := a.bilibiliWorks(ctx, target)
	followOK(t, err)
	if sure || len(works) != 1 || works[0].Media != 10 {
		t.Fatalf("alias should be a candidate only: %v %v", works, sure)
	}
}

func TestDanmakuDoesNotFollowDoubtfulNumber(t *testing.T) {
	known := domain.Metadata{Season: 2, Subject: domain.Subject{ID: 2, Episodes: 2},
		Episodes: []domain.SubjectEpisode{
			{ID: 201, Kind: domain.EpisodeRegular, Number: 1, Sort: 2},
			{ID: 202, Kind: domain.EpisodeRegular, Number: 2, Sort: 3},
		},
	}
	first, second := numbered(1, 2, 1), numbered(2, 2, 2)
	places := numbering.New(known, []domain.EpisodeView{first, second})
	if p, ok := places.FindEpisode(second); !ok || !p.Doubt {
		t.Fatalf("expected ambiguous numbering: %+v", p)
	}
	if sameDanmakuWork(places, second, first, false) || sameDanmakuWork(places, first, second, false) {
		t.Fatal("a doubtful number established a work")
	}
}
