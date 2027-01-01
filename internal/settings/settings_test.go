package settings

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"utsuri/internal/domain"
)

func TestDefaultAndNormalized(t *testing.T) {
	def := Default()
	if def.Normalized() != def {
		t.Fatalf("Default().Normalized() = %#v, want %#v", def.Normalized(), def)
	}

	validLow := Settings{
		Appearance:       "light",
		Accent:           "#3f7be8",
		AccentFromCover:  true,
		Schedule:         true,
		ScanOnLaunch:     false,
		AutoNext:         false,
		NextDelay:        0,
		Resume:           false,
		AutoFullscreen:   true,
		Speed:            0.5,
		SeekStep:         1,
		HideAfter:        1,
		SubtitleScale:    50,
		SubtitleLanguage: "zh-Hant",
		AudioLanguage:    "zh",
		Volume:           0,
		Upscale:          "light",
		DanmakuScale:     50,
		DanmakuOpacity:   20,
		DanmakuArea:      25,
		PosterWidth:      160,
		SidebarHidden:    true,
	}
	if got := validLow.Normalized(); got != validLow {
		t.Errorf("validLow.Normalized() = %#v, want %#v", got, validLow)
	}

	validHigh := Settings{
		Appearance:       "dark",
		Accent:           AccentDefault,
		NextDelay:        30,
		Speed:            3,
		SeekStep:         120,
		HideAfter:        10,
		SubtitleScale:    200,
		SubtitleLanguage: "off",
		AudioLanguage:    "en",
		Volume:           100,
		Upscale:          "restore",
		Danmaku:          true,
		DanmakuScale:     200,
		DanmakuOpacity:   100,
		DanmakuArea:      100,
		DanmakuFixed:     true,
		DanmakuMerge:     true,
		PosterWidth:      280,
	}
	if got := validHigh.Normalized(); got != validHigh {
		t.Errorf("validHigh.Normalized() = %#v, want %#v", got, validHigh)
	}

	// Also confirm "ja" subtitle language is accepted.
	jaSub := def
	jaSub.SubtitleLanguage = "ja"
	if got := jaSub.Normalized(); got.SubtitleLanguage != "ja" {
		t.Errorf("SubtitleLanguage = %q, want %q", got.SubtitleLanguage, "ja")
	}

	loud := def
	loud.Accent = "#ABCDEF"
	if got := loud.Normalized().Accent; got != "#abcdef" {
		t.Errorf("Accent = %q, want it in lower case", got)
	}

	// Out-of-range and unknown values fall back to each field's default.
	bad := Settings{
		Appearance:       "sepia",
		Accent:           "#12345g",
		Schedule:         true,
		ScanOnLaunch:     false,
		AutoNext:         false,
		NextDelay:        31,
		Resume:           false,
		AutoFullscreen:   true,
		Speed:            math.NaN(),
		SeekStep:         0,
		HideAfter:        math.Inf(1),
		SubtitleScale:    49,
		SubtitleLanguage: "fr",
		AudioLanguage:    "de",
		Volume:           -1,
		Upscale:          "ultra",
		DanmakuScale:     49,
		DanmakuOpacity:   19,
		DanmakuArea:      60,
		DownloadUpload:   7,
		PosterWidth:      281,
		SidebarHidden:    true,
	}
	got := bad.Normalized()
	want := def
	want.Schedule = true
	want.ScanOnLaunch = false
	want.AutoNext = false
	want.Resume = false
	want.Danmaku = false
	want.DanmakuFixed = false
	want.DanmakuMerge = false
	want.AutoFullscreen = true
	want.SidebarHidden = true
	want.BlurStills = false
	if got != want {
		t.Errorf("bad.Normalized() =\n%#v\nwant:\n%#v", got, want)
	}

	// Check opposite-side bounds and negative zero.
	badOther := Settings{
		NextDelay:     -1,
		Speed:         0.4,
		SeekStep:      121,
		HideAfter:     0.9,
		SubtitleScale: 201,
		Volume:        100.1,
		PosterWidth:   159,
	}
	gotOther := badOther.Normalized()
	if gotOther.NextDelay != def.NextDelay ||
		gotOther.Speed != def.Speed ||
		gotOther.SeekStep != def.SeekStep ||
		gotOther.HideAfter != def.HideAfter ||
		gotOther.SubtitleScale != def.SubtitleScale ||
		gotOther.Volume != def.Volume ||
		gotOther.PosterWidth != def.PosterWidth {
		t.Errorf("badOther.Normalized() = %#v, want defaults for out-of-range fields", gotOther)
	}

	negZero := def
	negZero.Volume = math.Copysign(0, -1)
	if nz := negZero.Normalized(); nz.Volume != 0 || math.Signbit(nz.Volume) {
		t.Errorf("Volume = %v (signbit=%v), want +0", nz.Volume, math.Signbit(nz.Volume))
	}
}

func TestOpenMissingUsesDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "settings.json")
	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if got := store.Get(); got != Default() {
		t.Errorf("Get() = %#v, want %#v", got, Default())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("expected missing file not to be created by Open, stat err = %v", err)
	}
}

func TestOpenEmptyPath(t *testing.T) {
	_, err := Open("")
	if err == nil {
		t.Fatal("Open(\"\") error = nil, want error")
	}
	if got := domain.CodeOf(err); got != domain.CodeInvalidArgument {
		t.Errorf("CodeOf(err) = %q, want %q", got, domain.CodeInvalidArgument)
	}
}

func TestOpenPartialUnknownAndOutOfRange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	const raw = `{
		"appearance": "dark",
		"scan_on_launch": false,
		"volume": 0,
		"speed": 99,
		"unknown_future_key": {"nested": [1, 2, 3]}
	}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("WriteFile error = %v", err)
	}

	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	want := Default()
	want.Appearance = "dark"
	want.ScanOnLaunch = false
	want.Volume = 0
	if got := store.Get(); got != want {
		t.Errorf("Get() =\n%#v\nwant:\n%#v", got, want)
	}
}

func TestOpenCorruptRenamesToBroken(t *testing.T) {
	cases := []string{
		"{not json",
		"null",
		"[]",
		"",
		`{"volume": "loud"}`,
	}
	for _, raw := range cases {
		path := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatalf("WriteFile error = %v", err)
		}

		store, err := Open(path)
		if err != nil {
			t.Fatalf("Open(%q) error = %v", raw, err)
		}
		if got := store.Get(); got != Default() {
			t.Errorf("Open(%q) Get() = %#v, want defaults", raw, got)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("Open(%q) original file still exists, stat err = %v", raw, err)
		}
		broken, err := os.ReadFile(path + ".broken")
		if err != nil {
			t.Fatalf("Open(%q) ReadFile(.broken) error = %v", raw, err)
		}
		if string(broken) != raw {
			t.Errorf("Open(%q) .broken content = %q, want %q", raw, string(broken), raw)
		}
	}
}

func TestUpdateWritesAtomicallyAndSkipsNoOp(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "prefs")
	path := filepath.Join(dir, "settings.json")

	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	// No-op updates (including invalid values that normalize back to current) must not write.
	if err := store.Update(func(s *Settings) {
		s.Appearance = "unknown"
	}); err != nil {
		t.Fatalf("no-op Update() error = %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected no-op Update to skip writing, stat err = %v", err)
	}

	if err := store.Update(func(s *Settings) {
		s.Appearance = "dark"
		s.Schedule = true
		s.Volume = 42.5
		s.PosterWidth = 999 // Out of range: normalizes to default 220.
	}); err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("Stat(dir) error = %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Errorf("dir mode = %o, want 700", perm)
	}

	fileInfo, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat(file) error = %v", err)
	}
	if perm := fileInfo.Mode().Perm(); perm != 0o600 {
		t.Errorf("file mode = %o, want 600", perm)
	}

	dirEntries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(dir) error = %v", err)
	}
	if len(dirEntries) != 1 {
		t.Errorf("dir has %d entries, want 1 (no leftover temp files)", len(dirEntries))
	}

	// Verify snake_case JSON keys on disk.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	var keys map[string]any
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	expectedKeys := []string{
		"appearance",
		"accent",
		"accent_from_cover",
		"schedule",
		"explore",
		"scan_on_launch",
		"auto_next",
		"next_delay",
		"resume",
		"auto_fullscreen",
		"speed",
		"seek_step",
		"hide_after",
		"subtitle_scale",
		"subtitle_language",
		"audio_language",
		"volume",
		"upscale",
		"danmaku",
		"danmaku_scale",
		"danmaku_opacity",
		"danmaku_area",
		"danmaku_fixed",
		"danmaku_merge",
		"danmaku_online",
		"dandanplay",
		"danmaku_keywords",
		"metadata",
		"metadata_asked",
		"download_folder",
		"download_upload",
		"download_seed",
		"artwork", "artwork_asked", "blur_stills",
		"poster_width",
		"sidebar_hidden",
	}
	if len(keys) != len(expectedKeys) {
		t.Errorf("JSON has %d keys, want %d: %v", len(keys), len(expectedKeys), keys)
	}
	for _, k := range expectedKeys {
		if _, ok := keys[k]; !ok {
			t.Errorf("missing expected snake_case key %q", k)
		}
	}

	// Re-open from disk and confirm persistence.
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("re-Open() error = %v", err)
	}
	if got, want := reopened.Get(), store.Get(); got != want {
		t.Errorf("reopened.Get() =\n%#v\nwant:\n%#v", got, want)
	}

	// Make parent directory read-only to prove a no-op Update performs no write.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("Chmod(dir) error = %v", err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(dir, 0o700)
	})
	if err := store.Update(func(s *Settings) {
		s.Appearance = "dark"
	}); err != nil {
		t.Errorf("no-op Update() on read-only dir error = %v, want nil", err)
	}
}

func TestDanmakuConsentAndKeywords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"danmaku_online":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := store.Get(); !got.DanmakuOnline || got.Dandanplay != "" {
		t.Fatal("legacy consent must cover only Bilibili")
	}
	for _, mode := range []string{DandanplaySupplied, DandanplayKeychain, "unexpected", ""} {
		if err := store.Update(func(s *Settings) {
			s.Dandanplay = mode
			s.DanmakuKeywords = " ,  剧透，Spoiler Alert;剧透、spoiler alert\n 广告，\n"
		}); err != nil {
			t.Fatal(err)
		}
		reopened, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		want := mode
		if mode == "unexpected" {
			want = ""
		}
		got := reopened.Get()
		if !got.DanmakuOnline || got.Dandanplay != want || got.DanmakuKeywords != "剧透, Spoiler Alert, 广告" || got.Normalized() != got {
			t.Errorf("mode %q became %q, keywords %q", mode, got.Dandanplay, got.DanmakuKeywords)
		}
		got.DanmakuOnline = false
		if got.Normalized().Dandanplay != "" {
			t.Fatal("turning off online access must revoke Dandanplay access too")
		}
	}
}

func TestUpdateConcurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	const workers = 16
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := range workers {
		go func(i int) {
			defer wg.Done()
			_ = store.Get()
			if err := store.Update(func(s *Settings) {
				s.NextDelay = i % 31
				s.SidebarHidden = i%2 == 0
			}); err != nil {
				t.Errorf("worker %d Update() error = %v", i, err)
			}
			_ = store.Get()
		}(i)
	}
	wg.Wait()

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("re-Open() error = %v", err)
	}
	if got, want := reopened.Get(), store.Get(); got != want {
		t.Errorf("disk state %#v != memory state %#v", got, want)
	}
}
