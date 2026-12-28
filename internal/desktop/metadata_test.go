package desktop

import (
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/bangumi"
	"utsuri/internal/domain"
	"utsuri/internal/settings"
)

type metadataTransport func(*http.Request) (int, string)

func (f metadataTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	status, body := f(req)
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func metadataRig(t *testing.T, f metadataTransport, names ...string) *rig {
	r := newRig(t, names...)
	r.desk.Close()
	r.Tester.Close()
	host := r.desk.Host
	if err := r.prefs.Update(func(v *settings.Settings) { v.ScanOnLaunch = false }); err != nil {
		t.Fatal(err)
	}
	host.App = app.New(app.Deps{Catalog: r.app.Catalog, Logger: host.Logger, Bangumi: &bangumi.Client{HTTP: &http.Client{Transport: f}}, CoverDir: filepath.Join(r.dir, "covers")})
	r.desk = New(host)
	r.Tester = ui.NewTester(r.desk.View, 1440, 900)
	r.until("library", func() bool { return r.desk.shelf.Peek() != nil })
	r.rest()
	return r
}

func TestMetadataConsent(t *testing.T) {
	var calls atomic.Int32
	r := metadataRig(t, func(*http.Request) (int, string) { calls.Add(1); return 200, "{}" }, "海雾")
	r.Resize(900, 720)
	r.see("暂不")
	r.press("追番")
	r.see("暂不")
	r.rest()
	r.press("暂不")
	r.rest()
	r.press("首页")
	r.rest()
	if r.HasText("暂不") || !r.prefs.Get().MetadataAsked || r.prefs.Get().Metadata {
		t.Fatal("decline was not remembered")
	}
	r.desk.openSeries(r.desk.shelf.Peek().cards[0].Series.ID, "")
	r.see("第 3 集")
	drainDownloads(r) // a load that ends late rebuilds the page and closes the menu
	r.press("更多")
	r.see("重命名…")
	if r.HasText("选择对应条目…") || r.HasText("重新获取资料") || calls.Load() != 0 {
		t.Fatal("metadata active before consent")
	}
}

func TestMetadataCancel(t *testing.T) {
	var started, canceled atomic.Bool
	r := metadataRig(t, func(req *http.Request) (int, string) {
		started.Store(true)
		<-req.Context().Done()
		canceled.Store(true)
		return 200, "{}"
	}, "海雾")
	r.press("开启")
	r.until("sync started", started.Load)
	if !r.prefs.Get().MetadataAsked {
		t.Fatal("enable not recorded")
	}
	r.desk.set(func(v *settings.Settings) { v.Metadata = false })
	r.until("sync canceled", canceled.Load)
}

func TestMetadataPicker(t *testing.T) {
	var searches atomic.Int32
	var stale atomic.Bool
	var saving atomic.Bool
	release := make(chan struct{})
	r := metadataRig(t, func(req *http.Request) (int, string) {
		switch req.URL.Path {
		case "/v0/search/subjects":
			switch searches.Add(1) {
			case 1:
				return 200, "{}"
			case 2:
				<-req.Context().Done()
				stale.Store(true)
				return 200, `{"data":[{"id":1,"name":"旧结果"}]}`
			}
			return 200, `{"data":[{"id":2,"name":"海边","platform":"TV","date":"2024-01-01","eps":3},{"id":3,"name":"灯塔"}]}`
		case "/v0/subjects/2":
			if saving.Swap(true) {
				t.Error("duplicate save")
			}
			select {
			case <-release:
			case <-req.Context().Done():
			}
			return 200, `{"id":2,"name":"海边","summary":"海上的故事"}`
		case "/v0/subjects/3":
			return 200, `{"id":3,"name":"灯塔","summary":"灯塔的故事"}`
		case "/v0/episodes":
			return 200, `{"data":[{"type":0,"ep":1,"name":"启程"}]}`
		}
		return 404, ""
	}, "海雾")
	r.press("开启")
	id := r.desk.shelf.Peek().cards[0].Series.ID
	r.desk.openSeries(id, "")
	r.see("未找到对应资料")
	r.rest()
	r.press("选择条目")
	r.until("initial search", func() bool { return searches.Load() == 2 })
	r.Type("灯")
	r.Type("塔")
	r.see("海边")
	if !stale.Load() || r.HasText("旧结果") || searches.Load() != 3 {
		t.Fatal("stale search or no debounce")
	}
	r.Key(0, ui.KeyDown)
	r.Key(0, ui.KeyEnter)
	r.until("saving", saving.Load)
	r.Key(0, ui.KeyEscape)
	r.Key(0, ui.KeyEnter)
	if !r.HasText("不使用资料") {
		t.Fatal("dismissed during save")
	}
	close(release)
	r.see("海上的故事")
	r.see("启程")
	if _, ok := r.AccessNamed("第 1 集 启程"); !ok {
		t.Fatal("missing accessible title")
	}
	change := func() {
		drainDownloads(r)
		r.rest()
		r.press("更多")
		r.see("更换对应条目…")
		r.press("更换对应条目…")
		r.see("当前条目")
		r.rest()
	}
	change()
	r.Key(0, ui.KeyDown)
	r.Key(0, ui.KeyDown)
	r.Key(0, ui.KeyEnter)
	r.see("灯塔的故事")
	change()
	r.press("不使用资料")
	r.until("unlink", func() bool { return !r.HasText("灯塔的故事") && r.HasText("第 1 集") })
	m, err := r.app.Metadata(t.Context(), id)
	if err != nil || m.Subject.ID != 0 || m.Origin != domain.OriginManual || r.HasText("未找到对应资料") {
		t.Fatal("manual opt out lost")
	}
	if missed := r.Untracked(); len(missed) > 0 {
		t.Errorf("untracked reads: %q", missed)
	}
}

func TestMetadataCachedTitles(t *testing.T) {
	r := metadataRig(t, func(*http.Request) (int, string) { t.Error("network while disabled"); return 404, "" }, "海雾")
	id := r.desk.shelf.Peek().cards[0].Series.ID
	n := 4.0
	if _, err := r.app.EnsureEpisode(t.Context(), domain.Episode{SeriesID: id, Number: &n, Title: "文件标题", Kind: domain.EpisodeRegular}, nil); err != nil {
		t.Fatal(err)
	}
	m := domain.Metadata{SeriesID: id, CheckedAt: time.Now(), Origin: domain.OriginManual, Subject: domain.Subject{ID: 1}, Episodes: []domain.SubjectEpisode{
		{Kind: domain.EpisodeRegular, Number: 1, Title: "启程"},
		{Kind: domain.EpisodeRegular, Number: 4, Title: "在线标题"},
	}}
	if ok, err := r.app.SaveMetadata(t.Context(), m, "", nil); !ok || err != nil {
		t.Fatal(err)
	}
	r.desk.openSeries(id, "")
	r.see("启程")
	r.see("文件标题")
	if _, ok := r.AccessNamed("第 1 集 启程"); !ok {
		t.Fatal("online title lost")
	}
	if _, ok := r.AccessNamed("第 4 集 文件标题"); !ok {
		t.Fatal("local title lost")
	}
}

func TestMetadataTitlesOfSeasons(t *testing.T) {
	r := metadataRig(t, func(*http.Request) (int, string) { t.Error("network while disabled"); return 404, "" }, "海雾")
	id := r.desk.shelf.Peek().cards[0].Series.ID
	n, season := 1.0, 2
	if _, err := r.app.EnsureEpisode(t.Context(), domain.Episode{SeriesID: id, Number: &n, Kind: domain.EpisodeRegular}, &season); err != nil {
		t.Fatal(err)
	}
	list := func(title string) []domain.SubjectEpisode {
		return []domain.SubjectEpisode{{Kind: domain.EpisodeRegular, Number: 1, Title: title}}
	}
	m := domain.Metadata{SeriesID: id, CheckedAt: time.Now(), Origin: domain.OriginManual, Season: 1, Subject: domain.Subject{ID: 1}, Episodes: list("启程"),
		More: []domain.SeasonSubject{{Season: 2, Subject: domain.Subject{ID: 2}, Episodes: list("归来"), Origin: domain.OriginManual, CheckedAt: time.Now()}}}
	if ok, err := r.app.SaveMetadata(t.Context(), m, "", nil); !ok || err != nil {
		t.Fatal(err)
	}
	r.desk.openSeries(id, "")
	r.see("第一季")
	r.see("第二季")
	r.press("第一季")
	r.see("启程")
	if _, ok := r.AccessNamed("第 1 集 启程"); !ok {
		t.Fatal("season 1 title lost")
	}
	r.press("第二季")
	r.see("归来")
	if _, ok := r.AccessNamed("第 1 集 归来"); !ok {
		t.Fatal("season 2 title lost")
	}
}

func TestMetadataSyncCoalesces(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	r := metadataRig(t, func(req *http.Request) (int, string) {
		if calls.Add(1) == 1 {
			select {
			case <-release:
			case <-req.Context().Done():
			}
		}
		// A failed decode leaves the series due for the next run.
		return 200, "{"
	}, "海雾", "灯塔", "山谷")
	r.press("开启")
	r.until("first search", func() bool { return calls.Load() == 1 })
	for range 3 {
		r.desk.syncMetadata(false)
	}
	close(release)
	r.see("获取番剧资料失败，请重试")
	r.until("sync idle", func() bool { return !r.desk.metadata.running })
	if calls.Load() != 6 {
		t.Fatalf("got %d requests, want two runs of three", calls.Load())
	}
}
