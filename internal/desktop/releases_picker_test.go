package desktop

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/bangumi"
	"utsuri/internal/domain"
	"utsuri/internal/schedule"
)

// episodePickerFixture is deterministic and offline. The first episode is
// on disk in episodePickerRig. The second group is missing episode seven.
func episodePickerFixture() (domain.SeasonSubject, []domain.TorrentRelease) {
	part := domain.SeasonSubject{Season: 1, Subject: domain.Subject{ID: 42, Title: "星海与风铃", Episodes: 12}}
	var rows []domain.TorrentRelease
	for i := 1; i <= 12; i++ {
		aired := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, (i-1)*7)
		part.Episodes = append(part.Episodes, domain.SubjectEpisode{ID: 4200 + i, Kind: domain.EpisodeRegular, Number: float64(i), Sort: float64(i), AirDate: aired.Format(time.DateOnly)})
		for k, track := range []string{"简繁内封", "简体内嵌", "繁体内嵌", "简繁日内封"} {
			group := "青空字幕组"
			if k == 3 {
				if i == 7 {
					continue
				}
				group = "风铃字幕组"
			}
			hash := fmt.Sprintf("%040x", i*10+k)
			rows = append(rows, domain.TorrentRelease{
				Hash: hash, Magnet: hash,
				Title: fmt.Sprintf("[%s] 星海与风铃 [%02d][1080p][%s]", group, i, track),
				Size:  int64((228 + k*24 + i) << 20), Published: aired.Add(24 * time.Hour),
			})
		}
	}
	slices.Reverse(rows)
	return part, rows
}

func episodePickerRig(t *testing.T) (*rig, *fakeDownloads, domain.SeasonSubject) {
	t.Helper()
	part, rows := episodePickerFixture()
	f := &fakeDownloads{releases: rows}
	r := newRigWith(t, func(d *app.Deps, media string) {
		d.Downloads, d.Releases = f, f
		// Keep only the first of the three colocated rig files.
		for _, n := range []string{"02", "03"} {
			file := filepath.Join(media, part.Subject.Title+" (2024)", "[组] "+part.Subject.Title+" - "+n+" [1080p].mkv")
			if err := os.Rename(file, filepath.Join(filepath.Dir(media), n+".mkv")); err != nil {
				t.Fatal(err)
			}
		}
	}, part.Subject.Title)
	r.Resize(1090, 769)
	drainDownloads(r)
	series := r.desk.shelf.Peek().cards[0].Series.ID
	m := domain.Metadata{SeriesID: series, Subject: part.Subject, Season: 1, Episodes: part.Episodes, Origin: domain.OriginManual, CheckedAt: time.Now()}
	if ok, err := r.app.SaveMetadata(t.Context(), m, "", nil); !ok || err != nil {
		t.Fatal(ok, err)
	}
	r.desk.PickFolder = func() string { return filepath.Join(r.dir, "media") }
	return r, f, part
}

