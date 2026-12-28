package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"

	"utsuri/internal/artwork"
	"utsuri/internal/domain"
	"utsuri/internal/numbering"
)

type artworkState struct {
	gate    chan struct{}
	mu      sync.Mutex
	flights map[string]*pictureFlight
	swept   time.Time
	records map[int]domain.ArtworkRecord // of subjects that are not in the library
}

type pictureFlight struct {
	done chan struct{}
	err  error
}

func newArtworkState() artworkState {
	return artworkState{gate: make(chan struct{}, 1), flights: map[string]*pictureFlight{}, records: map[int]domain.ArtworkRecord{}}
}

func (a *App) ArtworkAvailable() bool { return a.d.Artwork != nil && a.d.ArtworkDir != "" }

func artLinks(m domain.Metadata) []int {
	var ids []int
	if m.Subject.ID > 0 {
		ids = append(ids, m.Subject.ID)
	}
	for _, l := range m.More {
		if l.Subject.ID > 0 {
			ids = append(ids, l.Subject.ID)
		}
	}
	return ids
}

// A subject without a series is only looked at, so what is known of its
// pictures lasts as long as the app runs. The files themselves stay cached.
func (a *App) artRecord(ctx context.Context, m domain.Metadata) (domain.ArtworkRecord, error) {
	if m.SeriesID > 0 {
		return a.LoadArtwork(ctx, m.SeriesID)
	}
	a.art.mu.Lock()
	defer a.art.mu.Unlock()
	r := a.art.records[m.Subject.ID]
	r.Logos = slices.Clone(r.Logos)
	return r, nil
}

func (a *App) saveArtRecord(ctx context.Context, r domain.ArtworkRecord, m domain.Metadata) (bool, error) {
	if m.SeriesID > 0 {
		return a.SaveArtwork(ctx, m.SeriesID, r, m)
	}
	r.Logos = slices.Clone(r.Logos)
	a.art.mu.Lock()
	defer a.art.mu.Unlock()
	a.art.records[m.Subject.ID] = r
	return true, nil
}

const day = 24 * time.Hour

func (a *App) pictureFile(path, suffix string) string {
	url := artwork.PictureURL(path)
	if url == "" || a.d.ArtworkDir == "" {
		return ""
	}
	return filepath.Join(a.d.ArtworkDir, "pictures", fmt.Sprintf("%x", sha256.Sum256([]byte(url+suffix))))
}

func (a *App) cached(file string, age time.Duration) bool {
	if file == "" {
		return false
	}
	st, err := os.Lstat(file)
	return err == nil && st.Mode().IsRegular() && st.Size() > 0 && a.d.Clock().Sub(st.ModTime()) < age
}

func (a *App) sweepPictures() {
	if a.d.ArtworkDir == "" {
		return
	}
	now := a.d.Clock()
	a.art.mu.Lock()
	defer a.art.mu.Unlock()
	if !a.art.swept.IsZero() && now.Sub(a.art.swept) < day {
		return
	}
	a.art.swept = now
	dir := filepath.Join(a.d.ArtworkDir, "pictures")
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return
	}
	list, _ := os.ReadDir(dir)
	for _, f := range list {
		if len(f.Name()) != 64 {
			continue
		}
		if _, err := hex.DecodeString(f.Name()); err != nil {
			continue
		}
		if info, err := f.Info(); err == nil && info.Mode().IsRegular() && now.Sub(info.ModTime()) >= 170*day {
			os.Remove(filepath.Join(dir, f.Name()))
		}
	}
}

func (a *App) files(path string, still bool) domain.Still {
	if still {
		return domain.Still{File: a.pictureFile(path, "#still"), Veiled: a.pictureFile(path, "#veiled")}
	}
	return domain.Still{File: a.pictureFile(path, "")}
}

