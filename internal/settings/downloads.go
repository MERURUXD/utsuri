package settings

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"utsuri/internal/domain"
)

// Keep the variable-length, per-subject choices out of Settings. No release
// titles, search terms or torrent links need to survive a restart.
func (s *Store) versionsPath() string {
	return filepath.Join(filepath.Dir(s.path), "download-versions.json")
}

func (s *Store) readVersions(ctx context.Context) (map[int]domain.DownloadVersion, error) {
	if err := ctx.Err(); err != nil {
		return nil, domain.E(domain.CodeCanceled, "download versions", err)
	}
	versions := make(map[int]domain.DownloadVersion)
	data, err := os.ReadFile(s.versionsPath())
	if errors.Is(err, os.ErrNotExist) {
		return versions, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &versions)
	}
	if err != nil || versions == nil {
		return nil, domain.E(domain.CodeOpenFailed, "read download versions", err)
	}
	return versions, nil
}

func (s *Store) DownloadVersion(ctx context.Context, subject int) (domain.DownloadVersion, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	versions, err := s.readVersions(ctx)
	return versions[subject], err
}

// SaveDownloadVersion forgets a previous choice when v is empty.
func (s *Store) SaveDownloadVersion(ctx context.Context, subject int, v domain.DownloadVersion) error {
	if subject <= 0 || (v.Group == "" && v != (domain.DownloadVersion{})) {
		return domain.E(domain.CodeInvalidArgument, "download version", nil)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	versions, err := s.readVersions(ctx)
	if err != nil || versions[subject] == v {
		return err
	}
	if v.Group == "" {
		delete(versions, subject)
	} else {
		versions[subject] = v
	}
	if err = writeAtomic(s.versionsPath(), versions); err != nil {
		return domain.E(domain.CodeInternal, "save download version", err)
	}
	return nil
}