func TestEpisodePickerRange(t *testing.T) {
	r, f, part := episodePickerRig(t)
	r.desk.showDownloadChoices(part, 0)
	drainDownloads(r)
	if !r.HasText("已入库") || !r.HasText("第 2–12 集") || !r.HasText("11/11") || !r.HasText("下载 11 集") || !r.Checked("第 12 集") || r.Checked("第 1 集") {
		t.Fatal(r.Texts())
	}
	r.press("清空")
	r.press("第 2 集")
	r.HoldModifiers(ui.Shift)
	r.press("第 8 集")
	r.HoldModifiers(0)
	if !r.Checked("第 5 集") || r.Checked("第 9 集") || !r.HasText("下载 7 集") {
		t.Fatal(r.Texts())
	}
	r.press("补齐缺集")
	r.press("版本")
	r.chooseMenu("1080p · 简体内嵌")
	r.press("字幕组")
	r.chooseMenu("风铃字幕组")
	if !r.HasText("10/11") || !r.HasText("风铃字幕组 缺第 7 集") || r.Checked("第 7 集") || !r.HasText("下载 10 集") {
		t.Fatal(r.Texts())
	}
	const replace = "仅此集用青空字幕组 · 1080p · 简繁内封"
	r.press(replace)
	if !r.Checked("第 7 集") || !r.HasText("下载 11 集") || !r.HasText("已替换") {
		t.Fatal(r.Texts())
	}
	r.press("撤销替换")
	r.press(replace)
	r.press("全部资源")
	r.press("按集下载")
	if !r.Checked("第 7 集") || !r.HasText("已替换") || len(f.requests) > 0 {
		t.Fatal(r.Texts())
	}
	r.press(downloadLabelForPicker(t, r, 11))
	drainDownloads(r)
	if len(f.requests) != 11 {
		t.Fatal(len(f.requests), r.Texts())
	}
	for i, req := range f.requests {
		n := i + 2
		track := 3
		if n == 7 {
			track = 0
		}
		if req.EpisodeID != 4200+n || req.Subject != 42 || req.ExpectedHash != fmt.Sprintf("%040x", n*10+track) {
			t.Errorf("episode %d: %+v", n, req)
		}
	}
	v, err := r.prefs.DownloadVersion(t.Context(), 42)
	if err != nil || v.Group != "风铃字幕组" || versionLabel(v) != "1080p · 简繁日内封" {
		t.Fatal(v, err)
	}
	r.desk.showDownloadChoices(part, 0)
	drainDownloads(r)
	if !r.HasText("暂无可补的剧集") || !r.HasText("正在下载") || r.Checked("第 7 集") {
		t.Fatal(r.Texts())
	}
	for _, button := range []string{"补齐缺集", "清空"} {
		if n, ok := r.AccessNamed(button); !ok || !n.Disabled {
			t.Errorf("button %s should be unavailable: %+v", button, n)
		}
	}
}

func downloadLabelForPicker(t *testing.T, r *rig, n int) string {
	t.Helper()
	for _, text := range r.Texts() {
		if strings.HasPrefix(text, fmt.Sprintf("下载 %d 集", n)) {
			return text
		}
	}
	t.Fatal(r.Texts())
	return ""
}

func TestEpisodePickerFromCard(t *testing.T) {
	r, f, part := episodePickerRig(t)
	rule := domain.FollowRule{Group: "风铃字幕组", Resolution: "1080p", Language: "zh-Hans"}
	r.desk.follows.list.Set(makeFollowList([]domain.Follow{{Subject: part.Subject, Rule: rule}}))
	r.desk.openSeries(r.desk.shelf.Peek().cards[0].Series.ID, "")
	drainDownloads(r)
	if _, ok := r.AccessNamed("下载第 1 集"); ok {
		t.Fatal("offered download for an owned episode")
	}
	r.press("下载第 2 集")
	drainDownloads(r)
	if !r.HasText("风铃字幕组  1/1") || !r.Checked("第 2 集") || r.Checked("第 3 集") || !r.HasText("下载 1 集") {
		t.Fatal(r.Texts())
	}
	r.press("字幕组")
	r.chooseMenu("青空字幕组")
	r.press("版本")
	r.chooseMenu("1080p · 繁体内嵌")
	r.press(downloadLabelForPicker(t, r, 1))
	drainDownloads(r)
	if len(f.requests) != 1 || f.requests[0].EpisodeID != 4202 {
		t.Fatal(f.requests)
	}
	r.press("下载第 3 集")
	drainDownloads(r)
	if !r.HasText("1080p · 繁体内嵌") || !r.HasText("正在下载") || !r.Checked("第 3 集") || r.Checked("第 2 集") {
		t.Fatal(r.Texts())
	}
	r.press("本季记住这个版本")
	r.press(downloadLabelForPicker(t, r, 1))
	drainDownloads(r)
	if got, err := r.prefs.DownloadVersion(t.Context(), part.Subject.ID); err != nil || got.Group != "" || r.desk.follows.list.Peek().byID[part.Subject.ID].Rule != rule {
		t.Fatal(got, err)
	}
}

