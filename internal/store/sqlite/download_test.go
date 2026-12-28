package sqlite

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestDownloadOrderSurvivesUpdates(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library.db")
	s := openDB(t, path)
	check(t, s.SaveDownload(ctx, "a", []byte("queued")))
	check(t, s.SaveDownload(ctx, "b", []byte("paused")))
	data := []byte{0, 255, 0}
	check(t, s.SaveDownload(ctx, "a", data))
	check(t, s.Close())
	s = openDB(t, path)
	rows, err := s.LoadDownloads(ctx)
	check(t, err)
	if len(rows) != 2 || !bytes.Equal(rows[0], data) || string(rows[1]) != "paused" {
		t.Fatal(rows)
	}
	check(t, s.DeleteDownload(ctx, "a"))
	rows, err = s.LoadDownloads(ctx)
	check(t, err)
	if len(rows) != 1 || string(rows[0]) != "paused" {
		t.Fatal(rows)
	}
}
