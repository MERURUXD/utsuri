package desktop

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/schedule"
	"utsuri/internal/settings"
)

const (
	danmakuMappedShow    = `{"success":true,"bangumi":{"animeId":36,"animeTitle":"星海初映","episodes":[{"episodeId":9101,"episodeNumber":"1"}]}}`
	danmakuAlternateShow = `{"success":true,"bangumi":{"animeId":78,"animeTitle":"星海重制","episodes":[{"episodeId":9201,"episodeNumber":"1"}]}}`
	danmakuSearchShows   = `{"animes":[{"animeId":78,"animeTitle":"星海重制","episodes":[{"episodeId":9201},{"episodeId":9202}]},{"animeId":93,"animeTitle":"微光","episodes":[{"episodeId":9301}]}]}`
)

func detailDanmakuRig(t *testing.T, rt http.RoundTripper, online bool) *rig {
	t.Helper()
	r := newOnlineRig(t, rt, online, "星海")
	r.Resize(900, 650)
	r.until("library", func() bool { return r.desk.shelf.Peek() != nil })
	id := r.desk.shelf.Peek().cards[0].Series.ID
	_, err := r.app.SaveMetadata(t.Context(), domain.Metadata{
		SeriesID: id, Origin: domain.OriginManual, Season: 1,
		Subject:  domain.Subject{ID: 57, Title: "星海", Episodes: 3},
		Episodes: []domain.SubjectEpisode{{ID: 571, Number: 1, Sort: 1, Kind: domain.EpisodeRegular}},
	}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.desk.openSeries(id, "")
	r.see("第 3 集")
	drainDownloads(r)
	return r
}

func openSeasonSources(r *rig) {
	r.Helper()
	r.rest()
	r.press("更多")
	r.chooseMenu("弹幕来源…")
	r.see("弹幕来源")
	r.rest()
}

func TestDetailDanmakuPicker(t *testing.T) {
	var bySubject, search, selected atomic.Int32
	r := detailDanmakuRig(t, testRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet {
			t.Errorf("sent file metadata: %s", req.URL)
		}
		switch req.URL.Path {
		case "/api/v2/bangumi/bgmtv/57":
			bySubject.Add(1)
			return fakeResponse(200, danmakuMappedShow), nil
		case "/api/v2/search/episodes":
			if q := req.URL.Query().Get("anime"); q != "星海" {
				t.Errorf("searched %s", q)
			}
			search.Add(1)
			return fakeResponse(200, danmakuSearchShows), nil
		case "/api/v2/bangumi/78":
			selected.Add(1)
			return fakeResponse(200, danmakuAlternateShow), nil
		default:
			t.Errorf("unexpected request %s", req.URL)
			return fakeResponse(404, ""), nil
		}
	}), true)
	if bySubject.Load() != 0 {
		t.Fatal("opening a detail prefetched danmaku")
	}
	openSeasonSources(r)
	r.see("自动匹配 · 星海初映 · #36")
	if search.Load() != 0 || selected.Load() != 0 {
		t.Fatal("picker sent a title without searching")
	}
	r.Key(0, ui.KeyEnter)
	r.see("微光 · #93")
	r.Key(0, ui.KeyDown)
	r.Key(0, ui.KeyEnter)
	r.until("saved source", func() bool { return !r.HasText("弹幕来源") })
	choice, err := r.app.DanmakuSeason(t.Context(), 57)
	if err != nil || choice.WorkID != 78 || choice.Title != "星海重制" || selected.Load() != 1 || search.Load() != 1 {
		t.Fatal(choice, err, selected.Load(), search.Load())
	}
	openSeasonSources(r)
	r.see("手动关联 · 星海重制 · #78")
	r.press("恢复自动")
	r.until("reset", func() bool { return !r.HasText("弹幕来源") })
	choice, err = r.app.DanmakuSeason(t.Context(), 57)
	if err != nil || choice.WorkID != 0 || choice.Revision != 2 {
		t.Fatal(choice, err)
	}
	openSeasonSources(r)
	r.see("自动匹配 · 星海初映 · #36")
	r.Type("#78")
	r.Key(0, ui.KeyEnter)
	r.see("星海重制 · #78")
	r.Key(0, ui.KeyEscape)
	drainDownloads(r)
	if search.Load() != 1 || selected.Load() != 2 || bySubject.Load() != 2 || r.HasText("弹幕来源") {
		t.Fatal(search.Load(), selected.Load(), bySubject.Load(), r.Texts())
	}
	if len(r.Untracked())+len(r.StaticEffects())+len(r.OwnedWrites()) != 0 {
		t.Fatal(r.Untracked(), r.StaticEffects(), r.OwnedWrites())
	}
}

func TestDetailDanmakuOfflineReset(t *testing.T) {
	r := detailDanmakuRig(t, testRoundTripper(func(req *http.Request) (*http.Response, error) {
		t.Errorf("unexpected request %s", req.URL)
		return fakeResponse(400, ""), nil
	}), false)
	ctx := t.Context()
	if saved, err := r.app.SaveDanmakuSeason(ctx, domain.DanmakuSeason{Subject: 57, WorkID: 78, Title: "星海重制"}); err != nil || !saved {
		t.Fatal(saved, err)
	}
	openSeasonSources(r)
	r.see("未开启在线匹配弹幕")
	r.see("手动关联 · 星海重制 · #78")
	if r.HasText("关联本季") {
		t.Fatal("offered network search before consent")
	}
	r.press("恢复自动")
	r.until("reset", func() bool { return !r.HasText("弹幕来源") })
	if choice, err := r.app.DanmakuSeason(ctx, 57); err != nil || choice.WorkID != 0 {
		t.Fatal(choice, err)
	}
}

