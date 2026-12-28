package mpv

import (
	"context"
	"embed"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"utsuri/internal/domain"
	"utsuri/internal/playback"
)

// The files are unmodified copies from Anime4K v4.0.1. Each carries its notice:
// MIT, or public domain for the two AutoDownscalePre files.
//
//go:embed shaders/*.glsl
var shaderFiles embed.FS

// Order matters: each file works on the output of the one before it. The
// second upscaler runs only when the picture grows beyond twice its size.
var tiers = map[playback.Upscale][]string{
	playback.UpscaleLight:    {"Upscale_CNN_x2_S"},
	playback.UpscaleStandard: {"Upscale_CNN_x2_M", "AutoDownscalePre_x2", "AutoDownscalePre_x4", "Upscale_CNN_x2_S"},
	playback.UpscaleRestore:  {"Clamp_Highlights", "Restore_CNN_M", "Upscale_CNN_x2_M", "AutoDownscalePre_x2", "AutoDownscalePre_x4", "Upscale_CNN_x2_S"},
}

// shader joins the files of a tier, so that switching is one property change.
func shader(v playback.Upscale) (string, error) {
	var out strings.Builder
	for _, name := range tiers[v] {
		text, err := shaderFiles.ReadFile("shaders/Anime4K_" + name + ".glsl")
		if err != nil {
			return "", err
		}
		s := string(text)
		if strings.HasPrefix(name, "Restore") {
			// Unlike the upscalers, restoring has no condition of its own, and its
			// cost follows the source: at 4K it would stall playback for nothing.
			s = strings.ReplaceAll(s, "//!HOOK MAIN\n", "//!HOOK MAIN\n//!WHEN NATIVE.w NATIVE.h * 2100000 <\n")
		}
		out.WriteString(s)
		out.WriteByte('\n')
	}
	return out.String(), nil
}

func (b *Backend) SetUpscale(ctx context.Context, v playback.Upscale) error {
	if !v.Valid() {
		return domain.E(domain.CodeInvalidArgument, "upscale", nil)
	}
	if v != playback.UpscaleOff && b.options.Video == VideoNull {
		return domain.E(domain.CodeUnsupported, "upscale", nil)
	}
	return b.with(ctx, func() error { return b.applyUpscale(v) })
}

// applyUpscale runs inside the gate.
func (b *Backend) applyUpscale(v playback.Upscale) error {
	if v == b.upscale {
		return nil
	}
	path := ""
	if v != playback.UpscaleOff {
		var err error
		if path, err = b.shaderPath(v); err != nil {
			return domain.E(domain.CodeUnavailable, "upscale", err)
		}
	}
	if err := b.check(b.a.set(b.h, "glsl-shaders", path), "glsl-shaders"); err != nil {
		return err
	}
	b.upscale = v
	return nil
}

// shaderPath writes the tier to a private directory that lives as long as the
// engine: mpv reads shaders from files only.
func (b *Backend) shaderPath(v playback.Upscale) (string, error) {
	if b.shaders == "" {
		dir, err := os.MkdirTemp("", "utsuri-shaders-")
		if err != nil {
			return "", err
		}
		b.shaders = dir
	}
	path := filepath.Join(b.shaders, string(v)+".glsl")
	if strings.ContainsRune(path, filepath.ListSeparator) {
		return "", errors.New("the temporary directory contains a path list separator")
	}
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	text, err := shader(v)
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, []byte(text), 0600)
}
