package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
	"utsuri/internal/schedule"
	"utsuri/internal/settings"
)

func showCalendar(r *rig, entries ...schedule.Entry) *week {
	r.desk.set(func(p *settings.Settings) { p.Schedule = true })
	w := &week{Week: schedule.Week{FetchedAt: time.Now()}}
	w.Days[time.Monday] = entries
	r.desk.week.Set(w)
	r.press("放送日历")
	r.desk.day.Set(0)
	r.see(entries[0].Title)
	r.rest()
	return w
}

func TestSubjectPage(t *testing.T) {
	var calls atomic.Int32
	var cover bytes.Buffer
	if err := png.Encode(&cover, image.NewRGBA(image.Rect(0, 0, 4, 6))); err != nil {
		t.Fatal(err)
	}
	r := metadataRig(t, func(req *http.Request) (int, string) {
		switch req.URL.Path {
		case "/v0/subjects/7":
			if calls.Add(1) == 1 {
				return 404, ""
			}
			return 200, `{"id":7,"name":"風","name_cn":"风","summary":"` + strings.Repeat("风吹过山谷。", 100) + `","tags":[{"name":"奇幻"}],"images":{"large":"https://lain.bgm.tv/cover"}}`
		case "/v0/episodes":
			return 200, `{"data":[{"id":71,"type":0,"ep":1,"name":"山谷","airdate":"2024-03-04"}]}`
		case "/cover":
			return 200, cover.String()
		}
		t.Errorf("unexpected path %s", req.URL.Path)
		return 404, ""
	})
	r.Resize(900, 720)
	showCalendar(r, schedule.Entry{ID: 7, Title: "春风", Score: 8, Votes: 53, Weekday: time.Monday, URL: "https://bgm.tv/subject/7"})
	r.press("春风")
	r.see("重试")
	r.see("春风")
	r.see("Bangumi 8.0")
	r.see("周一播出")
	r.see("在 Bangumi 查看")
	r.rest()
	r.press("重试")
	r.see("山谷")
	r.see("3月4日")
	r.see("奇幻")
	r.see("展开")
	r.press("展开")
	r.see("收起")
	r.desk.requests.Wait()
	r.rest()
	files, err := os.ReadDir(filepath.Join(r.dir, "covers"))
	if err != nil || len(files) != 1 || r.HasText("重试") || r.HasText("播放第 1 集") || r.prefs.Get().Metadata {
		t.Fatal("foreign page")
	}
	for _, dark := range []bool{false, true} {
		r.SetDark(dark)
		r.Image()
	}
	r.press("返回")
	r.see("春风")
	if r.desk.at.Peek().page != pageSchedule {
		t.Fatal("back")
	}
	if missed := r.Untracked(); len(missed) > 0 {
		t.Errorf("untracked reads: %q", missed)
	}
}

func TestSubjectLeave(t *testing.T) {
	var started, canceled atomic.Bool
	r := metadataRig(t, func(req *http.Request) (int, string) {
		started.Store(true)
		<-req.Context().Done()
		canceled.Store(true)
		return 200, "{}"
	})
	showCalendar(r, schedule.Entry{ID: 8, Title: "大海", Original: "海"})
	r.press("大海")
	r.until("subject request", started.Load)
	r.see("海")
	r.rest()
	r.press("返回")
	r.until("subject canceled", canceled.Load)
	if r.desk.at.Peek().page != pageSchedule {
		t.Fatal("back")
	}
}

func TestSubjectOwned(t *testing.T) {
	r := metadataRig(t, func(req *http.Request) (int, string) { t.Error("owned subject requested"); return 404, "" }, "山谷", "海边")
	cards := r.desk.shelf.Peek().cards
	first, second := cards[0].Series, cards[1].Series
	m := domain.Metadata{SeriesID: first.ID, Subject: domain.Subject{ID: 5}, Origin: domain.OriginManual, CheckedAt: time.Now()}
	if ok, err := r.app.SaveMetadata(t.Context(), m, "", nil); !ok || err != nil {
		t.Fatal(err)
	}
	w := showCalendar(r, schedule.Entry{ID: 5, Title: second.Title}, schedule.Entry{ID: 6, Title: second.Title})
	ids := r.desk.owned(t.Context(), w.Week)
	if ids[5] != first.ID || ids[6] != second.ID {
		t.Fatalf("matches %v", ids)
	}
	// The calendar on screen predates the link.
	r.desk.openEntry(w, w.Days[time.Monday][0])
	r.see("第 3 集")
	if r.desk.at.Peek().series != first.ID {
		t.Fatal("wrong series")
	}
	r.rest()
	r.press("返回")
	if r.desk.at.Peek().page != pageSchedule {
		t.Fatal("extra history entry")
	}
}

