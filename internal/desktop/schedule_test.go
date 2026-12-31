package desktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/schedule"
	"utsuri/internal/settings"
)

// openWeek shows a week with the series of the library on the days given,
// counted from Monday, each with an episode on that day.
func openWeek(t *testing.T, r *rig, w schedule.Week, days map[string]int) {
	t.Helper()
	r.until("the library", func() bool { return r.desk.shelf.Peek() != nil })
	monday, _ := weekOf(time.Now())
	w.FetchedAt, w.Format = time.Now(), 1<<10
	id := 900
	for _, c := range r.desk.shelf.Peek().cards {
		day, ok := days[c.Series.Title]
		if !ok {
			continue
		}
		id++
		m := domain.Metadata{SeriesID: c.Series.ID, Subject: domain.Subject{ID: id, Title: c.Series.Title}, Origin: domain.OriginManual, CheckedAt: time.Now(), Episodes: []domain.SubjectEpisode{
			{ID: id * 10, Kind: domain.EpisodeRegular, Number: 2, Sort: 2, Title: c.Series.Title + "之二", AirDate: monday.AddDate(0, 0, day).Format(time.DateOnly)},
		}}
		if ok, err := r.app.SaveMetadata(t.Context(), m, "", nil); !ok || err != nil {
			t.Fatal(err)
		}
		wd := (day + 1) % 7
		w.Days[wd] = append(w.Days[wd], schedule.Entry{ID: id, Title: c.Series.Title, Weekday: time.Weekday(wd)})
	}
	r.desk.set(func(p *settings.Settings) { p.Schedule = true })
	r.desk.week.Set(&week{Week: w})
	r.desk.matchWeek()
	r.until("the episodes of the week", func() bool { return len(r.desk.week.Peek().airing) == len(days) })
	r.press("放送日历")
	r.rest()
}

func dayLabel(day int) string {
	monday, today := weekOf(time.Now())
	date := monday.AddDate(0, 0, day)
	name := weekdays[date.Weekday()]
	if day == today {
		name = "今天"
	}
	return fmt.Sprintf("%d 月 %d 日，%s", date.Month(), date.Day(), name)
}

func TestCalendarDelaysInputWithTheCards(t *testing.T) {
	r := newRig(t)
	r.see("添加番剧文件夹")
	day := time.Now().Weekday()
	w := schedule.Week{FetchedAt: time.Now()}
	w.Days[day] = []schedule.Entry{{ID: 71, Title: "初夏", Weekday: day}}
	r.desk.set(func(p *settings.Settings) { p.Schedule = true })
	r.desk.week.Set(&week{Week: w})
	r.press("放送日历")
	r.until("first card", func() bool { return r.shows("初夏") })
	card, _ := r.AccessNamed("初夏")
	r.RightClickAt(card.Bounds.Center())
	if !card.Disabled || len(r.Menu()) != 0 {
		t.Fatal("a card handled input before unfolding")
	}
	r.rest()
	r.RightClickAt(r.at("初夏").Center())
	if len(r.Menu()) == 0 {
		t.Fatal("a visible card did not accept input")
	}
}

func TestCalendarDays(t *testing.T) {
	r := newRig(t, "海雾", "夏影", "山谷")
	var w schedule.Week
	w.Days[time.Monday] = []schedule.Entry{
		{ID: 1, Title: "少人看", Doing: 40, Score: 9.9, Votes: 3}, {ID: 2, Title: "多人看", Doing: 23456, Score: 7.94, Votes: 60},
	}
	w.Days[time.Thursday] = []schedule.Entry{{ID: 3, Title: "周四的番", Doing: 100}}
	openWeek(t, r, w, map[string]int{"海雾": 0, "夏影": 3})
	_, today := weekOf(time.Now())
	if v, ok := r.AccessNamed(dayLabel(today)); !ok || v.Role != ui.RoleRadio || r.desk.day.Peek() != today {
		t.Fatalf("the calendar opens on day %d, want %d", r.desk.day.Peek(), today)
	}
	r.press(dayLabel(0))
	r.see("海雾之二")
	r.see("第 2 集")
	r.see("其他 2 部")
	r.see("7.9 分　2.3 万人在看")
	r.see("40 人在看") // three votes make no score
	r.rest()
	first, _ := r.AccessNamed("多人看")
	second, _ := r.AccessNamed("少人看")
	if first.Bounds.X >= second.Bounds.X || first.Bounds.Y != second.Bounds.Y {
		t.Errorf("order by viewers: %v, %v", first.Bounds, second.Bounds)
	}
	if r.HasText("周四的番") {
		t.Error("two days at once")
	}
	r.press(dayLabel(3))
	r.see("夏影之二")
	if r.HasText("多人看") {
		t.Error("the day before stays")
	}
	r.press(dayLabel(1))
	r.see("这一天没有放送")
	r.rest()
	r.press(dayLabel(3))
	r.press("周四的番")
	r.until("its page", func() bool { return r.desk.at.Peek().page == pageSeries })
	r.rest()
	r.press("返回")
	r.see("夏影之二") // and not today
	r.press("首页")
	r.rest()
	r.press("放送日历")
	if r.desk.day.Peek() != today {
		t.Error("the calendar does not start over on today")
	}
	if missed := r.Untracked(); len(missed) > 0 {
		t.Errorf("untracked reads: %q", missed)
	}
}