func (a *App) fetchPicture(ctx context.Context, path string, still bool) (bool, error) {
	files := a.files(path, still)
	s := &a.art
	s.mu.Lock()
	if a.cached(files.File, 150*day) && (!still || a.cached(files.Veiled, 150*day)) {
		s.mu.Unlock()
		return false, nil
	}
	if f := s.flights[files.File]; f != nil {
		s.mu.Unlock()
		select {
		case <-f.done:
			return f.err == nil, f.err
		case <-ctx.Done():
			return false, domain.E(domain.CodeCanceled, "picture", ctx.Err())
		}
	}
	f := &pictureFlight{done: make(chan struct{})}
	s.flights[files.File] = f
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.flights, files.File)
		close(f.done)
		s.mu.Unlock()
	}()
	data, blur, err := a.d.Artwork.Picture(ctx, path, still)
	if err != nil {
		f.err = err
		return false, err
	}
	now := a.d.Clock()
	save := func(name string, data []byte) error {
		if err := writeCover(name, data); err != nil {
			return err
		}
		return os.Chtimes(name, now, now)
	}
	if err = save(files.File, data); err == nil && still {
		err = save(files.Veiled, blur)
	}
	if err != nil {
		f.err = domain.E(domain.CodeInternal, "save picture", err)
	}
	return f.err == nil, f.err
}

func stillPaths(m domain.Metadata, eps []domain.EpisodeView, r domain.ArtworkRecord, only domain.EpisodeID) map[domain.EpisodeID]string {
	parts := map[int]domain.SeasonSubject{}
	for _, part := range numbering.Ordered(m, eps) {
		parts[part.Subject.ID] = part
	}
	out := map[domain.EpisodeID]string{}
	paths := map[int]map[int]string{}
	for id, p := range numbering.New(m, eps).Episodes(eps) {
		if p.Doubt || id == 0 || only != 0 && only != id {
			continue
		}
		if _, ok := paths[p.Subject]; !ok {
			part := parts[p.Subject]
			paths[p.Subject] = artwork.Match(r, part.Subject, part.Episodes)
		}
		if path := paths[p.Subject][p.Episode.ID]; path != "" {
			out[id] = path
		}
	}
	return out
}

// listedPaths is stillPaths for the episodes that Bangumi lists.
func listedPaths(m domain.Metadata, eps []domain.EpisodeView, r domain.ArtworkRecord) map[int]string {
	out := map[int]string{}
	for _, part := range numbering.Ordered(m, eps) {
		for id, path := range artwork.Match(r, part.Subject, part.Episodes) {
			if id > 0 && path != "" {
				out[id] = path
			}
		}
	}
	return out
}

// Artwork returns only local files, including while offline.
func (a *App) Artwork(ctx context.Context, id domain.SeriesID) (domain.Artwork, error) {
	m, err := a.Metadata(ctx, id)
	if err != nil {
		return domain.Artwork{}, err
	}
	return a.artworkOf(ctx, m)
}

// SubjectArtwork is Artwork for a subject that is not in the library.
func (a *App) SubjectArtwork(ctx context.Context, m domain.Metadata) (domain.Artwork, error) {
	return a.artworkOf(ctx, foreign(m))
}

func foreign(m domain.Metadata) domain.Metadata {
	m.SeriesID, m.More = 0, nil
	return m
}

func (a *App) artworkOf(ctx context.Context, m domain.Metadata) (domain.Artwork, error) {
	var out domain.Artwork
	if a.d.ArtworkDir == "" {
		return out, nil
	}
	a.sweepPictures()
	ids := artLinks(m)
	if len(ids) == 0 {
		return out, nil
	}
	r, err := a.artRecord(ctx, m)
	if err != nil || len(r.Links) == 0 || r.Links[0] != ids[0] {
		return out, err
	}
	if file := a.pictureFile(r.Backdrop, ""); a.cached(file, 170*day) {
		out.Backdrop = file
	}
	for _, path := range r.Logos {
		if file := a.pictureFile(path, ""); a.cached(file, 170*day) {
			out.Logos = append(out.Logos, file)
		}
	}
	if len(r.Seasons) == 0 {
		return out, nil
	}
	var eps []domain.EpisodeView
	if m.SeriesID > 0 {
		if eps, err = a.Episodes(ctx, m.SeriesID); err != nil {
			return out, err
		}
	}
	out.Stills, out.Listed = map[domain.EpisodeID]domain.Still{}, map[int]domain.Still{}
	for ep, path := range stillPaths(m, eps, r, 0) {
		if files, ok := a.cachedStill(path); ok {
			out.Stills[ep] = files
		}
	}
	for ep, path := range listedPaths(m, eps, r) {
		if files, ok := a.cachedStill(path); ok {
			out.Listed[ep] = files
		}
	}
	return out, nil
}

