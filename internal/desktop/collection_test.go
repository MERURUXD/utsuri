package desktop

import (
	"fmt"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/schedule"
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
	drainDownloads(r)
	// Refresh the mounted wall from the same store as its search results.
	for i, kind := range []domain.CollectionType{domain.Wish, domain.OnHold, domain.Dropped} {
		sub := collectedTitle(7+i, kind).Subject()
		if err := r.desk.App.SetCollection(t.Context(), sub, kind); err != nil {
			t.Fatal(err)
		}
	}
	r.desk.reload()
	drainDownloads(r)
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
	r.desk.requests.Wait()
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
	r.desk.requests.Wait()
	r.rest()
	r.desk.set(func(v *settings.Settings) { v.Schedule = true })
	list := &collected{}
	for id := 1; id <= 300; id++ {
		list.titles = append(list.titles, collectedTitle(id, domain.Wish))
	}
	r.desk.collection.Set(list)
	r.rest()
	r.desk.requests.Wait()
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

func TestCollectionExploreAndListedDetail(t *testing.T) {
	r := newExploreRig(t, func(searched) (int, []searchHit, int) { return 0, nil, 200 })
	var week schedule.Week
	week.Days[time.Monday] = []schedule.Entry{{ID: 82, Title: "蓝色山谷", Cover: "https://lain.bgm.tv/test.jpg", AirDate: time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)}}
	r.open(week)
	r.wait("蓝色山谷")
	if err := r.RightClick("蓝色山谷"); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"想看", "在看", "看过", "搁置", "抛弃"} {
		if !slices.Contains(r.Menu(), label) {
			t.Fatal(r.Menu())
		}
	}
	if err := r.ChooseMenuItem("想看"); err != nil {
		t.Fatal(err)
	}
	r.until("wish saved", func() bool { return r.desk.collectedAs(82) == domain.Wish })
	if got := r.desk.shelf.Peek().titles[0].Subject(); got.ID != 82 || got.AirDate != "2025-01-02" || got.CoverURL != week.Days[time.Monday][0].Cover {
		t.Fatal(got)
	}
	r.press("蓝色山谷")
	r.see("在 Bangumi 查看")
	r.see("重试")
	r.rest()
	if r.named("喜欢") {
		t.Fatal("local favorite without a series")
	}
	r.press("更多")
	r.rest()
	r.press("在看")
	r.until("doing saved", func() bool { return r.desk.collectedAs(82) == domain.Doing })
}

func TestListedCollectionUsesDetailsThatArriveWhileMenuIsOpen(t *testing.T) {
	info := make(chan struct{})
	r := metadataRig(t, func(req *http.Request) (int, string) {
		if req.URL.Path == "/v0/subjects/7" {
			select {
			case <-info:
			case <-req.Context().Done():
			}
			return 200, `{"id":7,"name":"風","name_cn":"春风吹过山谷"}`
		}
		return 200, `{"data":[],"total":0}`
	})
	r.desk.set(func(p *settings.Settings) { p.Metadata = true })
	showCalendar(r, schedule.Entry{ID: 7, Title: "春风", Weekday: time.Monday})
	r.press("春风")
	r.see("正在获取剧集…")
	r.rest()
	r.press("更多")
	r.see("想看")
	close(info)
	r.until("updated title", func() bool {
		return r.desk.details[listed(7)].meta.Subject.Title == "春风吹过山谷"
	})
	r.rest()
	r.press("想看")
	r.until("saved", func() bool { return r.desk.collectedAs(7) == domain.Wish })
	if got := r.desk.shelf.Peek().titles[0].Subject(); got.Title != "春风吹过山谷" || got.Original != "風" {
		t.Fatalf("saved the initial listing instead of the loaded subject: %+v", got)
	}
}

func TestCollectionMenuAndLocalFavorite(t *testing.T) {
	r := wallRig(t, []wallShow{{name: "云海", ago: 1}})
	if err := r.RightClick("云海，未看"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.Menu(), "喜欢（仅本机）") {
		t.Fatal(r.Menu())
	}
	if err := r.ChooseMenuItem("收藏状态", "抛弃"); err != nil {
		t.Fatal(err)
	}
	r.until("drop saved", func() bool { return r.desk.collectedAs(100) == domain.Dropped && r.shows("番剧已隐藏") })
	if r.desk.shelf.Peek().cards[0].Series.Favorite {
		t.Fatal("collection changed local favorite")
	}
	r.press("显示搁置和抛弃")
	r.until("hidden title", func() bool { return r.shows("云海，抛弃") })
	if err := r.RightClick("云海，抛弃"); err != nil {
		t.Fatal(err)
	}
	if err := r.ChooseMenuItem("收藏状态", "在看"); err != nil {
		t.Fatal(err)
	}
	r.until("restored", func() bool { return r.desk.collectedAs(100) == domain.Doing })
}

func TestCollectionWorkerRefreshesAfterWatch(t *testing.T) {
	r := wallRig(t, []wallShow{{name: "云海", ago: 1}})
	if err := r.app.SetSyncOptions(t.Context(), domain.SyncOptions{}); err != nil {
		t.Fatal(err)
	}
	r.watch(r.desk.shelf.Peek().cards[0].Series.ID, 1)
	// No manual reload: the worker must post the change to the main window.
	r.until("auto-collection", func() bool { return r.desk.collectedAs(100) == domain.Doing && r.shows("在看 1") })
}
