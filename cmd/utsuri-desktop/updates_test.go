package main

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"

	"utsuri/internal/desktop"
)

func TestChannelData(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(key, home)
	}
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	for channel, want := range map[string]string{
		"":        "",
		"preview": filepath.Join(config, "utsuri-preview"),
		"dev":     filepath.Join(config, "utsuri-dev"),
	} {
		if got, err := channelData("", channel); err != nil || got != want {
			t.Errorf("%q: path %q, %v, want %q", channel, got, err, want)
		}
		if got, err := channelData(home, channel); err != nil || got != home {
			t.Errorf("%q ignored -data: %q, %v", channel, got, err)
		}
	}
	if mygo.CompareUpdateVersions("0.1.0-dev.10", "0.1.0-dev.9") <= 0 {
		t.Fatal("dev releases would not advance numerically")
	}
}

func TestUpdaterDefaults(t *testing.T) {
	// A plugin is registered once per process. Exercise two real launches
	// without sharing its singleton or touching the user's preferences.
	dir := os.Getenv("UTSURI_TEST_UPDATE_DIR")
	if dir == "" || os.Getenv("UTSURI_TEST_UPDATE_PHASE") == "" {
		dir = t.TempDir()
		for _, phase := range []string{"first", "again"} {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestUpdaterDefaults$")
			cmd.Env = append(os.Environ(), "UTSURI_TEST_UPDATE_DIR="+dir, "UTSURI_TEST_UPDATE_PHASE="+phase)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v\n%s", phase, err, out)
			}
		}
		return
	}
	configureApp(dir)
	var log bytes.Buffer
	opts := updateOptions(slog.New(slog.NewTextHandler(&log, nil)))
	if !opts.DisableAutomaticChecks || opts.Language != "zh-Hans" {
		t.Fatal("updates must be opt-in and use the language of the app")
	}
	if detail := opts.ErrorDetail(os.ErrPermission); detail != "" || log.Len() == 0 {
		t.Fatal("updater diagnostics belong in the log only")
	}
	// Registering also validates every translated format string.
	mygo.Use(updater.New(opts))
	w := windows{desk: &desktop.Desk{}}
	items := w.menu().Items()[0].Submenu
	if items[0].Role != mygo.RoleAbout || items[1].Label != "检查更新…" || items[1].Click == nil {
		t.Fatalf("missing localized update command: %+v", items)
	}
	saved := os.Getenv("UTSURI_TEST_UPDATE_PHASE") == "again"
	if updater.AutomaticChecks() != saved || updater.AutomaticDownloads() != saved || !updater.LastCheck().IsZero() {
		t.Fatal("unexpected update preferences or network check")
	}
	if !saved {
		updater.SetAutomaticChecks(true)
		updater.SetAutomaticDownloads(true)
	}
}

func TestPreviewFeed(t *testing.T) {
	dir := t.TempDir()
	f := previewFeed(dir)
	archive := "utsuri-1.0.0-darwin-arm64.tar.gz"
	if mygo.CompareUpdateVersions("1.0.0", "1.0.0-preview") <= 0 {
		t.Fatal("the rehearsal app would not see the update")
	}
	for _, name := range []string{"update-darwin-arm64.json", archive} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(body io.ReadCloser, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		defer body.Close()
		data, err := io.ReadAll(body)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if read(f.Manifest(t.Context(), false)) != "update-darwin-arm64.json" ||
		read(f.Open(t.Context(), "https://example.invalid/release/"+archive)) != archive {
		t.Fatal("preview did not read its own release")
	}
	if _, err := f.Open(t.Context(), "../update-darwin-arm64.json"); err == nil {
		t.Fatal("preview accepted a non-archive")
	}
}