func TestEpisodePickerPartial(t *testing.T) {
	r, f, part := episodePickerRig(t)
	for i, release := range f.releases {
		if release.Hash == fmt.Sprintf("%040x", 70) {
			f.releases[i].Magnet = "bad"
		}
	}
	r.desk.showDownloadChoices(part, 0)
	drainDownloads(r)
	choose := r.desk.PickFolder
	r.desk.PickFolder = func() string { return "" }
	r.press(downloadLabelForPicker(t, r, 11))
	drainDownloads(r)
	if len(f.requests) != 0 || !r.Checked("第 7 集") {
		t.Fatal("folder cancellation submitted or lost the selection")
	}
	if v, err := r.prefs.DownloadVersion(t.Context(), 42); err != nil || v.Group != "" {
		t.Fatal(v, err)
	}
	r.desk.PickFolder = choose
	r.press(downloadLabelForPicker(t, r, 11))
	drainDownloads(r)
	if len(f.requests) != 11 || !r.HasText("已添加 10 项，1 项未添加") || !r.HasText("连接超时") || !r.Checked("第 7 集") || !r.HasText("下载 1 集") || r.Checked("第 6 集") {
		t.Fatal(len(f.requests), r.Texts())
	}
	r.press("版本")
	r.chooseMenu("1080p · 简体内嵌")
	if r.HasText("连接超时") || r.HasText("查看下载") {
		t.Fatal("stale feedback after choosing another release")
	}
	r.press(downloadLabelForPicker(t, r, 1))
	drainDownloads(r)
	if len(f.requests) != 12 || f.requests[11].EpisodeID != 4207 || f.requests[11].Magnet == "bad" {
		t.Fatal(f.requests)
	}
}

func TestEpisodePickerManualCancellation(t *testing.T) {
	part, rows := episodePickerFixture()
	f := delayedReleases{&fakeDownloads{}, make(chan []domain.TorrentRelease, 1)}
	r := newRigWith(t, func(d *app.Deps, _ string) { d.Downloads, d.Releases = f, f })
	f.results <- rows
	r.desk.showDownloadChoices(part, 4205)
	drainDownloads(r)
	r.press("全部资源")
	r.press("手动搜索")
	clearAndType(r, "番名", "风铃")
	r.press("搜索")
	r.press("按集下载")
	drainDownloads(r)
	if !r.Checked("第 5 集") || !r.HasText("下载 1 集") {
		t.Fatal(r.Texts())
	}
	r.press("全部资源")
	if r.HasText("搜索中") || !r.HasText(rows[0].Title) {
		t.Fatal(r.Texts())
	}
	r.press("手动搜索")
	f.results <- []domain.TorrentRelease{{Hash: "raw", Title: "[青空字幕组] 其他条目 [05][1080p]"}}
	r.press("搜索")
	drainDownloads(r)
	if !r.HasText("其他条目") || r.HasText("选集") {
		t.Fatal("manual search entered picker", r.Texts())
	}
	r.press("按集下载")
	if !r.Checked("第 5 集") || len(f.requests) > 0 {
		t.Fatal("manual result changed episode selection")
	}
}

func TestEpisodePickerLongSeason(t *testing.T) {
	part, rows := episodePickerFixture()
	for i := 13; i <= 132; i++ {
		part.Episodes = append(part.Episodes, domain.SubjectEpisode{ID: 4200 + i, Kind: domain.EpisodeRegular, Number: float64(i), Sort: float64(i)})
	}
	part.Subject.Episodes = len(part.Episodes)
	rows = append(rows, domain.TorrentRelease{Hash: "last", Title: "[青空字幕组] 星海与风铃 [132][1080p][简繁内封]"})
	r := downloadRig(t, &fakeDownloads{releases: rows})
	r.Resize(900, 600)
	r.desk.showDownloadChoices(part, 4332)
	drainDownloads(r)
	r.rest()
	if !r.Checked("第 132 集") || r.HasExactText("01") || !r.HasText("下载 1 集") {
		t.Fatal(r.Texts())
	}
	if err := r.Focus("第 132 集"); err != nil {
		t.Fatal(err)
	}
	r.Key(0, ui.KeySpace)
	if r.Checked("第 132 集") || !r.HasText("未选中剧集") {
		t.Fatal(r.Texts())
	}
}

