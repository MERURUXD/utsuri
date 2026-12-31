package desktop

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
)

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
