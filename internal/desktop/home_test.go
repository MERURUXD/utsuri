package desktop

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/playback"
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

func TestHomeContinueCardsAndPendingCard(t *testing.T) {
	// Two matched shows plus two unparseable pending files populate the hero,
	// continueCard row, and pendingCard on Home.
	r, _, media := customRig(t, map[string]string{
		"海雾与口琴/[组] 海雾与口琴 - 01 [1080p].mkv": "show1 ep1",
		"海雾与口琴/[组] 海雾与口琴 - 02 [1080p].mkv": "show1 ep2",
		"铁皮花园/[组] 铁皮花园 - 01 [1080p].mkv":   "show2 ep1",
		"mystery_clip.mkv": "pending one",
		"another_clip.mkv": "pending two",
	}, nil)

	s1 := seriesByTitle(t, r.app, "海雾与口琴")
	s2 := seriesByTitle(t, r.app, "铁皮花园")

	// Watch pending file, then 铁皮花园, then 海雾与口琴 so 海雾与口琴 is the
	// hero and both 铁皮花园 and mystery_clip.mkv appear as continueCards.
	pendingPath := filepath.Join(media, "mystery_clip.mkv")
	saveProgress(t, r, app.PlayRequest{Path: pendingPath}, 2*time.Minute)
	saveProgress(t, r, app.PlayRequest{SeriesID: s2.Series.ID}, 3*time.Minute)
	saveProgress(t, r, app.PlayRequest{SeriesID: s1.Series.ID}, 4*time.Minute)

	var revealed string
	r.desk.Reveal = func(path string) { revealed = path }
	r.desk.c.Post(r.desk.reload)
	r.see("继续播放")
	r.see("2 个文件待确认")
	r.rest()

	// Context menu on the series continueCard exposes series navigation,
	// marking watched, and Reveal in Finder.
	cardLabel := "铁皮花园 第 1 集，还剩 21 分钟"
	r.until("series continue card", func() bool { _, ok := r.AccessNamed(cardLabel); return ok })
	if err := r.Hover(cardLabel); err != nil {
		t.Fatal(err)
	}
	if err := r.RightClick(cardLabel); err != nil {
		t.Fatal(err)
	}
	menu := r.Menu()
	for _, want := range []string{"打开番剧页", "标记为看过", "在访达中显示"} {
		if !slices.Contains(menu, want) {
			t.Fatalf("continueCard menu %q missing %q", menu, want)
		}
	}
	if err := r.ChooseMenuItem("在访达中显示"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(revealed, "铁皮花园") {
		t.Fatalf("Reveal got %q, want 铁皮花园 asset", revealed)
	}

	// Clicking the series continueCard resumes via continueRequest(EpisodeID).
	r.press(cardLabel)
	m := <-r.mocks
	r.until("continueCard opened 铁皮花园 at 3m", func() bool {
		opens := m.State().Opens
		return len(opens) == 1 && strings.Contains(opens[0].Path, "铁皮花园") && opens[0].Start == 3*time.Minute
	})
	r.press("返回")
	r.until("closed series continue player", func() bool { return m.State().Closed && r.desk.player.Peek() == nil })
	r.rest()

	// Clicking the pending continueCard resumes via continueRequest(Path).
	pendingLabel := "mystery_clip.mkv 待确认，还剩 22 分钟"
	r.until("pending continue card", func() bool { _, ok := r.AccessNamed(pendingLabel); return ok })
	r.press(pendingLabel)
	m2 := <-r.mocks
	r.until("pending continueCard opened path at 2m", func() bool {
		opens := m2.State().Opens
		return len(opens) == 1 && opens[0].Path == pendingPath && opens[0].Start == 2*time.Minute
	})
	r.press("返回")
	r.until("closed pending continue player", func() bool { return m2.State().Closed && r.desk.player.Peek() == nil })
	r.rest()

	// Hero "更多" menu can start over from 0:00 or mark the episode watched.
	drainDownloads(r) // a load that ends late rebuilds the page and closes the menu
	r.press("更多")
	r.Advance(menuTime)
	r.press("从头播放")
	mHero := nextMock(r)
	r.until("hero start over opened at 0:00", func() bool {
		opens := mHero.State().Opens
		return len(opens) == 1 && strings.Contains(opens[0].Path, "海雾与口琴") && opens[0].Start == 0
	})
	r.rest()
	r.press("返回")
	r.until("closed hero start over", func() bool { return mHero.State().Closed && r.desk.player.Peek() == nil })
	drainDownloads(r)
	r.rest()

	r.press("更多")
	r.Advance(menuTime)
	r.press("标记为看过")
	r.see("播放下一集")
	r.see("接着看第 2 集")
	if got := seriesByTitle(t, r.app, "海雾与口琴").Watched; got != 1 {
		t.Fatalf("hero 标记为看过 left Watched=%d, want 1", got)
	}

	// Clicking the pendingCard ("去确认") opens the pending confirmation page.
	r.press("去确认")
	r.see("待确认")
	r.see("mystery_clip.mkv")
}

func TestLibraryOfflineNoteAndFavorite(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	r.see("最近添加")

	// Add a second root representing a removable drive and scan it, then unplug it.
	usb := filepath.Join(r.dir, "usb")
	ep := filepath.Join(usb, "远方的岛", "[组] 远方的岛 - 01 [1080p].mkv")
	if err := os.MkdirAll(filepath.Dir(ep), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ep, []byte("offline show ep 1"), 0o644); err != nil {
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

	r.press("追番")
	r.see("“usb”未连接，1 部番剧无法播放")
	r.see("硬盘未连接")
	r.rest()

	// Favorite via context menu on the library poster (with system menus enabled).
	if err := r.RightClick("海雾与口琴，未看"); err != nil {
		t.Fatal(err)
	}
	if err := r.ChooseMenuItem("收藏"); err != nil {
		t.Fatal(err)
	}
	r.until("favorite saved in store", func() bool {
		return seriesByTitle(t, r.app, "海雾与口琴").Series.Favorite
	})
	r.until("favorite count updated", func() bool { _, ok := r.AccessNamed("收藏 1"); return ok })
	// Wait for the library grid query to finish remaking the poster cell with
	// Favorite == true before opening its context menu again.
	r.desk.jobs.Wait()
	r.rest()

	// Unfavorite using in-window popover menus (SetSystemMenus(false)).
	r.SetSystemMenus(false)
	if err := r.RightClick("海雾与口琴，未看"); err != nil {
		t.Fatal(err)
	}
	r.see("取消收藏")
	r.press("取消收藏")
	r.until("unfavorited in store", func() bool {
		return !seriesByTitle(t, r.app, "海雾与口琴").Series.Favorite
	})
	r.until("favorite count back to 0", func() bool { _, ok := r.AccessNamed("收藏 0"); return ok })

	// Favorite from the series detail page heart button.
	r.rest()
	r.press("海雾与口琴，未看")
	r.see("播放第 1 集")
	r.rest()
	r.press("收藏")
	r.until("heart favorited in store", func() bool {
		return seriesByTitle(t, r.app, "海雾与口琴").Series.Favorite
	})
	r.until("heart label flipped", func() bool { _, ok := r.AccessNamed("取消收藏"); return ok })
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
	r.DragFilesOut()
	r.until("drop hint hidden", func() bool { return !r.HasText("松开以添加文件夹") })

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
