package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/settings"
)

// wallShow is a series with three episodes, of a season counted back from the
// one on air. -1 has no date.
type wallShow struct {
	name   string
	ago    int
	seen   int
	total  int // 3 when 0
	follow *domain.Follow
}

func date(ago int) string {
	if ago < 0 {
		return ""
	}
	return quarterAt(time.Now()).add(-ago).start().AddDate(0, 0, 4).Format(time.DateOnly)
}

// awaitedFollow is a follow whose next episode airs in some days.
func awaitedFollow(id int, name string, next float64, days int) *domain.Follow {
	return &domain.Follow{Subject: domain.Subject{ID: id, Title: name, Episodes: 12, AirDate: date(0), Kind: domain.SeriesTV}, Rule: domain.FollowRule{Group: "组"},
		Episodes: []domain.FollowEpisode{{Number: next, State: domain.FollowWaiting, AirDate: time.Now().AddDate(0, 0, days).Format(time.DateOnly)}}}
}

func wallRig(t *testing.T, shows []wallShow, alone ...*domain.Follow) *followTestRig {
	t.Helper()
	var names []string
	var follows []domain.Follow
	for i, v := range shows {
		names = append(names, v.name)
		if v.follow != nil {
			v.follow.Subject.ID = 100 + i
			follows = append(follows, *v.follow)
		}
	}
	for _, f := range alone {
		follows = append(follows, *f)
	}
	r := newFollowRig(t, followRigOpts{now: time.Now(), names: names, follows: follows})
	// These fixtures exercise the stage inferred from local files alone.
	if err := r.app.SetSyncOptions(t.Context(), domain.SyncOptions{NoAutoCollect: true}); err != nil {
		t.Fatal(err)
	}
	r.Resize(1440, 900)
	for _, c := range r.desk.shelf.Peek().cards {
		i := slices.IndexFunc(shows, func(v wallShow) bool { return v.name == c.Series.Title })
		v := shows[i]
		sub := domain.Subject{ID: 100 + i, Title: v.name, Episodes: max(v.total, 3), AirDate: date(v.ago), Kind: domain.SeriesTV}
		m := domain.Metadata{SeriesID: c.Series.ID, Subject: sub, Origin: domain.OriginManual, CheckedAt: time.Now()}
		for n := range 3 {
			m.Episodes = append(m.Episodes, domain.SubjectEpisode{ID: 1000*i + n + 1, Kind: domain.EpisodeRegular, Number: float64(n + 1), Sort: float64(n + 1), AirDate: sub.AirDate})
		}
		if ok, err := r.app.SaveMetadata(t.Context(), m, "", nil); !ok || err != nil {
			t.Fatal(err)
		}
		r.watch(c.Series.ID, v.seen)
	}
	r.desk.reload()
	r.until("the library", func() bool {
		v := r.desk.shelf.Peek()
		known := func(t app.Title) bool {
			i := slices.IndexFunc(shows, func(v wallShow) bool { return v.name == t.Card.Series.Title })
			return i < 0 || shows[i].seen == t.Card.Watched && (shows[i].ago < 0 || t.AirDate != "")
		}
		return len(v.titles) == len(shows)+len(alone) && !slices.ContainsFunc(v.titles, func(t app.Title) bool { return !known(t) })
	})
	drainDownloads(r.rig)
	r.press("追番")
	r.rest()
	return r
}

func (fr *followTestRig) watch(id domain.SeriesID, n int) {
	fr.Helper()
	eps, err := fr.app.Episodes(fr.Context(), id)
	if err != nil {
		fr.Fatal(err)
	}
	for i := range n {
		if err := fr.app.SetWatched(fr.Context(), eps[i].Episode.ID, true); err != nil {
			fr.Fatal(err)
		}
	}
}

func (r *rig) at(name string) ui.Rect {
	r.Helper()
	v, ok := r.AccessNamed(name)
	if !ok {
		var all []string
		for _, a := range r.AccessAll() {
			all = append(all, a.Name)
		}
		r.Fatalf("no %q among %q", name, all)
	}
	return v.Bounds
}

func (r *rig) shows(name string) bool { _, ok := r.AccessNamed(name); return ok }

func label(q quarter) string { return fmt.Sprintf("%d 年%s季", q.year, q.season()) }

