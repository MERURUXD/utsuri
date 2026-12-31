package desktop

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

type delayedReleases struct {
	*fakeDownloads
	results chan []domain.TorrentRelease
}

func (f delayedReleases) Find(ctx context.Context, _ int, _ []string) ([]domain.TorrentRelease, error) {
	return f.Search(ctx, "")
}

func (f delayedReleases) Search(ctx context.Context, text string) ([]domain.TorrentRelease, error) {
	f.search = text
	select {
	case rows := <-f.results:
		if rows == nil {
			return nil, context.DeadlineExceeded
		}
		return rows, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestReleaseRetryUsesEditedQuery(t *testing.T) {
	f := delayedReleases{&fakeDownloads{}, make(chan []domain.TorrentRelease, 1)}
	r := newRigWith(t, func(d *app.Deps, _ string) { d.Downloads, d.Releases = f, f })
	drainDownloads(r)
	f.results <- nil
	r.desk.showReleases(domain.Subject{ID: 42, Title: "春风"})
	drainDownloads(r)
	r.press("手动搜索")
	r.rest()
	clearAndType(r, "番名", "春风 第二季")
	f.results <- []domain.TorrentRelease{{Hash: "b", Title: "第二季第一集"}}
	r.press("重试")
	drainDownloads(r)
	row, ok := r.AccessByRole(ui.RoleCheckBox, "第二季第一集")
	if f.search != "春风 第二季" || !ok || row.Disabled {
		t.Fatalf("retry searched %q, available result=%v", f.search, ok && !row.Disabled)
	}
}

func TestReleasePickerWaitsInPlace(t *testing.T) {
	f := delayedReleases{&fakeDownloads{}, make(chan []domain.TorrentRelease, 1)}
	r := newRigWith(t, func(d *app.Deps, _ string) { d.Downloads, d.Releases = f, f })
	r.Resize(1090, 769)
	drainDownloads(r)
	r.desk.showReleases(domain.Subject{ID: 42, Title: "春风"})
	r.see("搜索中…")
	r.rest()
	cancel, manual := r.at("取消"), r.at("手动搜索")
	a := domain.TorrentRelease{Hash: "a", Title: "第一集 [720p]"}
	b := domain.TorrentRelease{Hash: "b", Title: "第二集 [1080p]"}
	reply := func(rows []domain.TorrentRelease) {
		t.Helper()
		f.results <- rows
		drainDownloads(r)
		if got := r.at("取消"); got != cancel {
			t.Errorf("cancel moved from %+v to %+v", cancel, got)
		}
	}
	reply([]domain.TorrentRelease{a, b})
	if r.at("手动搜索") != manual {
		t.Error("initial results displaced manual search")
	}
	r.press(a.Title)
	r.press(b.Title)
	r.press("手动搜索")
	r.rest()
	field := r.at("番名")
	check := func() {
		t.Helper()
		r.rest()
		if r.at("番名") != field || r.at("取消") != cancel {
			t.Error("search moved the field or cancel button")
		}
		for _, e := range r.AccessAll() {
			if e.Role == ui.RoleButton && strings.HasPrefix(e.Name, "下载") && !e.Disabled {
				t.Errorf("can submit a stale selection via %q", e.Name)
			}
		}
	}
	r.press("搜索")
	check()
	if row, ok := r.AccessByRole(ui.RoleCheckBox, b.Title); !ok || !row.Disabled || !row.Checked {
		t.Error("same-query refresh should retain the visible, inactive selection")
	}
	reply(nil)
	check()
	r.press("重试")
	check()
	reply([]domain.TorrentRelease{b})
	if !r.Checked(b.Title) || !r.HasExactText("下载 1 项") {
		t.Error("retry lost a matching selection")
	}
	r.press("搜索")
	reply([]domain.TorrentRelease{b, a})
	if r.Checked(a.Title) || !r.Checked(b.Title) {
		t.Error("a removed result came back checked")
	}
	clearAndType(r, "番名", "夏雨")
	check()
	r.press("搜索")
	reply([]domain.TorrentRelease{b})
	if r.Checked(b.Title) || len(f.requests) != 0 {
		t.Fatal("different query inherited an old selection")
	}
}

func checkFocusedRadio(t *testing.T, r *rig, name string) {
	t.Helper()
	r.rest()
	a, ok := r.AccessByRole(ui.RoleRadio, name)
	if !ok || !a.Focused || !a.Checked || a.Disabled || a.Offscreen ||
		a.Bounds.W+0.5 < a.UnclippedBounds.W || a.Bounds.H+0.5 < a.UnclippedBounds.H {
		t.Fatalf("expected %q focused, selected and fully visible: %+v", name, a)
	}
}

func TestReleaseFilterKeyboardNavigation(t *testing.T) {
	f := &fakeDownloads{}
	for i := range 14 {
		res := []string{"1080p", "720p"}[i%2]
		f.releases = append(f.releases, domain.TorrentRelease{
			Hash: fmt.Sprint(i), Group: fmt.Sprintf("青空字幕组 %02d", i), Title: fmt.Sprintf("候选 %02d [%s]", i, res),
		})
	}
	r := downloadRig(t, f)
	r.Resize(900, 600)
	r.desk.showReleases(domain.Subject{ID: 42, Title: "春风"})
	drainDownloads(r)
	first, last := f.releases[0], f.releases[len(f.releases)-1]
	r.press(first.Group)
	if err := r.Focus(first.Group); err != nil {
		t.Fatal(err)
	}
	r.Key(0, ui.KeyRight)
	checkFocusedRadio(t, r, f.releases[1].Group)
	r.Key(0, ui.KeyEnd)
	checkFocusedRadio(t, r, last.Group)
	if !r.HasText(last.Title) || r.HasText(first.Title) {
		t.Fatal("moving the focus did not apply the group filter")
	}
	r.Key(0, ui.KeyTab)
	r.Key(0, ui.KeyRight)
	checkFocusedRadio(t, r, "1080p")
	if !r.HasText("未找到资源") {
		t.Fatal("resolution and group filters did not combine")
	}
	r.Key(ui.Shift, ui.KeyTab)
	checkFocusedRadio(t, r, last.Group)
	r.Key(0, ui.KeyHome)
	r.Key(0, ui.KeyRight)
	checkFocusedRadio(t, r, first.Group)
	if !r.HasText(first.Title) || r.Checked(first.Title) {
		t.Fatal("filter navigation changed the download selection")
	}
}

func TestReleaseFiltersAtMinimumSize(t *testing.T) {
	f := &fakeDownloads{items: []domain.Download{{Hash: "0", State: domain.DownloadPaused}}}
	for i := range 12 {
		res := "1080p"
		if i == 0 {
			res = "720p"
		}
		f.releases = append(f.releases, domain.TorrentRelease{
			Hash: fmt.Sprint(i), Title: fmt.Sprintf("候选 %02d [%s] ", i, res) + strings.Repeat("长标题 ", 42),
			Size: 512 << 20, Group: fmt.Sprintf("青空字幕组 %02d", i), Published: time.Date(2026, 1, 7, 9, 0, 0, 0, time.UTC),
		})
	}
	r := downloadRig(t, f)
	r.Resize(900, 600)
	r.desk.showReleases(domain.Subject{ID: 42, Title: strings.Repeat("窗边的星星", 24)})
	drainDownloads(r)
	r.press("手动搜索")
	r.rest()
	first, ok := r.AccessByRole(ui.RoleCheckBox, f.releases[0].Title)
	if !ok || !first.Disabled || !strings.Contains(first.Description, "已暂停") || !strings.Contains(first.Description, "512 MB") {
		t.Fatalf("unavailable release lacks context: %+v", first)
	}
	for _, name := range []string{"字幕组", "清晰度"} {
		if _, ok := r.AccessByRole(ui.RoleRadioGroup, name); !ok {
			t.Fatalf("no named %s filter", name)
		}
	}
	bounds := func() ui.Rect {
		list, ok := r.AccessByRole(ui.RoleList, "资源")
		cancel := r.at("取消")
		if !ok || list.Bounds.H < 3*first.UnclippedBounds.H || list.Bounds.Y+list.Bounds.H > cancel.Y || cancel.Y+cancel.H > 600-24 {
			t.Fatalf("list %+v, cancel %+v", list.Bounds, cancel)
		}
		return cancel
	}
	before := bounds()
	r.press(f.releases[1].Group)
	r.press("720p")
	r.rest()
	if !r.HasText("未找到资源") || bounds() != before {
		t.Fatal("empty results moved the controls")
	}
	r.press("1080p")
	if err := r.Focus(f.releases[1].Title); err != nil {
		t.Fatal(err)
	}
	r.Key(0, ui.KeySpace)
	if !r.Checked(f.releases[1].Title) || !r.HasText("下载 1 项 · 512 MB") {
		t.Fatalf("selection lost: %v", r.Texts())
	}
	r.Key(0, ui.KeyEscape)
	r.rest()
	if r.shows("取消") {
		t.Fatal("Escape did not close the picker")
	}
	if len(r.Untracked()) != 0 || len(r.StaticEffects()) != 0 {
		t.Fatal(r.Untracked(), r.StaticEffects())
	}
}
