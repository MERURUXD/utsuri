package desktop

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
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

// customRig builds the desktop rig over explicit media files (relative to media
// root) and returns the rig plus the root ID and media directory.
func customRig(t *testing.T, files map[string]string, wrap func(app.Catalog) app.Catalog) (*rig, domain.RootID, string) {
	t.Helper()
	ctx, dir := t.Context(), t.TempDir()
	media := filepath.Join(dir, "media")
	if err := os.MkdirAll(media, 0o755); err != nil {
		t.Fatal(err)
	}
	for rel, body := range files {
		full := filepath.Join(media, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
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
	var catalog app.Catalog = db
	if wrap != nil {
		catalog = wrap(db)
	}
	r := &rig{T: t, mocks: make(chan *playback.Mock, 4), prefs: prefs, dir: dir}
	r.app = app.New(app.Deps{
		Catalog: catalog, Store: db, Prober: fakeProber{}, Logger: log,
		Scanner: &library.Scanner{Store: db, Parse: parser.ParseFolder, Prober: fakeProber{}},
		Engine: func() (playback.Backend, error) {
			m := playback.NewMock()
			m.Duration = 24 * time.Minute
			r.mocks <- m
			return m, nil
		},
	})
	root, err := r.app.AddRoot(ctx, media)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.app.Scan(ctx, root.ID, nil); err != nil {
		t.Fatal(err)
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
	return r, root.ID, media
}

func seriesByTitle(t *testing.T, a *app.App, title string) domain.SeriesCard {
	t.Helper()
	cards, err := a.Series(t.Context(), domain.SeriesQuery{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cards {
		if c.Series.Title == title {
			return c
		}
	}
	t.Fatalf("series %q not found in %+v", title, cards)
	return domain.SeriesCard{}
}

func recordWatchHistory(t *testing.T, r *rig, seriesID domain.SeriesID) {
	t.Helper()
	ctx := t.Context()
	p, err := r.app.OpenPlayer(ctx, app.PlayRequest{SeriesID: seriesID})
	if err != nil {
		t.Fatal(err)
	}
	m := <-r.mocks
	for u := range p.Updates {
		if u.Kind == playback.UpdateState && u.Snapshot.State == playback.StatePlaying {
			break
		}
	}
	if err := m.Emit(ctx, playback.Event{Kind: playback.EventPosition, Generation: 1, Position: 45 * time.Second}); err != nil {
		t.Fatal(err)
	}
	for u := range p.Updates {
		if u.Kind == playback.UpdatePosition && u.Snapshot.Position == 45*time.Second {
			break
		}
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
}

func seeExact(r *rig, text string) {
	r.Helper()
	r.until("exact text "+text, func() bool { return r.HasExactText(text) })
}

func clearAndType(r *rig, label, text string) {
	r.Helper()
	if err := r.Focus(label); err != nil {
		r.Fatal(err)
	}
	r.Key(ui.Cmd, ui.KeyA)
	r.Key(0, ui.KeyBackspace)
	if text != "" {
		r.Type(text)
	}
}

func TestRenameSeriesAndCancel(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	r.see("最近添加")
	r.press("追番")
	r.until("the poster", func() bool { _, ok := r.AccessNamed("海雾与口琴，未看"); return ok })
	r.rest()

	// Context menu on poster -> open rename dialog.
	if err := r.RightClick("海雾与口琴，未看"); err != nil {
		t.Fatal(err)
	}
	if err := r.ChooseMenuItem("重命名…"); err != nil {
		t.Fatal(err)
	}
	r.see("重命名")
	// Unchanged title cannot be saved; Enter does nothing and dialog stays open.
	r.Key(0, ui.KeyEnter)
	r.Advance(100 * time.Millisecond)
	if !r.HasText("重命名") {
		t.Fatal("unchanged title should not save or close")
	}
	// Current title starts selected, so Backspace empties it; empty cannot save.
	r.Key(0, ui.KeyBackspace)
	r.Key(0, ui.KeyEnter)
	r.Advance(100 * time.Millisecond)
	if !r.HasText("重命名") {
		t.Fatal("empty title should not save or close")
	}
	// Typing and pressing Escape cancels without mutating the store.
	r.Type("取消的新名字")
	r.Key(0, ui.KeyEscape)
	r.until("rename dialog closed", func() bool { return !r.HasText("重命名") })
	cards, err := r.app.Series(t.Context(), domain.SeriesQuery{})
	if err != nil || len(cards) != 1 || cards[0].Series.Title != "海雾与口琴" {
		t.Fatalf("escaped rename changed store: %+v, %v", cards, err)
	}

	// Open series page -> 更多 -> 重命名… -> type replaces selection -> Enter saves.
	r.press("海雾与口琴，未看")
	r.see("播放第 1 集")
	drainDownloads(r) // a load that ends late rebuilds the page and closes the menu
	r.rest()
	r.press("更多")
	r.chooseMenu("重命名…")
	r.see("重命名")
	// Render in light and dark to verify themes.
	r.SetDark(false)
	r.Image()
	r.SetDark(true)
	r.Image()
	r.Type("海雾物语")
	r.Key(0, ui.KeyEnter)
	r.until("renamed on series page", func() bool { return !r.HasText("重命名") && r.HasText("海雾物语") })

	updated, err := r.app.SeriesByID(t.Context(), cards[0].Series.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Series.Title != "海雾物语" || updated.Series.Origin != domain.OriginManual {
		t.Fatalf("series after rename: %+v", updated.Series)
	}
	if missed := r.Untracked(); len(missed) > 0 {
		t.Errorf("untracked reads: %q", missed)
	}
}

func TestMergeSeriesWithTrailAndHistory(t *testing.T) {
	r := newRig(t, "海雾与口琴", "铁皮花园", "星辰之歌")
	r.see("新添加")
	from := seriesByTitle(t, r.app, "铁皮花园")
	into := seriesByTitle(t, r.app, "海雾与口琴")

	// Record watch history on the source series before merging.
	recordWatchHistory(t, r, from.Series.ID)
	r.desk.reload()

	r.press("追番")
	r.until("wall ready", func() bool { _, ok := r.AccessNamed("铁皮花园，0 / 3"); return ok })
	r.rest()
	r.press("铁皮花园，0 / 3")
	r.see("第 3 集")
	drainDownloads(r) // a load that ends late rebuilds the page and closes the menu
	r.rest()

	// Open merge from series page's 更多 menu.
	r.press("更多")
	r.chooseMenu("合并到其他番剧…")
	r.see("合并到其他番剧")

	// Source series must be excluded from the destination list.
	if _, ok := r.AccessNamed("铁皮花园，2024 年，3 集"); ok {
		t.Fatal("current series appeared in merge destinations")
	}
	// Search narrows the list.
	r.Type("海雾")
	r.until("filtered out non-matching", func() bool { return !r.HasText("星辰之歌") && r.HasText("海雾与口琴") })
	r.press("海雾与口琴")
	r.press("继续")

	// Confirm step names both series and states only the consequence.
	r.see("将“铁皮花园”合并到“海雾与口琴”？")
	r.see("合并后原番剧会被删除，无法撤销")
	r.press("合并")

	// Navigates to destination series page; deleted series removed from d.details.
	r.until("destination series page", func() bool {
		now := r.desk.at.Peek()
		return now.page == pageSeries && now.series == into.Series.ID && !r.HasText("合并后原番剧会被删除，无法撤销")
	})
	r.see("海雾与口琴")
	if _, ok := r.desk.details[from.Series.ID]; ok {
		t.Fatalf("d.details still holds deleted series %d", from.Series.ID)
	}

	// History from the merged series is preserved and now points to the destination.
	hist, err := r.app.History(t.Context(), 10, 0)
	if err != nil || len(hist) != 1 || hist[0].Series == nil || hist[0].Series.ID != into.Series.ID {
		t.Fatalf("history after merge: %+v, %v", hist, err)
	}

	// Going back must never lead to the deleted series.
	r.rest()
	r.press("返回")
	r.until("back to library wall", func() bool {
		return r.desk.at.Peek().page == pageLibrary
	})
	if r.desk.at.Peek().series == from.Series.ID {
		t.Fatal("goBack led to deleted series")
	}
	if missed := r.Untracked(); len(missed) > 0 {
		t.Errorf("untracked reads: %q", missed)
	}
}

func TestMergeDisambiguatesSameTitleByYearAndEpisodes(t *testing.T) {
	r, _, _ := customRig(t, map[string]string{
		"同名番 (2011)/[组] 同名番 - 01 [1080p].mkv": strings.Repeat("a", 120),
		"同名番 (2024)/[组] 同名番 - 01 [1080p].mkv": strings.Repeat("b", 120),
		"同名番 (2024)/[组] 同名番 - 02 [1080p].mkv": strings.Repeat("c", 120),
		"待合并 (2024)/[组] 待合并 - 01 [1080p].mkv": strings.Repeat("d", 120),
	}, nil)
	r.see("新添加")
	r.press("追番")
	r.until("wall loaded", func() bool { _, ok := r.AccessNamed("待合并，未看"); return ok })
	r.rest()

	// Open merge from poster context menu.
	if err := r.RightClick("待合并，未看"); err != nil {
		t.Fatal(err)
	}
	if err := r.ChooseMenuItem("合并到其他番剧…"); err != nil {
		t.Fatal(err)
	}
	r.see("合并到其他番剧")
	r.see("2011 年，1 集")
	r.see("2024 年，2 集")
	// Pick the 2011 one specifically via its disambiguated label.
	r.press("同名番，2011 年，1 集")
	r.press("继续")
	r.see("将“待合并”合并到“同名番”？")
	r.press("合并")
	r.until("merge done", func() bool { return !r.HasText("将“待合并”合并到“同名番”？") })

	// Verify merged into the 2011 series (now 2 episodes or 1 episode with 2 assets).
	cards, err := r.app.Series(t.Context(), domain.SeriesQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(cards) != 2 {
		t.Fatalf("expected 2 series after merge, got %d", len(cards))
	}
	var s2011 domain.SeriesCard
	for _, c := range cards {
		if c.Series.Year == 2011 {
			s2011 = c
		}
	}
	eps, err := r.app.Episodes(t.Context(), s2011.Series.ID)
	if err != nil || len(eps) != 1 || len(eps[0].Assets) != 2 {
		t.Fatalf("expected 2011 series ep 1 to hold 2 assets, got %+v, %v", eps, err)
	}
}

func TestCorrectEpisodeSurvivesRescanAndEmptiesSeries(t *testing.T) {
	r, rootID, _ := customRig(t, map[string]string{
		"海雾与口琴 (2024)/[组] 海雾与口琴 - 01 [1080p].mkv": strings.Repeat("1", 120),
		"错认番 (2024)/[组] 错认番 - 01 [1080p].mkv":     strings.Repeat("2", 120),
	}, nil)
	r.see("新添加")
	r.press("追番")
	r.until("wall ready", func() bool { _, ok := r.AccessNamed("错认番，未看"); return ok })
	r.rest()

	wrong := seriesByTitle(t, r.app, "错认番")
	target := seriesByTitle(t, r.app, "海雾与口琴")

	r.press("错认番，未看")
	seeExact(r, "第 1 集")
	r.rest()

	// Right-click episode 1 -> 更正识别….
	if err := r.RightClick("第 1 集"); err != nil {
		t.Fatal(err)
	}
	if err := r.ChooseMenuItem("更正识别…"); err != nil {
		t.Fatal(err)
	}
	r.see("更正识别")
	// Prefilled from library state (not fresh parse): title is 错认番, episode is 1.
	if !r.HasText("错认番") {
		t.Fatal("dialog not prefilled with current series title")
	}

	// Reassign to 海雾与口琴 season 2 episode 4.
	clearAndType(r, "番剧", "海雾与口琴")
	clearAndType(r, "季", "2")
	clearAndType(r, "集", "4")
	r.press("保存")

	// Core deletes the now-empty auto series; page goes back cleanly to library.
	r.until("left emptied series", func() bool {
		return !r.HasText("更正识别") && r.desk.at.Peek().page == pageLibrary
	})
	if _, err := r.app.SeriesByID(t.Context(), wrong.Series.ID); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("expected emptied series deleted, err=%v", err)
	}
	if _, ok := r.desk.details[wrong.Series.ID]; ok {
		t.Fatalf("d.details still holds emptied series %d", wrong.Series.ID)
	}

	checkAssigned := func(stage string) {
		t.Helper()
		eps, err := r.app.Episodes(t.Context(), target.Series.ID)
		if err != nil {
			t.Fatal(err)
		}
		var found *domain.AssetView
		for _, ep := range eps {
			if ep.Season != nil && ep.Season.Number != nil && *ep.Season.Number == 2 && ep.Episode.Number != nil && *ep.Episode.Number == 4 && len(ep.Assets) == 1 {
				a := ep.Assets[0]
				found = &a
			}
		}
		if found == nil {
			t.Fatalf("%s: season 2 episode 4 not found in %+v", stage, eps)
		}
		if found.Asset.Match != domain.MatchManual {
			t.Fatalf("%s: expected MatchManual, got %s", stage, found.Asset.Match)
		}
	}
	checkAssigned("after save")

	// Rescanning the root must keep the manual assignment.
	if _, err := r.app.Scan(t.Context(), rootID, nil); err != nil {
		t.Fatal(err)
	}
	checkAssigned("after rescan")

	// Reopening 更正识别… on that moved file must prefill from the library
	// (海雾与口琴 / 2 / 4), not from a fresh parse of "[组] 错认番 - 01".
	r.desk.reload()
	r.until("wall has target", func() bool { _, ok := r.AccessNamed("海雾与口琴，未看"); return ok })
	r.rest()
	r.press("海雾与口琴，未看")
	seeExact(r, "第 4 集")
	r.rest()
	if err := r.RightClick("第 4 集"); err != nil {
		t.Fatal(err)
	}
	if err := r.ChooseMenuItem("更正识别…"); err != nil {
		t.Fatal(err)
	}
	r.see("更正识别")
	if !r.HasText("海雾与口琴") || !r.HasText("2") || !r.HasText("4") {
		t.Fatalf("expected prefill from library (海雾与口琴/2/4), got %q", r.Texts())
	}
	r.Key(0, ui.KeyEscape)
	r.until("closed", func() bool { return !r.HasText("更正识别") })
}

func TestCorrectMultiFileAndOfflineEpisode(t *testing.T) {
	r, _, media := customRig(t, map[string]string{
		"海雾与口琴 (2024)/[A组] 海雾与口琴 - 01 [1080p].mkv": strings.Repeat("a", 120),
		"海雾与口琴 (2024)/[B组] 海雾与口琴 - 01 [720p].mkv":  strings.Repeat("b", 120),
	}, nil)
	r.see("最近添加")
	r.press("追番")
	r.until("wall", func() bool { _, ok := r.AccessNamed("海雾与口琴，未看"); return ok })
	r.press("海雾与口琴，未看")
	r.see("2 个版本")
	r.rest()

	// Episode has two files; dialog lets user choose which file, named like the version menu.
	if err := r.RightClick("第 1 集"); err != nil {
		t.Fatal(err)
	}
	if err := r.ChooseMenuItem("更正识别…"); err != nil {
		t.Fatal(err)
	}
	r.see("更正识别")
	r.see("A组")
	r.see("B组")
	r.press("B组")
	clearAndType(r, "集", "2")
	away := filepath.Join(r.dir, "away")
	r.moveAndRescan(media, away)
	for _, group := range []string{"A组", "B组"} {
		offline := false
		for _, a := range r.AccessAll() {
			if a.Role == ui.RoleRadio && strings.Contains(a.Name, group) && strings.Contains(a.Name, "硬盘未连接") {
				offline = true
			}
		}
		if !offline {
			t.Errorf("%s still looks available", group)
		}
	}
	r.press("保存")
	r.until("episode 2 created", func() bool { return !r.HasText("更正识别") && r.HasText("第 2 集") })
	r.see("硬盘未连接")
	r.rest()

	// Even when offline, episode row's context menu opens and allows 更正识别….
	if err := r.RightClick("第 2 集"); err != nil {
		t.Fatal(err)
	}
	if err := r.ChooseMenuItem("更正识别…"); err != nil {
		t.Fatal(err)
	}
	r.see("更正识别")
	clearAndType(r, "集", "3")
	r.moveAndRescan(away, media)
	if r.HasText("硬盘未连接") || r.HasText("文件缺失") {
		t.Errorf("a reconnected file still looks missing: %q", r.Texts())
	}
	r.press("保存")
	r.until("offline asset corrected to ep 3", func() bool { return !r.HasText("更正识别") && r.HasText("第 3 集") })
}

func TestCorrectMultiEpisodeAssetWarns(t *testing.T) {
	r, _, _ := customRig(t, map[string]string{
		"海雾与口琴 (2024)/[组] 海雾与口琴 - 01-02 [1080p].mkv": strings.Repeat("m", 120),
	}, nil)
	r.see("最近添加")
	r.press("追番")
	r.until("wall", func() bool { _, ok := r.AccessNamed("海雾与口琴，未看"); return ok })
	r.press("海雾与口琴，未看")
	r.see("第 1 集")
	r.see("第 2 集")
	r.rest()

	if err := r.RightClick("第 1 集"); err != nil {
		t.Fatal(err)
	}
	if err := r.ChooseMenuItem("更正识别…"); err != nil {
		t.Fatal(err)
	}
	r.see("更正识别")
	// Must warn explicitly rather than silently reducing 01-02 to one episode.
	r.see("当前对应 2 集，保存后只保留 1 集")

	// Cancelling preserves both episodes.
	r.Key(0, ui.KeyEscape)
	r.until("closed", func() bool { return !r.HasText("更正识别") })
	s := seriesByTitle(t, r.app, "海雾与口琴")
	eps, err := r.app.Episodes(t.Context(), s.Series.ID)
	if err != nil || len(eps) != 2 {
		t.Fatalf("expected 2 episodes kept after cancel, got %+v, %v", eps, err)
	}

	// Saving after seeing the warning reduces it to 1 episode.
	if err := r.RightClick("第 1 集"); err != nil {
		t.Fatal(err)
	}
	if err := r.ChooseMenuItem("更正识别…"); err != nil {
		t.Fatal(err)
	}
	r.see("当前对应 2 集，保存后只保留 1 集")
	r.press("保存")
	r.until("reduced to one episode", func() bool { return !r.HasText("更正识别") && !r.HasText("第 2 集") })
	eps, err = r.app.Episodes(t.Context(), s.Series.ID)
	if err != nil || len(eps) != 1 {
		t.Fatalf("expected 1 episode after save, got %+v, %v", eps, err)
	}
}

func TestCorrectAmbiguousTitleStaysOpen(t *testing.T) {
	r, _, _ := customRig(t, map[string]string{
		"同名番 (2011)/[组] 同名番 - 01 [1080p].mkv":     strings.Repeat("a", 120),
		"同名番 (2024)/[组] 同名番 - 01 [1080p].mkv":     strings.Repeat("b", 120),
		"海雾与口琴 (2024)/[组] 海雾与口琴 - 01 [1080p].mkv": strings.Repeat("c", 120),
	}, nil)
	r.see("新添加")
	r.press("追番")
	r.until("wall", func() bool { _, ok := r.AccessNamed("海雾与口琴，未看"); return ok })
	r.press("海雾与口琴，未看")
	seeExact(r, "第 1 集")
	r.rest()

	if err := r.RightClick("第 1 集"); err != nil {
		t.Fatal(err)
	}
	if err := r.ChooseMenuItem("更正识别…"); err != nil {
		t.Fatal(err)
	}
	r.see("更正识别")
	clearAndType(r, "番剧", "同名番")
	r.press("保存")

	// Must show actionable conflict message and keep dialog open with typed text.
	r.see("有多部同名番剧，请先重命名或合并")
	if !r.HasText("更正识别") || !r.HasText("同名番") {
		t.Fatalf("dialog did not stay open with text: %q", r.Texts())
	}
}

// blockingCatalog pauses RenameSeries once so we can verify double-submit guard.
type blockingCatalog struct {
	app.Catalog
	mu      sync.Mutex
	calls   int
	entered chan struct{}
	release chan struct{}
}

func (b *blockingCatalog) RenameSeries(ctx context.Context, id domain.SeriesID, title string) error {
	b.mu.Lock()
	b.calls++
	first := b.calls == 1
	b.mu.Unlock()
	if first {
		close(b.entered)
		<-b.release
	}
	return b.Catalog.RenameSeries(ctx, id, title)
}

func TestDialogPreventsDoubleSubmitWhileBusy(t *testing.T) {
	var gate *blockingCatalog
	r, _, _ := customRig(t, map[string]string{
		"海雾与口琴 (2024)/[组] 海雾与口琴 - 01 [1080p].mkv": strings.Repeat("x", 120),
	}, func(c app.Catalog) app.Catalog {
		gate = &blockingCatalog{Catalog: c, entered: make(chan struct{}), release: make(chan struct{})}
		return gate
	})
	r.see("最近添加")
	r.press("追番")
	r.until("wall", func() bool { _, ok := r.AccessNamed("海雾与口琴，未看"); return ok })
	r.rest()

	if err := r.RightClick("海雾与口琴，未看"); err != nil {
		t.Fatal(err)
	}
	if err := r.ChooseMenuItem("重命名…"); err != nil {
		t.Fatal(err)
	}
	r.see("重命名")
	r.Type("新番剧名")
	r.Key(0, ui.KeyEnter)
	<-gate.entered
	// Repeated Enter and Escape while busy must neither resend nor dismiss.
	r.Key(0, ui.KeyEnter)
	r.Key(0, ui.KeyEscape)
	r.Advance(100 * time.Millisecond)
	if !r.HasText("重命名") {
		t.Fatal("dialog dismissed while save was still running")
	}
	close(gate.release)
	r.until("rename finished", func() bool { return !r.HasText("重命名") && r.HasText("新番剧名") })

	gate.mu.Lock()
	calls := gate.calls
	gate.mu.Unlock()
	if calls != 1 {
		t.Fatalf("expected 1 RenameSeries call, got %d", calls)
	}
}

func TestAssignKindShowsOpeningAndEndingInFull(t *testing.T) {
	var truncated ui.Reader[bool]
	w := ui.NewTester(func() {
		form := newAssignForm("", "1", "1", domain.EpisodeRegular)
		row := ui.Row().Style(s.Gap(12))
		row.Children(func() { assignDetailFields(form, func() {}) })
		truncated = row.Truncated()
	}, 284, 80)
	defer w.Close()
	for _, name := range []string{"无字幕片头", "无字幕片尾"} {
		if err := w.Click("类型"); err != nil {
			t.Fatal(err)
		}
		if err := w.ChooseMenuItem(name); err != nil {
			t.Fatal(err)
		}
		w.Frame()
		v, ok := w.AccessByRole(ui.RolePopUpButton, "类型")
		if !ok || v.Value != name || truncated.Peek() || v.Bounds != v.UnclippedBounds {
			t.Errorf("want %q in full, got %q at %v, truncated=%t", name, v.Value, v.Bounds, truncated.Peek())
		}
	}
	if len(w.Untracked())+len(w.StaticEffects()) != 0 {
		t.Fatal(w.Untracked(), w.StaticEffects())
	}
}

func TestPendingFieldsStayTogether(t *testing.T) {
	r, _, _ := customRig(t, map[string]string{"mystery.mkv": strings.Repeat("p", 120)}, nil)
	r.press("追番")
	r.see("1 个文件待确认")
	r.press("1 个文件待确认")
	r.see("可能是“mystery”，未识别集数")
	for _, width := range []float32{900, 1280} {
		r.Resize(width, 600)
		r.rest()
		first := r.at("番剧")
		if first.W < 192 {
			t.Fatalf("the title is cramped at %v: %v", width, first)
		}
		end := first.X + first.W
		for _, field := range []string{"季", "集", "类型", "确认"} {
			at := r.at(field)
			if at.Y+at.H/2 != first.Y+first.H/2 || at.X < end || at.X+at.W > width-edge {
				t.Fatalf("at width %v %q left the form row: %v after %v", width, field, at, first)
			}
			end = at.X + at.W
		}
	}
}

func TestPendingPageUsesSharedForm(t *testing.T) {
	r, _, _ := customRig(t, map[string]string{
		"mystery.mkv": strings.Repeat("p", 120),
	}, nil)
	r.press("追番")
	r.see("1 个文件待确认")
	r.press("1 个文件待确认")
	r.see("mystery.mkv")
	r.see("可能是“mystery”，未识别集数") // it fills the form when it comes

	r.press("类型")
	r.chooseMenu("特别篇")
	if v, ok := r.AccessByRole(ui.RolePopUpButton, "类型"); !ok || v.Value != "特别篇" {
		t.Fatalf("missing selected episode kind: %+v", v)
	}
	r.press("类型")
	r.chooseMenu("正片")

	// Empty submission validates and shows feedback.
	r.press("确认")
	r.see("请填写番名和集数")

	// Valid submission assigns the pending file.
	clearAndType(r, "番剧", "手动番剧")
	clearAndType(r, "集", "1")
	r.press("确认")
	r.see("没有待确认的文件")
	s := seriesByTitle(t, r.app, "手动番剧")
	if s.Episodes != 1 {
		t.Fatalf("expected 1 episode, got %+v", s)
	}
}

type gatedProber struct {
	fakeProber
	release chan struct{}
}

func (p gatedProber) Probe(ctx context.Context, path string) (domain.MediaInfo, error) {
	select {
	case <-p.release:
	case <-ctx.Done():
		return domain.MediaInfo{}, ctx.Err()
	}
	return p.fakeProber.Probe(ctx, path)
}

// Reading a file can take longer than typing: what was typed stays, and the
// rest is still filled in.
func TestPendingGuessKeepsWhatWasTyped(t *testing.T) {
	for _, typed := range []struct{ field, text, title, number string }{
		{"番剧", "手动番剧", "手动番剧", ""},
		{"集", "7", "mystery", "7"},
	} {
		t.Run(typed.field, func(t *testing.T) {
			p := gatedProber{release: make(chan struct{})}
			r := newRigWith(t, func(deps *app.Deps, media string) {
				deps.Prober = p
				if err := os.WriteFile(filepath.Join(media, "mystery.mkv"), []byte(strings.Repeat("p", 120)), 0o644); err != nil {
					t.Fatal(err)
				}
			}, "海雾与口琴")
			r.press("追番")
			r.see("1 个文件待确认")
			r.press("1 个文件待确认")
			r.see("正在识别…")
			// Finish the page transition while the probe is still blocked.
			r.rest()
			clearAndType(r, typed.field, typed.text)
			if v, ok := r.AccessNamed(typed.field); !ok || v.Value != typed.text {
				t.Fatalf("before probe: %s holds %q, want %q", typed.field, v.Value, typed.text)
			}
			// A rescan republishes source metadata for the same file.
			shelf := *r.desk.shelf.Peek()
			shelf.pending = append([]domain.AssetView(nil), shelf.pending...)
			shelf.pending[0].Sources = nil
			r.desk.shelf.Set(&shelf)
			r.rest()
			close(p.release)
			r.see("可能是“mystery”，未识别集数")
			for field, want := range map[string]string{"番剧": typed.title, "集": typed.number} {
				if v, ok := r.AccessNamed(field); !ok || v.Value != want {
					t.Errorf("%s holds %q, want %q", field, v.Value, want)
				}
			}
		})
	}
}
