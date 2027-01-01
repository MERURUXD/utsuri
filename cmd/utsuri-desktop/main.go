// Command utsuri-desktop is the graphical client of the Utsuri core.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/artwork"
	"utsuri/internal/bangumi"
	"utsuri/internal/danmaku"
	"utsuri/internal/desktop"
	"utsuri/internal/download"
	"utsuri/internal/library"
	"utsuri/internal/parser"
	"utsuri/internal/playback"
	"utsuri/internal/playback/mpv"
	"utsuri/internal/probe"
	"utsuri/internal/release"
	"utsuri/internal/schedule"
	"utsuri/internal/settings"
	"utsuri/internal/store/sqlite"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "utsuri:", err)
		os.Exit(1)
	}
}

func configureApp(data string) {
	name := "Utsuri"
	if releaseChannel == "dev" {
		name = "Utsuri Dev"
	}
	mygo.App.SetName(name)
	if data != "" {
		// MyGo restores and saves window-state.json under PathUserData.
		mygo.App.SetPath(mygo.PathUserData, data)
	}
}

func run() (err error) {
	data := flag.String("data", "", "directory for the library, settings and cache")
	flag.Parse()
	*data, err = channelData(*data, releaseChannel)
	if err != nil {
		return err
	}
	if releaseChannel == "preview" {
		if err := preparePreview(); err != nil {
			return err
		}
	}
	configureApp(*data)
	id, secret := bangumiKeys()
	// On Windows and Linux a protocol link starts another process.
	if id != "" && secret != "" && (runtime.GOOS == "windows" || runtime.GOOS == "linux") && !mygo.App.RequestSingleInstanceLock() {
		return nil
	}
	if *data == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		*data = filepath.Join(dir, "utsuri")
	}
	if err := os.MkdirAll(*data, 0o700); err != nil {
		return err
	}
	log, closeLog := openLog(*data)
	defer closeLog()
	defer func() {
		// Apps opened from the Finder have no visible stderr.
		if err != nil {
			log.Error("exit", "error", err)
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db, err := sqlite.Open(ctx, filepath.Join(*data, "library.db"), sqlite.Options{Key: parser.MatchKey})
	if err != nil {
		return err
	}
	defer db.Close()
	prefs, err := settings.Open(filepath.Join(*data, "settings.json"))
	if err != nil {
		return err
	}
	var screens screens
	ffprobe := tool("ffprobe")
	deps := app.Deps{Catalog: db, Store: db, Prober: probe.NewFFprobe(ffprobe), Logger: log, Engine: func() (playback.Backend, error) {
		b, err := mpv.Open(mpv.Options{Video: mpv.VideoSurface, HardwareDecoding: true, SubtitleScale: float64(prefs.Get().SubtitleScale) / 100})
		if err != nil {
			return nil, err
		}
		screens.set(b.Surface())
		return b, nil
	}}
	scanner := &library.Scanner{Store: db, Parse: parser.ParseFolder, Prober: deps.Prober}
	if ffprobe == "" {
		log.Warn("ffprobe is missing, durations stay unknown until a file plays")
		scanner.Prober = nil
	}
	deps.Scanner = scanner
	deps.OAuth.ClientID, deps.OAuth.ClientSecret = id, secret
	if id != "" && secret != "" {
		deps.Vault = vault{}
	}
	deps.Artwork = artwork.New(artworkAddress())
	deps.ArtworkDir = filepath.Join(*data, "artwork")
	deps.Bangumi = &bangumi.Client{}
	deps.CoverDir = filepath.Join(*data, "covers")
	deps.BrowseDir = filepath.Join(*data, "explore")
	deps.Bilibili = &danmaku.Bilibili{Dir: filepath.Join(*data, "danmaku")}
	if id, secret := dandanplayKeys(); id != "" && secret != "" {
		deps.Danmaku = &danmaku.Client{AppID: id, Secret: secret, Dir: filepath.Join(*data, "danmaku")}
	}
	downloads, err := download.New(download.Options{Store: db, Dir: filepath.Join(*data, "downloads"), Logger: log})
	if err != nil {
		return err
	}
	defer downloads.Close()
	deps.Downloads = downloads
	deps.Releases = &release.Client{Dir: *data}
	deps.Follows = db

	w := &windows{log: log}
	w.desk = desktop.New(desktop.Host{
		App: app.New(deps), Settings: prefs, Logger: log,
		Updates:      configureUpdates(log),
		OpenBrowser:  mygo.Shell.OpenExternal,
		Schedule:     schedule.New(*data, &http.Client{Timeout: 20 * time.Second}),
		PopupMenu:    w.popupMenu,
		NewTransport: newTransport(w),
		PickYear:     newYearPicker(w),
		Screen:       screens.get, PickFolder: w.pickFolder, PickSubtitle: w.pickSubtitle,
		Reveal: mygo.Shell.ShowItemInFolder, ToggleFullScreen: func() { w.main.ToggleFullScreen() }, OpenSettings: w.settings, ShowMain: func() { w.main.Focus() },
		KeepAwake:  func() func() { return mygo.Power.KeepAwake("Utsuri 正在播放视频", true) },
		NowPlaying: mygo.NowPlaying.Set, ClearPlaying: mygo.NowPlaying.Clear, OnMediaCommand: mygo.NowPlaying.OnCommand,
		Notify: func(id, title, body string) {
			if err := mygo.NewNotification(mygo.NotificationOptions{ID: id, Title: title, Body: body}).Show(); err != nil {
				log.Warn("notify", "id", id, "error", err)
			}
		},
	})
	defer mygo.App.OnOpenURL(w.desk.OpenURL)()
	mygo.App.WhenReady(w.open)
	mygo.App.OnWindowAllClosed(mygo.App.Quit)
	// The last position is saved here: when the system logs out, the process
	// may end as soon as this returns.
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		w.desk.Close()
		downloads.Close()
	})
	err = mygo.App.Run()
	w.desk.Close()
	return err
}

