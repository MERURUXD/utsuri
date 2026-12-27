//go:build mpv && !windows

package mpv

import (
	"os"
	"strings"
	"testing"

	"utsuri/internal/domain"
	"utsuri/internal/playback"
)

// The null output draws nothing, so this covers files and options, not pixels.
func TestUpscaleFiles(t *testing.T) {
	b, err := Open(Options{Video: VideoNull, Audio: AudioNull})
	must(t, err)
	defer b.Close()
	if err := b.SetUpscale(t.Context(), playback.UpscaleLight); domain.CodeOf(err) != domain.CodeUnsupported {
		t.Fatal(err)
	}
	must(t, b.SetUpscale(t.Context(), playback.UpscaleOff))
	for v := range tiers {
		must(t, b.applyUpscale(v))
		path := b.str("glsl-shaders")
		text, err := os.ReadFile(path)
		must(t, err)
		if !strings.Contains(string(text), "MIT License") {
			t.Fatal(v, "lost its notice")
		}
		if got := strings.Count(string(text), "//!WHEN NATIVE.w NATIVE.h * 2100000 <"); (got == 8) != (v == playback.UpscaleRestore) {
			t.Fatal(v, got)
		}
	}
	must(t, b.applyUpscale(playback.UpscaleOff))
	if v := b.str("glsl-shaders"); v != "" {
		t.Fatal(v)
	}
	dir := b.shaders
	must(t, b.Close())
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("shader files left behind", err)
	}
}