func TestSubjectOpenedDuringCalendarMatch(t *testing.T) {
	r := metadataRig(t, func(*http.Request) (int, string) { return 404, "" }, "夏影")
	r.desk.set(func(p *settings.Settings) { p.Schedule = true })
	e := schedule.Entry{ID: 7, Title: "夏影", Weekday: time.Monday}
	w := &week{Week: schedule.Week{FetchedAt: time.Now()}}
	w.Days[time.Monday] = []schedule.Entry{e}
	r.desk.week.Set(w)
	r.desk.matchWeek()
	// The user opens the unbound calendar entry before the title match
	// gets back to the window. A subject ID lookup alone cannot find it.
	r.desk.openEntry(w, e)
	drainDownloads(r)
	id := r.desk.shelf.Peek().cards[0].Series.ID
	if r.desk.week.Peek().owned[7] != id || r.desk.at.Peek().series != id || !r.shows("播放第 1 集") {
		t.Fatalf("matched %v but opened %v, want %v", r.desk.week.Peek().owned[7], r.desk.at.Peek().series, id)
	}
}

func TestSubjectImportDuringCalendarRefresh(t *testing.T) {
	const file = "晴空列车 S01E01.mkv"
	dl := &fakeDownloads{items: []domain.Download{{
		Hash: "episode", Title: file, Series: "晴空列车", Subject: 7, Files: []string{file}, State: domain.DownloadRunning,
	}}}
	refresh := make(chan struct{})
	r := newFollowRig(t, followRigOpts{
		names: []string{"海雾"}, downloads: dl,
		bangumiFn: func(req *http.Request) (int, string) {
			switch req.URL.Path {
			case "/calendar":
				select {
				case <-refresh:
					return 200, `[{"weekday":{"id":1},"items":[{"id":7,"name":"晴空列车"}]}]`
				case <-req.Context().Done():
					return 503, ""
				}
			case "/v0/subjects/7":
				return 200, `{"id":7,"name":"晴空列车","summary":"列车穿过山谷。"}`
			case "/v0/episodes":
				return 200, `{"data":[{"id":71,"type":0,"ep":1,"name":"出发"}],"total":1}`
			}
			return 404, ""
		},
	}).rig
	w := schedule.Week{FetchedAt: time.Now().Add(-24 * time.Hour)}
	w.Days[time.Monday] = []schedule.Entry{{ID: 7, Title: "晴空列车", Weekday: time.Monday}}
	data, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.dir, "schedule.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	r.desk.set(func(p *settings.Settings) { p.Schedule = true })
	r.desk.loadWeek(false)
	r.until("cached calendar", func() bool { return r.desk.week.Peek().provisional })
	r.press("放送日历")
	r.desk.day.Set(0)
	r.rest()
	r.press("晴空列车")
	r.see("列车穿过山谷。")

	// Finish the actual scan and library reload before the network answers.
	if err := os.WriteFile(filepath.Join(dl.items[0].Folder, file), []byte("new episode"), 0o600); err != nil {
		t.Fatal(err)
	}
	dl.items[0].State = domain.DownloadDone
	dl.signal()
	r.until("playback before the calendar answers", func() bool { return r.shows("播放第 1 集") })
	r.rest()
	id := r.desk.at.Peek().series
	if play, ok := r.AccessByRole(ui.RoleButton, "播放第 1 集"); !ok || play.Disabled || !r.shows("喜欢") || id <= 0 {
		t.Fatalf("imported episode is not playable: %q", r.Texts())
	}
	r.press("返回")
	close(refresh)
	drainDownloads(r)
	r.rest()
	if w := r.desk.week.Peek(); w.busy || w.owned[7] != id {
		t.Fatal("the refreshed calendar lost the import")
	}
	if r.desk.at.Peek().page != pageSchedule || r.desk.day.Peek() != 0 {
		t.Fatal("Back did not return to the original day")
	}
}