func (a *App) cachedStill(path string) (domain.Still, bool) {
	files := a.files(path, true)
	return files, a.cached(files.File, 170*day) && a.cached(files.Veiled, 170*day)
}

// retryAge is how long a series waits after a lookup that failed.
const retryAge = 10 * time.Minute

// PrepareArtwork gets the table of IDs that every series needs, so that
// leaving a page does not break off its download.
func (a *App) PrepareArtwork(ctx context.Context) error {
	if !a.ArtworkAvailable() {
		return nil
	}
	_, err := a.d.Artwork.Lookup(ctx, a.d.ArtworkDir, nil, a.d.Clock())
	return err
}

// FetchArtwork refreshes the series pictures independently of the selected season.
func (a *App) FetchArtwork(ctx context.Context, id domain.SeriesID) (bool, error) {
	return a.fetchArtwork(ctx, func() (domain.Metadata, error) { return a.Metadata(ctx, id) })
}

// FetchSubjectArtwork is FetchArtwork for a subject that is not in the library.
func (a *App) FetchSubjectArtwork(ctx context.Context, m domain.Metadata) (bool, error) {
	return a.fetchArtwork(ctx, func() (domain.Metadata, error) { return foreign(m), nil })
}

func (a *App) fetchArtwork(ctx context.Context, read func() (domain.Metadata, error)) (bool, error) {
	select {
	case a.art.gate <- struct{}{}:
		defer func() { <-a.art.gate }()
	case <-ctx.Done():
		return false, domain.E(domain.CodeCanceled, "artwork", ctx.Err())
	}
	m, err := read()
	ids := artLinks(m)
	if err != nil || len(ids) == 0 {
		return false, err
	}
	if !a.ArtworkAvailable() {
		return false, domain.E(domain.CodeUnsupported, "artwork", nil)
	}
	a.sweepPictures()
	old, err := a.artRecord(ctx, m)
	if err != nil {
		return false, err
	}
	now := a.d.Clock()
	age := refreshAge
	if old.Partial {
		age = day
	}
	due := old.Main != m.Subject.ID || !slices.Equal(old.Links, ids) || now.Sub(old.CheckedAt) >= age
	r := old
	if due {
		r, err = a.lookupArtwork(ctx, ids, old, now)
		if ctx.Err() != nil {
			return false, domain.E(domain.CodeCanceled, "artwork", ctx.Err())
		}
		r.Main = m.Subject.ID
	} else if old.Partial {
		return false, nil
	}
	changed := false
	sameWork := old.ID == r.ID && old.Type == r.Type && len(old.Links) > 0 && old.Links[0] == ids[0]
	for i, path := range append([]string{r.Backdrop}, r.Logos...) {
		if path == "" {
			continue
		}
		fetched, e := a.fetchPicture(ctx, path, false)
		changed = changed || fetched
		err = cmp.Or(err, e)
		// Keep the last usable file until its replacement has arrived.
		if e != nil && sameWork {
			if i == 0 && old.Backdrop != "" {
				r.Backdrop = old.Backdrop
			}
			if i > 0 && i <= len(old.Logos) {
				r.Logos[i-1] = old.Logos[i-1]
			}
		}
	}
	if err != nil {
		a.d.Logger.Warn("fetch artwork", "series", m.SeriesID, "subject", m.Subject.ID, "code", domain.CodeOf(err))
		r.Partial = true
		r.CheckedAt = now.Add(retryAge - day) // so that it is due again soon
	}
	if due || err != nil {
		saved, e := a.saveArtRecord(ctx, r, m)
		if !saved || e != nil {
			return false, cmp.Or(e, err)
		}
		changed = changed || r.Backdrop != old.Backdrop || !slices.Equal(r.Logos, old.Logos) ||
			(len(r.Seasons) > 0 || len(old.Seasons) > 0) && (!reflect.DeepEqual(r.Seasons, old.Seasons) || !reflect.DeepEqual(r.Targets, old.Targets))
	}
	return changed, err
}

