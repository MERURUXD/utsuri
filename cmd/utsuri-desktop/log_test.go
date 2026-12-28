package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestOpenLogWritesBothDestinations(t *testing.T) {
	dir := t.TempDir()
	var stderr bytes.Buffer

	log, sink := openLogTo(dir, &stderr, maxLogBytes)
	log.Info("library ready", "series", 3)
	log.Warn("ffprobe missing")

	if err := sink.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := sink.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	// Late logs after Close must still reach stderr without touching the closed file.
	log.Info("after close")

	logPath := filepath.Join(dir, logDirName, logFileName)
	fileData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	fileText := string(fileData)
	stderrText := stderr.String()

	version := buildVersion()
	for name, text := range map[string]string{"stderr": stderrText, "file": fileText} {
		firstLine, _, _ := strings.Cut(text, "\n")
		for _, want := range []string{"os=" + runtime.GOOS, "arch=" + runtime.GOARCH, "version=" + version} {
			if !strings.Contains(firstLine, want) {
				t.Errorf("%s first line %q missing %q", name, firstLine, want)
			}
		}
		for _, want := range []string{`msg="library ready"`, "series=3", `msg="ffprobe missing"`} {
			if !strings.Contains(text, want) {
				t.Errorf("%s missing %q:\n%s", name, want, text)
			}
		}
	}

	if !strings.Contains(stderrText, `msg="after close"`) {
		t.Errorf("stderr missing post-close message:\n%s", stderrText)
	}
	if strings.Contains(fileText, `msg="after close"`) {
		t.Errorf("closed log file unexpectedly received post-close message:\n%s", fileText)
	}
}

func TestOpenLogStartupRotation(t *testing.T) {
	t.Run("rotates over 5 MiB and replaces existing backup", func(t *testing.T) {
		dir := t.TempDir()
		logDir := filepath.Join(dir, logDirName)
		if err := os.MkdirAll(logDir, logDirPerm); err != nil {
			t.Fatal(err)
		}
		logPath := filepath.Join(logDir, logFileName)
		backupPath := logPath + ".1"

		oversized := bytes.Repeat([]byte("a"), maxLogBytes+1)
		if err := os.WriteFile(logPath, oversized, logFilePerm); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(backupPath, []byte("stale backup\n"), logFilePerm); err != nil {
			t.Fatal(err)
		}

		var stderr bytes.Buffer
		log, sink := openLogTo(dir, &stderr, maxLogBytes)
		log.Info("fresh run")
		if err := sink.Close(); err != nil {
			t.Fatal(err)
		}

		backup, err := os.ReadFile(backupPath)
		if err != nil {
			t.Fatalf("read backup: %v", err)
		}
		if len(backup) != len(oversized) || !bytes.Equal(backup, oversized) {
			t.Fatalf("backup size=%d, want rotated oversized log (%d bytes)", len(backup), len(oversized))
		}

		current, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("read current log: %v", err)
		}
		if len(current) >= maxLogBytes {
			t.Fatalf("new log was not started afresh: size=%d", len(current))
		}
		if !strings.Contains(string(current), `msg="fresh run"`) {
			t.Errorf("current log missing new entry:\n%s", current)
		}
	})

	t.Run("appends when at or under limit", func(t *testing.T) {
		dir := t.TempDir()
		logDir := filepath.Join(dir, logDirName)
		if err := os.MkdirAll(logDir, logDirPerm); err != nil {
			t.Fatal(err)
		}
		logPath := filepath.Join(logDir, logFileName)
		backupPath := logPath + ".1"

		existing := "prior run entry\n"
		if err := os.WriteFile(logPath, []byte(existing), logFilePerm); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(backupPath, []byte("older backup\n"), logFilePerm); err != nil {
			t.Fatal(err)
		}

		var stderr bytes.Buffer
		log, sink := openLogTo(dir, &stderr, maxLogBytes)
		log.Info("next run")
		if err := sink.Close(); err != nil {
			t.Fatal(err)
		}

		current, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(current), existing) || !strings.Contains(string(current), `msg="next run"`) {
			t.Errorf("expected append to existing log, got:\n%s", current)
		}

		backup, err := os.ReadFile(backupPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(backup) != "older backup\n" {
			t.Errorf("existing backup unexpectedly replaced: %q", backup)
		}
	})
}

