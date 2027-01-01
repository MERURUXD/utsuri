// Package download runs BitTorrent downloads.
package download

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"golang.org/x/time/rate"
	"utsuri/internal/domain"
)

// Store keeps opaque restart records in insertion order. Updating a record preserves its position.
type Store interface {
	LoadDownloads(context.Context) ([][]byte, error)
	SaveDownload(context.Context, string, []byte) error
	DeleteDownload(context.Context, string) error
}

type Options struct {
	Store    Store
	Dir      string
	Logger   *slog.Logger
	Clock    func() time.Time
	Limits   domain.DownloadLimits
	loopback func(string, string) (net.PacketConn, error)
}

type record struct {
	domain.Download
	ownership
	Torrent   []byte
	Magnet    string
	AutoTitle bool
	Retries   int
}

type task struct {
	record
	torrent          *torrent.Torrent
	disk             *disk
	retrySave        bool // RetryAt is for the failed record, not the transfer.
	started, sampled time.Time
	read, written    int64
}

type Manager struct {
	mu         sync.Mutex
	opt        Options
	tasks      []*task
	nextID     uint64
	client     *torrent.Client
	upload     *rate.Limiter
	snapshot   atomic.Pointer[[]domain.Download]
	subs       map[*subscription]bool
	wake, stop chan struct{}
	wg         sync.WaitGroup
	closed     bool
	closeErr   error
}

func New(o Options) (*Manager, error) {
	if o.Store == nil {
		return nil, invalid()
	}
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	m := &Manager{
		opt:    o,
		upload: rate.NewLimiter(uploadRate(o.Limits.Upload), 64<<10),
		subs:   make(map[*subscription]bool),
		stop:   make(chan struct{}),
		wake:   make(chan struct{}, 1),
	}
	rows, err := o.Store.LoadDownloads(context.Background())
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		t := new(task)
		if err = json.Unmarshal(row, &t.record); err != nil {
			return nil, domain.E(domain.CodeInternal, "load download", err)
		}
		switch t.State {
		case domain.DownloadPaused, domain.DownloadDone, domain.DownloadFailed:
		default:
			t.State = domain.DownloadQueued
		}
		t.Down, t.Up, t.Peers = 0, 0, 0
		m.nextID++
		t.Instance = m.nextID
		m.tasks = append(m.tasks, t)
	}
	m.restoreEpisodes()
	m.publish(false)
	m.wg.Go(m.run)
	m.signal()
	return m, nil
}

// An interrupted failure write could leave an older transfer alongside
// its replacement. Keep pauses and completions, then the newest request.
// Persist the conflict so removing the winner cannot revive the other.
func (m *Manager) restoreEpisodes() {
	pending := func(t *task) bool {
		return t.DoneAt.IsZero() && (t.State == domain.DownloadQueued || !t.RetryAt.IsZero())
	}
	owners := make(map[[2]int]*task)
	for _, t := range m.tasks {
		if t.EpisodeID <= 0 || t.FailedTransfer() {
			continue
		}
		key := [2]int{t.Subject, t.EpisodeID}
		old := owners[key]
		switch {
		case old == nil:
			owners[key] = t
		case pending(old):
			owners[key] = t
			m.fail(old, conflict())
		case pending(t):
			m.fail(t, conflict())
		}
	}
}

func (m *Manager) signal() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) run() {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	retry := time.NewTimer(0)
	defer retry.Stop()
	var poll <-chan time.Time
	for {
		select {
		case <-m.stop:
			return
		case <-m.wake:
		case <-poll:
		}
		m.mu.Lock()
		if !m.closed {
			for _, t := range m.tasks {
				if t.torrent != nil {
					if err := m.update(t); err != nil {
						m.fail(t, err)
					}
				}
			}
			m.schedule()
			poll = nil
			if m.client != nil {
				poll = tick.C
			} else {
				// A lone timeout closes the client, so there may be no more ticks.
				var next time.Time
				for _, t := range m.tasks {
					if t.State == domain.DownloadFailed && !t.RetryAt.IsZero() && (next.IsZero() || t.RetryAt.Before(next)) {
						next = t.RetryAt
					}
				}
				if !next.IsZero() {
					retry.Reset(next.Sub(m.opt.Clock()))
					poll = retry.C
				}
			}
			m.publish(false)
		}
		m.mu.Unlock()
	}
}