func TestSubjectEpisodeRetrySurvivesCoverFailure(t *testing.T) {
	var attempts atomic.Int32
	cover := make(chan struct{})
	r := metadataRig(t, func(req *http.Request) (int, string) {
		switch req.URL.Path {
		case "/v0/subjects/7":
			return 200, `{"id":7,"name":"春风","images":{"large":"https://lain.bgm.tv/large"}}`
		case "/v0/episodes":
			if attempts.Add(1) == 1 {
				return 404, ""
			}
			return 200, `{"data":[{"id":71,"type":0,"ep":1,"name":"山谷"}],"total":1}`
		case "/large":
			select {
			case <-cover:
			case <-req.Context().Done():
			}
		}
		return 404, ""
	})
	const small = "https://lain.bgm.tv/small"
	file := writeSolidPNG(t, r.dir, "small.png", 32, 48, color.NRGBA{34, 80, 209, 255})
	r.desk.calendarCover(small).Set(calendarCover{file: file})
	showCalendar(r, schedule.Entry{ID: 7, Title: "春风", Weekday: time.Monday, Cover: small})
	r.press("春风")
	r.see("重试")
	close(cover)
	r.desk.requests.Wait()
	r.rest()
	if !r.shows("重试") {
		t.Fatal("the late cover failure hid the retry for missing episodes")
	}
	r.press("重试")
	r.see("山谷")
	r.desk.requests.Wait()
	r.rest()
	if r.shows("重试") || r.desk.details[listed(7)].card.Series.CoverPath != file {
		t.Fatal("retry did not recover the episode list with the cached cover")
	}
}