func TestCalendarStates(t *testing.T) {
	r := newRig(t, "海雾")
	// Opening on an empty day must not delay the next day's actions.
	_, today := weekOf(time.Now())
	day := (today + 1) % 7
	openWeek(t, r, schedule.Week{}, map[string]int{"海雾": day})
	r.press(dayLabel(day))
	r.see("播放")
	r.press("播放《海雾》")
	m := <-r.mocks
	r.until("the episode", func() bool { return len(m.State().Opens) == 1 })
	r.rest() // The mock can open before the player controls have appeared.
	r.press("返回")
	r.until("the calendar", func() bool { return r.desk.player.Peek() == nil })
	r.rest()
	e := r.desk.week.Peek().airing[901]
	r.desk.watched(true, e.Local.Episode.ID)
	r.see("看过")
	if r.HasText("播放") {
		t.Error("a watched episode asks to be played")
	}

	r.desk.week.Set(&week{Week: schedule.Week{FetchedAt: time.Now()}})
	r.see("本周暂无放送")
	r.desk.week.Set(&week{busy: true})
	r.Advance(100 * time.Millisecond)
	if _, ok := r.AccessNamed(dayLabel(4)); !ok || r.HasText("加载失败") {
		t.Error("the days wait for the rest")
	}
	r.desk.week.Set(&week{failed: domain.E(domain.CodeUnavailable, "", nil)})
	r.see("加载失败")
}

func TestCalendarTracksMissingEpisodeThroughReconnect(t *testing.T) {
	r := newRig(t, "海雾", "夏影")
	_, today := weekOf(time.Now())
	openWeek(t, r, schedule.Week{}, map[string]int{"海雾": today})
	r.see("播放《海雾》")
	root, away := filepath.Join(r.dir, "media"), filepath.Join(r.dir, "away")
	missing := filepath.Join(r.dir, "missing")
	for _, step := range []struct{ from, to, want string }{
		{filepath.Join(root, "海雾 (2024)"), missing, "文件缺失"},
		{root, away, "硬盘未连接"},
		{away, root, "文件缺失"},
		{missing, filepath.Join(root, "海雾 (2024)"), "播放《海雾》"},
	} {
		r.moveAndRescan(step.from, step.to)
		if !r.HasExactText(step.want) {
			t.Errorf("want %q on the same day, got %q", step.want, r.Texts())
		}
	}
}

func TestCalendarFollows(t *testing.T) {
	r := newRig(t)
	monday, _ := weekOf(time.Now())
	d := r.desk
	v := show{entry: schedule.Entry{ID: 7}, followed: true}
	d.week.Set(&week{Week: schedule.Week{FetchedAt: time.Now()}})
	for _, c := range []struct {
		episode domain.FollowEpisode
		want    airState
	}{
		{domain.FollowEpisode{State: domain.FollowWaiting}, airAwaited},
		{domain.FollowEpisode{State: domain.FollowOffered, Candidates: []domain.TorrentRelease{{Hash: "a"}}}, airOffered},
		{domain.FollowEpisode{State: domain.FollowTaken, Hash: "b"}, airLoading},
		{domain.FollowEpisode{State: domain.FollowTaken, Hash: "gone"}, airUnknown},
		{domain.FollowEpisode{State: domain.FollowSkipped}, airUnknown},
	} {
		c.episode.Number, c.episode.AirDate = 5, monday.AddDate(0, 0, -1).Format(time.DateOnly)
		d.follows.list.Set(makeFollowList([]domain.Follow{{Subject: domain.Subject{ID: 7}, Episodes: []domain.FollowEpisode{c.episode}}}))
		d.downloads.list.Set(&downloadList{items: []domain.Download{{Hash: "b", State: domain.DownloadRunning}}})
		if got := d.weekly(v, monday); got.state != c.want || got.number != 5 {
			t.Errorf("%s: %+v, want %d", c.episode.State, got, c.want)
		}
	}
	// What the library has counts before what the follow says.
	path := []domain.AssetView{{Path: "x"}}
	for _, c := range []struct {
		local domain.EpisodeView
		want  airState
	}{{domain.EpisodeView{Assets: path}, airReady}, {domain.EpisodeView{Assets: []domain.AssetView{{}}}, airMissing}, {domain.EpisodeView{Watch: domain.EpisodeWatch{Watched: true}}, airSeen}} {
		d.week.Set(&week{Week: schedule.Week{FetchedAt: time.Now()}, airing: map[int]app.SeasonEpisode{7: {Number: 5, Local: &c.local}}})
		if got := d.weekly(v, monday); got.state != c.want {
			t.Errorf("%+v, want %d", got, c.want)
		}
	}
}

