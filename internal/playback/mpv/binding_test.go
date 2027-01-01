package mpv

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestAbsentScriptingOptions(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		code        int32
		wantError   bool
	}{
		{"osc", "no", -5, false}, {"ytdl", "no", -5, false}, {"load-scripts", "no", -5, false},
		{"osc", "yes", -5, true}, {"config", "no", -5, true}, {"ytdl", "no", -7, true},
		{"load-scripts", "no", 0, false},
	} {
		b := Backend{a: &api{
			option:  func(uintptr, string, string) int32 { return tc.code },
			message: func(int32) string { return "failed" },
		}}
		if err := b.setOption(tc.name, tc.value); (err != nil) != tc.wantError {
			t.Errorf("%+v: got %v", tc, err)
		}
	}
}

func TestBundleLibraryPaths(t *testing.T) {
	t.Setenv("UTSURI_LIBMPV", "custom")
	contents := filepath.Join(t.TempDir(), "Utsuri.app", "Contents")
	exe := filepath.Join(contents, "MacOS", "Utsuri")
	want := []string{"custom", filepath.Join(contents, "Resources", "playback", "libmpv.2.dylib"),
		filepath.Join(contents, "Resources", "playback", "libmpv.dylib"), filepath.Join(contents, "Frameworks", "libmpv.2.dylib")}
	if got := libraryPaths("", exe, "darwin"); len(got) < len(want) || !slices.Equal(got[:len(want)], want) {
		t.Fatalf("unexpected library priority: %v", got)
	}
	if got := libraryPaths("explicit", exe, "darwin"); !slices.Equal(got, []string{"explicit"}) {
		t.Fatalf("explicit path fell back to %v", got)
	}
	if got := libraryPaths("", filepath.Join(contents, "bin", "utsuri"), "darwin"); slices.Contains(got, want[1]) {
		t.Fatalf("standalone executable searched bundle resources: %v", got)
	}
}
