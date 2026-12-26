package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"utsuri/internal/domain"
)

func invoke(t *testing.T, db string, want int, args ...string) string {
	t.Helper()
	var out, stderr bytes.Buffer
	code := run(args, strings.NewReader(""), &out, &stderr, func(k string) string { return map[string]string{"UTSURI_DB": db, "LANG": "zh_CN.UTF-8"}[k] })
	if code != want {
		t.Fatalf("%v: exit %d, want %d: %s %s", args, code, want, out.String(), stderr.String())
	}
	return out.String()
}
func readJSON[T any](t *testing.T, db string, args ...string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(invoke(t, db, 0, append(args, "--json")...)), &v); err != nil {
		t.Fatal(err)
	}
	return v
}
func TestCommands(t *testing.T) {
	db := filepath.Join(t.TempDir(), "nested", "library.db")
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "??? .mkv"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	invoke(t, db, 0, "scan", root)
	pending := readJSON[[]domain.AssetView](t, db, "library", "pending")
	if len(pending) != 1 || pending[0].Asset.ID != 1 {
		t.Fatal(pending)
	}
	invoke(t, db, 0, "library", "--series", "旅途", "assign", "1", "--season=1", "--episode", "1.5")
	invoke(t, db, 0, "library", "favorite", "1", "on")
	invoke(t, db, 0, "library", "rename", "1", "作品")
	v := readJSON[[]domain.SeriesCard](t, db, "--filter", "favorite", "library", "list", "--sort=year")
	if len(v) != 1 || v[0].Series.Title != "作品" || v[0].Next == nil || *v[0].Next.Number != 1.5 {
		t.Fatal(v)
	}
	if got := invoke(t, db, 0, "library", "search", "旅途"); !strings.Contains(got, "标题") || !strings.Contains(got, "作品") {
		t.Fatal(got)
	}
	invoke(t, db, 0, "watched", "1")
	invoke(t, db, 0, "unwatched", "1")
	invoke(t, db, 0, "roots", "remove", "1")
	invoke(t, db, 1, "library", "show", "999")
	invoke(t, db, 2, "library", "list", "--sort", "unknown")
	invoke(t, db, 2, "play", "--null", "--speed", "0", "file")
	invoke(t, db, 2, "play", "file", "--episode", "1", "--null")
	invoke(t, db, 2, "scan", "--bad")
	invoke(t, db, 1, "continue", "--null")
	if cells("あ中a") != 5 {
		t.Fatal("display width")
	}
}

func TestMissingProbeAndLocale(t *testing.T) {
	db := filepath.Join(t.TempDir(), "test.db")
	root := t.TempDir()
	for _, name := range []string{"Show - 01.mkv", "Show - 02.mkv"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", t.TempDir())
	var out, stderr bytes.Buffer
	code := run([]string{"--lang", "en", "scan", root, "--db", db}, nil, &out, &stderr, func(string) string { return "zh_CN" })
	if code != 0 || strings.Count(stderr.String(), "ffprobe") != 1 || !strings.Contains(out.String(), "2/2") {
		t.Fatal(code, out.String(), stderr.String())
	}
	if v := readJSON[[]domain.SeriesCard](t, db, "library", "list"); len(v) != 1 || v[0].Episodes != 2 {
		t.Fatal(v)
	}
}

func TestExplicitStart(t *testing.T) {
	env := func(string) string { return "" }
	for _, tc := range []struct {
		args     []string
		ok, over bool
	}{
		{[]string{"play", "a.mkv"}, true, false},
		{[]string{"play", "a.mkv", "--from", "0s"}, true, true},
		{[]string{"play", "a.mkv", "--from=5s"}, true, false},
		{[]string{"play", "a.mkv", "--from=0s", "--start-over"}, false, false},
	} {
		var c cli
		if ok := c.parse(tc.args, env); ok != tc.ok || ok && c.req.StartOver != tc.over {
			t.Error(tc.args, ok, c.req.StartOver)
		}
	}
}