func TestOpenLogBoundsGrowthWithinRun(t *testing.T) {
	dir := t.TempDir()
	const limit int64 = 512
	var stderr bytes.Buffer

	log, sink := openLogTo(dir, &stderr, limit)
	payload := strings.Repeat("x", 48)
	for i := range 40 {
		log.Info("burst", "seq", i, "payload", payload)
	}
	huge := strings.Repeat("Z", int(limit*2))
	log.Warn("oversized", "blob", huge)
	log.Info("final marker")

	if err := sink.Close(); err != nil {
		t.Fatal(err)
	}

	logDir := filepath.Join(dir, logDirName)
	entries, err := os.ReadDir(logDir)
	if err != nil {
		t.Fatal(err)
	}
	var total int64
	names := map[string]bool{}
	for _, entry := range entries {
		names[entry.Name()] = true
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() > limit {
			t.Errorf("%s exceeded bound: got %d bytes, max %d", entry.Name(), info.Size(), limit)
		}
		total += info.Size()
	}
	if len(entries) != 2 || !names[logFileName] || !names[logFileName+".1"] {
		t.Fatalf("unexpected log files %v, want only %s and %s.1", names, logFileName, logFileName)
	}
	if total > 2*limit {
		t.Errorf("total log disk usage %d exceeds %d", total, 2*limit)
	}

	current, err := os.ReadFile(filepath.Join(logDir, logFileName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(current), `msg="final marker"`) {
		t.Errorf("current log missing latest message:\n%s", current)
	}

	stderrText := stderr.String()
	for i := range 40 {
		want := fmt.Sprintf("seq=%d", i)
		if !strings.Contains(stderrText, want) {
			t.Fatalf("stderr missing %q", want)
		}
	}
	if !strings.Contains(stderrText, huge) {
		t.Error("stderr did not receive full oversized message")
	}
}

func TestOpenLogPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are not enforced on Windows")
	}

	dir := t.TempDir()
	const limit int64 = 256
	var stderr bytes.Buffer

	log, sink := openLogTo(dir, &stderr, limit)
	for i := range 10 {
		log.Info("fill", "seq", i, "data", strings.Repeat("p", 40))
	}
	if err := sink.Close(); err != nil {
		t.Fatal(err)
	}

	logDir := filepath.Join(dir, logDirName)
	dirInfo, err := os.Stat(logDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := dirInfo.Mode().Perm(); got != logDirPerm {
		t.Errorf("log dir perm = %04o, want %04o", got, logDirPerm)
	}

	for _, name := range []string{logFileName, logFileName + ".1"} {
		info, err := os.Stat(filepath.Join(logDir, name))
		if err != nil {
			t.Fatalf("stat %s: %v", name, err)
		}
		if got := info.Mode().Perm(); got != logFilePerm {
			t.Errorf("%s perm = %04o, want %04o", name, got, logFilePerm)
		}
	}

	// Verify an existing overly permissive file is tightened on open.
	broadDir := t.TempDir()
	broadLogDir := filepath.Join(broadDir, logDirName)
	if err := os.MkdirAll(broadLogDir, 0o755); err != nil {
		t.Fatal(err)
	}
	broadLog := filepath.Join(broadLogDir, logFileName)
	if err := os.WriteFile(broadLog, []byte("existing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(broadLog, 0o644); err != nil {
		t.Fatal(err)
	}
	_, sink2 := openLogTo(broadDir, &stderr, maxLogBytes)
	if err := sink2.Close(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(broadLog); err != nil {
		t.Fatal(err)
	} else if got := info.Mode().Perm(); got != logFilePerm {
		t.Errorf("existing log file perm = %04o, want %04o", got, logFilePerm)
	}
	if info, err := os.Stat(broadLogDir); err != nil {
		t.Fatal(err)
	} else if got := info.Mode().Perm(); got != logDirPerm {
		t.Errorf("existing log dir perm = %04o, want %04o", got, logDirPerm)
	}
}

func TestOpenLogUnwritableFolder(t *testing.T) {
	t.Run("logs path blocked by regular file", func(t *testing.T) {
		dir := t.TempDir()
		blocker := filepath.Join(dir, logDirName)
		if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
			t.Fatal(err)
		}

		var stderr bytes.Buffer
		log, sink := openLogTo(dir, &stderr, maxLogBytes)
		log.Info("still running")
		if err := sink.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if err := sink.Close(); err != nil {
			t.Fatalf("second Close: %v", err)
		}

		out := stderr.String()
		if !strings.Contains(out, "os="+runtime.GOOS) || !strings.Contains(out, `msg="log file unavailable"`) || !strings.Contains(out, `msg="still running"`) {
			t.Errorf("expected startup, warning, and normal logs on stderr, got:\n%s", out)
		}
	})

	t.Run("read-only logs folder", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("read-only directory permissions are not enforced here")
		}
		dir := t.TempDir()
		logDir := filepath.Join(dir, logDirName)
		if err := os.MkdirAll(logDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(logDir, 0o700) })

		var stderr bytes.Buffer
		log, sink := openLogTo(dir, &stderr, maxLogBytes)
		log.Error("playback failed", "code", "unavailable")
		if err := sink.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}

		out := stderr.String()
		if !strings.Contains(out, `msg="log file unavailable"`) || !strings.Contains(out, `msg="playback failed"`) {
			t.Errorf("expected fallback to stderr, got:\n%s", out)
		}
		if _, err := os.Stat(filepath.Join(logDir, logFileName)); !os.IsNotExist(err) {
			t.Errorf("log file should not exist in read-only dir, stat err=%v", err)
		}
	})

	t.Run("write failure mid-run degrades to stderr", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("read-only directory permissions are not enforced here")
		}
		dir := t.TempDir()
		var stderr bytes.Buffer
		log, sink := openLogTo(dir, &stderr, 200)

		logDir := filepath.Join(dir, logDirName)
		if err := os.Chmod(logDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(logDir, 0o700) })

		// Trigger in-run rotation inside the now-unwritable directory.
		for i := range 6 {
			log.Info("after chmod", "seq", i, "pad", strings.Repeat("w", 40))
		}
		if err := sink.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}

		out := stderr.String()
		for i := range 6 {
			want := fmt.Sprintf("seq=%d", i)
			if !strings.Contains(out, want) {
				t.Errorf("stderr missing %q after rotation failure:\n%s", want, out)
			}
		}
	})
}

