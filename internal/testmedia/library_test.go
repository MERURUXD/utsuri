package testmedia_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"utsuri/internal/testmedia"
)

func TestLibraryProtectsExistingMedia(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "media")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "existing.mkv")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := testmedia.NewLibrary(t.Context(), dir); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected root collision, got %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "original" {
		t.Fatalf("existing file changed: %q, %v", data, err)
	}
}

func TestCanceledLibrary(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	dir := t.TempDir()
	if _, err := testmedia.NewLibrary(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("unexpected output: %v, %v", files, err)
	}
}
