package desktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/bangumi"
	"utsuri/internal/domain"
	"utsuri/internal/schedule"
	"utsuri/internal/settings"
)

// searched is one request to look for series.
type searched struct {
	Keyword string
	Sort    string
	Filter  struct {
		AirDate []string `json:"air_date"`
		Tag     []string
	}
	offset int
	gone   <-chan struct{} // closes when nobody waits any more
}

type searchHit struct {
	id    int
	title string
	cover string
}

// exploreRig answers searches with f, whose error is a status.
type exploreRig struct {
	*rig
	mu    sync.Mutex
	asked []searched
}

func (r *exploreRig) requests() []searched {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.asked)
}

func newExploreRig(t *testing.T, f func(searched) (total int, hits []searchHit, status int), names ...string) *exploreRig {
	t.Helper()
	er := &exploreRig{}
	var cover bytes.Buffer
	if err := png.Encode(&cover, painted(color.RGBA{60, 90, 200, 255})); err != nil {
		t.Fatal(err)
	}
	answer := func(status int, data []byte) *http.Response {
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(data))}
	}
	transport := testRoundTripper(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Host, "bgm.tv") && strings.HasSuffix(req.URL.Path, ".jpg") {
			return answer(200, cover.Bytes()), nil
		}
		if req.URL.Path != "/v0/search/subjects" {
			return answer(404, nil), nil
		}
		var v searched
		if err := json.NewDecoder(req.Body).Decode(&v); err != nil {
			return nil, err
		}
		v.offset, _ = strconv.Atoi(req.URL.Query().Get("offset"))
		v.gone = req.Context().Done()
		er.mu.Lock()
		er.asked = append(er.asked, v)
		er.mu.Unlock()
		total, hits, status := f(v)
		items := []map[string]any{}
		for _, h := range hits {
			items = append(items, map[string]any{"id": h.id, "name": h.title, "date": "2021-05-03", "images": map[string]string{"common": h.cover},
				"rating": map[string]any{"score": 8.1, "total": 12345}, "collection": map[string]any{"doing": 77}})
		}
		data, err := json.Marshal(map[string]any{"total": total, "data": items})
		if err != nil {
			return nil, err
		}
		return answer(status, data), nil
	})
	er.rig = newRigWith(t, func(deps *app.Deps, media string) {
		dir := filepath.Dir(media)
		deps.Bangumi = &bangumi.Client{HTTP: &http.Client{Transport: transport}}
		deps.CoverDir, deps.BrowseDir = filepath.Join(dir, "covers"), filepath.Join(dir, "explore")
	}, names...)
	return er
}

// open shows the page with w on the schedule.
func (r *exploreRig) open(w schedule.Week) {
	r.Helper()
	w.FetchedAt, w.Format = time.Now(), 1<<10
	data, err := json.Marshal(w)
	if err != nil {
		r.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.dir, "schedule.json"), data, 0o600); err != nil {
		r.Fatal(err)
	}
	r.until("the library", func() bool { return r.desk.shelf.Peek() != nil })
	r.press("探索")
	r.see("探索未开启")
	r.press("开启")
	r.until("the season", func() bool { _, ok := r.AccessNamed(seasonLabel(0)); return ok })
	r.rest()
}

func (r *exploreRig) named(name string) bool { _, ok := r.AccessNamed(name); return ok }

func (r *exploreRig) wait(name string) {
	r.Helper()
	r.until(name, func() bool { return r.named(name) })
}

func seasonLabel(back int) string {
	q := quarterAt(time.Now()).add(-back)
	return fmt.Sprintf("%d 年%s季", q.year, q.season())
}

