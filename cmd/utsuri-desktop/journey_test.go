//go:build mpv && darwin

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/bangumi"
	"utsuri/internal/danmaku"
	"utsuri/internal/desktop"
	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/parser"
	"utsuri/internal/playback"
	"utsuri/internal/playback/mpv"
	"utsuri/internal/probe"
	"utsuri/internal/schedule"
	"utsuri/internal/settings"
	"utsuri/internal/store/sqlite"
	"utsuri/internal/testmedia"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type journey struct {
	*testing.T
	*ui.Tester
	desk     *desktop.Desk
	db       *sqlite.Store
	data     string
	files    testmedia.Library
	close    func()
	pictures map[[2]int]int
	popup    []*mygo.MenuItem
	dismiss  func()
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func launch(t *testing.T, data string, video mpv.Video, network transport) *journey {
	t.Helper()
	j := &journey{T: t, data: data, pictures: make(map[[2]int]int)}
	db, err := sqlite.Open(t.Context(), filepath.Join(data, "library.db"), sqlite.Options{Key: parser.MatchKey})
	check(t, err)
	j.db = db
	j.close = sync.OnceFunc(func() {
		if j.desk != nil {
			j.desk.Close()
		}
		if j.Tester != nil {
			j.Tester.Close()
		}
		check(t, db.Close())
	})
	t.Cleanup(j.close)
	prefs, err := settings.Open(filepath.Join(data, "settings.json"))
	check(t, err)
	if network == nil {
		network = func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") }
	}
	client := &http.Client{Transport: network}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ffprobe := tool("ffprobe")
	if ffprobe == "" {
		t.Fatal("ffprobe is required")
	}
	prober := probe.NewFFprobe(ffprobe)
	var surfaces screens
	deps := app.Deps{Catalog: db, Store: db, Prober: prober, Logger: log,
		Scanner: &library.Scanner{Store: db, Parse: parser.ParseFolder, Prober: prober},
		Bangumi: &bangumi.Client{HTTP: client}, Bilibili: &danmaku.Bilibili{HTTP: client}, CoverDir: filepath.Join(data, "covers"),
		Engine: func() (playback.Backend, error) {
			b, err := mpv.Open(mpv.Options{Video: video, Audio: mpv.AudioNull, SubtitleScale: float64(prefs.Get().SubtitleScale) / 100})
			if err != nil {
				t.Log(err)
				return nil, err
			}
			surfaces.set(b.Surface())
			return b, nil
		}}
	j.desk = desktop.New(desktop.Host{App: app.New(deps), Settings: prefs, Logger: log, Schedule: schedule.New(data, client),
		Screen: func() desktop.Screen {
			s := surfaces.get()
			if s != nil {
				return &observedScreen{Screen: s, pictures: j.pictures}
			}
			return s
		},
		PopupMenu: func(items []*mygo.MenuItem, _ ui.Point, closed func()) {
			j.popup, j.dismiss = items, closed
		},
		PickFolder: func() string { return j.files.Media }, PickSubtitle: func() string { return "" },
		Reveal: func(string) {}, ToggleFullScreen: func() {}, OpenSettings: func() {}, ShowMain: func() {},
	})
	j.Tester = ui.NewTester(j.desk.View, 1440, 900)
	return j
}

func (j *journey) until(what string, ok func() bool) {
	j.Helper()
	tick := time.NewTicker(16 * time.Millisecond)
	defer tick.Stop()
	limit := time.NewTimer(18 * time.Second)
	defer limit.Stop()
	for {
		j.Frame()
		if ok() {
			return
		}
		select {
		case <-tick.C:
		case <-limit.C:
			j.Fatalf("waiting for %s, window %q", what, j.Texts())
		}
	}
}

func (j *journey) see(s string) { j.Helper(); j.until(s, func() bool { return j.HasText(s) }) }

func (j *journey) click(s string) {
	j.Helper()
	j.until(s, func() bool { _, ok := j.AccessNamed(s); return ok || j.HasText(s) })
	// Finish transitions on the simulated UI clock before hit testing.
	j.Advance(500 * time.Millisecond)
	check(j.T, j.Click(s))
}

// Find by section because subtitles and audio can share a language label.
func (j *journey) popupRadio(button, section string, match func(string) bool) *mygo.MenuItem {
	j.Helper()
	j.click(button)
	j.until(button+" menu", func() bool { return j.dismiss != nil })
	var group string
	for _, item := range j.popup {
		if item.Disabled {
			group = item.Label
		} else if item.Type == mygo.MenuItemRadio && group == section && match(item.Label) {
			return item
		}
	}
	j.Fatalf("no matching %s choice in %s", section, button)
	return nil
}

func (j *journey) closePopup() {
	j.Helper()
	j.dismiss()
	j.popup, j.dismiss = nil, nil
	j.Frame()
}

func (j *journey) add(offline bool) {
	j.Helper()
	var err error
	j.files, err = testmedia.NewLibrary(j.Context(), j.TempDir())
	check(j.T, err)
	if offline {
		j.files.Media = j.files.Offline
	}
	j.click("添加文件夹")
	j.see("新添加")
}

func start(t *testing.T) *journey {
	t.Helper()
	j := launch(t, t.TempDir(), mpv.VideoNull, nil)
	j.add(false)
	j.click("暂不")
	return j
}

func (j *journey) open(title string) {
	j.Helper()
	j.click("追番")
	j.click(title + "，未看")
	j.click("播放第 1 集")
}

func (j *journey) playing() {
	j.Helper()
	j.until("advancing playback", func() bool { return j.HasText("0:01") || j.HasText("0:02") })
}

func (j *journey) drag(f float32) {
	j.Helper()
	a, ok := j.AccessNamed("播放位置")
	if !ok {
		j.Fatal(j.Texts())
	}
	b := a.Bounds
	j.Drag(ui.Point{X: b.X + 10, Y: b.Y + b.H/2}, ui.Point{X: b.X + b.W*f, Y: b.Y + b.H/2})
	j.MoveTo(ui.Point{X: 500, Y: 300})
}

func (j *journey) midpoint() {
	j.Helper()
	j.drag(.5)
	j.until("playback past the seek target", func() bool { return j.HasText("0:17") || j.HasText("0:18") })
}

func (j *journey) history() domain.WatchHistory {
	j.Helper()
	h, err := j.db.History(j.Context(), 1, 0)
	check(j.T, err)
	if len(h) == 0 {
		j.Fatal("missing playback history")
	}
	return h[0].History
}

func (j *journey) resume() {
	j.Helper()
	j.see("继续播放")
	h := j.history()
	p, err := j.db.Progress(j.Context(), h.AssetID)
	check(j.T, err)
	if h.Reason != domain.EndStopped || p == nil || p.Position < 16*time.Second || p.Position > 20*time.Second || p.Completed {
		j.Fatalf("history %+v progress %+v", h, p)
	}
	j.click("继续播放")
	j.see(fmt.Sprintf("0:%02d", int(p.Position/time.Second)+1))
	next := j.history()
	if next.ID == h.ID || next.AssetID != h.AssetID || next.StartPos != p.Position {
		j.Fatalf("resumed %+v from %+v", next, p)
	}
}

func TestJourneyQuit(t *testing.T) {
	j := start(t)
	j.open("灯塔来信")
	j.playing()
	j.midpoint()
	j.close()
	launch(t, j.data, mpv.VideoNull, nil).resume()
}

func TestJourneyWatch(t *testing.T) {
	j := start(t)
	j.open("灯塔来信")
	j.playing()
	j.drag(1)
	j.see("立即播放")
	h := j.history()
	checkWatch := func(h domain.WatchHistory, want bool) {
		t.Helper()
		if h.EpisodeID == nil || h.Reason != domain.EndEOF {
			t.Fatalf("history %+v", h)
		}
		ep, err := j.db.EpisodeByID(t.Context(), *h.EpisodeID)
		check(t, err)
		if ep.Watch.Watched != want {
			t.Fatalf("watch %+v after %+v", ep.Watch, h)
		}
	}
	checkWatch(h, false)
	j.click("立即播放")
	j.playing()
	speed := j.popupRadio("倍速", "", func(label string) bool { return label == "3×" })
	speed.Click(speed, nil)
	j.closePopup()
	j.until("triple speed", func() bool { return j.HasText("3×") && !j.HasText("1.5×") })
	j.see("灯塔来信，已看完")
	next := j.history()
	if next.AssetID == h.AssetID {
		t.Fatal("same episode")
	}
	checkWatch(next, true)
	checkWatch(h, false)
}

func TestJourneyOffline(t *testing.T) {
	j := launch(t, t.TempDir(), mpv.VideoNull, nil)
	j.add(true)
	j.click("暂不")
	j.click("追番")
	j.click("远方的岛，未看")
	j.see("第 2 集")
	cards, err := j.db.Series(t.Context(), domain.SeriesQuery{})
	check(t, err)
	if len(cards) != 1 {
		t.Fatal(cards)
	}
	episodes := func() []domain.EpisodeView {
		eps, err := j.db.Episodes(t.Context(), cards[0].Series.ID)
		check(t, err)
		if len(eps) != 2 {
			t.Fatal(eps)
		}
		return eps
	}
	before := episodes()
	for _, ep := range before {
		if len(ep.Assets) != 1 || ep.Assets[0].Path == "" || ep.Assets[0].Asset.Info.Duration.Round(time.Second) != 32*time.Second {
			t.Fatalf("scanned episode %+v", ep)
		}
	}
	root := j.files.Offline
	for _, online := range []bool{false, true} {
		from, to := root, root+".away"
		if online {
			from, to = to, from
		}
		check(t, os.Rename(from, to))
		j.desk.Rescan()
		if online {
			j.until("disk reconnected", func() bool { return !j.HasText("硬盘未连接") && j.HasText("播放第 1 集") })
		} else {
			j.see("硬盘未连接")
		}
		roots, err := j.db.Roots(t.Context())
		check(t, err)
		if len(roots) != 1 || roots[0].Online != online {
			t.Fatal(roots)
		}
		for i, e := range episodes() {
			if e.Episode.ID != before[i].Episode.ID || len(e.Assets) != 1 || e.Assets[0].Asset.ID != before[i].Assets[0].Asset.ID || (e.Assets[0].Path != "") != online {
				t.Fatalf("online %v episode %+v", online, e)
			}
		}
	}
	j.click("播放第 1 集")
	j.playing()
}

func TestJourneyMetadata(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var waiting, offline atomic.Bool
	j := launch(t, t.TempDir(), mpv.VideoNull, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v0/search/subjects" {
			return nil, errors.New("unexpected request")
		}
		if ctx.Err() != nil {
			offline.Store(true)
			return nil, errors.New("no connection")
		}
		waiting.Store(true)
		select {
		case <-r.Context().Done():
			return nil, r.Context().Err()
		case <-ctx.Done():
			return nil, context.DeadlineExceeded
		}
	})
	j.add(false)
	j.click("开启")
	j.until("metadata request", waiting.Load)
	j.open("灯塔来信")
	j.playing()
	cancel()
	j.until("offline request", offline.Load)
	j.midpoint()
	j.Key(0, ui.KeyN)
	j.see("第 2 集")
	j.playing()
}

