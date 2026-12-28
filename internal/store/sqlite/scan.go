package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/parser"
)

const rootCols = "id,path,online,added_at,last_scan_at"

func readRoot(r row) (domain.LibraryRoot, error) {
	var v domain.LibraryRoot
	var added int64
	var last *int64
	err := r.Scan(&v.ID, &v.Path, &v.Online, &added, &last)
	v.AddedAt = instant(added)
	v.LastScanAt = optional(last)
	return v, err
}

func (s *Store) Roots(ctx context.Context) ([]domain.LibraryRoot, error) {
	return collect(ctx, s.db, readRoot, "SELECT "+rootCols+" FROM library_roots ORDER BY id")
}

func (s *Store) AddRoot(ctx context.Context, path string, at time.Time) (domain.LibraryRoot, error) {
	if path == "" {
		return domain.LibraryRoot{}, domain.E(domain.CodeInvalidArgument, "root", nil)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return domain.LibraryRoot{}, fail(err)
	}
	v, err := readRoot(s.db.QueryRowContext(ctx, "SELECT "+rootCols+" FROM library_roots WHERE path=?", abs))
	if !errors.Is(err, sql.ErrNoRows) {
		return v, fail(err)
	}
	st, err := os.Stat(abs)
	if err != nil {
		code := domain.CodeUnavailable
		if os.IsNotExist(err) {
			code = domain.CodeNotFound
		}
		return v, domain.E(code, "stat library root", err)
	}
	if !st.IsDir() {
		return v, domain.E(domain.CodeInvalidArgument, "library root is not a directory", nil)
	}
	roots, err := s.Roots(ctx)
	if err != nil {
		return v, err
	}
	for _, r := range roots {
		switch {
		case r.Path == abs:
		case within(abs, r.Path) && within(r.Path, abs):
			return r, nil // the same folder spelled differently
		case within(abs, r.Path) || within(r.Path, abs):
			// Two records of one file would drift apart when it is replaced.
			return v, domain.E(domain.CodeConflict, "library root overlaps "+r.Path, nil)
		}
	}
	v, err = readRoot(s.db.QueryRowContext(ctx, "INSERT INTO library_roots(path,added_at) VALUES(?,?) ON CONFLICT(path) DO UPDATE SET path=excluded.path RETURNING "+rootCols, abs, at.UnixMilli()))
	return v, fail(err)
}

// within reports whether path is dir or lies below it, seeing through symbolic
// links and case-insensitive file systems. Folders that are offline compare by name.
func within(path, dir string) bool {
	if rel, err := filepath.Rel(dir, path); err == nil && filepath.IsLocal(rel) {
		return true
	}
	target, err := os.Stat(dir)
	if err != nil {
		return false
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	for {
		if st, err := os.Stat(path); err == nil && os.SameFile(st, target) {
			return true
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false
		}
		path = parent
	}
}

func (s *Store) RemoveRoot(ctx context.Context, id domain.RootID) error {
	return change(ctx, s.db, "DELETE FROM library_roots WHERE id=?", id)
}

// A named in-memory database is shared across handles in this process only.
// Its lifetime follows the open connections, so a crash leaves no stale lock.
func acquireScan(ctx context.Context, path string) (func(), error) {
	db, err := sql.Open("sqlite", fmt.Sprintf("file:scan-%x?mode=memory&cache=shared", sha256.Sum256([]byte(path))))
	if err != nil {
		return nil, fail(err)
	}
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS active(id INTEGER PRIMARY KEY)"); err != nil {
		db.Close()
		return nil, fail(err)
	}
	result, err := db.ExecContext(ctx, "INSERT OR IGNORE INTO active VALUES(1)")
	if err != nil {
		db.Close()
		return nil, fail(err)
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		db.Close()
		return nil, domain.E(domain.CodeConflict, "scan already active", err)
	}
	return func() {
		db.ExecContext(context.WithoutCancel(ctx), "DELETE FROM active")
		db.Close()
	}, nil
}