func TestExploreCurrentSeason(t *testing.T) {
	r := newExploreRig(t, func(searched) (int, []searchHit, int) { return 0, nil, 200 }, "海雾与口琴")
	var w schedule.Week
	w.Days[time.Monday] = []schedule.Entry{
		{ID: 1, Title: "少人看的好番", Score: 8.8, Votes: 900, Doing: 1200},
		{ID: 2, Title: "海雾与口琴", Score: 7.1, Votes: 800, Doing: 23456},
		{ID: 3, Title: "两个人打分的番", Score: 10, Votes: 2, Doing: 40},
	}
	r.open(w)
	r.wait("海雾与口琴，在追番里")
	r.see("7.1 分　2.3 万人在看")
	place := func(name string) float32 { v, _ := r.AccessNamed(name); return v.Bounds.X }
	if place("海雾与口琴，在追番里") > place("少人看的好番") {
		t.Error("not in the order of who watches")
	}
	if r.HasText("10.0 分") {
		t.Error("two votes make a score")
	}
	r.press("评分")
	r.rest()
	if place("海雾与口琴，在追番里") < place("少人看的好番") || r.named("两个人打分的番") {
		t.Error("not in the order of scores")
	}
	if n := len(r.requests()); n != 0 {
		t.Errorf("%d requests for what the schedule has", n)
	}
	r.press("海雾与口琴，在追番里")
	r.see("第 3 集")
	r.rest()
	r.press("返回")
	r.wait("少人看的好番")
}

// Agreeing to the calendar is agreeing to send nothing.
func TestExploreAsksBeforeItSends(t *testing.T) {
	r := newExploreRig(t, func(searched) (int, []searchHit, int) { return 1, []searchHit{{1, "一", ""}}, 200 })
	r.until("the library", func() bool { return r.desk.shelf.Peek() != nil })
	r.desk.set(func(p *settings.Settings) { p.Schedule = true })
	r.desk.week.Set(&week{Week: schedule.Week{FetchedAt: time.Now(), Format: 1 << 10}})
	r.press("探索")
	r.see("探索未开启")
	if r.named(seasonLabel(1)) {
		t.Error("the seasons are open without consent")
	}
	r.press("开启")
	r.wait(seasonLabel(1))
	r.press(seasonLabel(1))
	r.wait("一")
	r.desk.set(func(p *settings.Settings) { p.Explore = false })
	r.see("探索未开启")
	r.desk.explore.seek("雪")
	r.rest()
	if n := len(r.requests()); n != 1 {
		t.Errorf("%d requests, want the one that was allowed", n)
	}
}

func TestExploreOtherSeasons(t *testing.T) {
	r := newExploreRig(t, func(v searched) (int, []searchHit, int) {
		var hits []searchHit
		for i := v.offset; i < min(v.offset+20, 45); i++ {
			hits = append(hits, searchHit{i + 100, fmt.Sprintf("番%d", i), fmt.Sprintf("https://lain.bgm.tv/%d.jpg", i)})
		}
		return 45, hits, 200
	})
	r.open(schedule.Week{})
	r.press(seasonLabel(1))
	r.wait("番0")
	r.rest()
	q := quarterAt(time.Now()).add(-1)
	first := r.requests()[0]
	if want := []string{">=" + q.start().Format(time.DateOnly), "<" + q.add(1).start().Format(time.DateOnly)}; !slices.Equal(first.Filter.AirDate, want) || first.Sort != "heat" || first.Keyword != "" {
		t.Errorf("asked %+v", first)
	}
	r.see("8.1 分　1.2 万人评过")
	r.until("the covers", func() bool { return r.desk.calendarCover("https://lain.bgm.tv/0.jpg").Peek().file != "" })
	r.until("the last page", func() bool {
		r.Scroll(ui.Point{X: 800, Y: 600}, 0, 900)
		return r.named("番44")
	})
	r.rest()
	offsets := []int{}
	for _, v := range r.requests() {
		offsets = append(offsets, v.offset)
	}
	if !slices.Equal(offsets, []int{0, 20, 40}) {
		t.Errorf("pages from %v", offsets)
	}
	if items := r.desk.explore.lists[ask{season: q}].Items; len(items) != 45 {
		t.Errorf("%d series, want 45", len(items))
	}
	behind := func() color.Color { r.rest(); return r.Image().At(700, 20) }
	// Cover art scrolls behind the controls. Compare season colors at
	// the same scroll position, and require the glass to react to a scroll.
	scrolled := behind()
	r.desk.scroll(scrollExplore).ScrollTo(0, 0)
	tint := behind()
	if scrolled == tint {
		t.Error("the moving cover wall never reaches the filters")
	}
	r.press(seasonLabel(0))
	if behind() == tint {
		t.Error("a season without covers keeps the color of another")
	}
	r.press(seasonLabel(1))
	r.wait("番0")
	if got := behind(); got != tint {
		t.Errorf("the color behind is %v, was %v", got, tint)
	}
	if missed := r.Untracked(); len(missed) > 0 {
		t.Errorf("signals read once and never again: %q", missed)
	}
	if n := len(r.requests()); n != 3 {
		t.Errorf("going back asked again: %d requests", n)
	}
	// One not in the library opens as a page, without a made up weekday.
	r.press("番0")
	r.see("在 Bangumi 查看")
	if slices.ContainsFunc(r.Texts(), func(v string) bool { return strings.Contains(v, "播出") }) {
		t.Errorf("says when it is on: %q", r.Texts())
	}
	r.rest()
	r.press("返回")
	r.wait("番0")
}