func TestLibraryStandsBySeason(t *testing.T) {
	now := quarterAt(time.Now())
	r := wallRig(t, []wallShow{
		{name: "旧作", ago: 6, seen: 3}, {name: "上季", ago: 1, seen: 1, total: 12}, {name: "无日期", ago: -1}, {name: "本季", ago: 0, seen: 2, follow: awaitedFollow(0, "本季", 4, 3)},
		{name: "等待中", ago: 0, seen: 3, follow: awaitedFollow(0, "等待中", 4, 3)},
	}, awaitedFollow(900, "新番", 1, 9))
	next := time.Now().AddDate(0, 0, 3).Format(time.DateOnly)
	fresh, idle, new := "本季，第 3 集可以看", "等待中，"+airsOn(4, next), "新番，"+airsOn(1, time.Now().AddDate(0, 0, 9).Format(time.DateOnly))
	old := fmt.Sprintf("旧作，看完　%d", now.add(-6).year)
	for _, name := range []string{fresh, idle, new, "上季，1 / 12", old, "无日期，未看", label(now), label(now.add(-1)), label(now.add(-6)), "没有首播日期"} {
		r.at(name)
	}
	for _, text := range []string{"1 部有新集", "1 部，都看完", "日期不明"} {
		if !r.HasText(text) {
			t.Errorf("no %q in %q", text, r.Texts())
		}
	}
	first := r.at(fresh)
	if first.X >= r.at(idle).X || r.at(idle).Y != first.Y || r.at(new).Y != first.Y {
		t.Error("the new episode does not stand in front")
	}
	if a, b := first, r.at("上季，1 / 12"); a.W <= b.W || a.Y >= b.Y {
		t.Errorf("the season on air is not larger, or not first: %v %v", a, b)
	}
	// What is caught up with is not watched to its end.
	for tab, want := range map[string][]string{"看完": {old}, "在看": {fresh, idle, new, "上季，1 / 12"}, "未看": {"无日期，未看"}} {
		r.press(fmt.Sprintf("%s %d", tab, len(want)))
		r.rest()
		for _, name := range []string{fresh, idle, new, "上季，1 / 12", old, "无日期，未看"} {
			if got := r.shows(name); got != slices.Contains(want, name) {
				t.Errorf("%s: %q shows %v", tab, name, got)
			}
		}
	}
	if n := r.Untracked(); len(n) > 0 {
		t.Error("untracked", n)
	}
}

func TestLibraryTabsMoveCovers(t *testing.T) {
	r := wallRig(t, []wallShow{{name: "甲", ago: 1, seen: 3}, {name: "乙", ago: 1}})
	seen := fmt.Sprintf("甲，看完　%d", quarterAt(time.Now()).add(-1).year)
	left, right := r.at(seen), r.at("乙，未看")
	from, to, gone := right, left, "未看 1"
	who := "乙，未看"
	if left.X > right.X {
		from, to, gone, who = left, right, "看完 1", seen
	}
	r.press(gone)
	r.Advance(80 * time.Millisecond)
	if at := r.at(who); at.X >= from.X || at.X <= to.X {
		t.Errorf("the cover jumped to %v on its way from %v to %v", at, from, to)
	}
	r.rest()
	if at := r.at(who); at != to {
		t.Errorf("the cover came to %v, not %v", at, to)
	}
	r.press("搜索")
	r.Type("甲")
	r.until("the counts of the search", func() bool { return r.shows("全部 1") })
}

func years() []wallShow {
	var shows []wallShow
	for i := range 12 {
		shows = append(shows, wallShow{name: "番" + string([]rune("子丑寅卯辰巳午未申酉戌亥")[i]), ago: i * 4, seen: 3})
	}
	return shows
}

