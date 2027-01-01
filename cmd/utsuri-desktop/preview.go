package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
)

// Set at link time by release.sh. A dev install must never migrate a
// stable library, even if a later dev update fails to start.
var releaseChannel string

func channelData(data, channel string) (string, error) {
	if data != "" || (channel != "dev" && channel != "preview") {
		return data, nil
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(config, "utsuri-"+channel), nil
}

// The throwaway key cannot authenticate public releases, so both sides
// of a rehearsal stay local. Dev uses its packaged GitHub feed.
func preparePreview() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// Utsuri.app/Contents/MacOS/Utsuri, beside the signed update files.
	mygo.Updater.SetSource(previewFeed(filepath.Join(filepath.Dir(exe), "../../..")))
	return nil
}

type previewFeed string

func (f previewFeed) Manifest(context.Context, bool) (io.ReadCloser, error) {
	return os.Open(filepath.Join(string(f), "update-darwin-arm64.json"))
}

func (f previewFeed) Open(_ context.Context, url string) (io.ReadCloser, error) {
	name := filepath.Base(url)
	if !strings.HasPrefix(name, "utsuri-") || !strings.HasSuffix(name, "-darwin-arm64.tar.gz") {
		return nil, os.ErrInvalid
	}
	return os.Open(filepath.Join(string(f), name))
}