func TestExploreTags(t *testing.T) {
	r := newExploreRig(t, func(v searched) (int, []searchHit, int) {
		if slices.Contains(v.Filter.Tag, "美食") {
			return 0, nil, 200
		}
		return 1, []searchHit{{7, strings.Join(v.Filter.Tag, "+"), ""}}, 200
	})
	r.open(schedule.Week{})
	r.press("漫画改")
	r.wait("漫画改")
	r.press("日常")
	r.press("原创") // in place of the other source
	r.wait("原创+日常")
	r.press("美食")
	r.see("没有符合条件的番剧")
	r.press("清除条件")
	r.until("no tags", func() bool { return r.desk.explore.tags.Peek() == 0 })
}

func TestExploreKeepsCardsUntilTheNextSeasonCanReplaceThem(t *testing.T) {
	answer := make(chan struct{})
	r := newExploreRig(t, func(v searched) (int, []searchHit, int) {
		select {
		case <-answer:
			return 1, []searchHit{{8, "雪原", ""}}, 200
		case <-v.gone:
			return 0, nil, 503
		}
	})
	var w schedule.Week
	w.Days[time.Monday] = []schedule.Entry{{ID: 7, Title: "深海"}}
	r.open(w)
	r.wait("深海")
	r.rest()
	first := r.at("深海")
	for _, back := range []int{1, 2} {
		r.press(seasonLabel(back))
		r.Advance(100 * time.Millisecond)
		card, ok := r.AccessNamed("深海")
		if !ok || card.Bounds.Y != first.Y || !card.Disabled {
			t.Fatal("a quick season switch cleared the wall or left the old card actionable")
		}
	}
	r.Advance(findWait)
	if r.named("深海") || !r.named(seasonLabel(1)) {
		t.Fatal("a slow load should replace only the cards with placeholders")
	}
	close(answer)
	r.wait("雪原")
	if card, _ := r.AccessNamed("雪原"); card.Disabled {
		t.Error("the new season cannot be opened")
	}
}