func TestCalendarCovers(t *testing.T) {
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 4, 6))); err != nil {
		t.Fatal(err)
	}
	var asked atomic.Int32
	r := metadataRig(t, func(req *http.Request) (int, string) {
		asked.Add(1)
		if req.URL.Path == "/a" {
			return 200, picture.String()
		}
		return 404, ""
	})
	r.SetReduceMotion(true)
	var w schedule.Week
	w.Days[time.Monday] = []schedule.Entry{{ID: 1, Title: "甲", Cover: "https://lain.bgm.tv/a"}, {ID: 2, Title: "乙", Cover: "https://lain.bgm.tv/b"}}
	w.Days[time.Tuesday] = []schedule.Entry{{ID: 3, Title: "丙", Cover: "https://lain.bgm.tv/c"}, {ID: 4, Title: "丁"}}
	openWeek(t, r, w, nil)
	r.press(dayLabel(0))
	state := func(e schedule.Entry) calendarCover { return r.desk.calendarCover(e.Cover).Peek() }
	r.until("the covers of Monday", func() bool {
		return state(w.Days[time.Monday][0]).file != "" && state(w.Days[time.Monday][1]).missing
	})
	r.rest()
	if v, _ := r.AccessNamed("乙"); v.Bounds.H < 200 {
		t.Errorf("one cover is enough for a wall of them: %v", v.Bounds)
	}
	r.press(dayLabel(1))
	r.until("no cover on Tuesday", func() bool { return state(w.Days[time.Tuesday][0]).missing })
	r.rest()
	if v, _ := r.AccessNamed("丙"); v.Bounds.H != 76 {
		t.Errorf("without any cover there are cards: %v", v.Bounds)
	}
	n := asked.Load()
	r.press(dayLabel(0))
	r.press(dayLabel(1))
	r.rest()
	r.desk.requests.Wait()
	if asked.Load() != n {
		t.Error("asks again for what is known")
	}
	for _, size := range [][2]float32{{900, 600}, {1440, 900}} {
		r.Resize(size[0], size[1])
		r.Image()
	}
	if missed := r.Untracked(); len(missed) > 0 {
		t.Errorf("untracked reads: %q", missed)
	}
}

func TestCalendarShowsCacheWhileRefreshing(t *testing.T) {
	var started atomic.Bool
	answer := make(chan struct{})
	r := newFollowRig(t, followRigOpts{
		names: []string{"纸船"},
		bangumiFn: func(req *http.Request) (int, string) {
			if req.URL.Path != "/calendar" {
				return 404, ""
			}
			started.Store(true)
			select {
			case <-answer:
				return 200, `[{"weekday":{"id":1},"items":[{"id":8,"name":"新来的番"}]}]`
			case <-req.Context().Done():
				return 503, ""
			}
		},
	}).rig
	w := schedule.Week{FetchedAt: time.Now().Add(-24 * time.Hour)}
	w.Days[time.Monday] = []schedule.Entry{{ID: 7, Title: "上次的番", Weekday: time.Monday}}
	data, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.dir, "schedule.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	r.desk.set(func(p *settings.Settings) { p.Schedule = true })
	r.desk.loadWeek(false)
	r.until("refresh started", started.Load)
	r.press("放送日历")
	r.desk.day.Set(0)
	r.rest()
	if !r.HasText("上次的番") || !r.desk.week.Peek().busy {
		t.Fatal("refresh left the calendar empty despite a cached schedule")
	}
	close(answer)
	r.see("新来的番")
	r.rest()
	if r.desk.week.Peek().busy || r.HasText("上次的番") || r.desk.day.Peek() != 0 {
		t.Fatal("refresh did not replace the data in place")
	}
}

