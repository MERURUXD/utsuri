package desktop

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/playback"
	"utsuri/internal/schedule"
	"utsuri/internal/settings"
)

func saveProgress(t *testing.T, r *rig, req app.PlayRequest, pos time.Duration) {
	t.Helper()
	ctx := t.Context()
	pb, err := r.app.OpenPlayer(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	m := <-r.mocks
	for u := range pb.Updates {
		if u.Kind == playback.UpdateState && u.Snapshot.State == playback.StatePlaying {
			break
		}
	}
	if err := m.Emit(ctx, playback.Event{Kind: playback.EventPosition, Generation: 1, Position: pos}); err != nil {
		t.Fatal(err)
	}
	for u := range pb.Updates {
		if u.Kind == playback.UpdatePosition && u.Snapshot.Position == pos {
			break
		}
	}
	if err := pb.Close(); err != nil {
		t.Fatal(err)
	}
}

// twoStarted is a library with two series and a file of none half watched, the
// latest first.
func twoStarted(t *testing.T) (*rig, string) {
	t.Helper()
	r, _, media := customRig(t, map[string]string{
		"海雾与口琴/[组] 海雾与口琴 - 01 [1080p].mkv": "show1 ep1",
		"海雾与口琴/[组] 海雾与口琴 - 02 [1080p].mkv": "show1 ep2",
		"铁皮花园/[组] 铁皮花园 - 01 [1080p].mkv":   "show2 ep1",
		"mystery_clip.mkv": "pending one",
		"another_clip.mkv": "pending two",
	}, nil)
	pending := filepath.Join(media, "mystery_clip.mkv")
	// Times are kept in milliseconds, and two equal ones would not be ordered.
	apart := func() { time.Sleep(2 * time.Millisecond) }
	saveProgress(t, r, app.PlayRequest{Path: pending}, 2*time.Minute)
	apart()
	saveProgress(t, r, app.PlayRequest{SeriesID: seriesByTitle(t, r.app, "铁皮花园").Series.ID}, 3*time.Minute)
	apart()
	saveProgress(t, r, app.PlayRequest{SeriesID: seriesByTitle(t, r.app, "海雾与口琴").Series.ID}, 4*time.Minute)
	r.see("海雾与口琴")
	r.reload()
	r.pick("海雾与口琴，第 1 集")
	return r, pending
}

func (r *rig) reload() {
	r.Helper()
	was := r.desk.shelf.Peek()
	r.desk.c.Post(r.desk.reload)
	r.until("the library again", func() bool { return r.desk.shelf.Peek() != was })
	r.desk.requests.Wait()
	r.rest()
}

// chosen is the card of the row whose series is on show.
func (r *rig) chosen() string {
	for _, a := range r.AccessAll() {
		if a.Role == ui.RoleRadio && a.Checked {
			return a.Name
		}
	}
	return ""
}

func (r *rig) pick(card string) {
	r.Helper()
	r.until(card, func() bool { _, ok := r.AccessNamed(card); return ok })
	if r.chosen() != card {
		r.press(card)
	}
	r.until(card+" chosen", func() bool { return r.chosen() == card })
	r.rest()
}

func TestHomeChoosesThenPlays(t *testing.T) {
	r, pendingPath := twoStarted(t)
	var revealed string
	r.desk.Reveal = func(path string) { revealed = path }
	r.see("还剩 20 分钟")
	r.see("2 个文件待确认")

	const garden = "铁皮花园，第 1 集"
	if err := r.RightClick(garden); err != nil {
		t.Fatal(err)
	}
	menu := r.Menu()
	for _, want := range []string{"打开番剧页", "从头播放", "标记为看过", "在访达中显示"} {
		if !slices.Contains(menu, want) {
			t.Fatalf("menu %q misses %q", menu, want)
		}
	}
	if err := r.ChooseMenuItem("在访达中显示"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(revealed, "铁皮花园") {
		t.Fatalf("revealed %q", revealed)
	}

	// The first press shows a series, the second plays it.
	r.pick(garden)
	if len(r.mocks) != 0 || r.desk.player.Peek() != nil {
		t.Fatal("choosing a series played it")
	}
	r.press(garden)
	m := nextMock(r)
	r.until("the episode at 3m", func() bool {
		opens := m.State().Opens
		return len(opens) == 1 && strings.Contains(opens[0].Path, "铁皮花园") && opens[0].Start == 3*time.Minute
	})
	wakePlayerControls(r)
	r.press("返回")
	r.until("the player gone", func() bool { return m.State().Closed && r.desk.player.Peek() == nil })
	drainDownloads(r)
	r.rest()
	if got := r.chosen(); got != garden {
		t.Errorf("%q is chosen after playing", got)
	}

	// A file of no series is there too.
	const clip = "mystery_clip.mkv，待确认"
	r.pick(clip)
	r.press("继续播放")
	m = nextMock(r)
	r.until("the file at 2m", func() bool {
		opens := m.State().Opens
		return len(opens) == 1 && opens[0].Path == pendingPath && opens[0].Start == 2*time.Minute
	})
	wakePlayerControls(r)
	r.press("返回")
	r.until("the player gone", func() bool { return m.State().Closed && r.desk.player.Peek() == nil })
	drainDownloads(r) // a load that ends late rebuilds the page and closes the menu
	r.rest()

	r.pick("海雾与口琴，第 1 集")
	r.press("更多")
	r.chooseMenu("从头播放")
	m = nextMock(r)
	r.until("the episode from its start", func() bool {
		opens := m.State().Opens
		return len(opens) == 1 && strings.Contains(opens[0].Path, "海雾与口琴") && opens[0].Start == 0
	})
	wakePlayerControls(r)
	r.press("返回")
	r.until("the player gone", func() bool { return m.State().Closed && r.desk.player.Peek() == nil })
	drainDownloads(r)
	r.rest()

	// Marked as watched, the series goes on with its next episode in place.
	r.press("更多")
	r.chooseMenu("标记为看过")
	r.see("播放下一集")
	r.until("the next episode", func() bool { return r.chosen() == "海雾与口琴，第 2 集" })
	if got := seriesByTitle(t, r.app, "海雾与口琴").Watched; got != 1 {
		t.Fatalf("%d episodes watched, want 1", got)
	}

	r.press("2 个文件待确认")
	r.see("mystery_clip.mkv")
}

// What is on show stays until the user chooses another or it leaves the row.
func TestHomePosterClearsPager(t *testing.T) {
	for _, side := range []float32{sideWidth, railWidth, 88} {
		for width := float32(900); width <= 1680; width += 5 {
			m := computeHeroMetrics(width, side, width-side-2*edge)
			z := sceneOf(m, true)
			if z.coverTop+z.coverH > z.row-34 || z.coverLeft+z.coverW+z.coverRight != width {
				t.Fatalf("poster crossed the pager or its margins at width %v: %+v", width, z)
			}
			if one := sceneOf(m, false); one.coverW != m.coverW || one.coverH != m.coverH {
				t.Fatalf("single poster shrank with no row at %v", width)
			}
		}
	}
}

func TestHomePagesByWholeCardsWithoutChangingSeries(t *testing.T) {
	r := newRig(t, "海雾与口琴", "铁皮花园", "初夏列车", "浮岛来信", "蓝色星群", "白昼与海", "风之声", "夜航笔记")
	r.Resize(900, 600)
	r.see("新添加")
	r.rest()
	before := r.chosen()
	row := r.desk.scroll("home/leads")
	pitch := sceneOf(r.desk.heroMetricsPeek(), true)
	if before == "" || row.MaxX() <= 0 {
		t.Fatalf("missing choice or overflow: %q, %v", before, row.MaxX())
	}
	r.press("向后")
	r.rest()
	if got, want := row.X(), 3*(pitch.cardW+pitch.gap); got != want {
		t.Fatalf("first page reached %v, want %v", got, want)
	}
	r.press("向后")
	r.rest()
	if row.X() != row.MaxX() {
		t.Fatalf("final page at %v of %v", row.X(), row.MaxX())
	}
	r.press("向前")
	r.rest()
	r.press("向前")
	r.rest()
	if row.X() != 0 || before != r.chosen() || len(r.mocks) != 0 || r.desk.player.Peek() != nil {
		t.Fatalf("paging left the row at %v and changed %q to %q or played it", row.X(), before, r.chosen())
	}
	if err := r.Focus("向后"); err != nil {
		t.Fatal(err)
	}
	for _, other := range []string{"向前", "向后"} {
		for range 2 {
			r.Key(0, ui.KeyEnter)
			r.rest()
		}
		if !r.Focused(other) || before != r.chosen() {
			t.Fatalf("expected keyboard focus on %q with the same selection", other)
		}
	}
	if err := r.Focus(before); err != nil {
		t.Fatal(err)
	}
	for range 7 {
		r.Key(0, ui.KeyRight)
		r.rest()
	}
	for _, w := range []float32{1200, 900} {
		r.Resize(w, 800)
		r.rest()
		onScreen := false
		for _, a := range r.AccessAll() {
			if a.Focused && a.Role == ui.RoleRadio {
				onScreen = a.Name != before && a.Bounds.W+1 >= a.UnclippedBounds.W && a.Bounds.X >= sideWidth
			}
		}
		if !onScreen || r.chosen() != before {
			t.Fatalf("resizing to %v lost the focused card or changed the series", w)
		}
	}
	r.Resize(2200, 1000)
	r.rest()
	if _, ok := r.AccessNamed("向后"); ok {
		t.Fatal("page button remained when all cards fit")
	}
}

func TestHomeKeepsTheChosenSeries(t *testing.T) {
	r, _ := twoStarted(t)
	const garden = "铁皮花园，第 1 集"
	r.pick(garden)

	r.press("追番")
	r.rest()
	r.press("首页")
	r.until("the chosen series again", func() bool { return r.chosen() == garden })

	// An episode that comes in, and one watched later, do not take over.
	media := filepath.Join(r.dir, "media", "新来的", "[组] 新来的 - 0")
	if err := os.MkdirAll(filepath.Dir(media), 0o755); err != nil {
		t.Fatal(err)
	}
	add := func(n string) {
		t.Helper()
		if err := os.WriteFile(media+n+" [1080p].mkv", []byte("new"+n), 0o644); err != nil {
			t.Fatal(err)
		}
		roots, err := r.app.Roots(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.app.Scan(t.Context(), roots[0].ID, nil); err != nil {
			t.Fatal(err)
		}
	}
	add("1")
	eps, err := r.app.Episodes(t.Context(), seriesByTitle(t, r.app, "新来的").Series.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.app.SetWatched(t.Context(), eps[0].Episode.ID, true); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond) // times are kept in milliseconds
	add("2")
	r.reload()
	r.see("今天新到")
	if got := r.chosen(); got != garden {
		t.Fatalf("%q took over", got)
	}

	// With its last episode watched it leaves, and the one after it follows.
	r.press("更多")
	r.chooseMenu("标记为看过")
	r.until("the neighbor", func() bool { return r.chosen() == "mystery_clip.mkv，待确认" })
	if _, ok := r.AccessNamed(garden); ok {
		t.Error("the series is still in the row")
	}
}

func TestChosenLead(t *testing.T) {
	of := func(ids ...domain.SeriesID) (out []lead) {
		for _, id := range ids {
			out = append(out, lead{key: leadKey{series: id}})
		}
		return out
	}
	order := leadKeys(of(1, 2, 3, 4))
	for _, c := range []struct {
		list     []lead
		at, want domain.SeriesID
	}{
		{of(9, 1, 2, 3, 4), 2, 2}, {of(1, 3, 4), 2, 3}, {of(4, 1), 3, 4}, {of(1, 2, 3), 4, 3}, {of(9, 1), 4, 1}, {of(8, 9), 2, 8}, {of(5, 1), 0, 5},
	} {
		if v, ok := chosenLead(c.list, order, leadKey{series: c.at}); !ok || v.key.series != c.want {
			t.Errorf("%v at %d: %d, want %d", leadKeys(c.list), c.at, v.key.series, c.want)
		}
	}
	if _, ok := chosenLead(nil, order, leadKey{series: 1}); ok {
		t.Error("one of none")
	}
}

func TestLeadDays(t *testing.T) {
	now := time.Date(2024, 3, 13, 0, 30, 0, 0, time.Local) // Wednesday
	for days, want := range map[int]string{0: "今天", 1: "昨天", 2: "周一", 3: "上周日", 9: "上周一", 10: "3 月 3 日"} {
		if got := arrivedOn(now, now.AddDate(0, 0, -days)); got != want {
			t.Errorf("%d days ago: %q, want %q", days, got, want)
		}
	}
	for days, want := range map[int]string{-1: "昨天已更新", 0: "今天更新", 1: "明天更新", 4: "周日更新", 5: "下周一更新", 6: "下周二更新"} {
		if got := comingOn(now, now.AddDate(0, 0, days)); got != want {
			t.Errorf("in %d days: %q, want %q", days, got, want)
		}
	}
}

// Of one series there is nothing to choose.
func TestHomeOfOneSeriesHasNoRow(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	r.see("开始播放")
	if got := r.chosen(); got != "" {
		t.Errorf("a row with %q", got)
	}
	r.press("番剧页")
	r.see("播放第 1 集")
}

func TestHomeWaitsForAnActualWeeklyShelf(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	r.see("最近添加")
	r.rest()
	top := r.at("最近添加").Y
	r.desk.set(func(v *settings.Settings) { v.Schedule = true })
	r.desk.week.Set(&week{busy: true})
	for _, delay := range []time.Duration{100 * time.Millisecond, time.Second} {
		r.Advance(delay)
		if r.HasText("本周更新") || r.at("最近添加").Y != top {
			t.Fatal("an unconfirmed weekly shelf displaced local titles")
		}
	}
	r.desk.week.Set(&week{Week: schedule.Week{FetchedAt: time.Now()}})
	r.rest()
	if r.at("最近添加").Y != top {
		t.Fatal("a quiet week moved the local shelf")
	}
	openWeek(t, r, schedule.Week{}, map[string]int{"海雾与口琴": 0})
	full := *r.desk.week.Peek()
	cached := full
	cached.busy, cached.provisional = true, true
	r.desk.week.Set(&cached)
	r.press("首页")
	r.see("最近添加")
	r.rest()
	if r.HasText("本周更新") || r.at("最近添加").Y != top {
		t.Fatal("the last season displaced local titles")
	}
	r.desk.week.Set(&full)
	r.see("本周更新")
	// The matched titles can still become the lead itself. Hold the
	// corresponding shelf until both parts of Home have the same answer.
	r.desk.requests.Wait()
	r.rest()
	a := r.desk.front.ahead.Peek()
	r.desk.front.ahead.Set(nil)
	r.rest()
	if r.HasText("本周更新") {
		t.Fatal("the weekly shelf anticipated the choice of the lead")
	}
	r.desk.front.ahead.Set(a)
	r.see("本周更新")
	refresh := full
	refresh.busy = true
	r.desk.week.Set(&refresh)
	r.rest()
	if !r.HasText("本周更新") {
		t.Fatal("a refresh hid an existing shelf")
	}
}

func TestHomeWaitsForBroadcast(t *testing.T) {
	r := newRig(t, "海雾与口琴", "铁皮花园")
	r.see("新添加")
	ctx := t.Context()
	now := time.Now()
	w := schedule.Week{FetchedAt: now, Format: 1 << 10}
	for i, title := range []string{"海雾与口琴", "铁皮花园"} {
		id := seriesByTitle(t, r.app, title).Series.ID
		eps, err := r.app.Episodes(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range eps {
			if err := r.app.SetWatched(ctx, e.Episode.ID, true); err != nil {
				t.Fatal(err)
			}
		}
		day := now.AddDate(0, 0, i+1)
		m := domain.Metadata{SeriesID: id, Subject: domain.Subject{ID: 900 + i, Title: title}, Origin: domain.OriginManual, CheckedAt: now}
		for n := range 4 { // three are here
			m.Episodes = append(m.Episodes, domain.SubjectEpisode{ID: 9000 + 10*i + n, Kind: domain.EpisodeRegular, Number: float64(n + 1), Sort: float64(n + 1), AirDate: day.AddDate(0, 0, 7*(n-3)).Format(time.DateOnly)})
		}
		if ok, err := r.app.SaveMetadata(ctx, m, "", nil); !ok || err != nil {
			t.Fatal(err)
		}
		w.Days[day.Weekday()] = append(w.Days[day.Weekday()], schedule.Entry{ID: 900 + i, Title: title, Weekday: day.Weekday()})
	}
	r.desk.set(func(p *settings.Settings) { p.Schedule = true })
	r.desk.week.Set(&week{Week: w})
	r.desk.matchWeek()
	r.reload()
	r.see("明天，第 4 集")
	r.pick("海雾与口琴，第 4 集")
	r.see("明天更新")
	r.pick("铁皮花园，第 4 集")
	if r.HasText("本周更新") {
		t.Error("the week is there twice")
	}
	if _, ok := r.AccessNamed("开始播放"); ok {
		t.Error("something to play")
	}
	r.press("番剧页")
	r.see("铁皮花园")
	r.until("the series", func() bool { return r.desk.at.Peek().page == pageSeries })

	// At the start nothing else shows while the days are looked up.
	r.press("追番")
	r.rest()
	r.desk.front = newFront()
	r.press("首页")
	r.until("the first of the row", func() bool {
		got := r.chosen()
		if got == "" {
			// A library refresh posted by the previous frame can start
			// a new lookup. Do not run the test clock past its fallback.
			r.desk.requests.Wait()
			return false
		}
		if got != "海雾与口琴，第 4 集" {
			t.Fatalf("%q came first", got)
		}
		return true
	})
}

func TestHomeWithoutDisk(t *testing.T) {
	r, _ := twoStarted(t)
	usb := filepath.Join(r.dir, "usb")
	for n := range 2 {
		name := filepath.Join(usb, "远方的岛", "[组] 远方的岛 - 0"+string(rune('1'+n))+" [1080p].mkv")
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte{byte(n)}, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	root, err := r.app.AddRoot(ctx, usb)
	if err != nil {
		t.Fatal(err)
	}
	scan := func(id domain.RootID) {
		t.Helper()
		if _, err := r.app.Scan(ctx, id, nil); err != nil {
			t.Fatal(err)
		}
	}
	scan(root.ID)
	saveProgress(t, r, app.PlayRequest{SeriesID: seriesByTitle(t, r.app, "远方的岛").Series.ID}, 5*time.Minute)
	if err := os.RemoveAll(usb); err != nil {
		t.Fatal(err)
	}
	scan(root.ID)
	r.reload()

	// It was watched last, but cannot be: so it stands at the end.
	const island = "远方的岛，第 1 集"
	r.until("the series of the disk", func() bool { _, ok := r.AccessNamed(island); return ok })
	last := ""
	for _, a := range r.AccessAll() {
		if a.Role == ui.RoleRadio {
			last = a.Name
		}
	}
	if last != island {
		t.Errorf("%q is last", last)
	}
	r.pick(island)
	if v, ok := r.AccessNamed("继续播放"); !ok || !v.Disabled {
		t.Errorf("a file that is not there can be played: %+v", v)
	}
	r.press(island)
	r.rest()
	if r.desk.player.Peek() != nil {
		t.Error("the card played it")
	}

	// Without any disk there is a page about that alone.
	if err := os.RemoveAll(filepath.Join(r.dir, "media")); err != nil {
		t.Fatal(err)
	}
	roots, err := r.app.Roots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range roots {
		scan(v.ID)
	}
	r.reload()
	r.see("连接后重新扫描")
	r.see("重新扫描")
	if _, ok := r.AccessNamed(island); ok {
		t.Error("the row is still there")
	}
}

func TestHomeWhileScanningFirst(t *testing.T) {
	r := newRig(t)
	r.see("添加番剧文件夹")
	if _, err := r.app.AddRoot(t.Context(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	r.desk.scan.Set(&scanning{done: 214, discovered: 506})
	r.reload()
	r.see("正在扫描")
	r.see("已处理 214 / 已发现 506")
	r.desk.scan.Set(nil)
	r.rest()
	if r.HasText("正在扫描") {
		t.Error("still scanning")
	}
}

func TestLibraryOfflineNoteAndFavorite(t *testing.T) {
	r := newRig(t, "海雾与口琴", "铁皮花园")
	r.see("新添加")

	// Add a second root representing a removable drive and scan it, then unplug it.
	usb := filepath.Join(r.dir, "usb")
	ep := filepath.Join(usb, "远方的岛", "[组] 远方的岛 - 01 [1080p].mkv")
	if err := os.MkdirAll(filepath.Dir(ep), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ep, []byte("offline show ep 1"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Only the opening of another series lives on the drive.
	extra := filepath.Join(usb, "铁皮花园 (2024)", "铁皮花园 NCOP1.mkv")
	if err := os.MkdirAll(filepath.Dir(extra), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(extra, []byte("creditless opening"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	root2, err := r.app.AddRoot(ctx, usb)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.app.Scan(ctx, root2.ID, nil); err != nil {
		t.Fatal(err)
	}
	eps, err := r.app.Episodes(ctx, seriesByTitle(t, r.app, "铁皮花园").Series.ID)
	if err != nil || len(eps) != 4 || !eps[3].Episode.Kind.Extra() {
		t.Fatalf("opening not matched: %d episodes, %v", len(eps), err)
	}
	if err := os.RemoveAll(usb); err != nil {
		t.Fatal(err)
	}
	if _, err := r.app.Scan(ctx, root2.ID, nil); err != nil {
		t.Fatal(err)
	}
	r.desk.c.Post(r.desk.reload)
	r.until("offline root loaded in shelf", func() bool {
		v := r.desk.shelf.Peek()
		return v != nil && len(v.offline()) == 1
	})

	// The drive does not explain a file that disappeared on another one.
	r.moveAndRescan(filepath.Join(r.dir, "media", "铁皮花园 (2024)"), filepath.Join(r.dir, "missing"))
	r.press("追番")
	r.see("“usb”未连接，1 部番剧无法播放")
	r.see("远方的岛，未看，硬盘未连接")
	if !r.shows("铁皮花园，未看，文件缺失") {
		t.Errorf("a missing file blamed another disk: %q", r.Texts())
	}
	r.rest()

	// Favorite via context menu on the library poster (with system menus enabled).
	if err := r.RightClick("海雾与口琴，未看"); err != nil {
		t.Fatal(err)
	}
	if err := r.ChooseMenuItem("喜欢（仅本机）"); err != nil {
		t.Fatal(err)
	}
	r.until("favorite saved in store", func() bool {
		return seriesByTitle(t, r.app, "海雾与口琴").Series.Favorite
	})
	r.until("favorite count updated", func() bool { _, ok := r.AccessNamed("喜欢 1"); return ok })
	// Wait for the library grid query to finish remaking the poster cell with
	// Favorite == true before opening its context menu again.
	r.desk.requests.Wait()
	r.rest()

	// Unfavorite using in-window popover menus (SetSystemMenus(false)).
	r.SetSystemMenus(false)
	if err := r.RightClick("海雾与口琴，未看"); err != nil {
		t.Fatal(err)
	}
	r.see("取消喜欢（仅本机）")
	r.press("取消喜欢（仅本机）")
	r.until("unfavorited in store", func() bool {
		return !seriesByTitle(t, r.app, "海雾与口琴").Series.Favorite
	})
	r.until("favorite count back to 0", func() bool { _, ok := r.AccessNamed("喜欢 0"); return ok })

	// Favorite from the series detail page heart button.
	r.rest()
	r.press("海雾与口琴，未看")
	r.see("播放第 1 集")
	r.rest()
	r.press("喜欢")
	r.until("heart favorited in store", func() bool {
		return seriesByTitle(t, r.app, "海雾与口琴").Series.Favorite
	})
	r.until("heart label flipped", func() bool { _, ok := r.AccessNamed("取消喜欢"); return ok })
}

func TestDeskMenuCommandsAndDragDrop(t *testing.T) {
	r := newRig(t)
	r.see("添加番剧文件夹")

	// Cancelled folder picker via AddFolder is a no-op with no error toast.
	picked := ""
	r.desk.PickFolder = func() string { return picked }
	r.desk.AddFolder()
	r.Advance(100 * time.Millisecond)
	if roots, err := r.app.Roots(t.Context()); err != nil || len(roots) != 0 {
		t.Fatalf("cancelled AddFolder changed roots: %+v, %v", roots, err)
	}

	// Dragging files over the window shows dropHint; leaving hides it.
	centerPt := ui.Point{X: 720, Y: 450}
	if !r.DragFiles(centerPt) {
		t.Fatal("window did not accept file drag")
	}
	r.see("松开以添加文件夹")
	if a, ok := r.AccessByRole(ui.RoleButton, "添加文件夹"); !ok || !a.Disabled {
		t.Fatal("page button is active behind the drop hint")
	}
	r.DragFilesOut()
	r.until("drop hint hidden", func() bool { return !r.HasText("松开以添加文件夹") })
	if a, ok := r.AccessByRole(ui.RoleButton, "添加文件夹"); !ok || a.Disabled {
		t.Fatal("page button stayed disabled after leaving")
	}

	// Dropping a real folder adds and scans it.
	dropDir := filepath.Join(r.dir, "dropped")
	ep1 := filepath.Join(dropDir, "星之声", "[组] 星之声 - 01 [1080p].mkv")
	if err := os.MkdirAll(filepath.Dir(ep1), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ep1, []byte("dropped show"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !r.DropFiles(centerPt, dropDir) {
		t.Fatal("window did not accept file drop")
	}
	r.see("星之声")
	if roots, err := r.app.Roots(t.Context()); err != nil || len(roots) != 1 {
		t.Fatalf("dropped folder not saved in roots: %+v, %v", roots, err)
	}

	// AddFolder with a second real folder adds and scans it too.
	pickDir := filepath.Join(r.dir, "picked")
	ep2 := filepath.Join(pickDir, "灯塔来信", "[组] 灯塔来信 - 01 [1080p].mkv")
	if err := os.MkdirAll(filepath.Dir(ep2), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ep2, []byte("picked show"), 0o644); err != nil {
		t.Fatal(err)
	}
	picked = pickDir
	r.desk.AddFolder()
	r.see("灯塔来信")
	if roots, err := r.app.Roots(t.Context()); err != nil || len(roots) != 2 {
		t.Fatalf("picked folder not saved in roots: %+v, %v", roots, err)
	}

	// AddFolder with a non-existent folder reports an error toast.
	picked = filepath.Join(r.dir, "does-not-exist")
	r.desk.AddFolder()
	r.see("找不到内容")

	// ToggleSidebar toggles SidebarHidden through the host command.
	r.desk.ToggleSidebar()
	r.until("sidebar hidden", func() bool { return r.prefs.Get().SidebarHidden })
	r.desk.ToggleSidebar()
	r.until("sidebar shown again", func() bool { return !r.prefs.Get().SidebarHidden })

	// Find focuses the search input; typing navigates to Library filtered by text.
	r.desk.Find()
	r.Advance(16 * time.Millisecond)
	if !r.Focused("搜索") {
		t.Fatal("Find did not focus search field")
	}
	r.Type("灯塔")
	r.until("search opened library with 灯塔来信", func() bool {
		_, ok := r.AccessNamed("灯塔来信，未看")
		return ok && !r.HasText("星之声")
	})
	r.Key(0, ui.KeyEscape)
	r.until("Escape cleared search", func() bool {
		_, ok := r.AccessNamed("星之声，未看")
		return ok
	})

	// Back returns from a nested page (series detail -> library).
	r.rest()
	r.press("灯塔来信，未看")
	r.see("更多")
	r.desk.Back()
	r.until("Back returned to library", func() bool {
		return !r.HasText("更多") && r.HasText("显示哪些番剧") && r.HasText("星之声")
	})

	// Host browse commands are ignored while the player is covering the window.
	r.press("灯塔来信，未看")
	r.see("播放第 1 集")
	r.rest()
	r.press("播放第 1 集")
	m := <-r.mocks
	r.until("player open", func() bool { return len(m.State().Opens) == 1 })
	r.desk.ToggleSidebar()
	r.desk.Back()
	r.Advance(100 * time.Millisecond)
	if r.prefs.Get().SidebarHidden {
		t.Fatal("ToggleSidebar fired while player was open")
	}
	if r.desk.player.Peek() == nil {
		t.Fatal("Back closed player")
	}
}

func TestHomeLateLogoDoesNotOverprintTitle(t *testing.T) {
	const title = "海雾与口琴"
	r := newRig(t, title)
	file := writeSolidPNG(t, r.dir, "night.png", 320, 180, color.NRGBA{8, 12, 40, 255})
	r.desk.requests.Wait()
	r.desk.calls.artwork = func(context.Context, domain.SeriesID) (domain.Artwork, error) {
		return domain.Artwork{Backdrop: file}, nil
	}
	r.SetDark(true)
	r.see("开始播放")
	r.reload()
	id := r.desk.shelf.Peek().cards[0].Series.ID
	r.until("dark backdrop", func() bool { return r.desk.sceneLook(id).backdrop.Peek().darkLeft })
	r.rest()
	b := r.at(title)
	// Look for both white type and a red wordmark in the title area.
	ink := func() (text, mark bool) {
		img := r.Image()
		for y := int(b.Y); y < int(b.Y+b.H); y++ {
			for x := int(b.X); x < int(b.X+b.W); x++ {
				c := img.RGBAAt(x, y)
				text = text || c.G > 160 && c.B > 160
				mark = mark || c.R > 100 && c.G < 80 && c.B < 80
			}
		}
		return text, mark
	}
	if text, mark := ink(); !text || mark {
		t.Fatal("expected the text title before the artwork arrives")
	}
	logo := image.NewRGBA(image.Rect(0, 0, 320, 96))
	draw.Draw(logo, image.Rect(0, 0, 80, 96), image.NewUniform(color.RGBA{R: 255, A: 255}), image.Point{}, draw.Src)
	r.desk.sceneLook(id).logo.Set(&chosenLogo{bitmap: ui.NewBitmap(logo), w: 320, h: 96})
	r.Advance(32 * time.Millisecond)
	if text, mark := ink(); text && mark {
		t.Error("the incoming wordmark covers the outgoing title")
	}
	r.rest()
	if text, mark := ink(); text || !mark {
		t.Fatalf("after loading, text = %t, wordmark = %t", text, mark)
	}
}

// The page of the series on show keeps its picture where it is, with the
// colors already found, and so does the way back.
func TestHomePictureStaysOnTheSeriesPage(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	id := seriesByTitle(t, r.app, "海雾与口琴").Series.ID
	file := writeSolidPNG(t, r.dir, "night.png", 320, 180, color.NRGBA{8, 12, 40, 255})
	r.desk.requests.Wait()
	r.desk.calls.artworkAvailable = func() bool { return true }
	r.desk.calls.artwork = func(context.Context, domain.SeriesID) (domain.Artwork, error) {
		return domain.Artwork{Backdrop: file}, nil
	}
	r.desk.calls.fetchArtwork = func(context.Context, domain.SeriesID) (bool, error) { return false, nil }
	r.SetDark(false)
	r.see("开始播放")
	r.reload()
	r.until("the dark picture", func() bool { return r.desk.front.night.Peek() })
	r.rest()
	checkToggle := func() {
		t.Helper()
		b := r.at("切换侧栏")
		img := r.Image()
		pixel := func(x, y int) s.Color {
			v := img.RGBAAt(x, y)
			return s.RGB(v.R, v.G, v.B)
		}
		bg := pixel(int(b.X), int(b.Y))
		best := 0.
		for y := int(b.Y) + 8; y < int(b.Y+b.H)-8; y++ {
			for x := int(b.X) + 8; x < int(b.X+b.W)-8; x++ {
				best = max(best, contrast(bg, pixel(x, y)))
			}
		}
		if best < 3 {
			t.Errorf("sidebar toggle faded into the artwork at %v: %.2f", b, best)
		}
	}
	checkToggle()
	r.desk.ToggleSidebar()
	r.rest()
	checkToggle()

	r.press("番剧页")
	r.Advance(time.Millisecond)
	if r.desk.darkHero.Peek() != id {
		t.Error("the page of the series begins without its picture")
	}
	r.see("播放第 1 集")
	r.rest()
	checkToggle()
	if r.desk.front.night.Peek() {
		t.Error("the home page still colors the bar")
	}
	r.press("返回")
	r.see("开始播放")
	if !r.desk.front.night.Peek() {
		t.Error("the home page comes back without its picture")
	}
}

func TestHomeFocusSurvivesHeightAndWidthChanges(t *testing.T) {
	r, _ := twoStarted(t)
	r.rest()
	for _, card := range []string{r.chosen(), "2 个文件待确认"} {
		r.Resize(1440, 900)
		r.rest()
		if err := r.Focus(card); err != nil {
			t.Fatal(err)
		}
		for _, w := range []float32{1440, 900, 1280} {
			r.Resize(w, 600)
			r.rest()
			a, ok := r.AccessNamed(card)
			if !ok || !a.Focused || a.Bounds.H+1 < a.UnclippedBounds.H || a.Bounds.W+1 < a.UnclippedBounds.W || a.Bounds.X < sideWidth {
				t.Errorf("at width %v focused %q got %v of %v", w, card, a.Bounds, a.UnclippedBounds)
			}
		}
	}
}

func TestHomeRevealsScrolledAwayChoice(t *testing.T) {
	r := newRig(t, "海雾与口琴", "铁皮花园", "初夏列车", "浮岛来信", "蓝色星群", "白昼与海", "风之声", "夜航笔记")
	r.Resize(900, 600)
	r.see("新添加")
	r.rest()
	name := r.chosen()
	if err := r.Focus(name); err != nil {
		t.Fatal(err)
	}
	s := r.desk.scroll("home/leads")
	s.ScrollTo(s.MaxX(), 0)
	r.rest()
	if !r.Focused(name) || r.at(name).W > 0 {
		t.Fatal("scroll did not move the focus off screen")
	}
	r.Key(0, ui.KeyEnter)
	r.rest()
	if r.desk.player.Peek() != nil || r.at(name).X < sideWidth || r.at(name).W == 0 {
		t.Fatal("Enter should reveal the focused card before playing it")
	}
}

func TestHomeRevealsBothAxesBeforePlaying(t *testing.T) {
	names := []string{"海雾与口琴", "铁皮花园", "初夏列车", "浮岛来信", "蓝色星群", "白昼与海", "风之声", "夜航笔记"}
	r := newRig(t, names...)
	r.Resize(900, 600)
	r.see("新添加")
	for _, name := range names[:6] {
		saveProgress(t, r, app.PlayRequest{SeriesID: seriesByTitle(t, r.app, name).Series.ID}, time.Minute)
	}
	w := schedule.Week{FetchedAt: time.Now()}
	w.Days[time.Wednesday] = []schedule.Entry{{ID: 43, Title: "花间", Weekday: time.Wednesday}}
	r.desk.set(func(p *settings.Settings) { p.Schedule = true })
	r.desk.week.Set(&week{Week: w})
	r.reload()
	r.see("当季热门")
	r.rest()
	x, y := r.desk.scroll("home/leads"), r.desk.scroll("home")
	// The page and its native chevrons scroll below the fixed search field.
	pager := r.at("向后")
	y.ScrollTo(0, pager.Y-barTop)
	r.rest()
	if _, ok := r.AccessNamed("向后"); ok {
		t.Fatal("pager still active behind search")
	}
	y.ScrollTo(0, 0)
	r.rest()
	if _, ok := r.AccessNamed("向后"); !ok {
		t.Fatal("pager did not return")
	}
	x.ScrollTo(0, 0)
	r.rest()
	for _, a := range r.AccessAll() {
		if a.Role == ui.RoleRadio && a.Bounds.W > 0 {
			r.pick(a.Name)
			break
		}
	}
	name := r.chosen()
	if err := r.Focus(name); err != nil {
		t.Fatal(err)
	}
	x.ScrollTo(x.MaxX(), 0)
	y.ScrollTo(0, y.MaxY())
	r.rest()
	a, ok := r.AccessNamed(name)
	if !ok || !a.Focused || a.UnclippedBounds.X+a.UnclippedBounds.W > sideWidth || a.UnclippedBounds.Y+a.UnclippedBounds.H > pageTop {
		t.Fatalf("expected focus off screen in both directions: %+v, offset %v,%v", a, x.X(), y.Y())
	}
	r.Key(0, ui.KeyEnter)
	r.rest()
	a, ok = r.AccessNamed(name)
	if !ok || !a.Focused || a.Bounds.X < sideWidth || a.Bounds.Y < pageTop-1 || a.Bounds.W+1 < a.UnclippedBounds.W || a.Bounds.H+1 < a.UnclippedBounds.H || r.desk.player.Peek() != nil {
		t.Fatalf("first press should reveal the card on both axes: %+v, offset %v,%v", a, x.X(), y.Y())
	}
	r.Key(0, ui.KeyEnter)
	r.until("focused card played", func() bool { return r.desk.player.Peek() != nil })
}