func TestExploreWaitsForDelayedCardsToAppear(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		t.Run(fmt.Sprintf("reduced-%t", reduced), func(t *testing.T) {
			answer := make(chan struct{})
			r := newExploreRig(t, func(v searched) (int, []searchHit, int) {
				select {
				case <-answer:
					const cover = "https://lain.bgm.tv/test.jpg"
					return 5, []searchHit{{1, "山", cover}, {2, "海", cover}, {3, "雨", cover}, {4, "雪", cover}, {5, "迟来的风", cover}}, 200
				case <-v.gone:
					return 0, nil, 503
				}
			})
			r.SetPreferences(ui.Preferences{ReduceMotion: reduced})
			var w schedule.Week
			w.Days[time.Monday] = []schedule.Entry{{ID: 7, Title: "深海"}}
			r.open(w)
			r.wait("深海")
			r.rest()
			r.press(seasonLabel(1))
			r.Advance(findWait + enterTime)
			close(answer)
			r.wait("迟来的风")
			r.Frame()
			first, _ := r.AccessNamed("山")
			last, _ := r.AccessNamed("迟来的风")
			if first.Disabled {
				t.Error("visible card still waiting for the rest of the row")
			}
			if !reduced {
				r.RightClickAt(last.Bounds.Center())
				if len(r.Menu()) != 0 {
					t.Error("opened a menu over a transparent card")
					r.CloseMenu()
				}
				r.ClickAt(last.Bounds.Center())
				if r.desk.at.Peek().page != pageExplore || !last.Disabled {
					t.Fatal("a fully transparent card accepted a press")
				}
				r.rest()
			}
			r.RightClickAt(r.at("迟来的风").Center())
			if !slices.Contains(r.Menu(), "想看") {
				t.Error("a visible card did not accept input")
			}
		})
	}
}

func TestExploreWaitsForCurrentSeason(t *testing.T) {
	r := newExploreRig(t, func(v searched) (int, []searchHit, int) {
		if len(v.Filter.Tag) != 0 {
			<-v.gone
			return 0, nil, 503
		}
		return 1, []searchHit{{7, "雪原", ""}}, 200
	})
	// The calendar starts with the page, but the previous season arrives first.
	replies := make(chan int, 2)
	r.desk.Schedule = schedule.New("", &http.Client{Transport: metadataTransport(func(req *http.Request) (int, string) {
		select {
		case status := <-replies:
			return status, `[{"weekday":{"id":1},"items":[{"id":8,"name":"深海"}]}]`
		case <-req.Context().Done():
			return 503, ""
		}
	})})
	r.Resize(1000, 600)
	r.open(schedule.Week{})
	r.press(seasonLabel(1))
	r.wait("雪原")
	r.rest()
	before := r.at("雪原")
	r.press(seasonLabel(0))
	r.Advance(100 * time.Millisecond)
	if card, ok := r.AccessNamed("雪原"); !ok || !card.Disabled || card.Bounds != before {
		t.Fatal("returning to the pending calendar cleared or enabled the previous season")
	}
	r.ClickAt(before.Center())
	r.RightClickAt(before.Center())
	if r.desk.at.Peek().page != pageExplore || len(r.Menu()) != 0 {
		t.Fatal("opened a card of the previous season or its menu")
	}
	r.Advance(findWait + enterTime)
	// Only the placeholder grid is tall enough to scroll in this window.
	scroll := r.desk.scroll(scrollExplore)
	height := scroll.MaxY()
	if height <= 0 || r.named("雪原") {
		t.Fatal("the slow calendar did not replace the cards with placeholders")
	}
	for range 2 {
		r.press("日常")
		r.Advance(100 * time.Millisecond)
		if scroll.MaxY() != height {
			t.Fatal("switching between pending requests cleared the placeholders")
		}
	}
	replies <- 503
	r.see("加载失败")
	r.press("重试")
	r.press(seasonLabel(1))
	r.wait("雪原")
	replies <- 200
	r.until("retried calendar", func() bool { return !r.desk.week.Peek().busy })
	r.rest()
	if card, ok := r.AccessNamed("雪原"); !ok || card.Disabled || r.named("深海") {
		t.Fatal("a late calendar answer replaced the selected season")
	}
	r.press(seasonLabel(0))
	r.wait("深海")
	if card, _ := r.AccessNamed("深海"); card.Disabled || r.named("雪原") {
		t.Fatal("the retried calendar did not replace the wall")
	}
	r.rest()
	r.RightClickAt(r.at("深海").Center())
	if !slices.Contains(r.Menu(), "想看") {
		t.Fatal("the new season's menu is unavailable")
	}
	r.CloseMenu()
	if untracked, static := r.Untracked(), r.StaticEffects(); len(untracked)+len(static) > 0 {
		t.Errorf("untracked reads %q, static effects %q", untracked, static)
	}
}

