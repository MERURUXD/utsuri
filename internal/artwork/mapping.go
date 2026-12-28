package artwork

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"utsuri/internal/domain"
)

const releases = "https://github.com/open-ani/bangumi-tmdb/releases/"
const mapLimit = 32 << 20

type Mapping map[int][]domain.ArtTarget

func decode(data []byte, ids []int) (Mapping, error) {
	var file struct {
		SchemaVersion int
		Subjects      []struct {
			BangumiID int
			Targets   []domain.ArtTarget
		}
	}
	if json.Unmarshal(data, &file) != nil || file.SchemaVersion != 1 || len(file.Subjects) == 0 {
		return nil, failure(nil)
	}
	wanted := map[int]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	out := Mapping{}
	seen := map[int]bool{}
	for _, s := range file.Subjects {
		if s.BangumiID <= 0 || seen[s.BangumiID] || s.Targets == nil {
			return nil, failure(nil)
		}
		seen[s.BangumiID] = true
		for _, t := range s.Targets {
			if t.ID <= 0 || t.Type != "movie" && t.Type != "tv" || t.Season != nil && *t.Season < 0 || t.Episode < 0 || t.EpisodeEnd != 0 && (t.Episode == 0 || t.EpisodeEnd < t.Episode) {
				return nil, failure(nil)
			}
		}
		if wanted[s.BangumiID] {
			out[s.BangumiID] = s.Targets
		}
	}
	return out, nil
}

func (c *Client) download(ctx context.Context) ([]byte, error) {
	data, err := c.get(ctx, releases+"latest/download/manifest.json", 256<<10, true)
	if err != nil {
		return nil, err
	}
	var manifest struct {
		SchemaVersion int
		SourceCommit  string
		Files         map[string]struct{ SHA256 string }
	}
	if json.Unmarshal(data, &manifest) != nil || manifest.SchemaVersion != 1 || len(manifest.SourceCommit) != 40 {
		return nil, failure(nil)
	}
	sum := manifest.Files["subjects.json"].SHA256
	if _, err = hex.DecodeString(manifest.SourceCommit); err != nil || len(sum) != 64 {
		return nil, failure(nil)
	}
	data, err = c.get(ctx, releases+"download/data-"+manifest.SourceCommit+"/subjects.json", mapLimit, true)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(fmt.Sprintf("%x", sha256.Sum256(data)), sum) {
		return nil, failure(nil)
	}
	return data, nil
}

// Lookup returns stale entries alongside the refresh error.
func (c *Client) Lookup(ctx context.Context, dir string, ids []int, now time.Time) (Mapping, error) {
	select {
	case c.mapping <- struct{}{}:
		defer func() { <-c.mapping }()
	case <-ctx.Done():
		return nil, failure(ctx.Err())
	}
	path := filepath.Join(dir, "subjects.json")
	var old Mapping
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Size() <= mapLimit {
		if data, err := os.ReadFile(path); err == nil {
			old, _ = decode(data, ids)
			if old != nil && now.Sub(info.ModTime()) < 7*24*time.Hour {
				return old, nil
			}
		}
	}
	data, err := c.download(ctx)
	if err != nil {
		return old, err
	}
	fresh, err := decode(data, ids)
	if err != nil {
		return old, err
	}
	if err = saveMap(path, data, now); err != nil {
		return old, domain.E(domain.CodeInternal, "save mapping", err)
	}
	return fresh, nil
}

func saveMap(path string, data []byte, now time.Time) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".map-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Chtimes(f.Name(), now, now); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
