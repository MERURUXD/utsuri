package desktop

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/schedule"
	"utsuri/internal/settings"
)

type fakeDownloads struct {
	app.Releases
	items        []domain.Download
	releases     []domain.TorrentRelease
	requests     []domain.DownloadRequest
	limits       domain.DownloadLimits
	signal       func()
	reads, marks int
	lastImport   uint64
	removed      []bool
	names        []string
	search       string
	block        chan struct{}
	failImport   bool
}

func (f *fakeDownloads) Find(ctx context.Context, id int, names []string) ([]domain.TorrentRelease, error) {
	f.names = names
	if f.block != nil {
		close(f.block)
		<-ctx.Done()
	}
	return f.releases, nil
}
func (f *fakeDownloads) Search(ctx context.Context, text string) ([]domain.TorrentRelease, error) {
	f.search = text
	return []domain.TorrentRelease{{Hash: "manual", Title: "手动结果"}}, nil
}
func (f *fakeDownloads) List() []domain.Download           { f.reads++; return slices.Clone(f.items) }
func (f *fakeDownloads) Subscribe(fn func()) func()        { f.signal = fn; return func() { f.signal = nil } }
func (f *fakeDownloads) SetLimits(l domain.DownloadLimits) { f.limits = l }
func (f *fakeDownloads) Add(ctx context.Context, r domain.DownloadRequest) (domain.Download, error) {
	f.requests = append(f.requests, r)
	if r.Magnet == "bad" {
		return domain.Download{}, domain.E(domain.CodeTimeout, "add", nil)
	}
	dl := domain.Download{Title: r.Title, Hash: r.Magnet, State: domain.DownloadRunning, Folder: r.Folder}
	f.items = append(f.items, dl)
	f.signal()
	return dl, nil
}
func (f *fakeDownloads) Pause(ctx context.Context, hash string) error {
	f.items[0].State = domain.DownloadPaused
	f.signal()
	return nil
}
func (f *fakeDownloads) Resume(ctx context.Context, hash string) error {
	f.items[0].State = domain.DownloadRunning
	f.signal()
	return nil
}
func (f *fakeDownloads) Remove(ctx context.Context, hash string, files bool) error {
	f.removed = append(f.removed, files)
	f.items = nil
	f.signal()
	return nil
}
func (f *fakeDownloads) MarkImported(ctx context.Context, dl domain.Download) error {
	f.marks++
	f.lastImport = dl.Instance
	if f.failImport {
		return domain.E(domain.CodeInternal, "mark", nil)
	}
	return nil
}

func downloadRig(t *testing.T, f *fakeDownloads, names ...string) *rig {
	r := newRigWith(t, func(d *app.Deps, media string) {
		d.Downloads, d.Releases = f, f
		for i := range f.items {
			f.items[i].Folder = media
		}
	}, names...)
	r.Resize(900, 700)
	drainDownloads(r)
	return r
}

func drainDownloads(r *rig) {
	for range 8 {
		r.desk.requests.Wait()
		r.Advance(40 * time.Millisecond)
	}
	if missed := r.Untracked(); len(missed) > 0 {
		r.Fatalf("untracked: %q", missed)
	}
}

func TestReleaseDescription(t *testing.T) {
	for title, want := range map[string]string{
		"春风 - 03 [1080P][简日双语]":              "第 3 集　1080p　简日",
		"春风 S02E09 [4K][繁體]":                 "第 9 集　4K　繁",
		"第12話 [CHS][CHT]":                    "第 12 集　简繁",
		"春风 [01-12] [720p]":                  "720p",
		"春风 2025 [10bit] [x264] 24fps":       "",
		"春风 [1080p][720p]":                   "",
		"[甲] 风 - 03 [WebRip 1080p][简繁日内封字幕]": "第 3 集　1080p　简繁日", "[甲] 风 [04][简繁内封]": "第 4 集　简繁",
	} {
		got := describeReleases([]domain.TorrentRelease{{Title: title}}).rows[0].info
		if got != want {
			t.Errorf("%s = %q, want %q", title, got, want)
		}
	}
}