func TestLibraryYearsLeadAndFollow(t *testing.T) {
	r := wallRig(t, years())
	this := time.Now().Year()
	jump := func(y int) string { return fmt.Sprintf("跳到 %d 年", y) }
	current := func(y int) bool {
		v, ok := r.AccessNamed(jump(y))
		return ok && v.Current == ui.CurrentLocation
	}
	if !current(this) || current(this-3) {
		t.Error("the mark does not start at the first year")
	}
	r.press(jump(this - 3))
	r.Advance(60 * time.Millisecond)
	scroll := r.desk.scroll("library")
	half := scroll.Y()
	r.rest()
	if half <= 0 || half >= scroll.Y() {
		t.Errorf("no glide: %v of %v", half, scroll.Y())
	}
	if !current(this - 3) {
		t.Error("the mark did not follow the jump")
	}
	q := quarterAt(time.Now()).add(-12)
	head := func() float32 {
		for _, v := range r.AccessAll() {
			if v.Role == ui.RoleHeading && v.Name == q.season() && v.Bounds.Y >= wallTop {
				return v.Bounds.Y
			}
		}
		return -1
	}
	stuck := head()
	r.Wheel(ui.Point{X: 700, Y: 500}, 0, 100, true, 0)
	r.Advance(500 * time.Millisecond)
	if at := head(); at != stuck {
		t.Errorf("the name of the season went from %v to %v", stuck, at)
	}
	r.Wheel(ui.Point{X: 700, Y: 500}, 0, -4000, true, 0)
	r.rest()
	if !current(this) {
		t.Errorf("the mark did not follow the page back to %v", scroll.Y())
	}
	r.press(jump(this - 11))
	r.rest()
	if !current(this-11) || !r.shows(fmt.Sprintf("番亥，看完　%d", quarterAt(time.Now()).add(-44).year)) {
		t.Error("the last year")
	}
	if r.shows(fmt.Sprintf("番子，看完　%d", this)) {
		t.Error("a cover far away is still there")
	}
}

func TestLibraryReclaimsEmptyRails(t *testing.T) {
	for _, w := range []float32{636, 1016, 1176} {
		for _, size := range []int{160, usualPoster, 280} {
			titles := []app.Title{{AirDate: "2026-08-01"}, {AirDate: "2026-07-10"}}
			for _, known := range []bool{true, false} {
				if !known {
					titles = []app.Title{{}, {}}
				}
				l := wallLookOf(w, size, titles)
				if !l.oneSeason || l.strip != 0 || l.gutter != 0 || l.covers != w || l.now != l.then {
					t.Fatalf("a single group did not use its full width: %+v", l)
				}
				if size == usualPoster && l.then.w < 136 {
					t.Fatalf("default poster too small at width %v: %+v", w, l)
				}
			}
			titles = []app.Title{{AirDate: "2026-08-01"}, {AirDate: "2026-05-01"}}
			l := wallLookOf(w, size, titles)
			if l.oneSeason || l.strip != 0 || l.gutter == 0 || l.covers+l.gutter != w {
				t.Fatalf("two seasons in the same year: %+v", l)
			}
			titles = append(titles, app.Title{})
			if l := wallLookOf(w, size, titles); l.strip == 0 || l.gutter == 0 || l.oneSeason {
				t.Fatalf("lost the jump to undated titles: %+v", l)
			}
		}
	}
}

func TestLibraryArrowKeys(t *testing.T) {
	look := wallLookOf(1174, usualPoster, nil)
	if look.now.n != 6 || look.then.n != 8 {
		t.Fatalf("columns: %+v", look)
	}
	if small := wallLookOf(770, usualPoster, nil); small.now.n != 5 || small.then.n != 6 || !small.compact {
		t.Fatalf("columns of a small window: %+v", small)
	}
	var titles []app.Title
	for i := range 20 {
		v := app.Title{Stage: domain.FilterUnwatched}
		v.Card.Series.ID = domain.SeriesID(i + 1)
		if v.AirDate = date(0); i >= 8 {
			v.AirDate = date(1)
		}
		titles = append(titles, v)
	}
	l := layWall(titles, func(app.Title) caption { return caption{rank: rankRest} }, look, quarterAt(time.Now()), domain.FilterAll)
	for _, c := range []struct{ from, dx, dy, to int }{
		{1, 1, 0, 2}, {1, -1, 0, 0}, {1, 0, -1, 0}, {1, 0, 1, 7}, {6, 1, 0, 7}, {6, 0, 1, 8}, {7, 0, 1, 9}, {9, 0, -1, 7}, {20, 1, 0, 0}, {20, 0, 1, 0},
	} {
		if got := l.beside(domain.SeriesID(c.from), c.dx, c.dy); got != domain.SeriesID(c.to) {
			t.Errorf("from %d by %d, %d: %d, not %d", c.from, c.dx, c.dy, got, c.to)
		}
	}
}

