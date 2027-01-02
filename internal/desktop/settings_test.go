package desktop

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
)

func TestSettingsKeyboardNavigation(t *testing.T) {
	r := newRig(t)
	w := ui.NewTester(r.desk.SettingsView, 560, 480)
	defer w.Close()
	w.SetPreferences(ui.Preferences{ReduceMotion: true})
	w.Key(0, ui.KeyTab)
	for _, step := range []struct {
		key  ui.Key
		page string
	}{
		{ui.KeyRight, "播放"},
		{ui.KeyEnd, "字幕和音轨"},
		{ui.KeyHome, "通用"},
	} {
		w.Key(0, step.key)
		tab, ok := w.AccessByRole(ui.RoleTab, step.page)
		if !ok || !tab.Selected || !tab.Focused {
			t.Fatalf("tab %q after %v: %+v", step.page, step.key, tab)
		}
		if _, ok := w.AccessByRole(ui.RoleTabPanel, step.page); !ok {
			t.Fatalf("missing page %q", step.page)
		}
	}
	w.Key(0, ui.KeyTab)
	for _, step := range []struct {
		key         ui.Key
		name, value string
	}{
		{ui.KeyHome, "浅色", "light"},
		{ui.KeyRight, "深色", "dark"},
		{ui.KeyEnd, "跟随系统", "system"},
	} {
		w.Key(0, step.key)
		radio, ok := w.AccessByRole(ui.RoleRadio, step.name)
		if !ok || !radio.Checked || !radio.Focused || r.prefs.Get().Appearance != step.value {
			t.Fatalf("appearance after %v: %+v, saved %q", step.key, radio, r.prefs.Get().Appearance)
		}
		w.Key(ui.Shift, ui.KeyTab)
		w.Key(0, ui.KeyTab)
		if !w.Focused(step.name) {
			t.Fatalf("returning to Appearance lost the checked choice %q", step.name)
		}
	}
	w.Key(0, ui.KeyTab)
	w.Key(0, ui.KeyHome)
	w.Key(0, ui.KeyRight)
	w.Key(ui.Shift, ui.KeyTab)
	w.Key(0, ui.KeyTab)
	if !w.Focused(presets[0].name) || r.prefs.Get().Accent != presets[0].color {
		t.Fatal("returning to Accent lost the chosen color")
	}
	if len(w.Untracked()) != 0 || len(w.StaticEffects()) != 0 {
		t.Fatal(w.Untracked(), w.StaticEffects())
	}
}

func TestSettingsKeepsFolderValueAndControlsTogether(t *testing.T) {
	r := newRig(t, "灯塔")
	r.see("最近添加")
	w := ui.NewTester(r.desk.SettingsView, 560, 480)
	defer w.Close()
	var wide float32
	for _, width := range []float32{560, 900, 1280} {
		w.Resize(width, 620)
		link, ok := w.AccessByRole(ui.RoleButton, "媒体库文件夹")
		if !ok || link.Value != "1 个" || link.Bounds.Center().X != width/2 {
			t.Fatalf("folder row at %v: %+v", width, link)
		}
		if width == 900 {
			wide = link.Bounds.W
		}
		if width == 1280 && link.Bounds.W != wide {
			t.Fatalf("settings keep stretching across the window: %v to %v", wide, link.Bounds.W)
		}
		scan, ok := w.AccessByRole(ui.RoleSwitch, "启动时自动扫描")
		if !ok || scan.Bounds.H < scan.UnclippedBounds.H-0.5 || scan.Bounds.X+scan.Bounds.W > link.Bounds.X+link.Bounds.W {
			t.Fatalf("scan switch at %v: %+v", width, scan)
		}
	}
}