func (j *journey) leave() {
	j.Helper()
	j.click("返回")
	j.until("series detail", func() bool { _, ok := j.AccessNamed("播放位置"); return !ok && j.HasText("第 2 集") })
	j.Advance(time.Second)
}

func TestJourneyContinue(t *testing.T) {
	j := start(t)
	// Home promotes the latest item to the hero and lists older resumes below.
	j.open("灯塔来信")
	j.playing()
	j.midpoint()
	j.leave()
	j.click("返回")
	j.see("全部")
	j.open("星の旅")
	j.playing()
	j.midpoint()
	first := j.history()
	j.Key(0, ui.KeyN)
	j.see("第 2 集")
	j.playing()
	second := j.history()
	if second.AssetID == first.AssetID || second.EpisodeID == nil || first.EpisodeID == nil || *second.EpisodeID == *first.EpisodeID {
		t.Fatalf("next %+v after %+v", second, first)
	}
	j.midpoint()
	j.leave()
	j.click("返回")
	j.see("全部")
	j.click("首页")
	j.until("latest episode on home", func() bool { return j.HasText("第 2 集") && j.HasText("继续播放") })
	j.resume()
}

func TestJourneyCorrupt(t *testing.T) {
	j := start(t)
	bad, err := j.db.AssetByPath(t.Context(), j.files.Corrupt)
	check(t, err)
	eps, err := j.db.EpisodesOfAsset(t.Context(), bad.Asset.ID)
	check(t, err)
	if len(eps) == 0 {
		pending, err := j.db.Pending(t.Context())
		check(t, err)
		j.click(fmt.Sprintf("%d 个文件待确认", len(pending)))
		j.see(filepath.Base(j.files.Corrupt))
		j.click("直接播放")
	} else {
		card, err := j.db.SeriesByID(t.Context(), eps[0].SeriesID)
		check(t, err)
		j.open(card.Series.Title)
	}
	j.see("重试")
	j.until("playback error", func() bool { return strings.Contains(strings.Join(j.Texts(), " "), "无法播放") })
	j.click("返回")
	j.until("exit failed player", func() bool { return !j.HasText("重试") })
	cards, err := j.db.Series(t.Context(), domain.SeriesQuery{})
	check(t, err)
	for _, c := range cards {
		if c.Watched != 0 {
			t.Fatalf("watched after open failure %+v", c)
		}
	}
	p, err := j.db.Progress(t.Context(), bad.Asset.ID)
	check(t, err)
	if p != nil && (p.Completed || p.Position != 0) {
		t.Fatal(p)
	}
	j.open("灯塔来信")
	j.playing()
	if j.history().AssetID == bad.Asset.ID {
		t.Fatal("failed asset still active")
	}
}