func TestExploreScrollResetsOnlyOnReplacement(t *testing.T) {
	answer := make(chan struct{})
	r := newExploreRig(t, func(v searched) (int, []searchHit, int) {
		select {
		case <-answer:
			var hits []searchHit
			for i := range 20 {
				hits = append(hits, searchHit{100 + i, fmt.Sprintf("往季%d", i), ""})
			}
			return len(hits), hits, 200
		case <-v.gone:
			return 0, nil, 503
		}
	})
	var w schedule.Week
	for i := range currentStep + 10 {
		w.Days[time.Monday] = append(w.Days[time.Monday], schedule.Entry{ID: i + 1, Title: fmt.Sprintf("本季%d", i)})
	}
	r.Resize(1000, 600)
	r.open(w)
	r.wait("本季0")
	scroll := r.desk.scroll(scrollExplore)
	scroll.ScrollTo(0, scroll.MaxY())
	last := fmt.Sprintf("本季%d", currentStep+9)
	r.wait(last)
	scroll.ScrollTo(0, scroll.MaxY())
	r.rest()
	y, before := scroll.Y(), r.at(last)
	if y == 0 || before.Empty() {
		t.Fatal("did not reach the second page")
	}
	for _, back := range []int{1, 0, 1} {
		// The seasons are out of view here, so choose without a click.
		r.desk.explore.season.Set(quarterAt(time.Now()).add(-back))
		r.Advance(80 * time.Millisecond)
		card, ok := r.AccessNamed(last)
		if !ok || card.Bounds != before || scroll.Y() != y || card.Disabled != (back != 0) {
			t.Fatalf("season %d moved the old wall from %v to %v or lost its last card", back, y, scroll.Y())
		}
	}
	close(answer)
	r.wait("往季0")
	r.rest()
	if scroll.Y() != 0 || scroll.MaxY() <= 0 || r.at("往季0").Empty() {
		t.Fatal("the replacement did not start at the top")
	}
}

func TestExploreSearch(t *testing.T) {
	release := make(chan struct{})
	r := newExploreRig(t, func(v searched) (int, []searchHit, int) {
		switch v.Keyword {
		case "慢":
			select {
			case <-release:
			case <-v.gone:
			}
			return 1, []searchHit{{1, "旧的答案", ""}}, 200
		case "无":
			return 0, nil, 200
		}
		return 1, []searchHit{{2, "新的答案", ""}}, 200
	})
	r.open(schedule.Week{})
	r.press("搜索")
	r.Type("慢")
	r.Advance(200 * time.Millisecond)
	if len(r.requests()) != 0 {
		t.Fatal("asked while the user types")
	}
	r.until("the request", func() bool { return len(r.requests()) == 1 })
	r.Type("车")
	r.wait("新的答案")
	r.see("8.1 分　2021 年春")
	close(release)
	r.rest()
	if r.named("旧的答案") || !r.named("新的答案") {
		t.Error("a late answer took the place of a newer one")
	}
	if words := r.requests()[1]; words.Keyword != "慢车" || len(words.Filter.AirDate) != 0 {
		t.Errorf("asked %+v", words)
	}
	r.press("清除搜索")
	r.Type("无")
	r.see("没有找到“无”")
	if v, _ := r.AccessByRole(ui.RoleRadio, seasonLabel(0)); v.Checked {
		t.Error("a season is chosen while searching in all")
	}
	r.press("清除搜索")
	r.until("the season again", func() bool { return r.desk.explore.asked.Peek() == "" })
}