func TestSettingsLongNicknameKeepsSignOutInPlace(t *testing.T) {
	r, _ := signedInLibrary(t)
	d := r.desk
	w := ui.NewTester(d.SettingsView, 560, 480)
	defer w.Close()
	drainDownloads(r)
	w.Advance(time.Second)
	w.Scroll(ui.Point{X: 280, Y: 360}, 0, 360)
	w.Advance(time.Second)
	before, ok := w.AccessByRole(ui.RoleButton, "退出登录")
	if !ok || before.Offscreen || before.Bounds.H < before.UnclippedBounds.H-0.5 {
		t.Fatalf("sign out not visible: %+v", before)
	}

	v := d.account.Peek()
	v.me.Nickname = strings.Repeat("海上有一座灯塔", 12)
	d.account.Set(v)
	w.Advance(time.Second)
	after, ok := w.AccessByRole(ui.RoleButton, "退出登录")
	if !ok || after.Bounds != before.Bounds {
		t.Fatalf("sign out moved from %v to %v", before.Bounds, after.Bounds)
	}
	name, ok := w.AccessNamed(v.me.Nickname)
	if !ok || name.Bounds.X+name.Bounds.W > after.Bounds.X {
		t.Fatalf("nickname overlaps sign out: %+v", name)
	}
	w.MoveTo(name.Bounds.Center())
	w.Advance(time.Second)
	if strings.Count(strings.Join(w.Texts(), "\n"), v.me.Nickname) != 2 {
		t.Fatalf("missing full nickname in tooltip: %q", w.Texts())
	}
}

func TestSettingsImportKeepsConflictsWithBothChoices(t *testing.T) {
	r := newRig(t)
	busy := ui.NewSignal(false)
	preview := domain.ImportPreview{Subjects: 1940, Ratings: 884, Episodes: 10925, Conflicts: 12}
	problem := ui.NewSignal("")
	w := ui.NewTester(func() { r.desk.importChoice(preview, busy.Get, problem) }, 360, 200)
	defer w.Close()
	for _, locked := range []bool{false, true} {
		busy.Set(locked)
		if locked {
			problem.Set("本机记录已变化，请重新确认")
		}
		w.Frame()
		for _, label := range []string{"保留在本机", "合并"} {
			b, ok := w.AccessByRole(ui.RoleButton, label)
			if !ok || b.Offscreen || b.Disabled != locked || !strings.Contains(b.Description, "12 项冲突") ||
				!strings.Contains(b.Description, "10925 集进度") || !strings.Contains(b.Description, problem.Peek()) {
				t.Errorf("%q locked=%t: %+v", label, locked, b)
			}
		}
	}
}

func TestSettingsTabsClearWindowControls(t *testing.T) {
	r := newRig(t)
	w := ui.NewTester(r.desk.SettingsView, 560, 480)
	defer w.Close()
	for _, bar := range []ui.TitleBar{
		{Left: 76, ControlsLeft: 18, Bottom: 28},
		{Right: 138, Bottom: 32},
	} {
		w.SetTitleBar(bar)
		tabs, ok := w.AccessByRole(ui.RoleTabList, "设置")
		b := tabs.Bounds
		if !ok || b.Y < bar.Bottom && (b.X < bar.Left || b.X+b.W > 560-bar.Right) {
			t.Fatalf("tab strip %v overlaps window controls %+v", b, bar)
		}
		if w.DragRegionAt(b.Center()) || !w.DragRegionAt(ui.Point{X: b.X - 12, Y: b.Center().Y}) {
			t.Fatal("expected a drag region beside the tabs only")
		}
	}
}

func TestSettingsSystemMenu(t *testing.T) {
	r := newRig(t)
	w := ui.NewTester(r.desk.SettingsView, 560, 620)
	defer w.Close()
	if err := w.Click("播放"); err != nil {
		t.Fatal(err)
	}
	w.Advance(time.Second)
	const label = "下一集倒计时"
	if err := w.Click(label); err != nil {
		t.Fatal(err)
	}
	if err := w.ChooseMenuItem("15 秒"); err != nil {
		t.Fatal(err)
	}
	if v, ok := w.AccessByRole(ui.RolePopUpButton, label); !ok || v.Value != "15 秒" || r.prefs.Get().NextDelay != 15 {
		t.Fatalf("lost selected delay: %+v", v)
	}
	if err := w.Click("自动播放下一集"); err != nil {
		t.Fatal(err)
	}
	if v, ok := w.AccessByRole(ui.RolePopUpButton, label); !ok || !v.Disabled {
		t.Fatalf("countdown still available: %+v", v)
	}
	w.Click(label)
	if w.SystemMenu() != nil {
		t.Fatal("disabled menu opened")
	}
}