func (m *Manager) find(hash string) int {
	return slices.IndexFunc(m.tasks, func(t *task) bool { return t.Hash == hash })
}

func (m *Manager) save(ctx context.Context, t *task) error {
	data, err := json.Marshal(t.record)
	if err != nil {
		return domain.E(domain.CodeInternal, "save download", err)
	}
	if err = m.opt.Store.SaveDownload(ctx, t.Hash, data); err == nil {
		t.retrySave = false
	}
	return err
}

func (m *Manager) publish(notify bool) {
	list := make([]domain.Download, len(m.tasks))
	for k, t := range m.tasks {
		list[len(list)-1-k] = t.Download
	}
	m.snapshot.Store(&list)
	if notify {
		for s := range m.subs {
			s.notify()
		}
	}
}

// No engine or database lock on the UI thread.
func (m *Manager) List() []domain.Download {
	list := slices.Clone(*m.snapshot.Load())
	for k := range list {
		list[k].Files = slices.Clone(list[k].Files)
	}
	return list
}

func (t *task) metadata(i *metainfo.Info) error {
	names, size, err := layout(i)
	if err != nil {
		return err
	}
	// A magnet may not reveal a batch until the metadata arrives. Check
	// before opening storage, including after a restart or a retry.
	if !t.acceptsFiles(names) {
		return invalid()
	}
	if t.AutoTitle {
		t.Title = i.BestName()
	}
	t.Files, t.Size = names, size
	return nil
}

// A follow and the picker can fetch different versions of the same
// episode before either task is visible. Check under the manager lock,
// including when reviving an older failed task.
func (m *Manager) hasOtherVersion(t *task) bool {
	if t.EpisodeID <= 0 {
		return false
	}
	return slices.ContainsFunc(m.tasks, func(old *task) bool {
		return old != t && old.Subject == t.Subject && old.EpisodeID == t.EpisodeID && !old.FailedTransfer()
	})
}

func (m *Manager) Add(ctx context.Context, r domain.DownloadRequest) (domain.Download, error) {
	var zero domain.Download
	if !filepath.IsAbs(r.Folder) || !utf8.ValidString(r.Folder) || strings.ContainsRune(r.Folder, 0) {
		return zero, invalid()
	}
	s, err := parse(r.Torrent, r.Magnet)
	if err != nil {
		return zero, err
	}
	if r.ExpectedHash != "" && s.InfoHash.HexString() != r.ExpectedHash {
		return zero, invalid()
	}
	t := new(task)
	t.Download = domain.Download{
		Hash: s.InfoHash.HexString(), Title: r.Title,
		Subject: r.Subject, EpisodeID: r.EpisodeID, Target: r.Target, Series: r.Series, Folder: filepath.Clean(r.Folder),
		State: domain.DownloadQueued, AddedAt: m.opt.Clock(),
	}
	t.Owned = make(map[string]fileID)
	t.Dirs = make(map[string]fileID)
	t.AutoTitle = r.Title == ""
	if t.AutoTitle {
		t.Title = s.DisplayName
	}
	if len(r.Torrent) > 0 {
		var info metainfo.Info
		if bencode.Unmarshal(s.InfoBytes, &info) != nil || t.metadata(&info) != nil {
			return zero, invalid()
		}
		t.Torrent = bytes.Clone(r.Torrent)
	} else {
		t.Magnet = r.Magnet
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return zero, closed()
	}
	if m.hasOtherVersion(t) {
		return zero, conflict()
	}
	k := m.find(t.Hash)
	if k >= 0 {
		old := m.tasks[k]
		if old.State != domain.DownloadFailed || t.EpisodeID > 0 && !old.FailedTransfer() {
			return zero, conflict()
		}
		// Replace the record in one write. Never discard partial files or
		// forget their identities if the store rejects the retry.
		if old.Folder == t.Folder {
			t.ownership, t.Done = old.ownership, old.Done
			if len(t.Torrent) == 0 && len(old.Torrent) != 0 {
				if !t.acceptsFiles(old.Files) {
					return zero, invalid()
				}
				t.Torrent, t.Magnet = old.Torrent, ""
				t.Files, t.Size = old.Files, old.Size
			}
		} else if len(old.Owned) != 0 || len(old.Dirs) != 0 || old.CreatedFolder {
			return zero, conflict()
		}
		t.AddedAt = old.AddedAt
	}
	if err = m.save(ctx, t); err != nil {
		return zero, err
	}
	m.nextID++
	t.Instance = m.nextID
	if k >= 0 {
		m.tasks[k] = t
	} else {
		m.tasks = append(m.tasks, t)
	}
	m.publish(true)
	m.signal()
	out := t.Download
	out.Files = slices.Clone(out.Files)
	return out, nil
}