type blockedEpisodeSource struct {
	*fakeDownloads
	fetching chan struct{}
}

func (f blockedEpisodeSource) Torrent(ctx context.Context, _ string) ([]byte, error) {
	close(f.fetching)
	<-ctx.Done()
	return []byte("ignored cancellation"), nil
}

func TestEpisodePickerStopBatch(t *testing.T) {
	part, rows := episodePickerFixture()
	for i, row := range rows {
		if row.Hash == fmt.Sprintf("%040x", 20) {
			rows[i].Torrent = "memory://blocked"
		}
	}
	source := blockedEpisodeSource{&fakeDownloads{releases: rows}, make(chan struct{})}
	r := newRigWith(t, func(d *app.Deps, _ string) { d.Downloads, d.Releases = source, source })
	r.desk.PickFolder = func() string { return r.dir }
	drainDownloads(r)
	r.desk.showDownloadChoices(part, 0)
	drainDownloads(r)
	r.press(downloadLabelForPicker(t, r, 12))
	r.until("second torrent lookup", func() bool {
		select {
		case <-source.fetching:
			return true
		default:
			return false
		}
	})
	r.press("停止添加")
	drainDownloads(r)
	if len(source.requests) != 1 || source.requests[0].EpisodeID != 4201 || !r.HasText("已停止添加") || !r.HasText("下载 11 集") || r.Checked("第 1 集") || !r.Checked("第 2 集") {
		t.Fatal(source.requests, r.Texts())
	}
}

func TestEpisodePickerListedSeasonUsesSameNumberFromBothButtons(t *testing.T) {
	f := &fakeDownloads{}
	for _, n := range []int{1, 2} {
		h := fmt.Sprintf("%040x", n)
		f.releases = append(f.releases, domain.TorrentRelease{Hash: h, Magnet: h,
			Title: fmt.Sprintf("[第%d组] Sky S%02dE01 [1080p]", n, n), Group: fmt.Sprintf("第%d组", n)})
	}
	r := newRigWith(t, func(d *app.Deps, media string) {
		d.Downloads, d.Releases = f, f
		d.Bangumi = &bangumi.Client{HTTP: &http.Client{Transport: metadataTransport(func(req *http.Request) (int, string) {
			switch req.URL.Path {
			case "/v0/subjects/7":
				return 200, `{"id":7,"name":"Sky 第二季","eps":1}`
			case "/v0/episodes":
				return 200, `{"data":[{"id":71,"type":0,"ep":1,"sort":1,"name":"山谷","airdate":"2024-03-04"}]}`
			}
			t.Errorf("unexpected path %s", req.URL.Path)
			return 404, ""
		})}}
	})
	drainDownloads(r)
	showCalendar(r, schedule.Entry{ID: 7, Title: "Sky 第二季", Weekday: time.Monday})
	r.press("Sky 第二季")
	r.see("山谷")
	for _, button := range []string{"下载", "下载第 1 集"} {
		r.press(button)
		drainDownloads(r)
		if !r.HasText("第2组") || r.HasText("第1组") || !r.HasText("下载 1 集") {
			t.Fatalf("%s picked the wrong season: %q", button, r.Texts())
		}
		r.press("取消")
		drainDownloads(r)
	}
}