type vault struct{}

func (vault) Get(key string) ([]byte, error) {
	b, err := mygo.Secrets.Get(key)
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return nil, nil
	}
	return b, err
}

func (vault) Set(key string, value []byte) error { return mygo.Secrets.Set(key, value) }
func (vault) Delete(key string) error            { return mygo.Secrets.Delete(key) }

// tool finds a program. Apps opened from the Finder have no shell's PATH.
func tool(name string) string {
	exe, _ := os.Executable()
	return findTool(exe, name)
}

func findTool(exe, name string) string {
	if exe != "" {
		dir := filepath.Dir(exe)
		if filepath.Base(dir) == "MacOS" && filepath.Base(filepath.Dir(dir)) == "Contents" {
			if p := filepath.Join(dir, "..", "Resources", "playback", name); runs(p) {
				return p
			}
		}
		if p := filepath.Join(dir, name); runs(p) {
			return p
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin"} {
		if p := filepath.Join(dir, name); runs(p) {
			return p
		}
	}
	return ""
}

func runs(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0
}

// screens remembers the surface of the engine opened last.
type screens struct {
	mu   sync.Mutex
	last *mpv.Surface
}

func (s *screens) set(v *mpv.Surface) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last = v
}

func (s *screens) get() desktop.Screen {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last == nil {
		return nil
	}
	return newScreen(s.last)
}

type windows struct {
	log         *slog.Logger
	desk        *desktop.Desk
	main, prefs *mygo.Window
}

func (w *windows) open() {
	mygo.App.SetMenu(w.menu())
	w.main = mygo.NewWindow(mygo.WindowOptions{
		Title: "Utsuri", Width: 1440, Height: 900, MinWidth: 900, MinHeight: 600, StateKey: "main",
		TitleBarStyle: mygo.TitleBarHidden, TrafficLightPosition: &mygo.Point{X: 14, Y: 19},
		Content: ui.View(w.desk.View),
	})
	w.main.OnClosed(func() {
		if w.prefs != nil {
			w.prefs.Close()
		}
	})
	if version := mygo.Updater.RolledBack(); version != "" {
		w.log.Warn("rolled back software update", "version", version)
		mygo.Dialog.Message(mygo.MessageOptions{
			Parent: w.main, Message: "新版未能启动，已恢复到上一版", Buttons: []string{"好"},
		})
	}
}