func TestDownloadReleases(t *testing.T) {
	f := &fakeDownloads{items: []domain.Download{{Hash: "old", State: domain.DownloadPaused}}, releases: []domain.TorrentRelease{
		{Title: "已有资源", Hash: "old", Group: "乙"},
		{Title: "第一项 [720p]", Hash: "bad", Magnet: "bad", Group: "甲", Size: 1024},
		{Title: "第二项 [1080p]", Hash: "ok", Magnet: "ok", Group: "甲", Size: 2048, Published: time.Now()},
	}}
	for i := range 240 {
		f.releases = append(f.releases, domain.TorrentRelease{Hash: fmt.Sprint(i), Title: strings.Repeat("长标题", 35) + fmt.Sprint(i)})
	}
	found := describeReleases(f.releases)
	if !slices.Equal(found.groups, []string{"甲", "乙", ""}) || found.rows[0].Hash != "ok" {
		t.Fatal(found.groups)
	}
	r := downloadRig(t, f)
	r.desk.PickFolder = func() string { return r.dir }
	r.desk.showReleases(domain.Subject{ID: 42, Title: "风", Original: "風", Aliases: []string{"春风"}})
	drainDownloads(r)
	if !slices.Equal(f.names, []string{"风", "風", "春风"}) || r.HasText(found.rows[200].Title) {
		t.Fatal(f.names)
	}
	r.press("已有资源")
	if r.Checked("已有资源") {
		t.Fatal("existing selected")
	}
	r.press("甲")
	r.press("720p")
	if r.HasText("第二项") {
		t.Fatal("filter")
	}
	r.press("第一项 [720p]")
	r.press("1080p")
	if err := r.Focus("第二项 [1080p]"); err != nil {
		t.Fatal(err)
	}
	r.Key(0, ui.KeySpace)
	for _, dark := range []bool{false, true} {
		r.SetDark(dark)
		r.Image()
	}
	r.press("下载 2 项 · 3 KB")
	drainDownloads(r)
	if len(f.requests) != 2 || f.requests[0].Subject != 42 || f.requests[0].Folder != filepath.Join(r.dir, "风") || !r.HasText("连接超时") || r.prefs.Get().DownloadFolder != r.dir {
		t.Fatal(f.requests, r.Texts())
	}
	r.rest()
	r.press("查看下载")
	drainDownloads(r)
	if !r.HasText("第二项") {
		t.Fatal(r.Texts())
	}
}

func TestDownloadSearchCancellation(t *testing.T) {
	for _, closeDialog := range []bool{true, false} {
		f := &fakeDownloads{block: make(chan struct{}), releases: []domain.TorrentRelease{{Title: "旧结果"}}}
		r := downloadRig(t, f)
		r.desk.showReleases(domain.Subject{ID: 3, Title: "春风"})
		r.rest()
		<-f.block
		if closeDialog {
			r.press("取消")
		} else {
			r.press("手动搜索")
			r.press("搜索")
		}
		r.rest()
		drainDownloads(r)
		if r.HasText("旧结果") || !closeDialog && (!r.HasText("手动结果") || f.search != "春风") {
			t.Fatal(r.Texts())
		}
	}
}