func TestEpisodePickerSplitSeason(t *testing.T) {
	r, f, _ := episodePickerRig(t)
	id := r.desk.shelf.Peek().cards[0].Series.ID
	m, err := r.app.Metadata(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	for i, title := range []string{"风铃 北陆篇", "风铃 南陆篇"} {
		m.More = append(m.More, domain.SeasonSubject{Season: 2, Subject: domain.Subject{ID: 43 + i, Title: title, Original: title + " 原名", Aliases: []string{title + " 别名"}},
			Episodes: []domain.SubjectEpisode{{ID: 4301 + i, Kind: domain.EpisodeRegular, Sort: 13 + float64(i), Number: 1}},
			Origin:   domain.OriginManual, CheckedAt: time.Now()})
	}
	if ok, err := r.app.SaveMetadata(t.Context(), m, "", nil); !ok || err != nil {
		t.Fatal(ok, err)
	}
	// Expose both tabs even though the library has no season-two file.
	r.desk.calls.seasons = func(_ []domain.EpisodeView, m domain.Metadata) []app.Season { return r.app.Seasons(nil, m) }
	r.desk.openSeries(id, "")
	drainDownloads(r)
	r.press("第二季")
	r.rest()
	r.press("下载")
	r.chooseMenu("第 2 部分 · 风铃 南陆篇")
	drainDownloads(r)
	want := []string{"风铃 南陆篇", "风铃 南陆篇 原名", "风铃 南陆篇 别名"}
	if !slices.Equal(f.names, want) || !r.HasText("下载 1 集") {
		t.Fatal(f.names, r.Texts())
	}
	r.press("取消")
	drainDownloads(r)
	r.press("下载第 2 集")
	drainDownloads(r)
	if !slices.Equal(f.names, want) || !r.HasText("下载 1 集") {
		t.Fatal(f.names, r.Texts())
	}
	r.press(downloadLabelForPicker(t, r, 1))
	drainDownloads(r)
	if len(f.requests) != 1 || f.requests[0].Subject != 44 || f.requests[0].EpisodeID != 4302 {
		t.Fatal(f.requests)
	}
}

func TestEpisodePickerLoadingLayout(t *testing.T) {
	part, rows := episodePickerFixture()
	f := delayedReleases{&fakeDownloads{}, make(chan []domain.TorrentRelease, 1)}
	r := newRigWith(t, func(d *app.Deps, _ string) { d.Downloads, d.Releases = f, f })
	r.Resize(900, 600)
	r.desk.showDownloadChoices(part, 0)
	r.see("搜索中…")
	r.rest()
	bounds := r.at("下载资源")
	f.results <- rows
	drainDownloads(r)
	if got := r.at("下载资源"); got != bounds {
		t.Fatalf("picker jumped from %+v to %+v", bounds, got)
	}
	if _, ok := r.AccessByRole(ui.RoleCheckBox, "第 12 集"); !ok {
		t.Fatal("missing last episode at minimum size")
	}
}

func TestDownloadVersionsDistinguishDepthAndSource(t *testing.T) {
	base := domain.DownloadVersion{Resolution: "1080p", Group: "海风", VideoCodec: "hevc", Source: "WebRip", BitDepth: 10}
	if got := versionLabel(base); got != "1080p · WebRip · HEVC 10bit" {
		t.Errorf("label = %q", got)
	}
	other, shallow := base, base
	other.Source = "BDRip"
	shallow.BitDepth = 8
	for _, v := range []domain.DownloadVersion{other, shallow} {
		if versionLabel(v) == versionLabel(base) || compareVersions(v, base) == 0 || compareVersions(v, base) != -compareVersions(base, v) {
			t.Errorf("indistinguishable version: %+v", v)
		}
	}
}

func TestRawResourceShowsConflictingEpisodeNumbers(t *testing.T) {
	feed := []domain.TorrentRelease{{Hash: "a", Title: "[海风] 星夜 [04][1080p]", Ambiguous: true}}
	result := describeReleases(feed)
	if len(result.rows) != 1 || result.rows[0].tags != "集号冲突　1080p" {
		t.Fatal(result.rows)
	}
}