func (j *journey) radio(what string, match func(ui.AccessInfo) bool) ui.AccessInfo {
	j.Helper()
	var found ui.AccessInfo
	j.until(what, func() bool {
		for _, a := range j.AccessAll() {
			if a.Role == ui.RoleRadio && match(a) {
				found = a
				return true
			}
		}
		return false
	})
	return found
}

func TestJourneyVersionsAndTracks(t *testing.T) {
	j := start(t)
	j.open("海雾与口琴")
	j.playing()
	first := j.history()
	j.click("选集")
	j.see("版本")
	j.Advance(500 * time.Millisecond)
	other := j.radio("alternate version", func(a ui.AccessInfo) bool {
		return !a.Checked && (strings.Contains(a.Name, "720p") || strings.Contains(a.Name, "1080p"))
	})
	j.ClickAt(other.Bounds.Center())
	j.until("version switch", func() bool { return j.history().AssetID != first.AssetID })
	second := j.history()
	if first.EpisodeID == nil || second.EpisodeID == nil || *first.EpisodeID != *second.EpisodeID {
		t.Fatalf("changed episodes %+v %+v", first, second)
	}
	j.click("选集")
	j.radio("selected version", func(a ui.AccessInfo) bool { return a.Checked && a.Name == other.Name })
	j.Key(0, ui.KeyEscape)
	j.leave()
	j.click("返回")
	j.see("全部")
	j.open("灯塔来信")
	j.playing()
	id := j.history().AssetID
	choose := func(section string, match func(string) bool) {
		t.Helper()
		item := j.popupRadio("字幕和音轨", section, match)
		item.Click(item, nil)
		j.closePopup()
		// Reopen after the command, checking a fresh snapshot from mpv.
		selected := j.popupRadio("字幕和音轨", section, match)
		if !selected.Checked {
			t.Fatalf("%s: %q not selected", section, selected.Label)
		}
		j.closePopup()
	}
	choose("音轨", func(label string) bool { return strings.HasPrefix(label, "英语") })
	choose("字幕", func(label string) bool { return label == "关闭" })
	choose("字幕", func(label string) bool { return label != "关闭" && !strings.HasSuffix(label, "（外挂）") })
	choose("字幕", func(label string) bool { return strings.HasSuffix(label, "（外挂）") })
	prefs, err := j.db.Prefs(t.Context(), id)
	check(t, err)
	if prefs.AudioLang != "eng" || prefs.SubtitleOff || filepath.Ext(prefs.SubtitlePath) != ".ass" {
		t.Fatalf("track preferences %+v", prefs)
	}
}

// Count only pictures consumed by the desktop, without taking a frame away from it.
type observedScreen struct {
	desktop.Screen
	pictures map[[2]int]int
}

func (s *observedScreen) Frame(now time.Time) (ui.VideoPicture, bool, bool) {
	pic, fresh, ok := s.Screen.Frame(now)
	if ok && fresh && pic != (ui.VideoPicture{}) {
		w, h := s.Size()
		s.pictures[[2]int{w, h}]++
	}
	return pic, fresh, ok
}

func TestJourneyResize(t *testing.T) {
	j := launch(t, t.TempDir(), mpv.VideoSurface, nil)
	j.add(false)
	j.click("暂不")
	j.open("灯塔来信")
	for _, size := range [][2]int{{1440, 900}, {960, 640}, {1280, 720}} {
		j.Resize(float32(size[0]), float32(size[1]))
		j.until(fmt.Sprint("fresh pictures at ", size), func() bool {
			if j.HasText("重试") {
				t.Fatal(j.Texts())
			}
			return j.pictures[size] >= 3
		})
	}
}
