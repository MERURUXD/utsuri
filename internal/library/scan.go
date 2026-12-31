// Package library reconciles a media folder with its catalog.
package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/parser"
	"utsuri/internal/probe"
)

// Known is the previous scan state needed to avoid opening an unchanged file.
type Known struct {
	Source domain.MediaSource
	Hash   string
	Probed bool
	Match  domain.MatchState
}

type File struct {
	Source      domain.MediaSource
	Hash, Cover string
	Parsed      parser.Result
	Info        domain.MediaInfo
	Unchanged   bool
}

// Store serializes scans of a root until the release returned by BeginScan.
// Each SaveFiles call is atomic. Only FinishScan may mark sources unavailable.
type Store interface {
	BeginScan(ctx context.Context, id domain.RootID) (domain.LibraryRoot, map[string]Known, func(), error)
	SaveFiles(ctx context.Context, id domain.RootID, files []File) error
	FinishScan(ctx context.Context, id domain.RootID, online bool, missing []domain.MediaSource) error
}

type Options struct{ Workers int }

// Scanner parses whole folders before probing files concurrently. A nil Prober disables probing.
type Scanner struct {
	Store   Store
	Parse   func(names, dirs []string) []parser.Result
	Prober  probe.Prober
	Options Options
}

type Progress struct {
	Discovered, Processed int
	Path                  string
}

type Problem struct {
	Path  string
	Err   error
	Probe bool // file was read but its media information could not be probed
}

type Report struct {
	Progress
	Offline  bool
	Problems []Problem
}

type job struct {
	path          string
	old           Known
	file          File
	err, probeErr error
}

// Scan reports progress synchronously. A canceled scan retains committed batches.
func (s *Scanner) Scan(ctx context.Context, id domain.RootID, progress func(Progress)) (Report, error) {
	var r Report
	if s.Store == nil || s.Parse == nil {
		return r, domain.E(domain.CodeInvalidArgument, "scan configuration", nil)
	}
	root, known, release, err := s.Store.BeginScan(ctx, id)
	if err != nil {
		return r, err
	}
	defer release()
	emit := func(path string) {
		r.Path = path
		if progress != nil {
			progress(r.Progress)
		}
	}
	problem := func(path string, err error) { r.Problems = append(r.Problems, Problem{Path: path, Err: err}) }
	var jobs []job
	covers := map[string]string{}
	season := regexp.MustCompile(`(?i)^(s(eason)?[ ._-]*[0-9]+|第[0-9一二三四五六七八九十]+季)(\b|$|[ ._-])`)
	videos := regexp.MustCompile(`(?i)\.(mkv|mp4|m4v|avi|mov|webm|ts|m2ts|flv|wmv|rmvb|ogm)$`)
	cover := regexp.MustCompile(`(?i)^(poster|cover|folder)\.(jpg|jpeg|png|webp)$`)
	// Nothing is known about files below a path that could not be read.
	var unreadable []string
	block := func(path string) {
		if rel, err := filepath.Rel(root.Path, path); err == nil {
			unreadable = append(unreadable, filepath.ToSlash(rel))
		}
	}
	var missing []domain.MediaSource
	err = filepath.WalkDir(root.Path, func(path string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			if path == root.Path {
				return walkErr
			}
			problem(path, domain.E(domain.CodeUnavailable, "walk", walkErr))
			block(path)
			return nil
		}
		if path == root.Path {
			if !d.IsDir() {
				return errors.New("root is not a directory")
			}
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		dir := filepath.Dir(path)
		if cover.MatchString(name) && dir != root.Path {
			if covers[dir] == "" || strings.HasPrefix(strings.ToLower(name), "poster.") {
				covers[dir] = path
			}
			return nil
		}
		if !videos.MatchString(name) {
			return nil
		}
		rel, err := filepath.Rel(root.Path, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		st, err := d.Info()
		if err != nil {
			problem(path, domain.E(domain.CodeUnavailable, "stat", err))
			block(path)
			return nil
		}
		if st.Size() == 0 {
			return nil
		}
		if _, err = os.Lstat(path + ".aria2"); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			problem(path, domain.E(domain.CodeUnavailable, "sidecar", err))
			block(path)
			return nil
		}
		old := known[rel]
		delete(known, rel)
		src := domain.MediaSource{RootID: id, RelPath: rel, Size: st.Size(), ModTime: st.ModTime()}
		jobs = append(jobs, job{path: path, old: old, file: File{Source: src}})
		r.Discovered++
		emit(path)
		return nil
	})
	if ctx.Err() != nil {
		return r, canceled(ctx)
	}
	if err != nil || len(unreadable) == 0 && len(jobs) == 0 && len(known) > 0 {
		if err != nil {
			problem(root.Path, domain.E(domain.CodeUnavailable, "scan root", err))
		}
		r.Offline = true
		return r, s.Store.FinishScan(ctx, id, false, nil)
	}
	if err := s.parseFolders(ctx, jobs); err != nil {
		return r, err
	}
	probes := scanProbe{backend: s.Prober}
	workers := s.Options.Workers
	if workers <= 0 {
		workers = min(4, runtime.NumCPU())
	}
	// Until new content is recorded, its path must not play as the old asset.
	replaced := func(j job) {
		if j.old.Source.Available && !j.file.Unchanged {
			missing = append(missing, j.old.Source)
		}
	}
	// Process in walk order so worker timing cannot decide the original name or match.
	for len(jobs) > 0 {
		batch := jobs[:min(len(jobs), 64)]
		jobs = jobs[len(batch):]
		queue := make(chan *job, len(batch))
		for i := range batch {
			j := &batch[i]
			dir := filepath.Dir(j.path)
			j.file.Cover = covers[dir]
			if j.file.Cover == "" && dir != root.Path && season.MatchString(filepath.Base(dir)) {
				j.file.Cover = covers[filepath.Dir(dir)]
			}
			queue <- j
		}
		close(queue)
		var done sync.WaitGroup
		for range min(workers, len(batch)) {
			done.Go(func() {
				for j := range queue {
					if ctx.Err() != nil {
						return
					}
					inspect(ctx, j, &probes)
				}
			})
		}
		done.Wait()
		if ctx.Err() != nil {
			return r, canceled(ctx)
		}
		var files []File
		for _, j := range batch {
			if j.err != nil {
				problem(j.path, domain.E(domain.CodeUnavailable, "inspect file", j.err))
				replaced(j)
			} else {
				files = append(files, j.file)
			}
			if j.probeErr != nil {
				r.Problems = append(r.Problems, Problem{Path: j.path, Err: j.probeErr, Probe: true})
			}
		}
		if len(files) > 0 {
			if err = s.Store.SaveFiles(ctx, id, files); err != nil {
				if ctx.Err() != nil {
					return r, canceled(ctx)
				}
				// Isolate a bad row without discarding the rest of the batch.
				for _, j := range batch {
					if j.err != nil {
						continue
					}
					f := j.file
					if err = s.Store.SaveFiles(ctx, id, []File{f}); err != nil {
						if ctx.Err() != nil {
							return r, canceled(ctx)
						}
						problem(j.path, err)
						replaced(j)
					}
				}
			}
		}
		for _, j := range batch {
			r.Processed++
			emit(j.path)
			if ctx.Err() != nil {
				return r, canceled(ctx)
			}
		}
	}
	for rel, k := range known {
		hidden := slices.ContainsFunc(unreadable, func(dir string) bool { return rel == dir || strings.HasPrefix(rel, dir+"/") })
		if k.Source.Available && !hidden {
			missing = append(missing, k.Source)
		}
	}
	return r, s.Store.FinishScan(ctx, id, true, missing)
}

