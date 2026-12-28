package download

import (
	"bytes"
	"context"
	"io"
	"os"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

type segment struct {
	name       string
	id         fileID
	partial    bool
	start, end int64
}

type disk struct {
	mu     sync.RWMutex
	root   *os.Root
	files  []segment
	pieces []atomic.Int32
	errors chan error
}

func (r *record) storage(i *metainfo.Info) (*disk, error) {
	root, err := r.openFolder(true)
	if err != nil {
		return nil, err
	}
	d := &disk{root: root, pieces: make([]atomic.Int32, i.NumPieces()), errors: make(chan error, 1)}
	var need int64
	k := 0
	for f := range i.UpvertedFilesIter() {
		s, n, err := r.prepare(root, r.Files[k], f.Length)
		if err != nil {
			root.Close()
			return nil, err
		}
		s.start = f.TorrentOffset
		s.end = s.start + f.Length
		d.files = append(d.files, s)
		need += n
		// Short pieces cannot pass the initial hash. Recheck all other data
		// from disk, including files that were complete on the previous run.
		if n > 0 {
			for p := int((s.end - n) / i.PieceLength); p < f.EndPieceIndex(i.PieceLength); p++ {
				d.pieces[p].Store(-1)
			}
		}
		k++
	}
	free, err := freeSpace(r.Folder)
	if err != nil || uint64(need) > free {
		root.Close()
		if err == nil {
			err = io.ErrShortWrite
		}
		return nil, err
	}
	return d, nil
}

func (d *disk) OpenTorrent(context.Context, *metainfo.Info, metainfo.Hash) (storage.TorrentImpl, error) {
	if d.root == nil {
		return storage.TorrentImpl{}, os.ErrInvalid
	}
	return storage.TorrentImpl{
		Piece: func(p metainfo.Piece) storage.PieceImpl { return piece{d, p} },
		Close: func() error {
			d.mu.Lock()
			defer d.mu.Unlock()
			return d.root.Close()
		},
	}, nil
}

func (d *disk) fail(err error) {
	select {
	case d.errors <- diskError(err):
	default:
	}
}

type piece struct {
	*disk
	metainfo.Piece
}

func (p piece) Completion() storage.Completion {
	n := p.pieces[p.Index()].Load()
	return storage.Completion{Ok: n != 0, Complete: n == 1}
}

func (p piece) MarkComplete() error {
	p.pieces[p.Index()].Store(1)
	return nil
}

func (p piece) MarkNotComplete() error {
	p.pieces[p.Index()].Store(-1)
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, s := range p.spans() {
		if s.partial {
			return nil
		}
	}
	p.fail(conflict())
	return nil
}

func (p piece) spans() []segment {
	start := p.Offset()
	end := start + p.Length()
	files := p.files
	a := sort.Search(len(files), func(k int) bool { return files[k].end > start })
	b := sort.Search(len(files), func(k int) bool { return files[k].start >= end })
	return files[a:b]
}

func (p piece) ReadAt(b []byte, off int64) (int, error) { return p.transfer(b, off, false) }

func (p piece) WriteAt(b []byte, off int64) (int, error) { return p.transfer(b, off, true) }

func (p piece) transfer(b []byte, off int64, write bool) (int, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	off += p.Offset()
	total := 0
	for _, s := range p.spans() {
		if s.end <= off || s.start == s.end {
			continue
		}
		n, err := s.transfer(p.root, b[:min(int64(len(b)), s.end-off)], off-s.start, write)
		total += n
		if err != nil {
			p.fail(err)
			return total, err
		}
		b = b[n:]
		off += int64(n)
		if len(b) == 0 {
			return total, nil
		}
	}
	return total, io.EOF
}

// Open only the file needed by this chunk. A season can have more files
// than the process descriptor limit.
func (s segment) transfer(root *os.Root, b []byte, off int64, write bool) (int, error) {
	mode := os.O_RDONLY
	if write && s.partial {
		mode = os.O_RDWR
	}
	f, err := root.OpenFile(s.name, mode, 0)
	if err != nil {
		return 0, err
	}
	id, err := identity(f)
	if err != nil {
		f.Close()
		return 0, err
	}
	if !id.same(s.id) {
		f.Close()
		return 0, conflict()
	}
	if write && s.partial {
		n, err := f.WriteAt(b, off)
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
		return n, err
	}
	defer f.Close()
	if !write {
		return f.ReadAt(b, off)
	}
	// A piece can straddle a read-only file and a missing file.
	existing := make([]byte, len(b))
	if _, err = f.ReadAt(existing, off); err != nil {
		return 0, err
	}
	if !bytes.Equal(existing, b) {
		return 0, conflict()
	}
	return len(b), nil
}