func (a *App) lookupArtwork(ctx context.Context, ids []int, old domain.ArtworkRecord, now time.Time) (domain.ArtworkRecord, error) {
	c := a.d.Artwork
	mapping, err := c.Lookup(ctx, a.d.ArtworkDir, ids, now)
	same := len(old.Links) > 0 && old.Links[0] == ids[0]
	r := domain.ArtworkRecord{Links: ids, CheckedAt: now, Targets: mapping, Seasons: map[string][]domain.ArtEpisode{}}
	fallback := func() (domain.ArtworkRecord, error) {
		if same {
			r = old
			r.Links = ids
			r.CheckedAt = now
		}
		r.Partial = true
		return r, err
	}
	if mapping == nil {
		return fallback()
	}
	for _, id := range ids {
		if kind, work := artwork.Work(mapping[id]); work > 0 {
			r.Subject, r.Type, r.ID = id, kind, work
			break
		}
	}
	if r.ID == 0 {
		return fallback()
	}
	backdrop, logos, e := c.Work(ctx, r.Type, r.ID)
	if e != nil {
		err = cmp.Or(err, e)
		return fallback()
	}
	r.Backdrop, r.Logos = backdrop, logos
	r.Partial = backdrop == "" && len(logos) == 0
	if same && old.Type == r.Type && old.ID == r.ID {
		if backdrop == "" && old.Backdrop != "" {
			r.Backdrop = old.Backdrop
			r.Partial = true
		}
		if len(logos) == 0 && len(old.Logos) > 0 {
			r.Logos = slices.Clone(old.Logos)
			r.Partial = true
		}
	}
	asked := map[string]bool{}
	for _, id := range ids {
		targets := mapping[id]
		if kind, _ := artwork.Work(targets); kind != "tv" {
			continue
		}
		for _, t := range targets {
			if t.Type != "tv" || t.Season == nil {
				continue
			}
			k := artwork.SeasonKey(t)
			if asked[k] {
				continue
			}
			asked[k] = true
			rows, e := c.Season(ctx, t.ID, *t.Season)
			if e != nil {
				err = cmp.Or(err, e)
				if prior, ok := old.Seasons[k]; ok {
					r.Seasons[k] = prior
				}
				if ctx.Err() != nil {
					return r, err
				}
				continue
			}
			if len(rows) == 0 {
				r.Partial = true
				if prior, ok := old.Seasons[k]; ok {
					rows = prior
				}
			}
			r.Seasons[k] = rows
		}
	}
	return r, err
}

// FetchStill gets only the requested local episode.
func (a *App) FetchStill(ctx context.Context, id domain.SeriesID, episode domain.EpisodeID) (domain.Still, error) {
	var zero domain.Still
	if episode <= 0 {
		return zero, nil
	}
	m, err := a.Metadata(ctx, id)
	ids := artLinks(m)
	if err != nil || len(ids) == 0 {
		return zero, err
	}
	if !a.ArtworkAvailable() {
		return zero, domain.E(domain.CodeUnsupported, "still", nil)
	}
	a.sweepPictures()
	r, err := a.LoadArtwork(ctx, id)
	if err != nil || len(r.Links) == 0 || r.Links[0] != ids[0] {
		return zero, err
	}
	eps, err := a.Episodes(ctx, id)
	if err != nil {
		return zero, err
	}
	return a.fetchStill(ctx, stillPaths(m, eps, r, episode)[episode])
}

// FetchListedStill gets the still of an episode that Bangumi lists for m, which
// may be of a series or of a subject that is not in the library.
func (a *App) FetchListedStill(ctx context.Context, m domain.Metadata, episode int) (domain.Still, error) {
	var zero domain.Still
	ids := artLinks(m)
	if episode <= 0 || len(ids) == 0 {
		return zero, nil
	}
	if !a.ArtworkAvailable() {
		return zero, domain.E(domain.CodeUnsupported, "still", nil)
	}
	r, err := a.artRecord(ctx, m)
	if err != nil || len(r.Links) == 0 || r.Links[0] != ids[0] {
		return zero, err
	}
	var eps []domain.EpisodeView
	if m.SeriesID > 0 {
		if eps, err = a.Episodes(ctx, m.SeriesID); err != nil {
			return zero, err
		}
	}
	return a.fetchStill(ctx, listedPaths(m, eps, r)[episode])
}

func (a *App) fetchStill(ctx context.Context, path string) (domain.Still, error) {
	var zero domain.Still
	if path == "" {
		return zero, nil
	}
	if _, err := a.fetchPicture(ctx, path, true); err != nil {
		return zero, err
	}
	return a.files(path, true), nil
}