func canceled(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return domain.E(domain.CodeTimeout, "scan", ctx.Err())
	}
	return domain.E(domain.CodeCanceled, "scan", ctx.Err())
}

func (s *Scanner) parseFolders(ctx context.Context, jobs []job) error {
	// WalkDir can visit a subtree between two files of the same directory.
	folders := make(map[string][]int)
	var order []string
	for i := range jobs {
		dir := filepath.Dir(jobs[i].file.Source.RelPath)
		if len(folders[dir]) == 0 {
			order = append(order, dir)
		}
		folders[dir] = append(folders[dir], i)
	}
	for _, dir := range order {
		if ctx.Err() != nil {
			return canceled(ctx)
		}
		indices := folders[dir]
		names := make([]string, len(indices))
		for i, k := range indices {
			names[i] = filepath.Base(jobs[k].path)
		}
		var dirs []string
		if dir != "." {
			dirs = strings.Split(filepath.ToSlash(dir), "/")
		}
		results := s.Parse(names, dirs)
		if len(results) != len(names) {
			return domain.E(domain.CodeInvalidState, "folder parse result count", nil)
		}
		for i, k := range indices {
			j := &jobs[k]
			src, old := j.file.Source, j.old.Source
			j.file.Unchanged = old.Size == src.Size && old.ModTime.Equal(src.ModTime)
			if !j.file.Unchanged || j.old.Match == domain.MatchPending {
				j.file.Parsed = results[i]
			}
		}
	}
	return nil
}

// Only the first probe checks availability alone. Once it returns, workers
// can probe in parallel without each launching a missing executable.
type scanProbe struct {
	backend     probe.Prober
	first       sync.Once
	unavailable atomic.Bool
}

func (p *scanProbe) run(ctx context.Context, j *job) {
	probeFile := func() {
		info, err := p.backend.Probe(ctx, j.path)
		if err != nil {
			if domain.CodeOf(err) == domain.CodeBackendUnavailable && p.unavailable.Swap(true) {
				return
			}
			j.probeErr = err
			return
		}
		if info.ProbedAt == nil {
			now := time.Now().UTC()
			info.ProbedAt = &now
		}
		j.file.Info = info
	}
	first := false
	p.first.Do(func() { first = true; probeFile() })
	if !first && !p.unavailable.Load() && ctx.Err() == nil {
		probeFile()
	}
}

func inspect(ctx context.Context, j *job, p *scanProbe) {
	f := &j.file
	src := f.Source
	old := j.old.Source

	if f.Unchanged {
		f.Hash = j.old.Hash
		f.Source.ID = old.ID
		f.Source.AssetID = old.AssetID
		if j.old.Probed || p.backend == nil || p.unavailable.Load() {
			return
		}
	} else {
		f.Hash, j.err = Fingerprint(ctx, j.path, src.Size)
		if j.err != nil {
			return
		}
	}
	if p.backend != nil {
		p.run(ctx, j)
	}
	st, err := os.Lstat(j.path)
	if err != nil {
		j.err = err
	} else if !st.Mode().IsRegular() || st.Size() != src.Size || !st.ModTime().Equal(src.ModTime) {
		j.err = errors.New("file changed during scan")
	}
}

// Fingerprint identifies content by hashing samples of it, without reading the
// whole file. Callers pass the size they saw.
func Fingerprint(ctx context.Context, path string, size int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	const block = 64 << 10
	h := sha256.New()
	// For short files read the union of overlapping samples only once.
	offsets := []int64{0}
	if size > 3*block {
		offsets = []int64{0, (size - block) / 2, size - block}
		size = block
	}
	buf := make([]byte, size)
	for _, offset := range offsets {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if _, err = f.ReadAt(buf, offset); err != nil {
			return "", err
		}
		h.Write(buf)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
