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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/bangumi"
	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/parser"
	"utsuri/internal/playback"
	"utsuri/internal/schedule"
	"utsuri/internal/settings"
	"utsuri/internal/store/sqlite"
)

type fakeFollowStore struct {
	mu      sync.Mutex
	items   []domain.Follow
	loads   int
	saves   int
	deletes int
	saveErr error
	delErr  error
	saveBlk chan struct{}
	saved   chan struct{}
}

func (s *fakeFollowStore) LoadFollows(ctx context.Context) ([]domain.Follow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loads++
	out := make([]domain.Follow, len(s.items))
	for i, f := range s.items {
		f.Episodes = slices.Clone(f.Episodes)
		f.Unsure = slices.Clone(f.Unsure)
		out[i] = f
	}
	return out, nil
}

func (s *fakeFollowStore) SaveFollow(ctx context.Context, f domain.Follow) error {
	s.mu.Lock()
	blk, saved, err := s.saveBlk, s.saved, s.saveErr
	s.saves++
	s.mu.Unlock()
	if saved != nil {
		select {
		case saved <- struct{}{}:
		default:
		}
	}
	if blk != nil {
		select {
		case <-blk:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.IndexFunc(s.items, func(x domain.Follow) bool { return x.Subject.ID == f.Subject.ID }); i >= 0 {
		s.items[i] = f
	} else {
		s.items = append(s.items, f)
	}
	return nil
}

func (s *fakeFollowStore) DeleteFollow(ctx context.Context, subject int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deletes++
	if s.delErr != nil {
		return s.delErr
	}
	i := slices.IndexFunc(s.items, func(x domain.Follow) bool { return x.Subject.ID == subject })
	if i < 0 {
		return domain.E(domain.CodeNotFound, "follow", nil)
	}
	s.items = slices.Delete(s.items, i, i+1)
	return nil
}

func (s *fakeFollowStore) snapshot() []domain.Follow {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.items)
}

func (s *fakeFollowStore) loadCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loads
}

type notice struct {
	id, title, body string
}

type followRigOpts struct {
	now       time.Time
	follows   []domain.Follow
	downloads *fakeDownloads
	hooks     followHooks
	names     []string
	bangumiFn func(*http.Request) (int, string)
}

type followTestRig struct {
	*rig
	store   *fakeFollowStore
	dl      *fakeDownloads
	notices []notice
	mu      sync.Mutex
}

func (fr *followTestRig) recordedNotices() []notice {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	return slices.Clone(fr.notices)
}

// The label of a switch is also the text beside it, which Checked finds first.
func (fr *followTestRig) switched(label string) bool {
	info, ok := fr.AccessByRole(ui.RoleSwitch, label)
	if !ok {
		fr.Fatalf("no switch %q", label)
	}
	return info.Checked
}