func TestLibraryCaptions(t *testing.T) {
	r := newFollowRig(t, followRigOpts{})
	ep := func(n int) domain.Episode {
		v := float64(n)
		return domain.Episode{Kind: domain.EpisodeRegular, Number: &v}
	}
	some := []domain.TorrentRelease{{Hash: "a"}}
	follow := func(change func(*domain.Follow), eps ...domain.FollowEpisode) *domain.Follow {
		f := &domain.Follow{Subject: domain.Subject{ID: 1, Title: "春", Episodes: 12}, Episodes: eps}
		if change != nil {
			change(f)
		}
		return f
	}
	waits := func(n float64, date string) domain.FollowEpisode {
		return domain.FollowEpisode{Number: n, State: domain.FollowWaiting, AirDate: date}
	}
	card := func(watched, all int) domain.SeriesCard {
		return domain.SeriesCard{Watched: watched, Episodes: all, Playable: all}
	}
	watching, done := domain.FilterWatching, domain.FilterWatched
	// It is April 20th, 2025.
	for _, c := range []struct {
		title app.Title
		text  string
		tone  captionTone
	}{
		{app.Title{Card: card(9, 10), Stage: watching, Follow: follow(nil), Ready: []domain.Episode{ep(10)}}, "第 10 集可以看", captionCall},
		{app.Title{Card: card(9, 12), Stage: watching, Upcoming: &domain.SubjectEpisode{}, Ready: []domain.Episode{ep(10), ep(11), ep(12)}}, "3 集可以看", captionCall},
		{app.Title{Card: card(9, 9), Stage: watching, Follow: follow(nil, domain.FollowEpisode{Number: 10, State: domain.FollowOffered, Candidates: some})}, "第 10 集待选择", captionCall},
		{app.Title{Card: card(9, 9), Stage: watching, Follow: follow(func(f *domain.Follow) { f.Unsure = some })}, "有资源待选择", captionCall},
		{app.Title{Card: card(9, 9), Stage: watching, Follow: follow(nil, waits(10, "2025-04-19"))}, "等待发布第 10 集", captionQuiet},
		{app.Title{Card: card(9, 9), Stage: watching, Follow: follow(nil, waits(10, "2025-04-26"))}, "第 10 集　4 月 26 日", captionQuiet},
		{app.Title{Card: card(9, 9), Stage: watching, Upcoming: &domain.SubjectEpisode{Number: 10, AirDate: "2025-04-26"}}, "第 10 集　4 月 26 日", captionQuiet},
		{app.Title{Card: card(9, 9), Stage: watching, Follow: follow(nil, domain.FollowEpisode{Number: 9, State: domain.FollowTaken, Candidates: some}, waits(10, "2025-04-26"))}, "第 9 集有修正版", captionCall},
		{app.Title{Card: card(4, 4), Stage: watching, Follow: follow(nil, waits(5, "2025-04-01"))}, "第 5 集迟迟未更新", captionQuiet},
		{app.Title{Card: card(4, 4), Stage: watching, Follow: follow(func(f *domain.Follow) { f.Paused = true }, waits(5, "2025-04-01"))}, "已暂停", captionQuiet},
		{app.Title{Card: card(4, 4), Stage: watching, Follow: follow(func(f *domain.Follow) { f.Code = domain.CodeTimeout }, waits(5, "2025-04-01"))}, "检查更新失败", captionTrouble},
		{app.Title{Card: card(5, 8), Stage: watching, Missing: 5, Ready: []domain.Episode{ep(6)}}, "5 / 13", captionQuiet},
		{app.Title{Card: card(0, 3), Stage: domain.FilterUnwatched, Ready: []domain.Episode{ep(1)}}, "未看", captionQuiet},
		{app.Title{Card: card(3, 3), Stage: done, AirDate: "2024-10-05"}, "看完　2024", captionQuiet},
		{app.Title{Card: card(3, 3), Stage: done}, "看完", captionQuiet},
		{app.Title{Stage: watching, Follow: follow(nil)}, "等待更新", captionQuiet},
	} {
		if got := r.desk.captionOf(c.title); got.text != c.text || got.tone != c.tone {
			t.Errorf("%q, %d, want %q, %d", got.text, got.tone, c.text, c.tone)
		}
	}
}