func TestExploreFailures(t *testing.T) {
	var mu sync.Mutex
	status := 400
	set := func(v int) { mu.Lock(); status = v; mu.Unlock() }
	r := newExploreRig(t, func(searched) (int, []searchHit, int) {
		mu.Lock()
		defer mu.Unlock()
		return 1, []searchHit{{1, "有了", ""}}, status
	})
	r.open(schedule.Week{})
	r.press(seasonLabel(1))
	r.see("加载失败")
	r.rest()
	if n := len(r.requests()); n != 1 {
		t.Errorf("%d requests for one failure", n)
	}
	if !r.named(seasonLabel(2)) || !r.named("奇幻") {
		t.Error("the seasons went with it")
	}
	set(200)
	r.press("重试")
	r.wait("有了")
	set(400)
	r.press("刷新")
	r.see("刷新失败，请检查网络")
	if !r.named("有了") {
		t.Error("a failed refresh lost what there was")
	}
	n := len(r.requests())
	r.rest()
	if len(r.requests()) != n {
		t.Error("a failure repeats by itself")
	}
}

// Places move between two requests, so a page can repeat what is there.
func TestExploreGoesPastRepeats(t *testing.T) {
	r := newExploreRig(t, func(v searched) (int, []searchHit, int) {
		return 3, []searchHit{{1 + v.offset/2, []string{"一", "二"}[v.offset/2], ""}}, 200
	})
	r.open(schedule.Week{})
	r.press(seasonLabel(1))
	r.wait("二")
	if n := len(r.requests()); n != 3 {
		t.Errorf("%d requests", n)
	}
}

// A page that fails waits for the user.
func TestExploreNextPageFails(t *testing.T) {
	var mu sync.Mutex
	status := 400
	r := newExploreRig(t, func(v searched) (int, []searchHit, int) {
		mu.Lock()
		defer mu.Unlock()
		if v.offset > 0 {
			return 2, []searchHit{{2, "二", ""}}, status
		}
		return 2, []searchHit{{1, "一", ""}}, 200
	})
	r.open(schedule.Week{})
	r.press(seasonLabel(1))
	r.wait("一")
	r.see("加载失败")
	r.rest()
	if n := len(r.requests()); n != 2 {
		t.Errorf("%d requests", n)
	}
	mu.Lock()
	status = 200
	mu.Unlock()
	r.press("重试")
	r.wait("二")
	r.until("no word of it", func() bool { return !r.HasText("加载失败") })
}

func TestExploreEndsItsRequests(t *testing.T) {
	r := newExploreRig(t, func(v searched) (int, []searchHit, int) { <-v.gone; return 0, nil, 200 })
	r.open(schedule.Week{})
	r.press(seasonLabel(1))
	r.until("the request", func() bool { return len(r.requests()) == 1 })
	r.press("下载")
	select {
	case <-r.requests()[0].gone:
	case <-time.After(10 * time.Second):
		t.Fatal("the request outlives the page")
	}
	r.rest()
	if r.HasText("加载失败") {
		t.Error("leaving counts as a failure")
	}
}

func TestExploreYears(t *testing.T) {
	r := newExploreRig(t, func(v searched) (int, []searchHit, int) { return 1, []searchHit{{1, v.Filter.AirDate[0], ""}}, 200 })
	r.open(schedule.Week{})
	year := quarterAt(time.Now()).year - 2
	r.press("年份")
	r.chooseMenu(fmt.Sprintf("%d 年", year))
	r.wait(fmt.Sprintf(">=%d-10-01", year))
	r.wait(fmt.Sprintf("%d 年秋季", year-1))
	if r.named(seasonLabel(0)) {
		t.Error("the row still starts today")
	}
}

func TestExploreFillsTheEntryIn(t *testing.T) {
	e := entryOf(domain.SubjectBrief{ID: 3, Title: "一", AirDate: "2021-05-03", CoverURL: "c", Votes: 60, Score: 7})
	if e.AirDate.Format(time.DateOnly) != "2021-05-03" || e.Weekday != noWeekday || e.Cover != "c" {
		t.Errorf("%+v", e)
	}
	if got := exploreFacts(e, ask{}, false); got != "7.0 分　60 人评过" {
		t.Errorf("%q", got)
	}
}