func TestDownloadPage(t *testing.T) {
	f := &fakeDownloads{}
	r := downloadRig(t, f)
	if f.limits != (domain.DownloadLimits{Active: 3, Upload: 1024 * 1024}) {
		t.Fatal(f.limits)
	}
	r.desk.set(func(p *settings.Settings) {
		p.DownloadSeed = true
		p.DownloadUpload = 128
		p.DownloadFolder = filepath.Join(r.dir, "removed")
	})
	r.desk.PickFolder = func() string { return r.dir }
	r.press("下载")
	r.rest()
	r.press("添加磁力链接…")
	r.rest()
	clearAndType(r, "磁力链接", "http://invalid")
	r.press("添加")
	if !r.HasText("链接无效") {
		t.Fatal(r.Texts())
	}
	magnet := "magnet:?xt=urn:btih:" + strings.Repeat("a", 40)
	clearAndType(r, "磁力链接", magnet)
	r.Key(0, ui.KeyEnter)
	drainDownloads(r)
	if len(f.requests) != 1 || f.requests[0].Magnet != magnet || f.limits.Upload != 128*1024 || !f.limits.Seed {
		t.Fatal(f.requests, f.limits, r.Texts())
	}
	n := f.reads
	r.Advance(time.Second)
	if f.reads != n+1 {
		t.Fatal("poll", n, f.reads)
	}
	r.press("暂停")
	drainDownloads(r)
	n = f.reads
	r.rest()
	if n != f.reads || !r.HasText("已暂停") {
		t.Fatal("paused", r.Texts())
	}
	r.press("继续")
	drainDownloads(r)
	r.press("首页")
	drainDownloads(r)
	n = f.reads
	r.rest()
	if f.reads != n {
		t.Fatal("hidden poll")
	}
	f.items[0].State = domain.DownloadDone
	f.items[0].Imported = true
	f.items[0].Series = "春风"
	f.signal()
	drainDownloads(r)
	if !r.HasText("春风下载完成") {
		t.Fatal(r.Texts())
	}
	r.press("下载")
	r.rest()
	r.press("删除")
	r.rest()
	if !r.Focused("仅移除记录") || !r.HasText("同时删除视频") {
		t.Fatal(r.Texts())
	}
	r.Key(0, ui.KeyEnter)
	drainDownloads(r)
	if !slices.Equal(f.removed, []bool{false}) {
		t.Fatal(f.removed)
	}
}

type delayedDownloadCatalog struct {
	app.Catalog
	hold    atomic.Bool
	started chan struct{}
	release chan error
}