// Run the native tracking loop outside the input handler so the window
// can still render playback updates. PopupAt also returns on Escape.
func (w *windows) popupMenu(items []*mygo.MenuItem, at ui.Point, closed func()) {
	mygo.App.WhenReady(func() {
		if w.main.IsDestroyed() {
			return
		}
		mygo.NewMenu(items).PopupAt(w.main, int(at.X), int(at.Y))
		if !w.main.IsDestroyed() {
			w.main.Update(closed)
		}
	})
}

func (w *windows) settings() {
	if w.prefs != nil {
		w.prefs.Focus()
		return
	}
	w.prefs = mygo.NewWindow(mygo.WindowOptions{
		Title: "设置", Width: 560, Height: 620, MinWidth: 560, MinHeight: 480, MaxWidth: 560,
		TitleBarStyle: mygo.TitleBarHidden, TrafficLightPosition: &mygo.Point{X: 18, Y: 14},
		Content: ui.View(w.desk.SettingsView),
	})
	w.prefs.OnClosed(func() { w.prefs = nil })
}

func (w *windows) pick(o mygo.OpenDialogOptions) string {
	o.Parent = w.main
	paths, err := mygo.Dialog.Open(o)
	if err != nil {
		w.log.Error("open dialog", "error", err)
	}
	if len(paths) == 0 {
		return ""
	}
	return paths[0]
}

func (w *windows) pickFolder() string {
	return w.pick(mygo.OpenDialogOptions{Directory: true, ButtonLabel: "添加", Message: "选择番剧文件夹"})
}

func (w *windows) pickSubtitle() string {
	return w.pick(mygo.OpenDialogOptions{ButtonLabel: "使用", Filters: []mygo.FileFilter{{Name: "字幕", Extensions: []string{"ass", "ssa", "srt", "vtt", "sup"}}}})
}

func (w *windows) menu() *mygo.Menu {
	item := func(label, key string, do func()) *mygo.MenuItem {
		return &mygo.MenuItem{Label: label, Accelerator: key, Click: func(*mygo.MenuItem, *mygo.Window) { do() }}
	}
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: "Utsuri", Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleAbout, Label: "关于 Utsuri"}, updater.MenuItem(), mygo.Separator(),
			item("设置…", "CmdOrCtrl+,", w.settings), mygo.Separator(),
			{Role: mygo.RoleHide, Label: "隐藏 Utsuri"}, {Role: mygo.RoleHideOthers, Label: "隐藏其他"}, {Role: mygo.RoleUnhide, Label: "全部显示"}, mygo.Separator(),
			{Role: mygo.RoleQuit, Label: "退出 Utsuri"},
		}},
		{Label: "文件", Submenu: []*mygo.MenuItem{
			item("添加文件夹…", "CmdOrCtrl+O", w.desk.AddFolder), item("重新扫描", "CmdOrCtrl+R", w.desk.Rescan), mygo.Separator(),
			{Role: mygo.RoleClose, Label: "关闭窗口"},
		}},
		{Label: "编辑", Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleUndo, Label: "撤销"}, {Role: mygo.RoleRedo, Label: "重做"}, mygo.Separator(),
			{Role: mygo.RoleCut, Label: "剪切"}, {Role: mygo.RoleCopy, Label: "拷贝"}, {Role: mygo.RolePaste, Label: "粘贴"}, {Role: mygo.RoleSelectAll, Label: "全选"}, mygo.Separator(),
			item("搜索", "CmdOrCtrl+F", w.desk.Find),
		}},
		{Label: "显示", Submenu: []*mygo.MenuItem{
			item("返回", "CmdOrCtrl+[", w.desk.Back), item("切换侧栏", "CmdOrCtrl+Shift+S", w.desk.ToggleSidebar), mygo.Separator(),
			{Role: mygo.RoleToggleFullScreen, Label: "全屏"},
		}},
		{Label: "窗口", Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleMinimize, Label: "最小化"}, {Role: mygo.RoleZoom, Label: "缩放"},
		}},
	})
}
