package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
)

// Set at link time only by release.sh preview. The throwaway key cannot
// authenticate public releases, so both sides of a rehearsal stay local.
var preview string

func preparePreview(data *string) error {
	if *data == "" {
		config, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		*data = filepath.Join(config, "utsuri-preview")
	}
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