func TestSettingsMenuRetriesFailedSave(t *testing.T) {
	r := newRig(t)
	w := ui.NewTester(r.desk.SettingsView, 560, 620)
	defer w.Close()
	w.SetReduceMotion(true)
	if err := w.Click("字幕和音轨"); err != nil {
		t.Fatal(err)
	}
	const label = "首选字幕"
	chooseOff := func(want, caption string) {
		t.Helper()
		if err := w.Click(label); err != nil {
			t.Fatal(err)
		}
		if i := slices.Index(w.Menu(), "简体"); i < 0 || !w.SystemMenu().Items[i].Checked {
			t.Error("expected the saved subtitle choice to be checked before each attempt")
		}
		if err := w.ChooseMenuItem("关闭"); err != nil {
			t.Fatal(err)
		}
		v, ok := w.AccessByRole(ui.RolePopUpButton, label)
		if got := r.prefs.Get().SubtitleLanguage; !ok || got != want || v.Value != caption {
			t.Errorf("saved %q, displayed %q, want %q and %q", got, v.Value, want, caption)
		}
	}
	// A directory in place of the settings file rejects the atomic rename.
	path := filepath.Join(r.dir, "settings.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	chooseOff("zh-Hans", "简体")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	chooseOff("off", "关闭")
	if len(w.Untracked())+len(w.StaticEffects()) != 0 {
		t.Fatal(w.Untracked(), w.StaticEffects())
	}
}

func TestCompactPreferenceMenus(t *testing.T) {
	r := newRig(t)
	w := ui.NewTester(r.desk.SettingsView, 560, 620)
	defer w.Close()
	w.Advance(time.Second)
	if err := w.Click("播放"); err != nil {
		t.Fatal(err)
	}
	w.Advance(time.Second)
	for _, label := range []string{"下一集倒计时", "默认超分", "默认倍速", "快进快退步长"} {
		info, ok := w.AccessByRole(ui.RolePopUpButton, label)
		b := info.UnclippedBounds
		if !ok || b.W < 70 || b.W > 104 || b.H < 24 || b.H > 28 {
			t.Errorf("%s button: %v", label, b)
		}
	}
}

func TestSettingsControlSaveAndRetry(t *testing.T) {
	r := newRig(t)
	w := ui.NewTester(r.desk.SettingsView, 560, 620)
	defer w.Close()
	w.SetReduceMotion(true)
	click := func(label string) {
		t.Helper()
		if err := w.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("弹幕")
	path := filepath.Join(r.dir, "settings.json")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	click("显示弹幕")
	click("75%")
	if !r.prefs.Get().Danmaku || r.prefs.Get().DanmakuArea != 50 {
		t.Fatal("failed write changed settings")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	click("75%")
	click("显示弹幕")
	if r.prefs.Get().Danmaku || r.prefs.Get().DanmakuArea != 75 {
		t.Fatal("controls did not retry after rollback")
	}
	click("字幕和音轨")
	for range 6 {
		w.Key(0, ui.KeyTab)
		if slider, ok := w.AccessByRole(ui.RoleSlider, "字幕大小"); ok && slider.Focused {
			break
		}
	}
	w.Key(0, ui.KeyRight)
	if got := r.prefs.Get().SubtitleScale; got != 105 {
		t.Fatalf("subtitle scale = %d, want 105", got)
	}
}

func TestSettingsActivationKeys(t *testing.T) {
	on := ui.NewSignal(false)
	saved, presses := false, 0
	w := ui.NewTester(func() {
		settingsControls.switchRow(on, "开关", "", func() bool { return saved }, func() { saved = on.Peek() })
		settingsButton("操作", func() { presses++ })
	}, 320, 140)
	defer w.Close()
	w.Key(0, ui.KeyTab)
	w.Key(0, ui.KeySpace)
	if !saved {
		t.Fatal("space did not toggle the switch")
	}
	w.Key(0, ui.KeyTab)
	w.Key(0, ui.KeyEnter)
	if presses != 1 {
		t.Fatalf("button activated %d times", presses)
	}
}
