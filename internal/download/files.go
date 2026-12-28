package download

import (
	"cmp"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"utsuri/internal/domain"
)

type fileID struct {
	Index uint64
	Birth int64
}

// same tells whether two looks found one file. A volume gets another device
// number each time it is mounted, and exFAT moves a file to another index once
// it has content, so the time of birth decides where the system keeps it.
func (a fileID) same(b fileID) bool {
	if a.Birth != 0 && b.Birth != 0 {
		return a.Birth == b.Birth
	}
	return a == b
}

type ownership struct {
	FolderID      fileID
	CreatedFolder bool
	Owned         map[string]fileID
	Dirs          map[string]fileID
}

func conflict() error { return domain.E(domain.CodeConflict, "download path", nil) }

func diskError(err error) error {
	if err == nil || domain.CodeOf(err) != domain.CodeInternal {
		return err
	}
	if errors.Is(err, os.ErrExist) {
		return conflict()
	}
	return domain.E(domain.CodeUnavailable, "download storage", err)
}

func inspect(root *os.Root, name string, dir bool) (fileID, int64, error) {
	st, err := root.Lstat(name)
	if err != nil {
		return fileID{}, 0, err
	}
	if dir && !st.IsDir() || !dir && !st.Mode().IsRegular() {
		return fileID{}, 0, conflict()
	}
	f, err := root.Open(name)
	if err != nil {
		return fileID{}, 0, err
	}
	defer f.Close()
	id, err := identity(f)
	return id, st.Size(), err
}

func (r *record) openFolder(create bool) (*os.Root, error) {
	if create && r.FolderID == (fileID{}) {
		err := os.Mkdir(r.Folder, 0755)
		if err == nil {
			r.CreatedFolder = true
		} else if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	st, err := os.Lstat(r.Folder)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, conflict()
	}
	root, err := os.OpenRoot(r.Folder)
	if err != nil {
		return nil, err
	}
	id, _, err := inspect(root, ".", true)
	if err != nil || r.FolderID != (fileID{}) && !r.FolderID.same(id) {
		root.Close()
		if err == nil {
			err = os.ErrNotExist
		}
		return nil, err
	}
	r.FolderID = id
	return root, nil
}

func (r *record) checkFolder() error {
	// A mounted volume can disappear while the open directory is still usable.
	root, err := r.openFolder(false)
	if err != nil {
		return diskError(err)
	}
	return diskError(root.Close())
}

func (r *record) parents(root *os.Root, name string) error {
	dir := ""
	for _, c := range strings.Split(filepath.Dir(name), string(filepath.Separator)) {
		if c == "." {
			break
		}
		dir = filepath.Join(dir, c)
		err := root.Mkdir(dir, 0755)
		if err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		id, _, e := inspect(root, dir, true)
		if e != nil {
			return e
		}
		if err == nil {
			r.Dirs[dir] = id
		}
	}
	return nil
}

func (r *record) prepare(root *os.Root, name string, length int64) (segment, int64, error) {
	var s segment
	id, size, err := inspect(root, name, false)
	if err == nil {
		if size != length {
			return s, 0, conflict()
		}
		return segment{name: name, id: id}, 0, nil
	}
	if !errors.Is(err, os.ErrNotExist) || r.State == domain.DownloadDone {
		return s, 0, err
	}
	if err = r.parents(root, name); err != nil {
		return s, 0, err
	}
	part := name + ".part"
	id, size, err = inspect(root, part, false)
	if errors.Is(err, os.ErrNotExist) {
		f, e := root.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0644)
		if e != nil {
			return s, 0, e
		}
		id, err = identity(f)
		f.Close()
		if err == nil {
			r.Owned[name] = id
		}
	} else if err == nil {
		if !id.same(r.Owned[name]) || size > length {
			return s, 0, conflict()
		}
		f, e := root.OpenFile(part, os.O_RDWR, 0)
		if e != nil {
			return s, 0, e
		}
		f.Close()
	}
	return segment{name: part, id: id, partial: true}, length - size, err
}

// Link publishes without the replacement semantics of Rename.
func (d *disk) finish() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	for k := range d.files {
		s := &d.files[k]
		id, n, err := inspect(d.root, s.name, false)
		if err != nil {
			return err
		}
		if !id.same(s.id) || n != s.end-s.start {
			return conflict()
		}
		if !s.partial {
			continue
		}
		final := strings.TrimSuffix(s.name, ".part")
		if err = d.root.Link(s.name, final); err == nil {
			err = d.root.Remove(s.name)
		} else if !errors.Is(err, os.ErrExist) {
			// exFAT and many network drives have no links.
			if _, e := d.root.Lstat(final); !errors.Is(e, os.ErrNotExist) {
				return cmp.Or(e, conflict())
			}
			err = d.root.Rename(s.name, final)
		}
		if err != nil {
			return err
		}
		s.name, s.partial = final, false
	}
	return nil
}

func removeOwned(root *os.Root, name string, id fileID, dir bool) error {
	got, _, err := inspect(root, name, dir)
	if errors.Is(err, os.ErrNotExist) || domain.CodeOf(err) == domain.CodeConflict {
		return nil
	}
	if err != nil || !got.same(id) {
		return err
	}
	if dir {
		f, err := root.Open(name)
		if err != nil {
			return err
		}
		_, err = f.Readdirnames(1)
		f.Close()
		if !errors.Is(err, io.EOF) {
			return err
		}
	}
	return root.Remove(name)
}

func (r *record) cleanup(files bool) error {
	if r.FolderID == (fileID{}) {
		return nil
	}
	root, err := r.openFolder(false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for name, id := range r.Owned {
		errs = append(errs, removeOwned(root, name+".part", id, false))
		if files {
			errs = append(errs, removeOwned(root, name, id, false))
		}
	}
	var dirs []string
	for dir := range r.Dirs {
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	for _, dir := range slices.Backward(dirs) {
		errs = append(errs, removeOwned(root, dir, r.Dirs[dir], true))
	}
	root.Close()
	if r.CreatedFolder {
		parent, e := os.OpenRoot(filepath.Dir(r.Folder))
		if e == nil {
			errs = append(errs, removeOwned(parent, filepath.Base(r.Folder), r.FolderID, true))
			parent.Close()
		}
	}
	return errors.Join(errs...)
}