func (c *delayedDownloadCatalog) Pending(ctx context.Context) ([]domain.AssetView, error) {
	if !c.hold.Load() {
		return c.Catalog.Pending(ctx)
	}
	// The reload already has its series list. Hold it without holding SQLite.
	select {
	case c.started <- struct{}{}:
	default:
	}
	select {
	case err := <-c.release:
		if err != nil {
			return nil, err
		}
		return c.Catalog.Pending(ctx)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func downloadImportRig(t *testing.T, subject int) (*rig, *fakeDownloads, *delayedDownloadCatalog) {
	t.Helper()
	const title = "晴空列车 S01E01.mkv"
	f := &fakeDownloads{items: []domain.Download{{
		Hash: "episode", Title: title, Subject: subject, State: domain.DownloadRunning,
		Files: []string{title}, Size: 10 << 20, Done: 9 << 20,
	}}}
	c := &delayedDownloadCatalog{started: make(chan struct{}, 1), release: make(chan error, 1)}
	r := newRigWith(t, func(d *app.Deps, media string) {
		d.Downloads, d.Releases = f, f
		c.Catalog, d.Catalog = d.Catalog, c
		f.items[0].Folder = media
	}, "海雾")
	drainDownloads(r)
	r.press("下载")
	r.rest()
	if err := os.WriteFile(filepath.Join(f.items[0].Folder, title), []byte("new episode"), 0600); err != nil {
		t.Fatal(err)
	}
	c.hold.Store(true)
	return r, f, c
}

func TestDownloadWaitsForImport(t *testing.T) {
	for _, subject := range []int{0, 51} {
		r, f, catalog := downloadImportRig(t, subject)
		title := f.items[0].Title
		old := r.desk.shelf.Peek()
		r.desk.reload()
		r.until("snapshot before import", func() bool { return len(catalog.started) > 0 })
		checkPending := func(phase string) {
			t.Helper()
			row, ok := r.AccessByRole(ui.RoleButton, title)
			if !ok || !row.Disabled || !row.Busy || !strings.Contains(row.Description, "正在入库") || !r.HasText("正在入库") {
				t.Errorf("subject %d during %s: disabled=%t busy=%t description=%q, %v", subject, phase, row.Disabled, row.Busy, row.Description, r.Texts())
			}
		}
		// The file has arrived but an earlier scan still owns the scanner.
		func() {
			r.desk.scans.Lock()
			defer r.desk.scans.Unlock()
			f.items[0].State = domain.DownloadDone
			f.items[0].Done = f.items[0].Size
			f.signal()
			r.rest()
			checkPending("scan")
		}()
		r.until("import finished", func() bool { return r.desk.downloads.importing == nil })
		checkPending("library reload")
		catalog.release <- nil
		r.until("old snapshot published", func() bool { return r.desk.shelf.Peek() != old })
		r.rest()
		checkPending("old snapshot")
		close(catalog.release)
		drainDownloads(r)
		row, ok := r.AccessByRole(ui.RoleButton, title)
		if !ok || row.Disabled || row.Busy || r.HasText("正在入库") || f.marks != 1 {
			t.Fatalf("subject %d after import: %+v, %v", subject, row, r.Texts())
		}
		r.press(title)
		drainDownloads(r)
		if r.desk.at.Peek().page != pageSeries || r.HasText("找不到番剧") {
			t.Fatal(r.Texts())
		}
	}
}

func TestDownloadImportEndsOnReloadFailure(t *testing.T) {
	r, f, catalog := downloadImportRig(t, 0)
	title := f.items[0].Title
	old := r.desk.shelf.Peek()
	catalog.release <- domain.E(domain.CodeUnavailable, "read library", nil)
	close(catalog.release)
	f.items[0].Done = f.items[0].Size
	f.items[0].State = domain.DownloadDone
	f.signal()
	drainDownloads(r)
	row, ok := r.AccessByRole(ui.RoleButton, title)
	if !ok || row.Busy || !row.Disabled || r.HasText("正在入库") || r.desk.shelf.Peek() != old || f.marks != 1 {
		t.Errorf("failed reload: busy=%t disabled=%t imports=%d, %v", row.Busy, row.Disabled, f.marks, r.Texts())
	}
	r.desk.reload()
	drainDownloads(r)
	row, ok = r.AccessByRole(ui.RoleButton, title)
	if !ok || row.Busy || row.Disabled || f.marks != 1 {
		t.Fatal("refresh did not recover", r.Texts())
	}
}

func TestDownloadReplacedBeforeScan(t *testing.T) {
	r, f, catalog := downloadImportRig(t, 0)
	close(catalog.release)
	func() {
		r.desk.scans.Lock()
		defer r.desk.scans.Unlock()
		f.items[0].State = domain.DownloadDone
		r.desk.refreshDownloads()
		// Both notifications were coalesced. The next snapshot already
		// shows the replacement as finished.
		f.items[0].Instance++
		r.desk.refreshDownloads()
	}()
	drainDownloads(r)
	if f.marks != 1 || f.lastImport != f.items[0].Instance {
		t.Fatalf("expected only the replacement to import: %d marks, last instance %d", f.marks, f.lastImport)
	}
}

func TestDownloadReplacedBeforeImportCallback(t *testing.T) {
	r, f, catalog := downloadImportRig(t, 0)
	close(catalog.release)
	f.items[0].State = domain.DownloadDone
	r.desk.refreshDownloads()
	// The first mark succeeded, but its UI callback is still queued.
	r.desk.requests.Wait()
	if f.marks != 1 {
		t.Fatal("first import", f.marks)
	}
	f.items[0].Instance++
	f.signal() // delivered after the callback
	drainDownloads(r)
	if f.marks != 2 || f.lastImport != f.items[0].Instance || r.desk.downloads.list.Peek().pending[f.items[0].Hash] {
		t.Fatalf("replacement did not finish its own import: %d marks", f.marks)
	}
}

func TestDownloadStartupImport(t *testing.T) {
	for _, fail := range []bool{true, false} {
		f := &fakeDownloads{failImport: fail, items: []domain.Download{{Hash: "one", Title: "春风资源", State: domain.DownloadDone, Files: []string{filepath.Join("春风 (2024)", "[组] 春风 - 01 [1080p].mkv")}}}}
		r := downloadRig(t, f, "春风")
		f.signal()
		f.signal()
		drainDownloads(r)
		if fail {
			if f.marks != 2 {
				t.Fatal(f.marks)
			}
			continue
		}
		if f.marks != 1 || r.HasText("春风资源下载完成") {
			t.Fatal(f.marks, r.Texts())
		}
		r.press("下载")
		r.rest()
		r.press("春风资源")
		drainDownloads(r)
		if r.desk.at.Peek().page != pageSeries {
			t.Fatal(r.Texts())
		}
	}
}

func TestDownloadSettings(t *testing.T) {
	f := &fakeDownloads{}
	r := downloadRig(t, f, "海雾")
	folder := filepath.Join(r.dir, "media", "海雾 (2024)")
	r.desk.PickFolder = func() string { return folder }
	w := ui.NewTester(r.desk.SettingsView, 560, 820)
	defer w.Close()
	for _, name := range []string{"下载位置", "完成后继续做种", "上传限速"} {
		if err := w.Click(name); err != nil {
			t.Fatal(err, w.Texts())
		}
		w.Advance(300 * time.Millisecond)
		drainDownloads(r)
	}
	if err := w.ChooseMenuItem("不限"); err != nil {
		t.Fatal(err, w.Menu())
	}
	drainDownloads(r)
	if r.prefs.Get().DownloadFolder != folder || len(r.desk.shelf.Peek().roots) != 1 || f.limits != (domain.DownloadLimits{Active: 3, Seed: true}) {
		t.Fatal(r.prefs.Get().DownloadFolder, f.limits)
	}
}

func TestDownloadRemove(t *testing.T) {
	for _, finished := range []bool{true, false} {
		dl := domain.Download{Hash: "one", Title: "海雾资源", State: domain.DownloadPaused}
		if finished {
			dl.State = domain.DownloadDone
			dl.Imported = true
		}
		f := &fakeDownloads{items: []domain.Download{dl}}
		r := downloadRig(t, f)
		r.press("下载")
		r.rest()
		r.press("删除")
		r.rest()
		if len(f.removed) != 0 || r.HasText("同时删除视频") != finished {
			t.Fatal(r.Texts())
		}
		if finished {
			r.press("同时删除视频")
		} else {
			r.press("删除")
		}
		drainDownloads(r)
		if !slices.Equal(f.removed, []bool{finished}) {
			t.Fatal(f.removed)
		}
	}
}

func TestDownloadEntryPoints(t *testing.T) {
	for _, owned := range []bool{false, true} {
		f := &fakeDownloads{}
		r := downloadRig(t, f, "海雾")
		if owned {
			id := r.desk.shelf.Peek().cards[0].Series.ID
			m := domain.Metadata{SeriesID: id, Subject: domain.Subject{ID: 7, Title: "海雾"}, Origin: domain.OriginManual, CheckedAt: time.Now()}
			if ok, err := r.app.SaveMetadata(t.Context(), m, "", nil); !ok || err != nil {
				t.Fatal(err)
			}
			r.desk.openSeries(id, "")
		} else {
			r.desk.set(func(p *settings.Settings) { p.Schedule = true })
			r.desk.openListed(schedule.Entry{ID: 8, Title: "春风"})
		}
		drainDownloads(r)
		r.rest()
		r.press("下载")
		drainDownloads(r)
		if !r.HasText("未找到资源") || !r.HasText("搜索") || len(f.names) == 0 {
			t.Fatal(f.names, r.Texts())
		}
	}
}