func TestFollowWithoutFilesOpensItsPage(t *testing.T) {
	r := wallRig(t, []wallShow{{name: "旧作", ago: 2, seen: 3}}, awaitedFollow(900, "新番", 1, 9))
	name := "新番，" + airsOn(1, time.Now().AddDate(0, 0, 9).Format(time.DateOnly))
	r.press(name)
	r.rest()
	// The calendar is off, but who follows it has asked for it.
	if at := r.desk.at.Peek(); at.page != pageSeries || at.series != listed(900) || at.entry.Title != "新番" {
		t.Fatalf("at %+v", at)
	}
	r.press("返回")
	r.rest()
	if err := r.RightClick(name); err != nil {
		t.Fatal(err)
	}
	items := r.Menu()
	for _, want := range []string{"打开番剧页", "立即检查更新", "暂停追更", "编辑追更…", "取消追更"} {
		if !slices.Contains(items, want) {
			t.Errorf("no %q in %q", want, items)
		}
	}
	if slices.Contains(items, "重命名…") {
		t.Error("a series without files can be renamed")
	}
}

func TestLibraryMenuButton(t *testing.T) {
	r := wallRig(t, []wallShow{{name: "甲", ago: 1}, {name: "乙", ago: 1}})
	wide := r.at("甲，未看").W
	r.press("海报大小、排序、媒体库文件夹")
	r.chooseMenu("番名")
	r.until("the order", func() bool { return r.desk.sort.Peek() == domain.SortTitle })
	r.press("海报大小、排序、媒体库文件夹")
	if i := slices.Index(r.Menu(), "番名"); i < 0 || !r.SystemMenu().Items[i].Checked {
		t.Fatal("sort did not stay selected", r.Menu())
	}
	r.chooseMenu("海报大小…")
	r.rest()
	if !r.Focused("海报大小") {
		t.Fatal("poster size slider did not take focus")
	}
	r.Key(0, ui.KeyEnd)
	r.Key(0, ui.KeyEscape)
	r.rest()
	if got := r.at("甲，未看").W; got <= wide {
		t.Errorf("larger posters are %v wide, not more than %v", got, wide)
	}
	r.press("海报大小、排序、媒体库文件夹")
	r.chooseMenu("媒体库文件夹")
	r.see("重新扫描")
}