func TestDetailDanmakuResumesSavedGrantBeforePlayback(t *testing.T) {
	var calls, reads atomic.Int32
	r := detailDanmakuRig(t, testRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet || req.URL.Path != "/api/v2/bangumi/bgmtv/57" {
			t.Errorf("unexpected request: %s", req.URL.Path)
		}
		calls.Add(1)
		return fakeResponse(200, danmakuMappedShow), nil
	}), true)
	core := r.desk.Dandanplay.Supplied
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	r.desk.Dandanplay = Dandanplay{ReadKeychain: func(context.Context) (*app.App, error) {
		reads.Add(1)
		<-gate
		return core, nil
	}}
	r.desk.set(func(p *settings.Settings) { p.Dandanplay = settings.DandanplayKeychain })
	openSeasonSources(r)
	r.see("正在读取钥匙串")
	if calls.Load() != 0 {
		t.Fatal("sent a request before the source was ready")
	}
	release()
	r.see("自动匹配 · 星海初映 · #36")
	if reads.Load() != 1 || calls.Load() != 1 {
		t.Fatalf("reads=%d calls=%d", reads.Load(), calls.Load())
	}
	r.desk.changeDandanplay()
	r.see("请在弹幕设置中启用弹弹play")
	if r.HasText("关联本季") {
		t.Fatal("search remained enabled after revocation")
	}
}

func TestDetailDanmakuOpensSourceSettings(t *testing.T) {
	r := detailDanmakuRig(t, testRoundTripper(func(req *http.Request) (*http.Response, error) {
		t.Errorf("unexpected request %s", req.URL)
		return fakeResponse(400, ""), nil
	}), false)
	var settingsWindow *ui.Tester
	r.desk.OpenSettings = func() {
		settingsWindow = ui.NewTester(r.desk.SettingsView, 560, 620)
		t.Cleanup(settingsWindow.Close)
	}
	openSeasonSources(r)
	r.press("弹幕设置…")
	if settingsWindow == nil || !settingsWindow.HasText("在线匹配弹幕") {
		t.Fatal("shortcut did not open the source preferences")
	}
}

func TestDetailDanmakuSearchCancellation(t *testing.T) {
	var started, canceled atomic.Int32
	r := detailDanmakuRig(t, testRoundTripper(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/v2/bangumi/bgmtv/57":
			return fakeResponse(200, danmakuMappedShow), nil
		case "/api/v2/search/episodes":
			started.Add(1)
			<-req.Context().Done()
			canceled.Add(1)
			return fakeResponse(200, danmakuSearchShows), nil
		}
		t.Errorf("unexpected request %s", req.URL)
		return fakeResponse(400, ""), nil
	}), true)
	openSeasonSources(r)
	r.see("自动匹配 · 星海初映 · #36")
	r.Key(0, ui.KeyEnter)
	r.until("started search", func() bool { return started.Load() == 1 })
	r.Type("星海重制")
	r.until("canceled first search", func() bool { return canceled.Load() == 1 })
	r.Key(0, ui.KeyEnter)
	r.until("started next search", func() bool { return started.Load() == 2 })
	r.Key(0, ui.KeyEscape)
	r.until("closed search", func() bool { return canceled.Load() == 2 })
	openSeasonSources(r)
	r.see("自动匹配 · 星海初映 · #36")
	r.Key(0, ui.KeyEnter)
	r.until("started final search", func() bool { return started.Load() == 3 })
	r.desk.set(func(prefs *settings.Settings) { prefs.DanmakuOnline = false })
	r.until("consent revoked", func() bool { return canceled.Load() == 3 && !r.HasText("弹幕来源") })
	drainDownloads(r)
	if r.HasText("星海重制 · #78") {
		t.Fatal("stale search result")
	}
}

func TestDetailDanmakuSubjectFollowsSeasonAndPart(t *testing.T) {
	sub := func(id int) domain.Subject { return domain.Subject{ID: id} }
	v := &detail{meta: domain.Metadata{Subject: sub(1)}, seasons: []app.Season{
		{Number: 1, Subjects: []domain.Subject{sub(1)}},
		{Number: 2, Subjects: []domain.Subject{sub(2), sub(3)}},
		{Number: 3},
		{Number: 0},
	}}
	if got := danmakuSubjects(v, 1); len(got) != 2 || got[0].ID != 2 || got[1].ID != 3 {
		t.Fatal(got)
	}
	for _, tab := range []int{-1, 2, 3, 4} {
		if got := danmakuSubjects(v, tab); len(got) > 0 {
			t.Fatal("fell back to a different season", tab, got)
		}
	}
	v = &detail{entry: &schedule.Entry{}, meta: domain.Metadata{Subject: sub(5)}}
	if got := danmakuSubjects(v, 0); len(got) != 1 || got[0].ID != 5 {
		t.Fatal(got)
	}
}