// Without a file a series has the same page: only what plays is missing.
func TestListedActionsDuringLoad(t *testing.T) {
	info, episodes, art := make(chan struct{}), make(chan struct{}), make(chan struct{})
	r := metadataRig(t, func(req *http.Request) (int, string) {
		switch req.URL.Path {
		case "/v0/subjects/7":
			select {
			case <-info:
			case <-req.Context().Done():
			}
			return 200, `{"id":7,"name":"風","name_cn":"春风","summary":"` + strings.Repeat("风吹过山谷。", 30) + `"}`
		case "/v0/episodes":
			select {
			case <-episodes:
			case <-req.Context().Done():
			}
			return 200, `{"data":[{"id":71,"type":0,"ep":1,"name":"山谷","airdate":"2024-03-04"}],"total":1}`
		}
		return 404, ""
	})
	file := writeSolidPNG(t, r.dir, "sky.png", 320, 180, color.NRGBA{240, 246, 250, 255})
	r.desk.calls.artworkAvailable = func() bool { return true }
	r.desk.calls.fetchSubjectArt = func(ctx context.Context, _ domain.Metadata) (bool, error) {
		select {
		case <-art:
			return true, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	r.desk.calls.subjectArtwork = func(context.Context, domain.Metadata) (domain.Artwork, error) {
		return domain.Artwork{Backdrop: file}, nil
	}
	r.Resize(1090, 769)
	r.desk.set(func(p *settings.Settings) { p.Metadata, p.Artwork = true, true })
	showCalendar(r, schedule.Entry{ID: 7, Title: "春风", Original: "風", Weekday: time.Monday, URL: "https://bgm.tv/subject/7"})
	r.press("春风")
	r.see("正在获取剧集…")
	r.rest()
	button, section := r.at("在 Bangumi 查看"), r.at("剧集")
	title := r.at("春风")
	// A rating control should never flash in the space the first two
	// rows of episodes are about to take.
	if y := r.at("评分").Y; y < section.Y+section.H+2*72 {
		t.Errorf("rating appeared among the pending episodes at %v", y)
	}
	check := func(stage string) {
		t.Helper()
		r.rest()
		if b, h := r.at("在 Bangumi 查看"), r.at("剧集"); b != button || h.Y != section.Y {
			t.Errorf("%s moved the main action or episode heading: %v / %v -> %v / %v", stage, button, section.Y, b, h.Y)
		}
	}
	close(info)
	r.see("展开")
	check("synopsis")
	if y := r.at("春风").Y; y != title.Y {
		t.Errorf("replacing the reserved synopsis moved the title from %v to %v", title.Y, y)
	}
	r.press("更多")
	if !r.menuHas("搁置") {
		t.Fatal(r.Menu())
	}
	close(episodes)
	r.until("episode data", func() bool { return len(r.desk.details[listed(7)].meta.Episodes) == 1 })
	close(art)
	r.until("backdrop", func() bool { return r.desk.backdropFor(listed(7)) == file })
	r.rest()
	if !r.menuHas("搁置") {
		t.Error("loading dismissed the collection menu")
	} else {
		r.CloseMenu()
	}
	check("episodes and artwork")
}

func TestListedArtwork(t *testing.T) {
	release := make(chan struct{})
	r := metadataRig(t, func(req *http.Request) (int, string) {
		switch req.URL.Path {
		case "/v0/subjects/7":
			return 200, `{"id":7,"name":"風","name_cn":"春风","summary":"风吹过山谷。"}`
		case "/v0/episodes":
			select {
			case <-release:
			case <-req.Context().Done():
			}
			return 200, `{"data":[{"id":71,"type":0,"ep":1,"name":"山谷","airdate":"2024-03-04"},{"id":72,"type":0,"ep":2,"name":"河流","airdate":"2024-03-11"}],"total":2}`
		}
		return 404, ""
	})
	file := filepath.Join(r.dir, "still.png")
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 32, 18))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	r.desk.calls.artworkAvailable = func() bool { return true }
	r.desk.calls.fetchSubjectArt = func(_ context.Context, m domain.Metadata) (bool, error) { return m.Subject.ID == 7, nil }
	r.desk.calls.subjectArtwork = func(context.Context, domain.Metadata) (domain.Artwork, error) {
		return domain.Artwork{Backdrop: file}, nil
	}
	r.desk.calls.fetchListedStill = func(_ context.Context, m domain.Metadata, ep int) (domain.Still, error) {
		if len(m.Episodes) != 2 {
			t.Error("asked for a still without the episodes")
		}
		return domain.Still{File: file, Veiled: file}, nil
	}
	r.desk.set(func(p *settings.Settings) { p.Metadata, p.Artwork = true, true })
	showCalendar(r, schedule.Entry{ID: 7, Title: "春风", Weekday: time.Monday})
	r.press("春风")
	r.see("风吹过山谷。") // though the episodes are still on their way
	r.see("正在获取剧集…")
	close(release)
	r.see("3月4日")
	r.see("未看剧照已模糊")
	r.desk.requests.Wait()
	r.rest()
	if r.desk.backdropFor(listed(7)) != file || r.HasText("无文件") || r.HasText("正在获取剧集…") || r.HasText("播放第 1 集") {
		t.Fatalf("listed page: %q", r.Texts())
	}
	if missed := r.Untracked(); len(missed) > 0 {
		t.Errorf("untracked reads: %q", missed)
	}
}

// The next start shows what was there, also without a connection.
func TestListedFromLastTime(t *testing.T) {
	r := metadataRig(t, func(*http.Request) (int, string) { return 503, "" })
	sub := domain.Subject{ID: 7, Title: "春风", Summary: "风吹过山谷。"}
	old := time.Now().Add(-3 * listAge)
	if err := r.app.SaveSeenSubject(t.Context(), sub, old); err != nil {
		t.Fatal(err)
	}
	if err := r.app.SaveSeenEpisodes(t.Context(), 7, []domain.SubjectEpisode{{ID: 71, Kind: domain.EpisodeRegular, Number: 1, Title: "山谷", AirDate: "2024-03-04"}}, old); err != nil {
		t.Fatal(err)
	}
	showCalendar(r, schedule.Entry{ID: 7, Title: "春风", Weekday: time.Monday})
	r.press("春风")
	r.see("风吹过山谷。")
	r.see("山谷")
	r.desk.requests.Wait()
	r.rest()
	if r.HasText("重试") || r.HasText("正在获取剧集…") {
		t.Fatalf("trouble over what is on show: %q", r.Texts())
	}
}