func TestCalendarDoesNotAnnounceAnEmptyCacheDuringRefresh(t *testing.T) {
	var started atomic.Bool
	done := make(chan struct{})
	defer close(done)
	r := newFollowRig(t, followRigOpts{bangumiFn: func(req *http.Request) (int, string) {
		if req.URL.Path != "/calendar" {
			return 404, ""
		}
		started.Store(true)
		<-done
		return 200, "[]"
	}}).rig
	data, err := json.Marshal(schedule.Week{FetchedAt: time.Now().Add(-24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.dir, "schedule.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	r.desk.set(func(p *settings.Settings) { p.Schedule = true })
	r.desk.loadWeek(false)
	r.until("refresh started", started.Load)
	r.press("放送日历")
	r.rest()
	if r.HasText("本周暂无放送") || !r.shows(dayLabel(2)) {
		t.Error("empty cache displaced the day controls")
	}
}

func TestCalendarIgnoresCanceledRefreshAfterReopening(t *testing.T) {
	var count atomic.Int32
	reply := make(chan struct{})
	release := sync.OnceFunc(func() { close(reply) })
	defer release()
	r := newFollowRig(t, followRigOpts{bangumiFn: func(req *http.Request) (int, string) {
		if req.URL.Path != "/calendar" {
			return 404, ""
		}
		if count.Add(1) == 1 {
			<-reply // The server already sent the old answer when we turned it off.
			return 200, `[{"weekday":{"id":1},"items":[{"id":7,"name":"旧一季"}]}]`
		}
		return 200, `[{"weekday":{"id":1},"items":[{"id":8,"name":"新一季"}]}]`
	}}).rig
	enable := func(on bool) {
		r.desk.set(func(p *settings.Settings) { p.Schedule = on })
		r.desk.loadWeek(false)
	}
	enable(true)
	r.until("first refresh", func() bool { return count.Load() == 1 })
	enable(false)
	enable(true)
	r.until("second refresh", func() bool { return count.Load() == 2 && !r.desk.week.Peek().busy })
	release()
	r.desk.requests.Wait()
	r.rest()
	latest := func(w schedule.Week) bool {
		return len(w.Days[time.Monday]) == 1 && w.Days[time.Monday][0].ID == 8
	}
	if !latest(r.desk.week.Peek().Week) {
		t.Error("a canceled refresh replaced the new season")
	}
	if cached, ok := r.desk.Schedule.Cached(); !ok || !latest(cached) {
		t.Error("a canceled refresh replaced the new season on disk")
	}
}

func TestCalendarRefreshFails(t *testing.T) {
	var up atomic.Bool
	fr := newFollowRig(t, followRigOpts{bangumiFn: func(req *http.Request) (int, string) {
		if req.URL.Path == "/calendar" && up.Load() {
			return 200, `[{"weekday":{"id":1},"items":[{"id":8,"name":"新来的番"}]}]`
		}
		return 503, ""
	}})
	r := fr.rig
	up.Store(true)
	r.desk.set(func(p *settings.Settings) { p.Schedule = true })
	r.desk.loadWeek(true)
	r.press("放送日历")
	r.until("the week", func() bool { w := r.desk.week.Peek(); return w != nil && !w.busy })
	r.desk.day.Set(0)
	r.see("新来的番")
	up.Store(false)
	r.rest()
	r.press("刷新")
	r.see("刷新失败，请检查网络")
	r.see("新来的番")
	r.rest()
	up.Store(true)
	r.press("重试")
	r.until("the second try", func() bool { w := r.desk.week.Peek(); return !w.busy && w.failed == nil })
}

// A day without shows turns the page gray; the same cover then colors it again.
func TestCalendarTintComesBack(t *testing.T) {
	r := newRig(t, "海雾")
	file := filepath.Join(t.TempDir(), "cover.png")
	img := image.NewRGBA(image.Rect(0, 0, 40, 60))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{200, 40, 40, 255}), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	const address = "https://example.test/cover.png"
	r.desk.calendarCover(address).Set(calendarCover{file: file})
	var w schedule.Week
	w.Days[time.Monday] = []schedule.Entry{{ID: 1, Title: "有封面", Cover: address}}
	openWeek(t, r, w, nil)
	behind := func(day int) color.RGBA {
		r.press(dayLabel(day))
		r.desk.requests.Wait()
		r.rest()
		return r.Image().RGBAAt(1430, 6)
	}
	tinted, gray := behind(0), behind(1)
	if tinted == gray {
		t.Fatalf("the cover does not color the page: %v", tinted)
	}
	if got := behind(0); got != tinted {
		t.Errorf("the color behind is %v, was %v", got, tinted)
	}
}
