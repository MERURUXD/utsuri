package download

import (
	"bytes"
	"context"
	"time"

	"github.com/anacrolix/torrent"
	"utsuri/internal/domain"
)

func (m *Manager) transition(t *task, state domain.DownloadState) error {
	t.State = state
	if err := m.save(context.Background(), t); err != nil {
		return err
	}
	m.publish(true)
	return nil
}

func (m *Manager) fail(t *task, err error) {
	t.drop()
	t.Code = domain.CodeOf(err)
	// Only retry discovery and client startup. A missing volume, a path
	// conflict or bad input needs attention and must stay stopped.
	t.RetryAt = time.Time{}
	if (t.Code == domain.CodeTimeout || t.Code == domain.CodeBackendUnavailable) && t.Retries < 3 {
		t.RetryAt = m.opt.Clock().Add(time.Minute << t.Retries)
		t.Retries++
	}
	m.saveFailure(t)
}

func (m *Manager) saveFailure(t *task) error {
	if t.retrySave {
		t.RetryAt = time.Time{}
	}
	err := m.transition(t, domain.DownloadFailed)
	if err != nil {
		m.opt.Logger.Warn("save failed download", "err", err)
		// Until the terminal failure is durable, both List and Add must
		// still see this episode as taken. Never persist this deadline.
		if t.EpisodeID > 0 && t.FailedTransfer() {
			t.retrySave = true
			t.RetryAt = m.opt.Clock().Add(time.Minute)
		}
		m.publish(true)
	}
	return err
}

func (m *Manager) schedule() {
	now := m.opt.Clock()
	slots := max(1, m.opt.Limits.Active)
	// Stop displaced tasks first. Resuming an older task must not briefly
	// exceed the limit or collide with a writer about to be paused.
	for _, t := range m.tasks {
		switch {
		case t.State == domain.DownloadDone:
			if !m.opt.Limits.Seed {
				t.drop()
			}
		case t.State == domain.DownloadQueued || active(t.State):
			if slots > 0 {
				slots--
				continue
			}
			if t.torrent != nil {
				t.drop()
				if err := m.transition(t, domain.DownloadQueued); err != nil {
					m.fail(t, err)
				}
			}
		}
	}
	// Background retries may use spare slots but never displace a live transfer.
	for _, t := range m.tasks {
		if t.State != domain.DownloadFailed || t.RetryAt.IsZero() || now.Before(t.RetryAt) {
			continue
		}
		if t.retrySave {
			m.saveFailure(t)
		} else if slots > 0 {
			t.State, t.Code, t.RetryAt = domain.DownloadQueued, "", time.Time{}
			slots--
		}
	}
	slots = max(1, m.opt.Limits.Active)
	live := false
	for _, t := range m.tasks {
		switch t.State {
		case domain.DownloadPaused, domain.DownloadFailed:
			continue
		case domain.DownloadDone:
			if !m.opt.Limits.Seed {
				continue
			}
		default:
			if slots == 0 {
				continue
			}
		}
		if t.torrent == nil {
			if err := m.start(t); err != nil {
				m.fail(t, err)
				continue
			}
		}
		live = true
		if t.State != domain.DownloadDone {
			slots--
		}
	}
	if !live {
		m.closeClient()
	}
}

func (m *Manager) start(t *task) error {
	spec, err := parse(t.Torrent, t.Magnet)
	if err != nil || spec.InfoHash.HexString() != t.Hash {
		return invalid()
	}
	if m.opt.loopback != nil {
		spec.Trackers = nil
	}
	if m.client == nil {
		m.client, err = torrent.NewClient(m.config())
		if err != nil {
			m.opt.Logger.Warn("torrent startup", "err", err)
			return domain.E(domain.CodeBackendUnavailable, "open torrent client", err)
		}
	}
	tr, fresh, err := m.client.AddTorrentSpec(spec)
	if err != nil {
		return domain.E(domain.CodeInvalidArgument, "add torrent", err)
	}
	if !fresh {
		return conflict()
	}
	t.torrent = tr
	t.started = m.opt.Clock()
	t.sampled = t.started
	t.read, t.written = 0, 0
	if len(t.Torrent) == 0 {
		return m.transition(t, domain.DownloadFetching)
	}
	return m.check(t)
}

func (m *Manager) check(t *task) error {
	tr := t.torrent
	i := tr.Info()
	if i == nil {
		return invalid()
	}
	if err := t.metadata(i); err != nil {
		return err
	}
	if len(t.Torrent) == 0 {
		mi := tr.Metainfo()
		var b bytes.Buffer
		if mi.Write(&b) != nil || b.Len() > 8<<20 {
			return invalid()
		}
		t.Torrent = b.Bytes()
		t.Magnet = ""
	}
	if t.State != domain.DownloadDone {
		if err := m.transition(t, domain.DownloadChecking); err != nil {
			return err
		}
	}
	d, err := t.storage(i)
	if err != nil {
		return diskError(err)
	}
	// Persist ownership before allowing the first chunk to be written.
	if err = m.save(context.Background(), t); err != nil {
		d.root.Close()
		return err
	}
	if err = tr.OpenStorage(context.Background(), d); err != nil {
		d.root.Close()
		return diskError(err)
	}
	t.disk = d
	if t.State != domain.DownloadDone {
		m.wg.Go(func() {
			select {
			case <-tr.Complete().On():
				m.signal()
			case <-tr.Closed():
			}
		})
	}
	return nil
}

func (m *Manager) update(t *task) error {
	tr := t.torrent
	now := m.opt.Clock()
	if t.State == domain.DownloadFetching {
		select {
		case <-tr.GotInfo():
			return m.check(t)
		default:
			if now.Sub(t.started) >= 3*time.Minute {
				return domain.E(domain.CodeTimeout, "fetch torrent info", nil)
			}
		}
	}
	stats := tr.Stats()
	t.Peers = stats.ActivePeers
	if elapsed := now.Sub(t.sampled).Seconds(); elapsed >= 1 {
		read, written := stats.BytesReadData.Int64(), stats.BytesWrittenData.Int64()
		t.Down = (2*t.Down + int64(float64(read-t.read)/elapsed)) / 3
		t.Up = (2*t.Up + int64(float64(written-t.written)/elapsed)) / 3
		t.read, t.written, t.sampled = read, written, now
		if t.disk != nil {
			if err := t.checkFolder(); err != nil {
				return err
			}
		}
	}
	if t.disk == nil {
		return nil
	}
	select {
	case err := <-t.disk.errors:
		return err
	default:
	}
	if t.State == domain.DownloadDone {
		return nil
	}
	t.Done = tr.BytesCompleted()
	if tr.Complete().Bool() {
		if !m.opt.Limits.Seed {
			tr.DisallowDataUpload()
		}
		if err := t.checkFolder(); err != nil {
			return err
		}
		if err := t.disk.finish(); err != nil {
			return diskError(err)
		}
		if !m.opt.Limits.Seed {
			t.drop()
		}
		t.Done = t.Size
		t.DoneAt = now
		return m.transition(t, domain.DownloadDone)
	}
	if t.State == domain.DownloadChecking && stats.PiecesQueuedForHash == 0 && stats.PiecesHashing == 0 {
		tr.DownloadAll()
		return m.transition(t, domain.DownloadRunning)
	}
	return nil
}