func newFollowRig(t *testing.T, o followRigOpts) *followTestRig {
	t.Helper()
	ctx, dir := t.Context(), t.TempDir()
	media := filepath.Join(dir, "media")
	n := 0
	for _, name := range o.names {
		folder := filepath.Join(media, name+" (2024)")
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		for i := range 3 {
			n++
			file := filepath.Join(folder, "[组] "+name+" - 0"+string(rune('1'+i))+" [1080p].mkv")
			if err := os.WriteFile(file, []byte(strings.Repeat("x", 100+n)), 0o644); err != nil {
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
	dl := o.downloads
	if dl == nil {
		dl = &fakeDownloads{}
	}
	for i := range dl.items {
		if dl.items[i].Folder == "" {
			dl.items[i].Folder = media
		}
	}
	store := &fakeFollowStore{items: slices.Clone(o.follows)}
	now := o.now
	if now.IsZero() {
		now = time.Date(2025, 4, 20, 12, 0, 0, 0, time.FixedZone("JST", 9*3600))
	}
	bgmFn := o.bangumiFn
	if bgmFn == nil {
		bgmFn = func(*http.Request) (int, string) { return 404, "" }
	}
	r := &rig{T: t, mocks: make(chan *playback.Mock, 4), prefs: prefs, dir: dir}
	deps := app.Deps{
		Catalog: db, Store: db, Prober: fakeProber{}, Logger: log,
		Scanner:   &library.Scanner{Store: db, Parse: parser.ParseFolder, Prober: fakeProber{}},
		Downloads: dl, Releases: dl, Follows: store,
		Bangumi:  &bangumi.Client{HTTP: &http.Client{Transport: metadataTransport(bgmFn)}},
		CoverDir: filepath.Join(dir, "covers"),
		Clock:    func() time.Time { return now },
		Engine: func() (playback.Backend, error) {
			m := playback.NewMock()
			m.Duration = 24 * time.Minute
			r.mocks <- m
			return m, nil
		},
	}
	r.app = app.New(deps)
	if len(o.names) > 0 {
		root, err := r.app.AddRoot(ctx, media)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.app.Scan(ctx, root.ID, nil); err != nil {
			t.Fatal(err)
		}
	}
	fr := &followTestRig{rig: r, store: store, dl: dl}
	r.desk = New(Host{
		App: r.app, Settings: prefs, Logger: log, Schedule: schedule.New(dir, &http.Client{Transport: metadataTransport(bgmFn)}),
		Screen: func() Screen { return nil }, PickFolder: func() string { return "" }, PickSubtitle: func() string { return "" },
		Reveal: func(string) {}, ToggleFullScreen: func() {}, OpenSettings: func() {}, ShowMain: func() {},
		Notify: func(id, title, body string) {
			fr.mu.Lock()
			fr.notices = append(fr.notices, notice{id, title, body})
			fr.mu.Unlock()
		},
	})
	r.desk.follows.hooks = o.hooks
	if o.hooks.run == nil { // checks of its own would change what a test set up
		r.desk.follows.hooks.run = func(ctx context.Context, _ func(domain.FollowEvent)) { <-ctx.Done() }
	}
	r.Tester = ui.NewTester(r.desk.View, 1100, 800)
	t.Cleanup(func() {
		r.desk.Close()
		r.Tester.Close()
	})
	drainDownloads(r)
	return fr
}

func TestFollowHiddenWhenUnavailable(t *testing.T) {
	// Downloads available, but Bangumi/Follows nil -> FollowsAvailable() is false.
	f := &fakeDownloads{}
	r := downloadRig(t, f, "海雾")
	id := r.desk.shelf.Peek().cards[0].Series.ID
	m := domain.Metadata{SeriesID: id, Subject: domain.Subject{ID: 7, Title: "海雾", Kind: domain.SeriesTV}, Origin: domain.OriginManual, CheckedAt: time.Now()}
	if ok, err := r.app.SaveMetadata(t.Context(), m, "", nil); !ok || err != nil {
		t.Fatal(err)
	}
	r.desk.openSeries(id, "")
	drainDownloads(r)
	if r.HasText("追更") || r.HasText("追更中") {
		t.Fatalf("follow button shown when unavailable: %q", r.Texts())
	}
	r.press("下载")
	r.rest()
	if r.HasText("追更") {
		t.Fatalf("follow section shown when unavailable: %q", r.Texts())
	}
}

func TestFollowEntryPointsAndFilmExclusion(t *testing.T) {
	fr := newFollowRig(t, followRigOpts{
		names: []string{"海雾", "夏影"},
		bangumiFn: func(req *http.Request) (int, string) {
			switch req.URL.Path {
			case "/v0/subjects/10":
				return 200, `{"id":10,"name":"TV","name_cn":"春风","platform":"TV"}`
			case "/v0/subjects/11":
				return 200, `{"id":11,"name":"Movie","name_cn":"夏影","platform":"剧场版"}`
			case "/v0/episodes":
				return 200, `{"data":[]}`
			}
			return 404, ""
		},
	})
	cards := fr.desk.shelf.Peek().cards
	var tvID, movieID domain.SeriesID
	for _, c := range cards {
		switch c.Series.Title {
		case "海雾":
			tvID = c.Series.ID
		case "夏影":
			movieID = c.Series.ID
		}
	}
	if tvID == 0 || movieID == 0 {
		t.Fatalf("library: %+v", cards)
	}
	// Linked TV series has follow button; linked film does not.
	if ok, err := fr.app.SaveMetadata(t.Context(), domain.Metadata{
		SeriesID: tvID, Subject: domain.Subject{ID: 1, Title: "海雾", Kind: domain.SeriesTV}, Origin: domain.OriginManual, CheckedAt: time.Now(),
	}, "", nil); !ok || err != nil {
		t.Fatal(err)
	}
	if ok, err := fr.app.SaveMetadata(t.Context(), domain.Metadata{
		SeriesID: movieID, Subject: domain.Subject{ID: 2, Title: "夏影", Kind: domain.SeriesMovie}, Origin: domain.OriginManual, CheckedAt: time.Now(),
	}, "", nil); !ok || err != nil {
		t.Fatal(err)
	}
	fr.desk.openSeries(tvID, "")
	drainDownloads(fr.rig)
	if !fr.HasText("追更") {
		t.Fatalf("missing follow button on TV series: %q", fr.Texts())
	}
	fr.desk.openSeries(movieID, "")
	drainDownloads(fr.rig)
	if fr.HasText("追更") || fr.HasText("追更中") {
		t.Fatalf("film detail page must not show follow button: %q", fr.Texts())
	}
	if _, ok := fr.AccessNamed("下载"); !ok {
		t.Fatalf("film detail page should still show download button")
	}

	// Subject page: TV shows follow button, film hides it once loaded.
	fr.desk.set(func(p *settings.Settings) { p.Schedule = true })
	fr.desk.openListed(schedule.Entry{ID: 10, Title: "春风"})
	drainDownloads(fr.rig)
	if !fr.HasText("追更") {
		t.Fatalf("missing follow button on TV subject page: %q", fr.Texts())
	}
	fr.desk.openListed(schedule.Entry{ID: 11, Title: "夏影"})
	drainDownloads(fr.rig)
	if fr.HasText("追更") || fr.HasText("追更中") {
		t.Fatalf("film subject page must not show follow button: %q", fr.Texts())
	}
	if !fr.HasText("下载") {
		t.Fatalf("film subject page should still show download button")
	}
}

func TestFollowCreateEditCancelAndGroupReset(t *testing.T) {
	opts := domain.FollowOptions{
		Next:  5,
		Aired: 4,
		Groups: []domain.FollowGroup{
			{Name: "甲组", Resolutions: []string{"1080p", "720p"}, Languages: []string{"zh-Hans", "zh-Hant"}, Latest: 4, LatestAt: time.Date(2025, 4, 19, 12, 0, 0, 0, time.UTC)},
			{Name: "乙组", Resolutions: []string{"1080p"}, Languages: []string{"zh-Hans"}, Latest: 3, LatestAt: time.Date(2025, 4, 12, 12, 0, 0, 0, time.UTC)},
		},
	}
	picks := 0
	fr := newFollowRig(t, followRigOpts{
		hooks: followHooks{
			options: func(ctx context.Context, sub domain.Subject) (domain.FollowOptions, error) {
				return opts, nil
			},
		},
	})
	fr.desk.PickFolder = func() string {
		picks++
		return fr.dir
	}
	fr.desk.set(func(p *settings.Settings) { p.Schedule = true })
	fr.desk.openListed(schedule.Entry{ID: 42, Title: "春风"})
	drainDownloads(fr.rig)

	fr.press("追更")
	drainDownloads(fr.rig)
	if !fr.HasText("第 4 集") || !fr.HasText("2025-04-19") {
		t.Fatalf("expected group latest info: %q", fr.Texts())
	}
	if !fr.Checked("从下一集开始") || !fr.switched("自动下载") {
		t.Fatalf("defaults wrong: next=%v auto=%v", fr.Checked("从下一集开始"), fr.switched("自动下载"))
	}

	// Pick 720p and 繁体 on 甲组, then switch to 乙组 which lacks both -> resets to 不限.
	fr.press("清晰度")
	fr.press("720p")
	fr.press("字幕")
	fr.press("繁体")
	if !fr.HasText("720p") || !fr.HasText("繁体") {
		t.Fatalf("choices not selected: %q", fr.Texts())
	}
	fr.press("乙组")
	fr.Advance(50 * time.Millisecond)
	if fr.HasText("720p") || fr.HasText("繁体") {
		t.Fatalf("group change did not reset unsupported choices: %q", fr.Texts())
	}

	// Pick 1080p and 简体 on 乙组, switch back to 甲组 -> kept because 甲组 has both.
	fr.press("清晰度")
	fr.press("1080p")
	fr.press("字幕")
	fr.press("简体")
	fr.press("甲组")
	fr.Advance(50 * time.Millisecond)
	if !fr.HasText("1080p") || !fr.HasText("简体") {
		t.Fatalf("supported choices should survive group change: %q", fr.Texts())
	}

	// Switch back to 乙组, choose 补齐已播出的, toggle 自动下载 off (shows 只提醒).
	fr.press("乙组")
	fr.press("补齐已播出的")
	fr.press("自动下载")
	if !fr.HasText("只提醒") {
		t.Fatalf("auto off should show 只提醒: %q", fr.Texts())
	}

	// Save error stays in dialog.
	fr.store.saveErr = domain.E(domain.CodeTimeout, "save", nil)
	fr.press("开始追更")
	drainDownloads(fr.rig)
	if !fr.HasText("请求超时") || !fr.HasText("开始追更") {
		t.Fatalf("save error should show in dialog: %q", fr.Texts())
	}
	if picks != 1 {
		t.Fatalf("expected folder asked once, got %d", picks)
	}

	// Clear error and test double submit prevention.
	fr.store.saveErr = nil
	fr.store.saveBlk = make(chan struct{})
	fr.store.saved = make(chan struct{}, 2)
	beforeSaves := fr.store.saves
	fr.press("开始追更")
	fr.until("saving", func() bool { return len(fr.store.saved) > 0 })
	fr.press("开始追更") // disabled/busy: must be ignored
	close(fr.store.saveBlk)
	drainDownloads(fr.rig)
	if fr.store.saves != beforeSaves+1 {
		t.Fatalf("double submit happened: saves=%d", fr.store.saves-beforeSaves)
	}
	if picks != 1 {
		t.Fatalf("folder should not be asked again once saved, got %d", picks)
	}

	got := fr.store.snapshot()
	if len(got) != 1 || got[0].Rule != (domain.FollowRule{Group: "乙组", Resolution: "1080p", Language: "zh-Hans", From: 1}) || got[0].Auto || got[0].Root != fr.dir {
		t.Fatalf("saved follow = %+v", got)
	}
	if !fr.HasText("追更中") {
		t.Fatalf("button should switch to 追更中: %q", fr.Texts())
	}

	// Edit existing follow via 追更中 button.
	fr.press("追更中")
	drainDownloads(fr.rig)
	if !fr.HasText("保存") || !fr.HasText("取消追更") || !fr.Checked("补齐已播出的") || fr.switched("自动下载") {
		t.Fatalf("edit dialog state wrong: %q", fr.Texts())
	}
	fr.press("从下一集开始")
	fr.press("自动下载")
	for _, dark := range []bool{false, true} {
		fr.SetDark(dark)
		fr.Image()
	}
	fr.press("保存")
	drainDownloads(fr.rig)
	got = fr.store.snapshot()
	if len(got) != 1 || got[0].Rule.From != 5 || !got[0].Auto {
		t.Fatalf("edited follow = %+v", got)
	}

	// Cancel follow inside edit dialog.
	fr.press("追更中")
	drainDownloads(fr.rig)
	fr.press("取消追更")
	drainDownloads(fr.rig)
	if len(fr.store.snapshot()) != 0 || !fr.HasText("追更") || fr.HasText("追更中") {
		t.Fatalf("cancel failed: items=%+v texts=%q", fr.store.snapshot(), fr.Texts())
	}
}

func TestFollowOptionsFailureRetryEmptyAndNoNext(t *testing.T) {
	var calls atomic.Int32
	fr := newFollowRig(t, followRigOpts{
		hooks: followHooks{
			options: func(ctx context.Context, sub domain.Subject) (domain.FollowOptions, error) {
				switch calls.Add(1) {
				case 1:
					return domain.FollowOptions{}, domain.E(domain.CodeUnavailable, "options", nil)
				case 2:
					return domain.FollowOptions{}, nil
				case 3:
					return domain.FollowOptions{
						Aired:  12, // all aired -> 从下一集开始 disabled
						Groups: []domain.FollowGroup{{Name: "单组"}},
					}, nil
				default:
					return domain.FollowOptions{Groups: []domain.FollowGroup{{Name: "单组"}}}, nil // no episode list
				}
			},
		},
	})
	fr.desk.showFollow(domain.Subject{ID: 7, Title: "海雾"})
	drainDownloads(fr.rig)
	if !fr.HasText("获取字幕组失败") || !fr.HasText("重试") {
		t.Fatalf("expected failure and retry: %q", fr.Texts())
	}
	fr.press("重试")
	drainDownloads(fr.rig)
	if !fr.HasText("暂无字幕组发布") {
		t.Fatalf("expected empty state: %q", fr.Texts())
	}
	fr.press("取消")
	fr.rest()

	// Re-open -> 3rd call has Next == 0 -> 从下一集开始 disabled, 补齐已播出的 selected.
	fr.desk.showFollow(domain.Subject{ID: 7, Title: "海雾"})
	drainDownloads(fr.rig)
	if !fr.Checked("补齐已播出的") || fr.Checked("从下一集开始") {
		t.Fatalf("expected 补齐已播出的 selected when Next==0")
	}
	fr.press("从下一集开始") // disabled, must stay 补齐已播出的
	if !fr.Checked("补齐已播出的") {
		t.Fatalf("disabled 从下一集开始 should not be selectable")
	}
	if err := fr.Focus("补齐已播出的"); err != nil {
		t.Fatal(err)
	}
	fr.Key(0, ui.KeyUp)
	checkFocusedRadio(t, fr.rig, "补齐已播出的")
	fr.press("取消")
	fr.rest()

	fr.desk.PickFolder = func() string { return fr.dir }
	fr.desk.showFollow(domain.Subject{ID: 7, Title: "海雾"})
	drainDownloads(fr.rig)
	if !fr.Checked("从下一集开始") {
		t.Fatalf("an unknown episode list must not fetch everything aired")
	}
	fr.press("开始追更")
	drainDownloads(fr.rig)
	if got := fr.store.snapshot(); len(got) != 1 || got[0].Rule.From != domain.FollowUpcoming {
		t.Fatalf("saved %+v", got)
	}
}

func TestFollowCloseDuringLoading(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	fr := newFollowRig(t, followRigOpts{
		hooks: followHooks{
			options: func(ctx context.Context, sub domain.Subject) (domain.FollowOptions, error) {
				close(started)
				<-ctx.Done()
				close(canceled)
				return domain.FollowOptions{Groups: []domain.FollowGroup{{Name: "幽灵组"}}}, nil
			},
		},
	})
	fr.desk.showFollow(domain.Subject{ID: 9, Title: "风"})
	fr.Advance(50 * time.Millisecond)
	<-started
	if !fr.HasText("加载中…") {
		t.Fatalf("expected loading state: %q", fr.Texts())
	}
	fr.press("取消")
	fr.rest()
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("options request not canceled on dialog close")
	}
	drainDownloads(fr.rig)
	if fr.HasText("幽灵组") {
		t.Fatalf("canceled options leaked into dialog: %q", fr.Texts())
	}
}

func TestFollowStatusesAndMenuOnDownloadsPage(t *testing.T) {
	now := time.Date(2025, 4, 20, 12, 0, 0, 0, time.FixedZone("JST", 9*3600))
	cand := domain.TorrentRelease{Hash: "aaa111", Title: "[甲组] 番剧 - 03 [1080p]", Size: 512 << 20, Published: time.Date(2025, 4, 19, 10, 0, 0, 0, time.UTC)}
	v2 := domain.TorrentRelease{Hash: "bbb222", Title: "[甲组] 番剧 - 02v2 [1080p]", Size: 600 << 20, Published: time.Date(2025, 4, 20, 1, 0, 0, 0, time.UTC)}
	unsure := domain.TorrentRelease{Hash: "ccc333", Title: "[甲组] 番剧 SP", Size: 300 << 20, Published: time.Date(2025, 4, 18, 1, 0, 0, 0, time.UTC)}

	seeded := []domain.Follow{
		{Subject: domain.Subject{ID: 1, Title: "一暂停"}, Rule: domain.FollowRule{Group: "甲"}, Paused: true, Code: domain.CodeTimeout},
		{Subject: domain.Subject{ID: 2, Title: "二断盘"}, Rule: domain.FollowRule{Group: "甲"}, Code: domain.CodeOpenFailed},
		{Subject: domain.Subject{ID: 3, Title: "三失败"}, Rule: domain.FollowRule{Group: "甲"}, Code: domain.CodeUnavailable},
		{Subject: domain.Subject{ID: 4, Title: "四待选"}, Rule: domain.FollowRule{Group: "甲"}, Episodes: []domain.FollowEpisode{{Number: 3, State: domain.FollowOffered, Candidates: []domain.TorrentRelease{cand}}}},
		{Subject: domain.Subject{ID: 5, Title: "五修正"}, Rule: domain.FollowRule{Group: "甲"}, Episodes: []domain.FollowEpisode{{Number: 2, State: domain.FollowTaken, Hash: "old", Candidates: []domain.TorrentRelease{v2}}}},
		{Subject: domain.Subject{ID: 6, Title: "六迟更"}, Rule: domain.FollowRule{Group: "甲"}, Episodes: []domain.FollowEpisode{{Number: 4, AirDate: "2025-04-10", State: domain.FollowWaiting}}},
		{Subject: domain.Subject{ID: 7, Title: "七已播"}, Rule: domain.FollowRule{Group: "甲"}, Episodes: []domain.FollowEpisode{{Number: 5, AirDate: "2025-04-18", State: domain.FollowWaiting}}},
		{Subject: domain.Subject{ID: 8, Title: "八预告"}, Rule: domain.FollowRule{Group: "甲"}, Episodes: []domain.FollowEpisode{{Number: 6, AirDate: "2025-05-03", State: domain.FollowWaiting}}},
		{Subject: domain.Subject{ID: 9, Title: "九完结", Episodes: 1}, Rule: domain.FollowRule{Group: "甲"}, Episodes: []domain.FollowEpisode{{Number: 1, AirDate: "2025-04-01", State: domain.FollowTaken}}},
		{Subject: domain.Subject{ID: 10, Title: "十等待"}, Rule: domain.FollowRule{Group: "甲"}},
		{Subject: domain.Subject{ID: 11, Title: "十一不定"}, Rule: domain.FollowRule{Group: "甲"}, Unsure: []domain.TorrentRelease{unsure}},
	}
	var checked []int
	fr := newFollowRig(t, followRigOpts{
		now:     now,
		follows: seeded,
		hooks: followHooks{
			check: func(ctx context.Context, subject int) error {
				checked = append(checked, subject)
				return nil
			},
			options: func(ctx context.Context, sub domain.Subject) (domain.FollowOptions, error) {
				return domain.FollowOptions{Groups: []domain.FollowGroup{{Name: "甲"}}}, nil
			},
		},
	})
	fr.Resize(1100, 1400)
	// No downloads at all -> 追更 section still shows on 下载 page.
	fr.press("下载")
	drainDownloads(fr.rig)
	for _, want := range []string{
		"追更",
		"已暂停",
		"硬盘未连接",
		"检查失败",
		"第 3 集待选择",
		"第 2 集有修正版",
		"第 4 集迟迟未更新",
		"等待字幕组发布第 5 集",
		"第 6 集 5 月 3 日播出",
		"已完结",
		"等待更新",
		"有资源待选择",
	} {
		if !fr.HasText(want) {
			t.Errorf("missing status %q in %q", want, fr.Texts())
		}
	}

	// Menu actions on 一暂停: 立即检查, 继续, 暂停, 编辑…, 取消追更.
	fr.press("一暂停 更多")
	fr.rest()
	fr.press("立即检查")
	drainDownloads(fr.rig)
	if !slices.Equal(checked, []int{1}) {
		t.Fatalf("checked = %v", checked)
	}
	fr.press("一暂停 更多")
	fr.rest()
	fr.press("继续")
	drainDownloads(fr.rig)
	if fr.store.snapshot()[0].Paused {
		t.Fatal("expected unpaused")
	}
	fr.press("一暂停 更多")
	fr.rest()
	fr.press("暂停")
	drainDownloads(fr.rig)
	if !fr.store.snapshot()[0].Paused {
		t.Fatal("expected paused")
	}
	fr.press("一暂停 更多")
	fr.rest()
	fr.press("编辑…")
	drainDownloads(fr.rig)
	if !fr.HasText("保存") {
		t.Fatalf("expected edit dialog from menu: %q", fr.Texts())
	}
	fr.press("取消")
	fr.rest()
	fr.press("一暂停 更多")
	fr.rest()
	fr.press("取消追更")
	drainDownloads(fr.rig)
	if slices.ContainsFunc(fr.store.snapshot(), func(f domain.Follow) bool { return f.Subject.ID == 1 }) {
		t.Fatal("expected follow 1 deleted")
	}
}

func TestFollowOfferTakeSkipAndCorrected(t *testing.T) {
	c1 := domain.TorrentRelease{Hash: "h1", Title: "候选一 [1080p]", Size: 500 << 20, Published: time.Date(2025, 4, 19, 12, 0, 0, 0, time.UTC)}
	c2 := domain.TorrentRelease{Hash: "h2", Title: "候选二 [720p]", Size: 250 << 20, Published: time.Date(2025, 4, 18, 12, 0, 0, 0, time.UTC)}
	v2 := domain.TorrentRelease{Hash: "hv2", Title: "修正版 v2 [1080p]", Size: 520 << 20, Published: time.Date(2025, 4, 20, 12, 0, 0, 0, time.UTC)}
	u1 := domain.TorrentRelease{Hash: "hu1", Title: "未识别资源", Size: 400 << 20, Published: time.Date(2025, 4, 17, 12, 0, 0, 0, time.UTC)}

	type takeCall struct {
		subject int
		ep      float64
		hash    string
	}
	var takes []takeCall

	fr := newFollowRig(t, followRigOpts{
		follows: []domain.Follow{
			{
				Subject:  domain.Subject{ID: 10, Title: "春风"},
				Rule:     domain.FollowRule{Group: "甲"},
				Episodes: []domain.FollowEpisode{{Number: 3, State: domain.FollowOffered, Candidates: []domain.TorrentRelease{c1, c2}}},
			},
			{
				Subject:  domain.Subject{ID: 11, Title: "夏雨"},
				Rule:     domain.FollowRule{Group: "甲"},
				Episodes: []domain.FollowEpisode{{Number: 4, State: domain.FollowOffered, Candidates: []domain.TorrentRelease{c1}}},
			},
			{
				Subject:  domain.Subject{ID: 12, Title: "秋叶"},
				Rule:     domain.FollowRule{Group: "甲"},
				Episodes: []domain.FollowEpisode{{Number: 2, State: domain.FollowTaken, Hash: "h0", Candidates: []domain.TorrentRelease{v2}}},
			},
			{
				Subject: domain.Subject{ID: 13, Title: "冬雪"},
				Rule:    domain.FollowRule{Group: "甲"},
				Unsure:  []domain.TorrentRelease{u1},
			},
		},
		hooks: followHooks{
			take: func(ctx context.Context, subject int, episode float64, hash string) error {
				takes = append(takes, takeCall{subject, episode, hash})
				return nil
			},
		},
	})
	fr.press("下载")
	drainDownloads(fr.rig)

	// Offered episode: choose 2nd candidate and download.
	fr.press("春风，第 3 集待选择")
	fr.rest()
	if !fr.HasText("候选一 [1080p]") || !fr.HasText("候选二 [720p]") || !fr.HasText("500 MB") || !fr.HasText("2025-04-19") || !fr.HasText("跳过这一集") {
		t.Fatalf("offer dialog missing info: %q", fr.Texts())
	}
	fr.press("候选二 [720p]")
	fr.press("下载")
	drainDownloads(fr.rig)
	if len(takes) != 1 || takes[0] != (takeCall{10, 3, "h2"}) {
		t.Fatalf("takes = %+v", takes)
	}

	// Offered episode: skip episode.
	fr.press("夏雨，第 4 集待选择")
	fr.rest()
	fr.press("跳过这一集")
	drainDownloads(fr.rig)
	for _, f := range fr.store.snapshot() {
		if f.Subject.ID == 11 && f.Episodes[0].State != domain.FollowSkipped {
			t.Fatalf("expected skipped, got %+v", f.Episodes[0])
		}
	}

	// Corrected version: no 跳过这一集 button; downloading calls TakeRelease.
	fr.press("秋叶，第 2 集有修正版")
	fr.rest()
	if fr.HasText("跳过这一集") || !fr.HasText("修正版 v2 [1080p]") {
		t.Fatalf("corrected dialog wrong: %q", fr.Texts())
	}
	fr.press("下载")
	drainDownloads(fr.rig)
	if len(takes) != 2 || takes[1] != (takeCall{12, 2, "hv2"}) {
		t.Fatalf("takes = %+v", takes)
	}

	// Unsure release: episode 0.
	fr.press("冬雪，有资源待选择")
	fr.rest()
	if fr.HasText("跳过这一集") || !fr.HasText("未识别资源") {
		t.Fatalf("unsure dialog wrong: %q", fr.Texts())
	}
	fr.press("下载")
	drainDownloads(fr.rig)
	if len(takes) != 3 || takes[2] != (takeCall{13, 0, "hu1"}) {
		t.Fatalf("takes = %+v", takes)
	}
}

func TestFollowRunnerEventsCoalesceAndClose(t *testing.T) {
	runnerStarted := make(chan func(domain.FollowEvent), 1)
	runnerDone := make(chan struct{})
	var runs atomic.Int32
	fr := newFollowRig(t, followRigOpts{
		names: []string{"海雾"},
		hooks: followHooks{
			run: func(ctx context.Context, each func(domain.FollowEvent)) {
				runs.Add(1)
				runnerStarted <- each
				<-ctx.Done()
				close(runnerDone)
			},
		},
	})
	emit := <-runnerStarted
	if runs.Load() != 1 {
		t.Fatalf("RunFollows started %d times", runs.Load())
	}

	// Burst of FollowChanged coalesces into a single LoadFollows read.
	before := fr.store.loadCount()
	for range 10 {
		emit(domain.FollowEvent{Kind: domain.FollowChanged})
	}
	drainDownloads(fr.rig)
	if got := fr.store.loadCount() - before; got != 1 {
		t.Fatalf("FollowChanged burst caused %d reads, want 1", got)
	}

	// FollowDownloaded -> toast when not playing.
	emit(domain.FollowEvent{Kind: domain.FollowDownloaded, Subject: 5, Title: "春风", Episode: 3})
	drainDownloads(fr.rig)
	if !fr.HasText("《春风》第 3 集开始下载") {
		t.Fatalf("missing download toast: %q", fr.Texts())
	}

	// FollowOffers -> system notification.
	emit(domain.FollowEvent{Kind: domain.FollowOffers, Subject: 5, Title: "春风", Episode: 4})
	drainDownloads(fr.rig)
	got := fr.recordedNotices()
	if len(got) != 1 || got[0].title != "《春风》第 4 集待选择" {
		t.Fatalf("notices = %+v", got)
	}

	// FollowDownloaded stays quiet during playback.
	fr.press("开始播放")
	m := <-fr.mocks
	fr.until("playing", func() bool { return len(m.State().Opens) > 0 })
	emit(domain.FollowEvent{Kind: domain.FollowDownloaded, Subject: 5, Title: "春风", Episode: 5})
	for range 8 { // the player's own work goes on, so there is nothing to wait for
		fr.Advance(40 * time.Millisecond)
	}
	if fr.HasText("《春风》第 5 集开始下载") {
		t.Fatalf("toast must stay quiet during playback: %q", fr.Texts())
	}

	// Desk.Close cancels and waits for the runner goroutine.
	fr.desk.Close()
	select {
	case <-runnerDone:
	default:
		t.Fatal("Desk.Close returned before RunFollows exited")
	}
}

func TestFollowNotificationOnImport(t *testing.T) {
	dl := &fakeDownloads{
		items: []domain.Download{
			{
				Hash: "followed-hash", Subject: 7, Series: "春风", Title: "[甲] 春风 - 02 [1080p]",
				State: domain.DownloadDone,
				Files: []string{filepath.Join("春风 (2024)", "[组] 春风 - 02 [1080p].mkv")},
			},
			{
				Hash: "manual-hash", Subject: 7, Series: "春风", Title: "[甲] 春风 - 01 [1080p]",
				State: domain.DownloadDone,
				Files: []string{filepath.Join("春风 (2024)", "[组] 春风 - 01 [1080p].mkv")},
			},
		},
	}
	fr := newFollowRig(t, followRigOpts{
		names:     []string{"春风"},
		downloads: dl,
		bangumiFn: func(r *http.Request) (int, string) {
			if r.URL.Path == "/v0/subjects/7" {
				return 200, `{"id":7,"name":"Spring","name_cn":"春风"}`
			}
			if r.URL.Path == "/v0/episodes" {
				return 200, `{"data":[]}`
			}
			return 404, ""
		},
		follows: []domain.Follow{
			{
				Subject: domain.Subject{ID: 7, Title: "春风"},
				Rule:    domain.FollowRule{Group: "甲"},
				Episodes: []domain.FollowEpisode{
					{Number: 2, State: domain.FollowTaken, Hash: "followed-hash"},
				},
			},
		},
	})
	drainDownloads(fr.rig) // one import follows the other
	if dl.marks != 2 {
		t.Fatalf("expected both downloads imported, marks=%d", dl.marks)
	}
	got := fr.recordedNotices()
	if len(got) != 1 || got[0].title != "《春风》第 2 集已入库" {
		t.Fatalf("expected single follow import notification, got %+v", got)
	}
}

func TestFollowRadioNavigation(t *testing.T) {
	var groups []domain.FollowGroup
	var offers []domain.TorrentRelease
	for i := range 14 {
		groups = append(groups, domain.FollowGroup{Name: fmt.Sprintf("夏日字幕组 %02d", i)})
		offers = append(offers, domain.TorrentRelease{Hash: fmt.Sprint(i), Title: fmt.Sprintf("候选 %02d", i)})
	}
	fr := newFollowRig(t, followRigOpts{hooks: followHooks{
		options: func(context.Context, domain.Subject) (domain.FollowOptions, error) {
			return domain.FollowOptions{Next: 2, Aired: 1, Groups: groups}, nil
		},
	}})
	r := fr.rig
	r.Resize(900, 600)
	sub := domain.Subject{ID: 21, Title: "月光"}
	r.desk.showFollow(sub)
	drainDownloads(r)
	if err := r.Focus(groups[0].Name); err != nil {
		t.Fatal(err)
	}
	r.Key(0, ui.KeyUp)
	checkFocusedRadio(t, r, groups[len(groups)-1].Name)
	r.Key(0, ui.KeyDown)
	checkFocusedRadio(t, r, groups[0].Name)
	if err := r.Focus("从下一集开始"); err != nil {
		t.Fatal(err)
	}
	r.Key(0, ui.KeyDown)
	checkFocusedRadio(t, r, "补齐已播出的")
	r.Key(0, ui.KeyEscape)
	r.rest()
	if r.shows("取消") || len(fr.store.snapshot()) != 0 {
		t.Fatal("keyboard selection saved a follow or blocked cancellation")
	}

	r.desk.showFollowOffer(domain.Follow{Subject: sub}, followOffer{episode: 2, candidates: offers})
	r.rest()
	if err := r.Focus(offers[0].Title); err != nil {
		t.Fatal(err)
	}
	r.Key(0, ui.KeyEnd)
	checkFocusedRadio(t, r, offers[len(offers)-1].Title)
	r.Key(0, ui.KeyTab)
	if !r.Focused("跳过这一集") {
		t.Fatal("Tab did not leave the candidate list")
	}
	r.Key(ui.Shift, ui.KeyTab)
	checkFocusedRadio(t, r, offers[len(offers)-1].Title)
	r.Key(0, ui.KeyLeft)
	checkFocusedRadio(t, r, offers[len(offers)-2].Title)
	r.Key(0, ui.KeyEscape)
	r.rest()
	if r.shows("取消") {
		t.Fatal("Escape did not close the offer")
	}
}

func TestFollowKeyboardAndAccessibility(t *testing.T) {
	fr := newFollowRig(t, followRigOpts{
		follows: []domain.Follow{
			{
				Subject:  domain.Subject{ID: 20, Title: "星辰"},
				Rule:     domain.FollowRule{Group: "甲组"},
				Episodes: []domain.FollowEpisode{{Number: 1, State: domain.FollowOffered, Candidates: []domain.TorrentRelease{{Hash: "h1", Title: "第一集", Size: 1024}}}},
			},
		},
		hooks: followHooks{
			options: func(ctx context.Context, sub domain.Subject) (domain.FollowOptions, error) {
				return domain.FollowOptions{
					Next: 2,
					Groups: []domain.FollowGroup{
						{Name: "甲组", Resolutions: []string{"1080p"}, Languages: []string{"zh-Hans"}, Latest: 1},
						{Name: "乙组", Resolutions: []string{"720p"}, Languages: []string{"zh-Hant"}, Latest: 1},
					},
				}, nil
			},
		},
	})
	fr.desk.PickFolder = func() string { return fr.dir }

	// Downloads page screen reader names.
	fr.press("下载")
	drainDownloads(fr.rig)
	if _, ok := fr.AccessByRole(ui.RoleHeading, "追更"); !ok {
		t.Fatal("missing 追更 heading role")
	}
	if _, ok := fr.AccessNamed("星辰 更多"); !ok {
		t.Fatal("missing follow menu accessible name")
	}
	if _, ok := fr.AccessByRole(ui.RoleButton, "星辰，第 1 集待选择"); !ok {
		t.Fatal("missing follow offer accessible name")
	}

	// Keyboard open offer dialog & inspect roles.
	if err := fr.Focus("星辰，第 1 集待选择"); err != nil {
		t.Fatal(err)
	}
	fr.Key(0, ui.KeyEnter)
	fr.rest()
	if _, ok := fr.AccessByRole(ui.RoleRadioGroup, "候选资源"); !ok {
		t.Fatal("missing 候选资源 radio group")
	}
	if _, ok := fr.AccessByRole(ui.RoleButton, "跳过这一集"); !ok {
		t.Fatal("missing 跳过这一集 button")
	}
	fr.Key(0, ui.KeyEscape)
	fr.rest()

	// Keyboard open follow edit dialog and toggle switch with Space.
	fr.desk.showFollow(domain.Subject{ID: 21, Title: "月光"})
	drainDownloads(fr.rig)
	if _, ok := fr.AccessByRole(ui.RoleRadioGroup, "字幕组"); !ok {
		t.Fatal("missing 字幕组 radio group")
	}
	if _, ok := fr.AccessByRole(ui.RoleRadioGroup, "开始集数"); !ok {
		t.Fatal("missing 开始集数 radio group")
	}
	if _, ok := fr.AccessNamed("清晰度"); !ok {
		t.Fatal("missing 清晰度 accessible name")
	}
	if _, ok := fr.AccessNamed("字幕"); !ok {
		t.Fatal("missing 字幕 accessible name")
	}
	if _, ok := fr.AccessByRole(ui.RoleSwitch, "自动下载"); !ok {
		t.Fatal("missing 自动下载 switch role")
	}
	if err := fr.Focus("乙组，第 1 集"); err != nil {
		t.Fatal(err)
	}
	fr.Key(0, ui.KeySpace)
	if !fr.Checked("乙组，第 1 集") {
		t.Fatal("keyboard space did not select group radio")
	}
	if err := fr.Focus("补齐已播出的"); err != nil {
		t.Fatal(err)
	}
	fr.Key(0, ui.KeyTab)
	fr.Key(0, ui.KeySpace)
	if fr.switched("自动下载") {
		t.Fatal("keyboard space did not toggle 自动下载")
	}
	if err := fr.Focus("开始追更"); err != nil {
		t.Fatal(err)
	}
	fr.Key(0, ui.KeyEnter)
	drainDownloads(fr.rig)
	if !slices.ContainsFunc(fr.store.snapshot(), func(f domain.Follow) bool {
		return f.Subject.ID == 21 && f.Rule.Group == "乙组" && !f.Auto && f.Rule.From == 2
	}) {
		t.Fatalf("keyboard submit failed: %+v", fr.store.snapshot())
	}
}

func TestFollowEditStrategies(t *testing.T) {
	root := t.TempDir()
	sub := domain.Subject{ID: 42, Title: "星海列车"}
	f := domain.Follow{Subject: sub, Auto: true, Root: root, Rule: domain.FollowRule{Group: "星砂", From: 3},
		Episodes: []domain.FollowEpisode{
			{Number: 3, State: domain.FollowOffered, Candidates: []domain.TorrentRelease{{Hash: "h3", Title: "第三集"}}},
			{Number: 4, State: domain.FollowWaiting},
		},
	}
	fr := newFollowRig(t, followRigOpts{follows: []domain.Follow{f}, hooks: followHooks{
		options: func(context.Context, domain.Subject) (domain.FollowOptions, error) {
			var groups []domain.FollowGroup
			for _, name := range []string{"星砂", "白帆", "蓝鲸", "秋叶", "橙光", "纸鸢"} {
				groups = append(groups, domain.FollowGroup{Name: name})
			}
			return domain.FollowOptions{Next: 5, Aired: 4, Groups: groups}, nil
		},
	}})
	if _, err := fr.app.AddRoot(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	fr.Resize(900, 600)
	open := func(auto, collect bool) {
		t.Helper()
		fr.desk.showFollow(sub)
		drainDownloads(fr.rig)
		sw, ok := fr.AccessByRole(ui.RoleSwitch, "补齐已看缺集")
		if !ok || sw.Disabled == auto || sw.Checked != collect || fr.switched("自动下载") != auto || fr.HasText("只提醒") == auto {
			t.Fatal(sw, fr.Texts())
		}
	}
	save := func(mode domain.FollowStrategy) {
		t.Helper()
		fr.press("保存")
		drainDownloads(fr.rig)
		got := fr.store.snapshot()[0]
		if got.Strategy != mode || got.Auto != (mode != domain.FollowNotify) || got.Rule != f.Rule || got.Root != root {
			t.Fatal(got)
		}
		// Saving requests fresh candidates. Neither pending episode may fall before the rule.
		if !got.CheckRequested || len(got.Episodes) != 2 ||
			got.Episodes[0].Number != 3 || got.Episodes[0].State != domain.FollowWaiting ||
			got.Episodes[1].Number != 4 || got.Episodes[1].State != domain.FollowWaiting {
			t.Fatalf("episodes 3 and 4 should still be pending: %+v", got)
		}
	}
	open(true, false) // legacy Auto
	// Return to the first choice after visiting the next one. Saving must
	// keep episodes 3 and 4 pending, just like saving without a change.
	if err := fr.Focus("补齐已播出的"); err != nil {
		t.Fatal(err)
	}
	fr.Key(0, ui.KeyHome)
	fr.Key(0, ui.KeyDown)
	fr.Key(0, ui.KeyUp)
	save(domain.FollowNormal)

	open(true, false)
	keep, ok := fr.AccessByRole(ui.RoleRadio, "保留原起点")
	next, nextOK := fr.AccessByRole(ui.RoleRadio, "从下一集开始")
	if !ok || !keep.Checked || keep.Description != "第 3 集" || !nextOK || next.Checked || next.Description != "第 5 集" {
		t.Fatal(keep, next)
	}
	if err := fr.Focus("保留原起点"); err != nil {
		t.Fatal(err)
	}
	fr.Key(0, ui.KeyHome)
	checkFocusedRadio(t, fr.rig, "保留原起点")
	save(domain.FollowNormal)

	open(true, false)
	fr.press("保留原起点")
	if err := fr.Focus("补齐已播出的"); err != nil {
		t.Fatal(err)
	}
	fr.Key(0, ui.KeyTab) // automatic downloads
	fr.Key(0, ui.KeyTab) // collect watched episodes
	fr.Key(0, ui.KeySpace)
	if !fr.switched("补齐已看缺集") {
		t.Fatal("keyboard did not enable collection")
	}
	save(domain.FollowCollect)

	fr.SetDark(true)
	open(true, true)
	fr.press("自动下载")
	if sw, ok := fr.AccessByRole(ui.RoleSwitch, "补齐已看缺集"); !ok || !sw.Disabled || !fr.HasText("只提醒") {
		t.Fatal(sw)
	}
	fr.press("自动下载")
	if !fr.switched("补齐已看缺集") {
		t.Fatal("lost draft choice")
	}
	fr.press("自动下载")
	fr.store.saveErr = domain.E(domain.CodeTimeout, "save", nil)
	fr.press("保存")
	drainDownloads(fr.rig)
	if !fr.HasText("请求超时") {
		t.Fatal(fr.Texts())
	}
	for _, name := range []string{"星海列车", "星砂", "保留原起点", "从下一集开始", "补齐已播出的", "自动下载", "补齐已看缺集", "取消追更", "取消", "保存"} {
		info, ok := fr.AccessNamed(name)
		if !ok || info.Bounds.H == 0 || info.Bounds.H != info.UnclippedBounds.H || info.Bounds.Y < 0 || info.Bounds.Y+info.Bounds.H > 600 {
			t.Errorf("clipped %s: %+v", name, info)
		}
	}
	fr.store.saveErr = nil
	save(domain.FollowNotify)
	open(false, false)
	fr.press("自动下载")
	save(domain.FollowNormal)
	open(true, false)
	fr.press("补齐已看缺集")
	save(domain.FollowCollect)

	open(true, true)
	fr.press("从下一集开始")
	fr.press("保存")
	drainDownloads(fr.rig)
	if got := fr.store.snapshot()[0]; got.Rule.From != 5 {
		t.Fatalf("explicitly choosing the next episode saved %v, want 5", got.Rule.From)
	}
	if len(fr.Untracked()) != 0 || len(fr.StaticEffects()) != 0 {
		t.Fatal(fr.Untracked(), fr.StaticEffects())
	}
}

func TestFollowEditStartChoices(t *testing.T) {
	for _, tc := range []struct {
		from, next, aired float64
		checked, detail   string
		choices           int
	}{
		{3, 0, 4, "保留原起点", "第 3 集", 3},
		{5, 0, 0, "保留原起点", "第 5 集", 3},
		{1, 0, 0, "补齐已播出的", "", 2},
		{5, 5, 4, "从下一集开始", "第 5 集", 2},
		{1, 1, 0, "从下一集开始", "第 1 集", 1},
		{1, 5, 4, "补齐已播出的", "", 2},
		{domain.FollowUpcoming, 0, 0, "从下一集开始", "集数待定", 2},
		{domain.FollowUpcoming, 5, 4, "保留原起点", "开启追更后的下一集", 3},
	} {
		t.Run(fmt.Sprintf("from=%g/next=%g", tc.from, tc.next), func(t *testing.T) {
			f := domain.Follow{Subject: domain.Subject{ID: 42, Title: "星海列车"}, Root: t.TempDir(), Rule: domain.FollowRule{Group: "星砂", From: tc.from}}
			fr := newFollowRig(t, followRigOpts{follows: []domain.Follow{f}, hooks: followHooks{
				options: func(context.Context, domain.Subject) (domain.FollowOptions, error) {
					return domain.FollowOptions{Next: tc.next, Aired: tc.aired, Groups: []domain.FollowGroup{{Name: "星砂"}}}, nil
				},
			}})
			if _, err := fr.app.AddRoot(t.Context(), f.Root); err != nil {
				t.Fatal(err)
			}
			fr.desk.showFollow(f.Subject)
			drainDownloads(fr.rig)
			group, _ := fr.AccessByRole(ui.RoleRadioGroup, "开始集数")
			var choices []string
			for _, a := range fr.AccessAll() {
				if a.ParentID == group.ID && a.Role == ui.RoleRadio {
					choices = append(choices, a.Name)
				}
			}
			checked, ok := fr.AccessByRole(ui.RoleRadio, tc.checked)
			if len(choices) != tc.choices || !ok || !checked.Checked || checked.Disabled || checked.Description != tc.detail {
				t.Fatal(choices, checked)
			}
			if err := fr.Focus(tc.checked); err != nil {
				t.Fatal(err)
			}
			fr.Key(0, ui.KeyUp)
			fr.Key(0, ui.KeyDown)
			checkFocusedRadio(t, fr.rig, tc.checked)
			fr.press("保存")
			drainDownloads(fr.rig)
			if got := fr.store.snapshot()[0]; !got.CheckRequested || got.Rule.From != tc.from {
				t.Fatal(got)
			}
		})
	}
}

func TestFollowEditExplicitModeOverridesLegacyFlag(t *testing.T) {
	fr := newFollowRig(t, followRigOpts{
		follows: []domain.Follow{
			{Subject: domain.Subject{ID: 1, Title: "星海"}, Strategy: domain.FollowCollect, Auto: false},
			{Subject: domain.Subject{ID: 2, Title: "春日"}, Strategy: domain.FollowNotify, Auto: true},
			{Subject: domain.Subject{ID: 3, Title: "白露"}, Strategy: domain.FollowNormal, Auto: false},
			{Subject: domain.Subject{ID: 4, Title: "月光"}, Auto: false},
		},
		hooks: followHooks{options: func(context.Context, domain.Subject) (domain.FollowOptions, error) {
			return domain.FollowOptions{Groups: []domain.FollowGroup{{Name: "甲组"}}}, nil
		}},
	})
	for _, tc := range []struct {
		id            int
		auto, collect bool
	}{{1, true, true}, {2, false, false}, {3, true, false}, {4, false, false}} {
		fr.desk.showFollow(domain.Subject{ID: tc.id})
		drainDownloads(fr.rig)
		if fr.switched("自动下载") != tc.auto || fr.switched("补齐已看缺集") != tc.collect {
			t.Fatal(tc, fr.Texts())
		}
		fr.press("取消")
		fr.rest()
	}
	if len(fr.Untracked()) != 0 || len(fr.StaticEffects()) != 0 {
		t.Fatal(fr.Untracked(), fr.StaticEffects())
	}
}

func TestFollowStatusUsesCollection(t *testing.T) {
	r := newFollowRig(t, followRigOpts{})
	f := domain.Follow{Strategy: domain.FollowNormal, SyncPaused: true, Episodes: []domain.FollowEpisode{
		{ID: 11, Number: 1, State: domain.FollowWaiting, RemoteWatched: true, AirDate: "2020-01-01"},
		{ID: 12, Number: 2, State: domain.FollowWaiting, AirDate: "2020-01-02"},
	}}
	status := func(want string) {
		t.Helper()
		if got := r.desk.followStatus(f, nil); got.text != want {
			t.Fatalf("%v, want %s", got, want)
		}
	}
	status("已随收藏状态暂停")
	f.SyncPaused = false
	status("第 2 集迟迟未更新")
	f.Strategy = domain.FollowCollect
	status("第 1 集迟迟未更新")
}

func TestFollowEditWithoutCurrentSchedule(t *testing.T) {
	// The original follow began after episode two. Its start was later
	// moved to five, so asking again for the first episode after creation
	// would re-enable downloads the user has already ruled out.
	f := domain.Follow{
		Subject: domain.Subject{ID: 42, Title: "星海列车"},
		Root:    t.TempDir(), Auto: true,
		CreatedAt: time.Date(2026, 4, 13, 12, 0, 0, 0, time.UTC),
		Rule:      domain.FollowRule{Group: "星砂", From: 5},
		Episodes: []domain.FollowEpisode{
			{Number: 2, AirDate: "2026-04-10", State: domain.FollowEarly},
			{Number: 3, AirDate: "2026-04-17", State: domain.FollowEarly},
			{Number: 4, AirDate: "2026-04-24", State: domain.FollowEarly},
			{Number: 5, AirDate: "2026-05-01", State: domain.FollowWaiting},
		},
	}
	fr := newFollowRig(t, followRigOpts{follows: []domain.Follow{f}, hooks: followHooks{
		options: func(context.Context, domain.Subject) (domain.FollowOptions, error) {
			return domain.FollowOptions{Groups: []domain.FollowGroup{{Name: "星砂"}}}, nil
		},
	}})
	if _, err := fr.app.AddRoot(t.Context(), f.Root); err != nil {
		t.Fatal(err)
	}
	fr.desk.showFollow(f.Subject)
	drainDownloads(fr.rig)
	if choice, ok := fr.AccessByRole(ui.RoleRadio, "从下一集开始"); !ok || !choice.Disabled {
		t.Error("unknown next episode must not reset an existing start")
	}
	fr.press("从下一集开始")
	fr.press("保存")
	drainDownloads(fr.rig)
	got := fr.store.snapshot()[0]
	if !got.CheckRequested || got.Rule.From != 5 || len(got.Episodes) != 4 || got.Episodes[1].State != domain.FollowEarly || got.Episodes[2].State != domain.FollowEarly || got.Episodes[3].State != domain.FollowWaiting {
		t.Fatalf("start changed to %g and episodes became %+v", got.Rule.From, got.Episodes)
	}
}