func (s *Store) BeginScan(ctx context.Context, id domain.RootID) (domain.LibraryRoot, map[string]library.Known, func(), error) {
	root, err := readRoot(s.db.QueryRowContext(ctx, "SELECT "+rootCols+" FROM library_roots WHERE id=?", id))
	if err != nil {
		return root, nil, nil, fail(err)
	}
	release, err := acquireScan(ctx, root.Path)
	if err != nil {
		return root, nil, nil, err
	}
	known := map[string]library.Known{}
	rows, err := s.db.QueryContext(ctx, `SELECT s.id,s.asset_id,s.rel_path,s.size,s.mod_time,s.available,a.hash,a.match,json_extract(a.info_json,'$.ProbedAt') IS NOT NULL
 FROM sources s JOIN assets a ON a.id=s.asset_id WHERE s.root_id=?`, id)
	if err != nil {
		release()
		return root, nil, nil, fail(err)
	}
	defer rows.Close()
	for rows.Next() {
		var k library.Known
		var mod int64
		v := &k.Source
		v.RootID = id
		if err = rows.Scan(&v.ID, &v.AssetID, &v.RelPath, &v.Size, &mod, &v.Available, &k.Hash, &k.Match, &k.Probed); err != nil {
			release()
			return root, nil, nil, fail(err)
		}
		v.ModTime = time.Unix(0, mod).UTC()
		known[v.RelPath] = k
	}
	if err = rows.Err(); err != nil {
		release()
		return root, nil, nil, fail(err)
	}
	return root, known, release, nil
}

func (s *Store) FinishScan(ctx context.Context, id domain.RootID, online bool, missing []domain.MediaSource) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if err := change(ctx, tx, "UPDATE library_roots SET online=?,last_scan_at=? WHERE id=?", online, time.Now().UnixMilli(), id); err != nil {
			return err
		}
		if !online {
			_, err := tx.ExecContext(ctx, "UPDATE sources SET available=0 WHERE root_id=?", id)
			return err
		}
		for _, v := range missing {
			if _, err := tx.ExecContext(ctx, "UPDATE sources SET available=0 WHERE root_id=? AND id=? AND asset_id=? AND mod_time=?", id, v.ID, v.AssetID, v.ModTime.UnixNano()); err != nil {
				return err
			}
		}
		return ctx.Err()
	})
}