func TestOpenLogConcurrentWriters(t *testing.T) {
	dir := t.TempDir()
	const (
		limit   int64 = 2048
		workers       = 16
		perRun        = 50
	)
	var stderr bytes.Buffer

	log, sink := openLogTo(dir, &stderr, limit)

	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			for i := range perRun {
				log.Info("concurrent", "worker", w, "seq", i)
			}
		})
	}
	wg.Wait()

	// Exercise concurrent Close calls and writes during shutdown under -race.
	var shutdown sync.WaitGroup
	for range 4 {
		shutdown.Go(func() {
			_ = sink.Close()
		})
		shutdown.Go(func() {
			log.Warn("shutdown race")
		})
	}
	shutdown.Wait()

	if err := sink.Close(); err != nil {
		t.Fatalf("final Close: %v", err)
	}

	out := stderr.String()
	if got := strings.Count(out, "msg=concurrent"); got != workers*perRun {
		t.Errorf("stderr recorded %d concurrent messages, want %d", got, workers*perRun)
	}

	entries, err := os.ReadDir(filepath.Join(dir, logDirName))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 || len(entries) > 2 {
		t.Fatalf("expected 1 or 2 log files, got %d", len(entries))
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() > limit {
			t.Errorf("%s size %d exceeds limit %d", entry.Name(), info.Size(), limit)
		}
	}
}

func TestCrashesAreKept(t *testing.T) {
	if dir := os.Getenv("UTSURI_TEST_CRASH"); dir != "" {
		openLog(dir)
		panic("journey went wrong")
	}
	dir := t.TempDir()
	child := exec.Command(os.Args[0], "-test.run=^TestCrashesAreKept$")
	child.Env = append(os.Environ(), "UTSURI_TEST_CRASH="+dir)
	if err := child.Run(); err == nil {
		t.Fatal("the child did not crash")
	}
	b, err := os.ReadFile(filepath.Join(dir, logDirName, crashFileName))
	if err != nil || !strings.Contains(string(b), "journey went wrong") || !strings.Contains(string(b), "goroutine ") {
		t.Fatalf("crash file %q, %v", b, err)
	}
}
