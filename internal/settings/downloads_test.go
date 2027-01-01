package settings

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"utsuri/internal/domain"
)

func TestDownloadVersionPerSubject(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test", "settings.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	start := s.Get()
	ctx := t.Context()
	versions := map[int]domain.DownloadVersion{
		42: {Group: "青空字幕组", Resolution: "1080p", Languages: "zh-Hans,zh-Hant", Subtitles: "soft", VideoCodec: "hevc", Source: "WebRip", BitDepth: 10},
		51: {Group: "风铃字幕组", Resolution: "720p", Languages: "zh-Hans"},
	}
	var wg sync.WaitGroup
	for id, v := range versions {
		wg.Go(func() {
			if err := s.SaveDownloadVersion(ctx, id, v); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	s, err = Open(path)
	if err != nil || s.Get() != start {
		t.Fatal("changed global settings", err)
	}
	for id, want := range versions {
		if got, err := s.DownloadVersion(ctx, id); err != nil || got != want {
			t.Fatal(id, got, err)
		}
	}
	if err := s.SaveDownloadVersion(ctx, 42, domain.DownloadVersion{}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.DownloadVersion(ctx, 42); err != nil || got.Group != "" {
		t.Fatal(got, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.SaveDownloadVersion(canceled, 51, versions[42]); domain.CodeOf(err) != domain.CodeCanceled {
		t.Fatal(err)
	}
	if got, err := s.DownloadVersion(ctx, 51); err != nil || got != versions[51] {
		t.Fatal(got, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("unexpected settings write", err)
	}
	if err := os.WriteFile(s.versionsPath(), []byte("null"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDownloadVersion(ctx, 42, versions[42]); domain.CodeOf(err) != domain.CodeOpenFailed {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(s.versionsPath()); err != nil || string(got) != "null" {
		t.Fatal("overwrote unreadable preferences", err)
	}
}
