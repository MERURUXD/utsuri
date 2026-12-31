package desktop

import (
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/settings"
)

func collectedTitle(id int, kind domain.CollectionType) app.Title {
	name := fmt.Sprintf("星海 %d", id)
	sub := domain.Subject{ID: id, Title: name, CoverURL: fmt.Sprintf("https://lain.bgm.tv/c/%d", id)}
	return app.Title{Card: domain.SeriesCard{Series: domain.Series{Title: name}}, Collections: []domain.Collection{{Subject: sub, Type: kind}}, Stage: domain.FilterUnwatched}
}

func TestCollectionWall(t *testing.T) {
	r := metadataRig(t, func(req *http.Request) (int, string) {
		t.Errorf("unexpected network request %s", req.URL.Path)
		return 404, ""
	})
	r.press("追番")
	r.rest()
	r.desk.jobs.Wait()
	r.rest()
	list := &collected{titles: []app.Title{collectedTitle(7, domain.Wish), collectedTitle(8, domain.OnHold), collectedTitle(9, domain.Dropped)}}
	shelf := *r.desk.shelf.Peek()
	shelf.titles = list.titles
	r.desk.shelf.Set(&shelf)
	r.desk.collection.Set(list)
	r.rest()
	if !r.shows("全部 1") || !r.shows("星海 7，想看") || r.shows("星海 8，搁置") {
		t.Fatal(r.Texts())
	}
	r.press("海报大小、排序、媒体库文件夹")
	r.rest()
	r.press("显示搁置和抛弃")
	r.rest()
	if !r.shows("全部 3") || !r.shows("星海 8，搁置") || !r.shows("星海 9，抛弃") {
		t.Fatal(r.Texts())
	}
	r.Key(0, ui.KeyEscape)
	r.rest()
	r.press("星海 7，想看")
	r.see("在 Bangumi 查看")
	r.desk.jobs.Wait()
	r.rest()
	if at := r.desk.at.Peek(); at.series != listed(7) || at.entry.Weekday != noWeekday || !r.HasText("星海 7") {
		t.Fatal(at)
	}
	if len(r.Untracked()) != 0 || len(r.StaticEffects()) != 0 {
		t.Fatal(r.Untracked(), r.StaticEffects())
	}
}

func TestCollectionWallRequestsOnlyNearbyCovers(t *testing.T) {
	var calls atomic.Int32
	r := metadataRig(t, func(*http.Request) (int, string) { calls.Add(1); return 404, "" })
	r.press("追番")
	r.rest()
	r.desk.jobs.Wait()
	r.rest()
	r.desk.set(func(v *settings.Settings) { v.Schedule = true })
	list := &collected{}
	for id := 1; id <= 300; id++ {
		list.titles = append(list.titles, collectedTitle(id, domain.Wish))
	}
	r.desk.collection.Set(list)
	r.rest()
	r.desk.jobs.Wait()
	r.rest()
	if n := calls.Load(); n == 0 || n >= 150 {
		t.Fatalf("%d requests for the first screen", n)
	}
	if r.desk.covers[list.titles[299].Subject().CoverURL] != nil {
		t.Fatal("last cover requested at the top")
	}
	r.desk.scroll("library").ScrollTo(0, 1e6)
	r.rest()
	r.until("last cover", func() bool { return r.desk.covers[list.titles[299].Subject().CoverURL] != nil })
}

func TestCollectionHiddenOnHome(t *testing.T) {
	a, b := collectedTitle(1, domain.OnHold), collectedTitle(2, domain.Doing)
	a.Card.Series.ID, b.Card.Series.ID = 7, 8
	b.Collections = append(b.Collections, a.Collections...)
	v := shelf{titles: []app.Title{a, b}, added: []domain.SeriesCard{a.Card, b.Card}, next: []domain.ContinueItem{{Series: &a.Card.Series}, {Series: &b.Card.Series}}}
	v.hideInactive()
	if !v.hidden[7] || v.hidden[8] || len(v.added) != 1 || v.added[0].Series.ID != 8 || len(v.next) != 1 || v.next[0].Series.ID != 8 {
		t.Fatal("wrong season hidden")
	}
	if got := (&collected{titles: v.titles, text: "星海"}).in(domain.FilterAll, false); len(got) != 2 {
		t.Fatal("search did not recover hidden title")
	}
}