func TestNewEpisodeComesToTheFront(t *testing.T) {
	r := wallRig(t, []wallShow{
		{name: "甲", ago: 0, seen: 3, follow: awaitedFollow(0, "甲", 4, 3)}, {name: "乙", ago: 0, seen: 3, follow: awaitedFollow(0, "乙", 4, 3)},
	})
	idle := airsOn(4, time.Now().AddDate(0, 0, 3).Format(time.DateOnly))
	who := "甲"
	if r.at("甲，"+idle).X < r.at("乙，"+idle).X {
		who = "乙"
	}
	from := r.at(who + "，" + idle)
	id := seriesByTitle(t, r.app, who).Series.ID
	eps, err := r.app.Episodes(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.app.SetWatched(t.Context(), eps[2].Episode.ID, false); err != nil {
		t.Fatal(err)
	}
	r.desk.reload()
	fresh := who + "，第 3 集可以看"
	r.until("the new words", func() bool { return r.shows(fresh) })
	if at := r.at(fresh); at.X == from.X-from.W-18 {
		t.Error("the cover jumped to the front")
	}
	r.rest()
	if at := r.at(fresh); at.X >= from.X || at.Y != from.Y {
		t.Errorf("the cover stands at %v, before at %v", at, from)
	}
}

func (r *rig) moveAndRescan(from, to string) {
	r.Helper()
	if err := os.Rename(from, to); err != nil {
		r.Fatal(err)
	}
	r.desk.rescan()
	drainDownloads(r)
}

func TestLibraryCountsAnOfflineTitleOnlyWithoutAPlayableCopy(t *testing.T) {
	r := newRig(t, "海雾")
	r.see("最近添加")
	media, usb := filepath.Join(r.dir, "media"), filepath.Join(r.dir, "usb")
	if err := os.CopyFS(usb, os.DirFS(media)); err != nil {
		t.Fatal(err)
	}
	root, err := r.app.AddRoot(t.Context(), usb)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.app.Scan(t.Context(), root.ID, nil); err != nil {
		t.Fatal(err)
	}
	r.reload()
	r.press("追番")
	r.see("海雾，未看")
	disconnected := filepath.Join(r.dir, "disconnected")
	r.moveAndRescan(usb, disconnected)
	if r.HasText("无法读取时长") {
		t.Error("an offline folder was mistaken for a duration probe failure")
	}
	if !r.HasExactText("“usb”未连接") || !r.shows("海雾，未看") {
		t.Errorf("a playable copy remains: %q", r.Texts())
	}
	r.moveAndRescan(media, filepath.Join(r.dir, "away"))
	if !r.HasText("2 个文件夹未连接，1 部番剧无法播放") || !r.shows("海雾，未看，硬盘未连接") {
		t.Errorf("one show on two drives: %q", r.Texts())
	}
	r.moveAndRescan(disconnected, usb)
	if !r.HasExactText("“media”未连接") || !r.shows("海雾，未看") {
		t.Errorf("the second copy came back: %q", r.Texts())
	}
}

func TestLibraryShowsWhatIsUnplugged(t *testing.T) {
	r := wallRig(t, []wallShow{{name: "甲", ago: 1}, {name: "乙", ago: 1}})
	root, away := filepath.Join(r.dir, "media"), filepath.Join(r.dir, "away")
	title, missing := filepath.Join(root, "甲 (2024)"), filepath.Join(r.dir, "missing")
	// The first card stays unavailable as the reason changes.
	r.moveAndRescan(title, missing)
	r.see("甲，未看，文件缺失")
	r.MoveTo(r.at("甲，未看，文件缺失").Center())
	r.rest()
	if !r.HasExactText("文件缺失") {
		t.Error("hovering the unavailable cover did not explain the problem")
	}
	r.moveAndRescan(root, away)
	r.see("“media”未连接，2 部番剧无法播放")
	for _, name := range []string{"甲", "乙"} {
		r.see(name + "，未看，硬盘未连接")
		if r.HasExactText("播放第 1 集，" + name) {
			t.Error("what is unplugged can be played")
		}
	}
	r.moveAndRescan(away, root)
	r.see("甲，未看，文件缺失")
	if !r.shows("乙，未看") {
		t.Fatal("the second cover still looks disconnected")
	}
	r.moveAndRescan(missing, title)
	cover := r.at("甲，未看")
	play := ui.Point{X: cover.Center().X, Y: cover.Y + (cover.H-wallText)*.42}
	r.MoveTo(play)
	r.rest()
	r.ClickAt(play)
	r.until("play after reconnect", func() bool { return r.desk.player.Peek() != nil })
}

// The line under a cover says what the tab says it is in, from the first
// minutes of the first episode on.
func TestLibraryCaptionAgreesWithTab(t *testing.T) {
	for _, v := range []struct {
		card  domain.SeriesCard
		stage domain.SeriesFilter
		want  string
	}{
		{domain.SeriesCard{Episodes: 5}, domain.FilterUnwatched, "未看"},
		{domain.SeriesCard{Episodes: 5, Started: true}, domain.FilterWatching, "0 / 5"},
		{domain.SeriesCard{Episodes: 5, Watched: 2}, domain.FilterWatching, "2 / 5"},
	} {
		if got := (&desk{}).captionText(app.Title{Card: v.card, Stage: v.stage}).text; got != v.want {
			t.Errorf("%+v reads %q, want %q", v.card, got, v.want)
		}
		if got := status(v.card); got != v.want {
			t.Errorf("the name of %+v ends in %q, want %q", v.card, got, v.want)
		}
	}
}

func TestLibraryKeepsKeyboardSelectionOnReflow(t *testing.T) {
	var names []string
	for i := range 36 {
		names = append(names, fmt.Sprintf("星之旅%02d", i))
	}
	r := newRig(t, names...)
	r.see("新添加")
	r.Resize(1440, 800)
	r.press("追番")
	r.see(names[0])
	r.rest()
	if err := r.Focus(names[0] + "，未看"); err != nil {
		t.Fatal(err)
	}
	for range 8 {
		r.Key(0, ui.KeyRight)
		r.rest()
	}
	var name string
	for _, a := range r.AccessAll() {
		if a.Focused {
			name = a.Name
		}
	}
	if name == "" || name == names[0]+"，未看" {
		t.Fatalf("arrow keys left focus on %q", name)
	}
	for _, w := range []float32{900, 1440, 900} {
		r.Resize(w, 800)
		r.rest()
		a, ok := r.AccessNamed(name)
		if !ok || !a.Focused || a.Offscreen || a.Bounds.H+1 < a.UnclippedBounds.H {
			t.Fatalf("at width %v, lost the selected cover %q: %+v", w, name, a)
		}
	}
	r.desk.set(func(p *settings.Settings) { p.PosterWidth = 280 })
	r.rest()
	if a, ok := r.AccessNamed(name); !ok || !a.Focused || a.Bounds.H+1 < a.UnclippedBounds.H {
		t.Fatalf("larger posters hid the selected cover %q: %+v", name, a)
	}
	r.Key(0, ui.KeyEnter)
	r.rest()
	if r.desk.at.Peek().page != pageSeries {
		t.Fatal("Enter failed to open the selected cover")
	}
}

func TestLibraryPlayRequiresVisibleButton(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		t.Run(fmt.Sprintf("reduced=%t", reduced), func(t *testing.T) {
			r := newRig(t, "初夏列车", "蓝色星群")
			r.SetPreferences(ui.Preferences{ReduceMotion: reduced})
			r.see("新添加")
			r.press("追番")
			r.see("初夏列车")
			r.MoveTo(ui.Point{X: 1, Y: 1})
			r.rest()
			cover := r.at("初夏列车，未看")
			play := ui.Point{X: cover.Center().X, Y: cover.Y + (cover.H-wallText)*.42}
			r.ClickAt(play)
			r.rest()
			if r.desk.player.Peek() != nil || r.desk.at.Peek().page != pageSeries {
				t.Fatal("a hidden play button took a click on the poster")
			}
			r.press("返回")
			r.see("初夏列车")
			r.MoveTo(play)
			r.rest()
			r.ClickAt(play)
			r.until("play from the cover", func() bool { return r.desk.player.Peek() != nil })

		})
	}
}