func closed() error { return domain.E(domain.CodeClosed, "downloads", nil) }

func (m *Manager) change(ctx context.Context, hash string, apply func(*task) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return closed()
	}
	k := m.find(hash)
	if k < 0 {
		return domain.E(domain.CodeNotFound, "download", nil)
	}
	t := m.tasks[k]
	prev := t.record
	if err := apply(t); err != nil {
		return err
	}
	m.signal()
	if err := m.save(ctx, t); err != nil {
		t.record = prev
		if t.torrent == nil && active(t.State) {
			t.State = domain.DownloadQueued
		}
		return err
	}
	m.publish(prev.State != t.State)
	return nil
}

func active(s domain.DownloadState) bool {
	return s == domain.DownloadChecking || s == domain.DownloadFetching || s == domain.DownloadRunning
}

func (m *Manager) Pause(ctx context.Context, hash string) error {
	return m.change(ctx, hash, func(t *task) error {
		if t.State == domain.DownloadFailed && m.hasOtherVersion(t) {
			return conflict()
		}
		if t.State != domain.DownloadDone {
			t.drop()
			t.State, t.Code = domain.DownloadPaused, ""
			t.RetryAt, t.Retries = time.Time{}, 0
		}
		return nil
	})
}

func (m *Manager) Resume(ctx context.Context, hash string) error {
	return m.change(ctx, hash, func(t *task) error {
		if t.State == domain.DownloadPaused || t.State == domain.DownloadFailed {
			if m.hasOtherVersion(t) {
				return conflict()
			}
			t.State, t.Code = domain.DownloadQueued, ""
			t.RetryAt, t.Retries = time.Time{}, 0
		}
		return nil
	})
}

func (m *Manager) MarkImported(ctx context.Context, dl domain.Download) error {
	return m.change(ctx, dl.Hash, func(t *task) error {
		if t.Instance != dl.Instance || t.State != domain.DownloadDone {
			return domain.E(domain.CodeInvalidState, "import download", nil)
		}
		t.Imported = true
		return nil
	})
}

func (m *Manager) Remove(ctx context.Context, hash string, files bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return closed()
	}
	k := m.find(hash)
	if k < 0 {
		return domain.E(domain.CodeNotFound, "download", nil)
	}
	return m.remove(ctx, k, files)
}

func (m *Manager) remove(ctx context.Context, k int, files bool) error {
	t := m.tasks[k]
	if err := m.opt.Store.DeleteDownload(ctx, t.Hash); err != nil {
		return err
	}
	t.drop()
	m.tasks = slices.Delete(m.tasks, k, k+1)
	m.publish(true)
	m.signal()
	return diskError(t.cleanup(files))
}

func (m *Manager) SetLimits(l domain.DownloadLimits) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	m.opt.Limits = l
	m.upload.SetLimit(uploadRate(l.Upload))
	m.schedule()
	m.publish(false)
	m.signal()
}

func (t *task) drop() {
	if t.torrent != nil {
		if t.disk != nil && t.State != domain.DownloadDone {
			t.Done = t.torrent.BytesCompleted()
		}
		t.torrent.Drop()
		t.torrent = nil
		t.disk = nil
	}
	t.Down, t.Up, t.Peers = 0, 0, 0
}

func (m *Manager) closeClient() {
	if m.client != nil {
		if err := errors.Join(m.client.Close()...); err != nil {
			m.opt.Logger.Warn("close torrent client", "err", err)
		}
		m.client = nil
	}
}

func (m *Manager) Close() error {
	m.mu.Lock()
	if !m.closed {
		m.closed = true
		close(m.stop)
		for s := range m.subs {
			close(s.stop)
			delete(m.subs, s)
		}
		for _, t := range m.tasks {
			if t.retrySave {
				m.closeErr = errors.Join(m.closeErr, m.saveFailure(t))
				continue
			}
			if t.torrent == nil {
				continue
			}
			t.drop()
			m.closeErr = errors.Join(m.closeErr, m.save(context.Background(), t))
		}
		m.closeClient()
		m.publish(false)
	}
	m.mu.Unlock()
	m.wg.Wait()
	return m.closeErr
}
