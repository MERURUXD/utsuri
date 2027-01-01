package main

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync"

	"github.com/egoist/mygo"
)

const (
	logDirName    = "logs"
	logFileName   = "utsuri.log"
	crashFileName = "crash.log"
	maxLogBytes   = 5 << 20
	logDirPerm    = 0o700
	logFilePerm   = 0o600
)

// openLog sends logs both to stderr and to <dataDir>/logs/utsuri.log.
// If the file cannot be opened, the returned logger still writes to stderr.
func openLog(dataDir string) (*slog.Logger, func() error) {
	log, sink := openLogTo(dataDir, os.Stderr, maxLogBytes)
	if err := keepCrashes(filepath.Join(dataDir, logDirName, crashFileName), maxLogBytes); err != nil {
		log.Warn("crash file unavailable", "error", err)
	}
	return log, sink.Close
}

// keepCrashes has the runtime copy fatal errors to a file: they bypass slog,
// and are lost when the app was opened from the Finder.
func keepCrashes(path string, maxBytes int64) error {
	if st, err := os.Stat(path); err == nil && st.Size() > maxBytes {
		if err := os.Rename(path, path+".1"); err != nil {
			return err
		}
	}
	f, err := openLogFile(path)
	if err != nil {
		return err
	}
	// The runtime keeps its own duplicate of the descriptor.
	return errors.Join(debug.SetCrashOutput(f, debug.CrashOptions{}), f.Close())
}

func openLogTo(dataDir string, stderr io.Writer, maxBytes int64) (*slog.Logger, *logSink) {
	sink := &logSink{
		stderr:   stderr,
		maxBytes: maxBytes,
	}
	var openErr error
	if dataDir == "" {
		openErr = errors.New("empty data directory")
	} else {
		dir := filepath.Join(dataDir, logDirName)
		sink.path = filepath.Join(dir, logFileName)
		openErr = sink.open(dir)
	}
	log := slog.New(slog.NewTextHandler(sink, nil))
	log.Info("start", "os", runtime.GOOS, "arch", runtime.GOARCH, "version", buildVersion())
	if openErr != nil {
		log.Warn("log file unavailable", "error", openErr)
	}
	return log, sink
}

func buildVersion() string {
	if v := mygo.App.Version(); v != "" {
		return v
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "(devel)"
}

// logSink fans each log record out to stderr and a size-bounded file.
// File failures degrade to stderr-only logging rather than failing the app.
type logSink struct {
	mu       sync.Mutex
	stderr   io.Writer
	path     string
	maxBytes int64
	file     *os.File
	size     int64
	closed   bool
}

func (s *logSink) open(dir string) error {
	if err := os.MkdirAll(dir, logDirPerm); err != nil {
		return err
	}
	// Strip group/other bits without granting owner write on an intentionally read-only dir.
	if st, err := os.Stat(dir); err == nil && st.Mode().Perm()&0o077 != 0 {
		_ = os.Chmod(dir, st.Mode().Perm()&logDirPerm)
	}
	if st, err := os.Stat(s.path); err == nil {
		if s.maxBytes > 0 && st.Size() > s.maxBytes {
			if err := os.Rename(s.path, s.backupPath()); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := openLogFile(s.path)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	s.file = f
	s.size = st.Size()
	return nil
}

func openLogFile(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, logFilePerm)
	if err != nil {
		return nil, err
	}
	_ = f.Chmod(logFilePerm)
	return f, nil
}

func (s *logSink) backupPath() string {
	return s.path + ".1"
}

func (s *logSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Write both targets independently so a broken stderr (e.g. Finder launch)
	// never stops file logging, and a file error never stops stderr logging.
	if s.stderr != nil {
		_, _ = s.stderr.Write(p)
	}
	if s.file != nil {
		s.writeFile(p)
	}
	return len(p), nil
}

func (s *logSink) writeFile(p []byte) {
	if s.maxBytes > 0 && s.size > 0 && s.size+int64(len(p)) > s.maxBytes {
		if err := s.rotate(); err != nil {
			return
		}
	}
	chunk := p
	if s.maxBytes > 0 && int64(len(chunk)) > s.maxBytes {
		// Copy to avoid mutating the caller's slice per the io.Writer contract.
		buf := make([]byte, s.maxBytes)
		copy(buf, chunk)
		if len(chunk) > 0 && chunk[len(chunk)-1] == '\n' && len(buf) > 0 {
			buf[len(buf)-1] = '\n'
		}
		chunk = buf
	}
	n, err := s.file.Write(chunk)
	s.size += int64(n)
	if err != nil {
		_ = s.file.Close()
		s.file = nil
	}
}

func (s *logSink) rotate() error {
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
	s.size = 0
	if err := os.Rename(s.path, s.backupPath()); err != nil {
		return err
	}
	f, err := openLogFile(s.path)
	if err != nil {
		return err
	}
	s.file = f
	return nil
}

func (s *logSink) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return nil
	}
	s.closed = true
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	return err
}