func TestLibraryFocusBeyondMountedRows(t *testing.T) {
	var names []string
	for i := range 44 {
		names = append(names, fmt.Sprintf("月球列车%02d", i))
	}
	r := newRig(t, names...)
	r.see("新添加")
	r.Resize(900, 600)
	r.press("追番")
	r.see(names[0])
	r.rest()
	first := names[0] + "，未看"
	if err := r.Focus(first); err != nil {
		t.Fatal(err)
	}
	visible := func(name string) {
		t.Helper()
		r.rest()
		r.Frame()
		r.rest()
		a, ok := r.AccessNamed(name)
		if !ok || !a.Focused || a.Offscreen || a.Bounds.H+1 < a.UnclippedBounds.H {
			t.Fatalf("expected %q to be visible and focused, got %v of %v, focused %v", name, a.Bounds, a.UnclippedBounds, a.Focused)
		}
	}
	r.Key(0, ui.KeyEnd)
	visible(names[43] + "，未看")
	r.Key(0, ui.KeyLeft)
	visible(names[42] + "，未看")
	r.Key(0, ui.KeyHome)
	visible(first)
	// Scrolling independently can move keyboard focus outside overscan.
	bottom := func() {
		s := r.desk.scroll("library")
		s.ScrollTo(0, s.MaxY())
		r.rest()
		r.Frame()
		if a, ok := r.AccessNamed(first); !ok || !a.Focused || a.Bounds.H > 0 {
			t.Fatal("expected the selected title to be off screen")
		}
	}
	bottom()
	r.Key(0, ui.KeyEnter)
	visible(first)
	if r.desk.at.Peek().page != pageLibrary {
		t.Fatal("Enter opened an unseen title")
	}
	bottom()
	r.Key(0, ui.KeyRight)
	visible(names[1] + "，未看")
}
