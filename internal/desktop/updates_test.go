package desktop

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSoftwareUpdatePreferences(t *testing.T) {
	r := newRig(t)
	w := ui.NewTester(r.desk.SettingsView, 560, 620)
	if w.HasText("软件更新") {
		t.Error("unsupported install offers background updates")
	}
	w.Close()

	var checks, downloads bool
	var requests int
	var notify func()
	r.desk.Updates = &SoftwareUpdates{
		Version: "1.2.3", Source: "来自 GitHub，需要联网", Check: func() { requests++ },
		AutomaticChecks: func() bool { return checks }, AutomaticDownloads: func() bool { return downloads },
		SetAutomaticChecks:    func(v bool) { checks = v; notify() },
		SetAutomaticDownloads: func(v bool) { downloads = v; notify() },
		OnChange:              func(f func()) func() { notify = f; return func() { notify = nil } },
	}
	w = ui.NewTester(r.desk.SettingsView, 560, 480)
	defer w.Close()
	w.Scroll(ui.Point{X: 280, Y: 360}, 0, 2000)
	w.Advance(time.Second)
	click := func(s string) {
		t.Helper()
		if err := w.Click(s); err != nil {
			t.Fatal(err)
		}
		w.Advance(time.Second)
	}
	switches := func() {
		t.Helper()
		for _, tc := range []struct {
			name              string
			checked, disabled bool
		}{
			{"自动检查更新", checks, false},
			{"自动下载并安装", downloads, !checks},
		} {
			s, ok := w.AccessByRole(ui.RoleSwitch, tc.name)
			if !ok || s.Offscreen || s.Checked != tc.checked || s.Disabled != tc.disabled {
				t.Errorf("%s: got %+v", tc.name, s)
			}
		}
	}
	if !w.HasText("Utsuri 1.2.3") || !w.HasText("来自 GitHub，需要联网") || requests != 0 {
		t.Fatal("opening preferences should only show the installed version")
	}
	switches()
	click("检查更新…")
	if requests != 1 || checks || downloads {
		t.Fatal("manual check changed automatic preferences")
	}
	click("自动检查更新")
	click("自动下载并安装")
	if !checks || !downloads {
		t.Fatal("choices not saved")
	}
	switches()
	// The update window changes the same download preference.
	downloads = false
	notify()
	w.Frame()
	switches()
	click("自动检查更新")
	switches()
	click("播放")
	if notify != nil {
		t.Fatal("observer outlived the tab")
	}
	if len(w.Untracked()) != 0 || len(w.StaticEffects()) != 0 {
		t.Fatal(w.Untracked(), w.StaticEffects())
	}
}