func (s *Store) SaveFiles(ctx context.Context, id domain.RootID, files []library.File) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		now := time.Now().UnixMilli()
		// Matching is stable within this write transaction unless we add an alias.
		matches := map[string][]candidate{}
		for _, f := range files {
			src := f.Source
			if f.Unchanged && f.Parsed.Confidence < parser.MinConfidence && f.Info.ProbedAt == nil && f.Cover == "" {
				if err := change(ctx, tx, "UPDATE sources SET available=1,last_seen=? WHERE id=? AND root_id=? AND asset_id=? AND rel_path=? AND mod_time=?", now, src.ID, id, src.AssetID, src.RelPath, src.ModTime.UnixNano()); err != nil {
					return err
				}
				continue
			}
			name := filepath.Base(src.RelPath)
			var aid domain.AssetID
			var state domain.MatchState
			err := tx.QueryRowContext(ctx, "SELECT id,match FROM assets WHERE size=? AND hash=?", src.Size, f.Hash).Scan(&aid, &state)
			fresh := errors.Is(err, sql.ErrNoRows)
			if fresh {
				release, err := json.Marshal(f.Parsed.Release)
				if err != nil {
					return err
				}
				err = tx.QueryRowContext(ctx, `INSERT INTO assets(size,hash,original_name,release_json,confidence,created_at) VALUES(?,?,?,?,?,?) RETURNING id`, src.Size, f.Hash, name, string(release), f.Parsed.Confidence, now).Scan(&aid)
				if err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
			if f.Info.ProbedAt != nil {
				data, err := json.Marshal(f.Info)
				if err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, "UPDATE assets SET info_json=? WHERE id=?", string(data), aid); err != nil {
					return err
				}
			}
			if fresh || state == domain.MatchPending {
				if err = s.match(ctx, tx, aid, f, now, matches); err != nil {
					return err
				}
			} else if f.Cover != "" {
				if _, err = tx.ExecContext(ctx, `UPDATE series SET cover_path=?,updated_at=? WHERE origin='auto' AND `+noLocalCover+` AND id IN
 (SELECT e.series_id FROM episodes e JOIN episode_assets l ON e.id=l.episode_id WHERE l.asset_id=?)`, f.Cover, now, aid); err != nil {
					return err
				}
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO sources(asset_id,root_id,rel_path,size,mod_time,last_seen) VALUES(?,?,?,?,?,?)
 ON CONFLICT(root_id,rel_path) DO UPDATE SET asset_id=excluded.asset_id,size=excluded.size,mod_time=excluded.mod_time,available=1,last_seen=excluded.last_seen`, aid, id, src.RelPath, src.Size, src.ModTime.UnixNano(), now)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

type candidate struct {
	id   domain.SeriesID
	year int
}

// Unknown years are compatible but never override an exact year. An undated file cannot disambiguate remakes.
func chooseSeries(options []candidate, year int) (domain.SeriesID, bool) {
	var id domain.SeriesID
	best, count := 0, 0
	for _, c := range options {
		rank := 1
		if year != 0 && c.year != 0 {
			if c.year != year {
				continue
			}
			rank = 2
		}
		if rank > best {
			best, count = rank, 0
		}
		if rank == best {
			id = c.id
			count++
		}
	}
	return id, count > 1
}

func (s *Store) match(ctx context.Context, tx *sql.Tx, aid domain.AssetID, f library.File, now int64, matches map[string][]candidate) error {
	p := f.Parsed
	title := strings.TrimSpace(p.Title)
	key := s.key(title)
	if title == "" || key == "" || !(p.Confidence >= parser.MinConfidence) {
		return nil
	}
	if p.Kind == "" {
		p.Kind = domain.EpisodeRegular
	}
	// The year beside a later season dates that season, not the series.
	if p.Season != nil && *p.Season > 1 {
		p.Year = 0
	}
	kind := domain.SeriesTV
	if p.Kind == domain.EpisodeMovie {
		kind = domain.SeriesMovie
		if len(p.Episodes) == 0 {
			p.Episodes = []float64{1}
		}
	}
	if len(p.Episodes) == 0 && p.Kind != domain.EpisodeSpecial {
		return nil
	}
	options, found := matches[key]
	var err error
	if !found {
		options, err = collect(ctx, tx, func(r row) (candidate, error) {
			var c candidate
			err := r.Scan(&c.id, &c.year)
			return c, err
		}, `SELECT id,year FROM series WHERE match_key=? UNION
 SELECT s.id,s.year FROM series_aliases a JOIN series s ON s.id=a.series_id WHERE a.match_key=?`, key, key)
		if err != nil {
			return err
		}
		matches[key] = options
	}
	sid, ambiguous := chooseSeries(options, p.Year)
	if ambiguous {
		return nil
	}
	if sid == 0 {
		err = tx.QueryRowContext(ctx, `INSERT INTO series(title,match_key,kind,year,cover_path,created_at,updated_at) VALUES(?,?,?,?,?,?,?) RETURNING id`, title, key, kind, p.Year, f.Cover, now, now).Scan(&sid)
		if err != nil {
			return err
		}
		matches[key] = append(options, candidate{sid, p.Year})
	}
	if p.Year != 0 && p.Kind == domain.EpisodeRegular {
		// An undated series takes the first year it meets. Otherwise it would
		// absorb the original and its remake alike.
		r, err := tx.ExecContext(ctx, "UPDATE series SET year=? WHERE id=? AND origin='auto' AND year=0", p.Year, sid)
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n > 0 {
			delete(matches, key)
		}
	}
	if f.Cover != "" {
		if _, err = tx.ExecContext(ctx, "UPDATE series SET cover_path=?,updated_at=? WHERE id=? AND origin='auto' AND "+noLocalCover, f.Cover, now, sid); err != nil {
			return err
		}
	}
	for _, alt := range p.AltTitles {
		delete(matches, s.key(alt))
		if err = s.alias(ctx, tx, sid, alt); err != nil {
			return err
		}
	}
	for i := 0; i < max(1, len(p.Episodes)); i++ {
		e := domain.Episode{SeriesID: sid, Kind: p.Kind, Origin: domain.OriginAuto}
		if len(p.Episodes) > 0 {
			e.Number = &p.Episodes[i]
		} else {
			name := filepath.Base(f.Source.RelPath)
			e.Title = strings.TrimSpace(regexp.MustCompile(`\[[^]]*\]|【[^】]*】`).ReplaceAllString(strings.TrimSuffix(name, filepath.Ext(name)), ""))
		}
		if i < len(p.Absolute) {
			e.Absolute = &p.Absolute[i]
		}
		eid, err := ensure(ctx, tx, e, p.Season)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO episode_assets(episode_id,asset_id,ordinal) VALUES(?,?,?)", eid, aid, i); err != nil {
			return err
		}
	}
	return change(ctx, tx, "UPDATE assets SET match='auto',confidence=? WHERE id=?", p.Confidence, aid)
}
