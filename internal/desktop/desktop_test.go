package desktop

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/parser"
	"utsuri/internal/playback"
	"utsuri/internal/schedule"
	"utsuri/internal/settings"
	"utsuri/internal/store/sqlite"
)

type fakeProber struct{}

func (fakeProber) Probe(context.Context, string) (domain.MediaInfo, error) {
	return domain.MediaInfo{Duration: 24 * time.Minute, Width: 1920, Height: 1080}, nil
}

type brokenDuration struct{ fakeProber }

func (p brokenDuration) Probe(ctx context.Context, path string) (domain.MediaInfo, error) {
	if filepath.Base(path) == "broken.mkv" {
		return domain.MediaInfo{}, domain.E(domain.CodeOpenFailed, "probe", nil)
	}
	return p.fakeProber.Probe(ctx, path)
}

type rejectedFile struct{ library.Store }

func (s rejectedFile) SaveFiles(ctx context.Context, id domain.RootID, files []library.File) error {
	for _, f := range files {
		if f.Source.RelPath == "rejected.mkv" {
			return domain.E(domain.CodeInvalidArgument, "save file", nil)
		}
	}
	return s.Store.SaveFiles(ctx, id, files)
}

func TestRescanReplacesOldProbeFailure(t *testing.T) {
	r := newRigWith(t, func(deps *app.Deps, _ string) {
		deps.Scanner.Prober = brokenDuration{}
		deps.Scanner.Store = rejectedFile{deps.Scanner.Store}
	}, "海雾")
	r.see("最近添加")
	// Home can appear during the launch scan, when rescan ignores requests.
	drainDownloads(r)
	media := filepath.Join(r.dir, "media")
	for _, name := range []string{"broken.mkv", "rejected.mkv"} {
		if err := os.WriteFile(filepath.Join(media, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r.desk.rescan()
	r.see("部分文件扫描失败，请检查后重新扫描")
	r.moveAndRescan(filepath.Join(media, "rejected.mkv"), filepath.Join(r.dir, "rejected.mkv"))
	r.see("扫描完成，部分文件无法读取时长")
	r.moveAndRescan(filepath.Join(media, "broken.mkv"), filepath.Join(r.dir, "broken.mkv"))
	if r.HasText("无法读取时长") || r.HasText("部分文件扫描失败") {
		t.Error("a successful scan kept an earlier failure")
	}
}

type rig struct {
	*testing.T
	*ui.Tester
	app   *app.App
	desk  *Desk
	mocks chan *playback.Mock
	popup testPopup
	prefs *settings.Store
	dir   string
}

// newRig opens the main window on a library of names with three episodes each.
func newRig(t *testing.T, names ...string) *rig {
	t.Helper()
	return newRigWith(t, nil, names...)
}

func newRigWith(t *testing.T, configure func(*app.Deps, string), names ...string) *rig {
	t.Helper()
	ctx, dir := t.Context(), t.TempDir()
	media := filepath.Join(dir, "media")
	n := 0
	for _, name := range names {
		folder := filepath.Join(media, name+" (2024)")
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		for i := range 3 {
			n++
			file := filepath.Join(folder, fmt.Sprintf("[组] %s - %02d [1080p].mkv", name, i+1))
			if err := os.WriteFile(file, []byte(strings.Repeat(fmt.Sprint(n, " "), 100)), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	db, err := sqlite.Open(ctx, filepath.Join(dir, "library.db"), sqlite.Options{Key: parser.MatchKey})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	prefs, err := settings.Open(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	r := &rig{T: t, mocks: make(chan *playback.Mock, 4), prefs: prefs, dir: dir}
	deps := app.Deps{
		Catalog: db, Store: db, Prober: fakeProber{}, Logger: log,
		Scanner: &library.Scanner{Store: db, Parse: parser.ParseFolder, Prober: fakeProber{}},
		Engine: func() (playback.Backend, error) {
			m := playback.NewMock()
			m.Duration = 24 * time.Minute
			r.mocks <- m
			return m, nil
		},
	}
	if configure != nil {
		configure(&deps, media)
	}
	r.app = app.New(deps)
	if len(names) > 0 {
		root, err := r.app.AddRoot(ctx, media)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.app.Scan(ctx, root.ID, nil); err != nil {
			t.Fatal(err)
		}
	}
	r.desk = New(Host{
		PopupMenu: r.showPopup,
		App:       r.app, Settings: prefs, Logger: log, Schedule: schedule.New(dir, http.DefaultClient),
		Screen: func() Screen { return nil }, PickFolder: func() string { return "" }, PickSubtitle: func() string { return "" },
		Reveal: func(string) {}, ToggleFullScreen: func() {}, OpenSettings: func() {}, ShowMain: func() {},
	})
	r.Tester = ui.NewTester(r.desk.View, 1440, 900)
	t.Cleanup(func() {
		r.desk.Close()
		r.Tester.Close()
	})
	return r
}

// until draws frames while background work finishes. The work runs on real
// goroutines, so this waits in real time, up to a limit.
func (r *rig) until(what string, ok func() bool) {
	r.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		r.Advance(16 * time.Millisecond)
		if ok() {
			return
		}
	}
	r.Fatalf("%s did not happen; the window shows %q", what, r.Texts())
}

func (r *rig) see(text string) {
	r.Helper()
	r.until("text "+text, func() bool { return r.HasText(text) })
}

func (r *rig) press(label string) {
	r.Helper()
	if err := r.Click(label); err != nil {
		r.Fatal(err)
	}
}

func (r *rig) rest() { r.Advance(2 * time.Second) }

func TestEmptyLibrary(t *testing.T) {
	r := newRig(t)
	r.see("添加番剧文件夹")
	r.see("添加文件夹")
}

func TestPagesSayWhyTheyAreEmpty(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	r.see("最近添加")
	for _, v := range [][2]string{
		{"追番", "全部"}, {"在看", "没有在看的番剧"}, {"看完", "没有看完的番剧"}, {"喜欢", "没有喜欢"},
		{"观看历史", "没有观看记录"}, {"放送日历", "放送日历未开启"}, {"探索", "探索未开启"}, {"下载", "暂不支持下载"},
	} {
		r.press(v[0])
		r.see(v[1])
	}
}

func TestSearchWithoutMatches(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	r.see("最近添加")
	r.press("追番")
	r.see("全部")
	r.press("喜欢")
	r.see("没有喜欢")
	r.press("搜索")
	r.Type("灯塔")
	r.see("没有找到“灯塔”")
	if !slices.Contains(r.Announcements(), "没有找到“灯塔”") {
		t.Errorf("announced %q", r.Announcements())
	}
	if r.HasText("查看全部") {
		t.Error("nothing is found elsewhere either")
	}
	r.press("清除搜索")
	r.see("没有喜欢")
	r.press("搜索")
	r.Type("海雾")
	r.see("仅搜索了当前分类")
	r.press("查看全部")
	r.until("the wall again", func() bool { _, ok := r.AccessNamed("海雾与口琴，未看"); return ok })
}

func TestPosterOpensSeriesAndBack(t *testing.T) {
	r := newRig(t, "海雾与口琴", "铁皮花园")
	r.see("新添加")
	r.press("追番")
	r.until("the wall", func() bool { _, ok := r.AccessNamed("铁皮花园，未看"); return ok })
	r.rest()
	r.press("铁皮花园，未看")
	r.see("播放第 1 集")
	r.see("第 3 集")
	r.rest()
	r.press("返回")
	r.until("the wall again", func() bool { return !r.HasText("第 3 集") && r.HasText("海雾与口琴") })
	if missed := r.Untracked(); len(missed) > 0 {
		t.Errorf("signals read once and never again: %q", missed)
	}
}

func TestSidebarFolds(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	r.see("最近添加")
	r.rest()
	open, _ := r.AccessNamed("首页")
	r.press("切换侧栏")
	r.until("saving the choice", func() bool { return r.prefs.Get().SidebarHidden })
	r.rest()
	shut, ok := r.AccessNamed("首页")
	if !ok || shut.Bounds.W >= open.Bounds.W || shut.Bounds.Y != open.Bounds.Y {
		t.Errorf("folded item %+v, was %+v", shut.Bounds, open.Bounds)
	}
}

func TestPlayToTheEnd(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	r.see("开始播放")
	r.press("开始播放")
	m := <-r.mocks
	r.until("loading", func() bool { return len(m.State().Opens) > 0 })
	r.see("第 1 集")
	if err := m.Emit(t.Context(), playback.Event{Generation: m.State().Opens[0].Generation, Kind: playback.EventEnded, Outcome: playback.OutcomeEOF}); err != nil {
		t.Fatal(err)
	}
	r.see("立即播放")
	r.rest()
	r.press("返回")
	r.rest()
	r.see("最近添加")
	// The end came without playing through, so nothing counts as watched.
	cards, err := r.app.Series(t.Context(), domain.SeriesQuery{})
	if err != nil || len(cards) != 1 || cards[0].Watched != 0 {
		t.Errorf("cards %+v, %v", cards, err)
	}
	r.until("the engine to close", func() bool { return m.State().Closed })
}

// What rows show under the sidebar is only right when they start beside it.
func TestRowsStartBesideTheSidebar(t *testing.T) {
	r := newRig(t, "一号", "二号", "三号", "四号", "五号", "六号", "七号", "八号", "九号")
	r.see("新添加")
	r.rest()
	card := func() ui.Rect {
		i := slices.IndexFunc(r.AccessAll(), func(a ui.AccessInfo) bool { return strings.HasSuffix(a.Name, "，新添加") })
		if i < 0 {
			t.Fatal("no cards")
		}
		return r.AccessAll()[i].Bounds
	}
	before := card()
	if before.X < sideWidth {
		t.Fatalf("the first card starts at %v, under the sidebar", before.X)
	}
	// The launch scan can rebuild the row in the frame of one scroll event.
	r.until("the row under the sidebar", func() bool {
		r.Scroll(ui.Point{X: before.X + 20, Y: before.Y + 20}, 150, 0)
		r.rest()
		return card().X < sideWidth
	})
}

// middle is the center of what has a name.
func (r *rig) middle(name string) ui.Point {
	r.Helper()
	v, ok := r.AccessNamed(name)
	if !ok {
		r.Fatalf("no %q in %q", name, r.Texts())
	}
	return ui.Point{X: v.Bounds.X + v.Bounds.W/2, Y: v.Bounds.Y + v.Bounds.H/2}
}

func TestSegmentsFollowADrag(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	r.see("最近添加")
	r.press("追番")
	r.until("the filters", func() bool { _, ok := r.AccessNamed("喜欢 0"); return ok })
	r.rest()
	from, to := r.middle("全部 1"), r.middle("喜欢 0")
	r.Drag(from, to)
	for range 12 {
		r.Advance(16 * time.Millisecond)
		r.Image() // the thumb on its way
	}
	r.see("没有喜欢")
	// And back, the way a click goes.
	r.press("全部 1")
	r.until("the wall", func() bool { _, ok := r.AccessNamed("海雾与口琴，未看"); return ok })
}

func TestMarkingAllCanBeUndone(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	r.see("最近添加")
	r.press("追番")
	r.until("the wall", func() bool { _, ok := r.AccessNamed("海雾与口琴，未看"); return ok })
	r.press("海雾与口琴，未看")
	r.see("第 3 集")
	r.rest()
	watched := func() int {
		cards, err := r.app.Series(t.Context(), domain.SeriesQuery{})
		if err != nil || len(cards) != 1 {
			t.Fatal(cards, err)
		}
		return cards[0].Watched
	}
	drainDownloads(r) // a load that ends late rebuilds the page and closes the menu
	r.press("更多")
	r.chooseMenu("全部标记为看过")
	r.see("3 集标记为看过")
	if n := watched(); n != 3 {
		t.Fatalf("%d episodes are watched", n)
	}
	r.rest()
	r.Image()
	r.press("撤销")
	r.until("the way back", func() bool { return watched() == 0 })
	r.rest()
	if r.HasText("3 集标记为看过") {
		t.Error("the message stays after its button")
	}
}

func TestPagesUnderTheLibraryLeadBack(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	r.see("最近添加")
	r.press("下载")
	r.see("暂不支持下载")
	r.press("管理文件夹")
	r.see("")
	r.rest()
	r.press("返回")
	r.see("暂不支持下载")
}

func TestReduceMotionHoldsStill(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	r.SetPreferences(ui.Preferences{ReduceMotion: true})
	r.see("最近添加")
	r.press("追番")
	r.until("the filters", func() bool { _, ok := r.AccessNamed("喜欢 0"); return ok })
	r.press("喜欢 0")
	r.see("没有喜欢")
	r.Image()
}

func TestSmallestWindowHoldsTheTools(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	r.see("最近添加")
	r.Resize(900, 600)
	r.press("追番")
	r.until("the filters", func() bool { _, ok := r.AccessNamed("喜欢 0"); return ok })
	r.rest()
	v, ok := r.AccessNamed("搜索")
	if !ok || v.Bounds.X+v.Bounds.W > 900-16 {
		t.Errorf("the search field ends at %v of 900", v.Bounds.X+v.Bounds.W)
	}
}

// The mark slides to the row that was pressed. Nothing may wait there for it.
func TestSelectionArrivesByMoving(t *testing.T) {
	r := newRig(t)
	r.see("添加番剧文件夹")
	slides := func(w *ui.Tester, role ui.AccessRole, from, to string, dx, dy float32) {
		t.Helper()
		spot := func(name string) (float32, float32) {
			b, ok := w.AccessByRole(role, name)
			if !ok {
				t.Fatalf("%q is missing", name)
			}
			return b.Bounds.X + dx, b.Bounds.Y + dy
		}
		light := func(x, y float32) uint32 { v, _, _, _ := w.Image().At(int(x), int(y)).RGBA(); return v >> 8 }
		w.SetDark(true)
		w.Advance(2 * time.Second)
		fx, fy := spot(from)
		x, y := spot(to)
		bare, marked := light(x, y), light(fx, fy)
		if marked < bare+8 {
			t.Fatalf("%s: the mark does not show, %d on %d", from, marked, bare)
		}
		b, _ := w.AccessByRole(role, to)
		p := ui.Point{X: b.Bounds.X + b.Bounds.W/2, Y: b.Bounds.Y + b.Bounds.H/2}
		w.MoveTo(p)
		w.Advance(time.Second)
		if got := light(x, y); got <= bare {
			t.Errorf("%s does not answer the pointer: %d on %d", to, got, bare)
		}
		w.Press(p, 0)
		w.Advance(80 * time.Millisecond)
		w.Release(p)
		w.Advance(0)
		if got := light(x, y); got > bare+2 {
			t.Errorf("%s is filled before the mark arrives: %d on %d", to, got, bare)
		}
		w.Advance(2 * time.Second)
		if got := light(x, y); got+2 < marked {
			t.Errorf("the mark did not arrive at %s: %d, not %d", to, got, marked)
		}
	}
	slides(r.Tester, ui.RoleButton, "首页", "下载", 100, 5)
	w := ui.NewTester(r.desk.SettingsView, 560, 620)
	defer w.Close()
	slides(w, ui.RoleTab, "通用", "字幕和音轨", 10, 25)
}

func TestSettingsLeadToTheFolders(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	r.see("最近添加")
	w := ui.NewTester(r.desk.SettingsView, 560, 620)
	defer w.Close()
	if err := w.Click("媒体库文件夹"); err != nil {
		t.Fatal(err)
	}
	r.see("重新扫描")
}
