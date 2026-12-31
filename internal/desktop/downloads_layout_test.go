package desktop

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
)

func TestDownloadProgressKeepsActionsInPlace(t *testing.T) {
	f := &fakeDownloads{items: []domain.Download{{
		Hash: "a", Title: "春风 - 03", State: domain.DownloadRunning,
		Size: 1000 << 20, Done: 90 << 20, Down: 1 << 20,
	}}}
	r := downloadRig(t, f)
	r.Resize(900, 600)
	r.press("下载")
	r.rest()
	before := r.at("暂停")
	if !r.HasText("9%") || !r.HasText("剩余 15:10") {
		t.Fatal(r.Texts())
	}
	f.items[0].Done = (1000 << 20) - 1
	f.items[0].Down = 101 << 20
	f.signal()
	drainDownloads(r)
	if !r.HasText("99%") || !r.HasText("剩余 0:01") || r.at("暂停") != before {
		t.Fatalf("progress update moved the pause button or rounded up to completion: %v", r.Texts())
	}
	f.items[0].Size, f.items[0].Done = 0, 0
	f.signal()
	drainDownloads(r)
	if r.HasText("%") || r.HasText("剩余") || r.at("暂停") != before {
		t.Fatalf("unknown total: %v", r.Texts())
	}
	var path string
	r.desk.Reveal = func(p string) { path = p }
	if err := r.Focus("在访达中显示"); err != nil {
		t.Fatal(err)
	}
	r.Key(0, ui.KeySpace)
	if path != f.items[0].Folder {
		t.Fatal("did not reveal the download folder")
	}
}

func TestFollowLongGroupLeavesRoomForTitleAndOffer(t *testing.T) {
	const title = "潮汐观测站"
	group := strings.Repeat("海岸字幕组联合制作", 18)
	r := newFollowRig(t, followRigOpts{follows: []domain.Follow{{
		Subject: domain.Subject{ID: 1, Title: title}, Rule: domain.FollowRule{Group: group},
		Unsure: []domain.TorrentRelease{{Hash: "a", Title: "候选"}},
	}}})
	r.Resize(900, 600)
	r.press("下载")
	r.rest()
	name, team := r.at(title), r.at(group)
	offer, menu := r.at(title+"，有资源待选择"), r.at(title+" 更多")
	if name.W < 64 || team.W < 64 || team.X+team.W > offer.X || offer.X+offer.W > menu.X || menu.X+menu.W > 900 || menu.W < 32 {
		t.Fatalf("name %+v, group %+v, offer %+v, menu %+v", name, team, offer, menu)
	}
	r.press(title + "，有资源待选择")
	r.rest()
	if _, ok := r.AccessByRole(ui.RoleRadioGroup, "候选资源"); !ok {
		t.Fatal("offer did not open")
	}
}

func TestDownloadMagnetValidationKeepsInputAndSubmitInPlace(t *testing.T) {
	r := downloadRig(t, &fakeDownloads{})
	r.Resize(900, 600)
	r.press("下载")
	r.rest()
	r.press("添加磁力链接…")
	r.rest()
	clearAndType(r, "磁力链接", "invalid")
	input, button := r.at("磁力链接"), r.at("添加")
	r.Key(0, ui.KeyEnter)
	r.rest()
	alert, ok := r.AccessByRole(ui.RoleAlert, "链接无效，请检查磁力链接")
	if !ok || alert.Bounds.W == 0 || alert.Bounds.X+alert.Bounds.W > r.at("取消").X || input != r.at("磁力链接") || button != r.at("添加") {
		t.Fatalf("validation moved the controls or hid the error: %+v", alert)
	}
}
