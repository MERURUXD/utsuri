package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/numbering"
)

func offlineMetadata() error { return domain.E(domain.CodeUnsupported, "bangumi", nil) }

func (a *App) SearchSubjects(ctx context.Context, text string) ([]domain.Subject, error) {
	if a.d.Bangumi == nil {
		return nil, offlineMetadata()
	}
	return a.d.Bangumi.Search(ctx, text, 20)
}

// Bangumi's episode list can hang while the rest of it answers.
const (
	episodesWait = 15 * time.Second
	patient      = 2 * time.Minute // where the rest is on show already
)

// SubjectInfo is what Bangumi knows of a subject without its episodes.
func (a *App) SubjectInfo(ctx context.Context, id int) (domain.Subject, error) {
	if a.d.Bangumi == nil {
		return domain.Subject{}, offlineMetadata()
	}
	if id <= 0 {
		return domain.Subject{}, domain.E(domain.CodeInvalidArgument, "subject id", nil)
	}
	sub, err := a.d.Bangumi.Subject(ctx, id)
	if err == nil {
		a.remember(ctx, id, a.d.Catalog.SaveSeenSubject(ctx, sub, a.d.Clock()))
	}
	return sub, err
}

// What could not be saved is only asked for again another time.
func (a *App) remember(ctx context.Context, subject int, err error) {
	if err != nil && ctx.Err() == nil {
		a.d.Logger.Warn("save subject", "subject", subject, "code", domain.CodeOf(err))
	}
}

// SeenSubject is what SubjectInfo, SubjectEpisodes and SubjectCover found
// before, without asking anyone. It has no subject if they never did, and no
// CheckedAt without the episodes.
func (a *App) SeenSubject(ctx context.Context, id int) (m domain.Metadata, cover string, err error) {
	m, _, err = a.d.Catalog.SeenSubject(ctx, id)
	if err == nil {
		cover = a.CachedCover(m.Subject.CoverURL)
	}
	return m, cover, err
}

// CachedCover is the file of a picture fetched before, "" when there is none.
func (a *App) CachedCover(address string) string {
	if address == "" || a.d.CoverDir == "" {
		return ""
	}
	if path := a.coverFile(domain.Subject{CoverURL: address}); isFile(path) {
		return path
	}
	return ""
}

func (a *App) coverFile(sub domain.Subject) string {
	return filepath.Join(a.d.CoverDir, fmt.Sprintf("%x", sha256.Sum256([]byte(sub.CoverURL))))
}

func isFile(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode().IsRegular() && st.Size() > 0
}

// SubjectEpisodes may take most of a minute.
func (a *App) SubjectEpisodes(ctx context.Context, id int) ([]domain.SubjectEpisode, error) {
	if a.d.Bangumi == nil {
		return nil, offlineMetadata()
	}
	ctx, cancel := context.WithTimeout(ctx, patient)
	defer cancel()
	eps, err := a.d.Bangumi.Episodes(ctx, id)
	if err == nil {
		a.remember(ctx, id, a.d.Catalog.SaveSeenEpisodes(ctx, id, eps, a.d.Clock()))
	}
	return eps, err
}

// Subject returns a zero CheckedAt when the episode list could not be had.
func (a *App) Subject(ctx context.Context, id int) (domain.Metadata, error) {
	return a.subject(ctx, id, episodesWait)
}

func (a *App) subject(ctx context.Context, id int, patience time.Duration) (domain.Metadata, error) {
	if a.d.Bangumi == nil {
		return domain.Metadata{}, offlineMetadata()
	}
	if id <= 0 {
		return domain.Metadata{}, domain.E(domain.CodeInvalidArgument, "subject id", nil)
	}
	sub, err := a.d.Bangumi.Subject(ctx, id)
	if err != nil {
		return domain.Metadata{}, err
	}
	wait, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	eps, err := a.d.Bangumi.Episodes(wait, id)
	if code := domain.CodeOf(err); err != nil && ctx.Err() == nil && (code == domain.CodeTimeout || code == domain.CodeUnavailable) {
		a.d.Logger.Warn("subject episodes", "subject", id, "code", code)
		return domain.Metadata{Subject: sub}, nil
	}
	if err != nil {
		return domain.Metadata{}, err
	}
	return domain.Metadata{Subject: sub, Episodes: eps, CheckedAt: a.d.Clock()}, nil
}

func (a *App) SubjectCover(ctx context.Context, sub domain.Subject) (string, error) {
	if a.d.Bangumi == nil {
		return "", offlineMetadata()
	}
	if sub.CoverURL == "" {
		return "", nil
	}
	if a.d.CoverDir == "" {
		return "", domain.E(domain.CodeUnsupported, "cover directory", nil)
	}
	select {
	case a.coverGate <- struct{}{}:
		defer func() { <-a.coverGate }()
	case <-ctx.Done():
		return "", domain.E(domain.CodeCanceled, "cover", ctx.Err())
	}
	path := a.coverFile(sub)
	if isFile(path) {
		return path, nil
	}
	data, err := a.d.Bangumi.Image(ctx, sub.CoverURL)
	if err != nil {
		return "", err
	}
	if err = writeCover(path, data); err != nil {
		return "", domain.E(domain.CodeInternal, "cache cover", err)
	}
	return path, nil
}

func writeCover(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".cover-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = cmp.Or(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// LinkSubject chooses the subject of the series as a whole. Where its name or
// the episodes tell that it is another season than the present one, that one
// stays linked to its own season.
func (a *App) LinkSubject(ctx context.Context, id domain.SeriesID, subject int) error {
	if a.d.Bangumi == nil {
		return offlineMetadata()
	}
	if subject <= 0 {
		return domain.E(domain.CodeInvalidArgument, "subject id", nil)
	}
	return a.chooseSubject(ctx, id, subject, 0, nil)
}

// UnlinkSubject wants nothing from Bangumi for the series, in any season.
func (a *App) UnlinkSubject(ctx context.Context, id domain.SeriesID) error {
	return a.chooseSubject(ctx, id, 0, 0, nil)
}

// LinkSeason chooses the subjects of one season, several where Bangumi splits
// it, and none for no subject at all. Other seasons keep theirs.
func (a *App) LinkSeason(ctx context.Context, id domain.SeriesID, season int, subjects ...int) error {
	if a.d.Bangumi == nil {
		return offlineMetadata()
	}
	if season < 1 {
		return domain.E(domain.CodeInvalidArgument, "season", nil)
	}
	for i, subject := range subjects {
		if subject <= 0 || slices.Contains(subjects[:i], subject) {
			return domain.E(domain.CodeInvalidArgument, "subject id", nil)
		}
	}
	known, err := a.Metadata(ctx, id)
	if err != nil {
		return err
	}
	eps, err := a.Episodes(ctx, id)
	if err != nil {
		return err
	}
	// The subject of the series as a whole is the one of its own season.
	own := numbering.LocalSeason(eps)
	if known.Subject.ID > 0 || known.Season > 0 {
		own = max(1, numbering.Season(known, eps))
	}
	lead, main := 0, season == own
	if known.Subject.ID > 0 && slices.Contains(subjects, known.Subject.ID) {
		lead, main = known.Subject.ID, true
	} else if main && len(subjects) > 0 {
		lead = subjects[0]
	}
	var links []domain.SeasonSubject
	for _, subject := range subjects {
		if subject == lead {
			continue
		}
		l, err := a.seasonSubject(ctx, known, subject, season, domain.OriginManual)
		if err != nil {
			return err
		}
		links = append(links, l)
	}
	if main {
		return a.chooseSubject(ctx, id, lead, season, links)
	}
	if len(links) == 0 {
		links = []domain.SeasonSubject{{Season: season, Origin: domain.OriginManual, CheckedAt: a.d.Clock()}}
	}
	return a.editSeasons(ctx, id, func(m *domain.Metadata) bool {
		replaceSeason(m, season, links)
		return true
	})
}

// A selected subject moves with the choice, even across seasons.
func replaceSeason(m *domain.Metadata, season int, links []domain.SeasonSubject) {
	m.More = slices.DeleteFunc(m.More, func(l domain.SeasonSubject) bool {
		return l.Season == season || l.Subject.ID > 0 && slices.ContainsFunc(links, func(k domain.SeasonSubject) bool {
			return k.Subject.ID == l.Subject.ID
		})
	})
	m.More = append(m.More, links...)
}

// A choice is made again when a sync saved something meanwhile.
const saveTries = 10

func (a *App) editSeasons(ctx context.Context, id domain.SeriesID, edit func(*domain.Metadata) bool) error {
	for range saveTries {
		old, err := a.Metadata(ctx, id)
		if err != nil {
			return err
		}
		m := old
		m.SeriesID, m.More = id, slices.Clone(old.More)
		if !edit(&m) {
			return nil
		}
		if saved, err := a.SaveSeasons(ctx, m, old); saved || err != nil {
			return err
		}
	}
	return domain.E(domain.CodeConflict, "season subjects", nil)
}

func episodesOf(m domain.Metadata, subject int) []domain.SubjectEpisode {
	if m.Subject.ID == subject {
		return m.Episodes
	}
	for _, l := range m.More {
		if l.Subject.ID == subject {
			return l.Episodes
		}
	}
	return nil
}

func (a *App) seasonSubject(ctx context.Context, known domain.Metadata, subject, season int, origin domain.Origin) (domain.SeasonSubject, error) {
	m, err := a.Subject(ctx, subject)
	if err != nil {
		return domain.SeasonSubject{}, err
	}
	if m.CheckedAt.IsZero() { // the next sync asks again
		m.Episodes = episodesOf(known, subject)
	}
	return domain.SeasonSubject{Season: season, Subject: m.Subject, Episodes: m.Episodes, Origin: origin, CheckedAt: m.CheckedAt}, nil
}

// rearrange makes room among the other seasons for the new subject of the
// series, and keeps the one it replaces if that covers another season.
func rearrange(known, m domain.Metadata, eps []domain.EpisodeView) domain.Metadata {
	if m.Subject.ID == 0 && m.Season == 0 && m.Origin == domain.OriginManual {
		m.More = nil
		return m
	}
	m.More = slices.DeleteFunc(slices.Clone(known.More), func(l domain.SeasonSubject) bool { return l.Subject.ID > 0 && l.Subject.ID == m.Subject.ID })
	if m.Subject.ID == 0 {
		return m
	}
	// Promoting a linked part changes the series card, not the other
	// links of that season. Its title need not name the season at all.
	promoted := false
	if m.Season == 0 {
		if known.Subject.ID == m.Subject.ID {
			m.Season = numbering.Season(known, eps)
		} else {
			for _, l := range known.More {
				if l.Subject.ID == m.Subject.ID {
					m.Season, promoted = l.Season, true
					break
				}
			}
			if !promoted {
				m.Season = numbering.Season(domain.Metadata{Subject: m.Subject, More: m.More}, eps)
			}
		}
	}
	old := max(1, numbering.Season(known, eps))
	moved := old != m.Season && m.Season > 0
	keep := known.Subject.ID > 0 || known.Season > 0 && known.Origin == domain.OriginManual
	if keep && known.Subject.ID != m.Subject.ID && (moved || promoted) {
		m.More = slices.DeleteFunc(m.More, func(l domain.SeasonSubject) bool { return l.Season == old && l.Subject.ID == 0 })
		m.More = append(m.More, domain.SeasonSubject{Season: old, Subject: known.Subject, Episodes: known.Episodes, Origin: known.Origin, CheckedAt: known.CheckedAt})
	}
	m.More = slices.DeleteFunc(m.More, func(l domain.SeasonSubject) bool {
		if l.Season != m.Season {
			return false
		}
		if l.Subject.ID == 0 {
			return true
		}
		return !promoted && known.Subject.ID != m.Subject.ID && (moved && m.Origin == domain.OriginManual || l.Origin != domain.OriginManual)
	})
	return m
}

func (a *App) chooseSubject(ctx context.Context, id domain.SeriesID, subject, season int, links []domain.SeasonSubject) error {
	m, cover := domain.Metadata{CheckedAt: a.d.Clock()}, ""
	if subject != 0 {
		var err error
		if m, cover, err = a.fetchSubject(ctx, id, subject, nil); err != nil {
			return err
		}
	}
	m.SeriesID, m.Season, m.Origin = id, season, domain.OriginManual
	for range saveTries {
		known, err := a.Metadata(ctx, id)
		if err != nil {
			return err
		}
		eps, err := a.Episodes(ctx, id)
		if err != nil {
			return err
		}
		next := rearrange(known, m, eps)
		if season > 0 {
			// Commit the main subject and its parts together. Readers must
			// never see a mixture of the old and new numbering.
			replaceSeason(&next, season, links)
		}
		if saved, err := a.SaveMetadata(ctx, next, cover, &known); saved || err != nil {
			return err
		}
	}
	return domain.E(domain.CodeConflict, "series subject", nil)
}

// fetchSubject falls back to what is known where Bangumi answers only in part.
func (a *App) fetchSubject(ctx context.Context, id domain.SeriesID, subject int, old *domain.Metadata) (domain.Metadata, string, error) {
	m, err := a.Subject(ctx, subject)
	if err != nil {
		return m, "", err
	}
	if m.CheckedAt.IsZero() { // the next sync asks again
		known, err := a.Metadata(ctx, id)
		if err != nil {
			return m, "", err
		}
		m.Episodes = episodesOf(known, subject)
	}
	if a.d.CoverDir == "" {
		return m, "", nil
	}
	// The pictures live on another host. Without them the rest is still
	// worth having, and SyncMetadata asks again.
	cover, err := a.SubjectCover(ctx, m.Subject)
	if err != nil {
		if ctx.Err() != nil {
			return m, "", err
		}
		a.d.Logger.Warn("subject cover", "subject", subject, "code", domain.CodeOf(err))
		if card, e := a.SeriesByID(ctx, id); e == nil && old != nil && old.Subject.ID == subject && filepath.Dir(card.Series.CoverPath) == filepath.Clean(a.d.CoverDir) {
			cover = card.Series.CoverPath
		}
	}
	return m, cover, nil
}

// linkSubject saves only while old is what is known.
func (a *App) linkSubject(ctx context.Context, id domain.SeriesID, subject int, origin domain.Origin, old domain.Metadata, eps []domain.EpisodeView) (bool, error) {
	m, cover := domain.Metadata{CheckedAt: a.d.Clock()}, ""
	if subject != 0 {
		var err error
		if m, cover, err = a.fetchSubject(ctx, id, subject, &old); err != nil {
			return false, err
		}
	}
	m.SeriesID, m.Origin = id, origin
	saved, err := a.SaveMetadata(ctx, rearrange(old, m, eps), cover, &old)
	return saved && (!reflect.DeepEqual(old.Subject, m.Subject) || !reflect.DeepEqual(old.Episodes, m.Episodes)), err
}

func (a *App) RefreshMetadata(ctx context.Context, id domain.SeriesID) error {
	if a.d.Bangumi == nil {
		return offlineMetadata()
	}
	card, err := a.SeriesByID(ctx, id)
	if err != nil {
		return err
	}
	old, err := a.Metadata(ctx, id)
	if err != nil {
		return err
	}
	_, err = a.refreshMetadata(ctx, card.Series, old, true)
	return err
}

const (
	refreshAge = 14 * 24 * time.Hour
	searchAge  = 7 * 24 * time.Hour // when nothing was found
)

// A subject the user refused is never due.
func subjectDue(subject domain.Subject, origin domain.Origin, checked, now time.Time) bool {
	if subject.ID == 0 {
		return origin != domain.OriginManual && now.Sub(checked) > searchAge
	}
	return now.Sub(checked) > refreshAge || subject.Votes > 0 && subject.Counts == [10]int{} && now.Sub(checked) >= 24*time.Hour
}

func refused(m domain.Metadata) bool {
	return m.Subject.ID == 0 && m.Season == 0 && m.Origin == domain.OriginManual
}

// earlier says that the series began before the season its subject covers, and
// that nobody has looked for the subject of that season yet.
func earlier(m domain.Metadata, eps []domain.EpisodeView) bool {
	first := numbering.LocalSeason(eps)
	return m.Subject.ID != 0 && m.Origin != domain.OriginManual && first < numbering.Season(m, eps) &&
		!slices.ContainsFunc(m.More, func(l domain.SeasonSubject) bool { return l.Season == first })
}

func (a *App) mainDue(s domain.Series, m domain.Metadata, eps []domain.EpisodeView) bool {
	now := a.d.Clock().Truncate(time.Millisecond)
	return m.SeriesID == 0 || subjectDue(m.Subject, m.Origin, m.CheckedAt, now) || earlier(m, eps) ||
		m.Subject.ID != 0 && m.Subject.CoverURL != "" && s.CoverPath == "" && now.Sub(m.CheckedAt) > 24*time.Hour
}

func (a *App) seasonsDue(m domain.Metadata, eps []domain.EpisodeView) bool {
	now := a.d.Clock().Truncate(time.Millisecond)
	return !refused(m) && (numbering.Missing(m, eps) > 0 || len(numbering.MissingParts(m, eps)) > 0) ||
		slices.ContainsFunc(m.More, func(l domain.SeasonSubject) bool { return subjectDue(l.Subject, l.Origin, l.CheckedAt, now) })
}

// refreshMetadata asks again about everything that is due, or with all about
// everything there is, and looks for the subjects of seasons without one.
func (a *App) refreshMetadata(ctx context.Context, s domain.Series, old domain.Metadata, all bool) (bool, error) {
	eps, err := a.Episodes(ctx, s.ID)
	if err != nil {
		return false, err
	}
	changed := false
	if all || a.mainDue(s, old, eps) {
		if changed, err = a.refreshMain(ctx, s, old, eps); err != nil {
			return changed, err
		}
		// The names may be others now.
		card, err := a.SeriesByID(ctx, s.ID)
		if err != nil {
			return changed, err
		}
		s = card.Series
		if old, err = a.Metadata(ctx, s.ID); err != nil {
			return changed, err
		}
	}
	if len(old.More) == 0 && !a.seasonsDue(old, eps) {
		return changed, nil
	}
	more, err := a.refreshSeasons(ctx, s, old, eps, all)
	return changed || more, err
}

func (a *App) refreshMain(ctx context.Context, s domain.Series, old domain.Metadata, eps []domain.EpisodeView) (bool, error) {
	id := old.Subject.ID
	if old.Origin == domain.OriginManual {
		if id == 0 {
			return false, nil
		}
		return a.linkSubject(ctx, s.ID, id, old.Origin, old, eps)
	}
	first := numbering.LocalSeason(eps)
	present := max(1, numbering.Season(old, eps))
	// A search that misses once must not take back what was right.
	right := id != 0 && matchSeason(s, present, present, []domain.Subject{old.Subject}) == id
	if right && !earlier(old, eps) {
		return a.linkSubject(ctx, s.ID, id, domain.OriginAuto, old, eps)
	}
	if slices.ContainsFunc(old.More, func(l domain.SeasonSubject) bool {
		return l.Season == first && (l.Subject.ID > 0 || l.Origin == domain.OriginManual)
	}) {
		return a.linkSubject(ctx, s.ID, 0, domain.OriginAuto, old, eps) // that season is settled
	}
	candidates, err := a.SearchSubjects(ctx, s.Title)
	if err != nil {
		return false, err
	}
	base := first
	if right {
		base = present
	}
	found := matchSeason(s, first, base, unlinked(old, candidates, right))
	if found == 0 && right {
		found = id
	}
	return a.linkSubject(ctx, s.ID, found, domain.OriginAuto, old, eps)
}

// unlinked leaves out what the series has for its other seasons.
func unlinked(m domain.Metadata, list []domain.Subject, main bool) []domain.Subject {
	return slices.DeleteFunc(slices.Clone(list), func(sub domain.Subject) bool {
		return main && sub.ID == m.Subject.ID || slices.ContainsFunc(m.More, func(l domain.SeasonSubject) bool { return l.Subject.ID == sub.ID })
	})
}

func (a *App) refreshSeasons(ctx context.Context, s domain.Series, old domain.Metadata, eps []domain.EpisodeView, all bool) (bool, error) {
	now := a.d.Clock().Truncate(time.Millisecond)
	m := old
	m.SeriesID, m.More = s.ID, nil
	base := 1 // the season that the year of the series is about
	if m.Subject.ID != 0 {
		base = max(1, numbering.Season(old, eps))
	}
	dirty := false
	var failure error
	for _, l := range old.More {
		manual := l.Origin == domain.OriginManual
		due := all && !(manual && l.Subject.ID == 0) || subjectDue(l.Subject, l.Origin, l.CheckedAt, now)
		if !due || failure != nil {
			m.More = append(m.More, l)
			continue
		}
		dirty = true
		if l.Subject.ID == 0 || !manual && matchSeason(s, l.Season, base, []domain.Subject{l.Subject}) != l.Subject.ID && !laterPart(old, eps, l) {
			continue // looked for again below
		}
		fresh, err := a.seasonSubject(ctx, old, l.Subject.ID, l.Season, l.Origin)
		if err != nil {
			failure, fresh = err, l
		}
		m.More = append(m.More, fresh)
	}
	var candidates []domain.Subject
	searched := false
	tried := map[int]bool{}
	for failure == nil && !refused(m) {
		// Before the next season, or the files of a later part would pass for it.
		parts := slices.DeleteFunc(numbering.MissingParts(m, eps), func(n int) bool { return tried[n] })
		if len(parts) > 0 {
			season := parts[0]
			tried[season] = true
			linked := subjectsOf(m, eps, season)
			if len(linked) == 0 {
				continue
			}
			options, err := a.SearchSubjects(ctx, linked[0].Title)
			if err != nil {
				failure = err
				break
			}
			l := domain.SeasonSubject{Season: season, Origin: domain.OriginAuto, CheckedAt: a.d.Clock()}
			if id := matchPart(linked, unlinked(m, options, true)); id != 0 {
				if l, failure = a.seasonSubject(ctx, old, id, season, domain.OriginAuto); failure != nil {
					break
				}
				tried[season] = false // there may be a third
			} else if !slices.ContainsFunc(eps, func(v domain.EpisodeView) bool { return numbering.SeasonOf(v) == season }) {
				continue // the files may as well be of the next season
			}
			m.More = append(m.More, l)
			dirty = true
			continue
		}
		season := numbering.Missing(m, eps)
		if season == 0 {
			break
		}
		if !searched {
			if candidates, failure = a.SearchSubjects(ctx, numbering.TrimSeason(s.Title)); failure != nil {
				break
			}
			searched = true
		}
		l := domain.SeasonSubject{Season: season, Origin: domain.OriginAuto, CheckedAt: a.d.Clock()}
		if id := matchSeason(s, season, base, unlinked(m, candidates, true)); id != 0 {
			if l, failure = a.seasonSubject(ctx, old, id, season, domain.OriginAuto); failure != nil {
				break
			}
		}
		m.More = append(m.More, l)
		dirty = true
	}
	if !dirty {
		return false, failure
	}
	if failure != nil {
		// What was dropped to be looked for again has not been.
		for _, l := range old.More {
			if !slices.ContainsFunc(m.More, func(k domain.SeasonSubject) bool { return k.Season == l.Season }) {
				m.More = append(m.More, l)
			}
		}
	}
	saved, err := a.SaveSeasons(ctx, m, old)
	return saved && !reflect.DeepEqual(learned(old), learned(m)), cmp.Or(failure, err)
}

// subjectsOf lists the parts of a season in order.
func subjectsOf(m domain.Metadata, eps []domain.EpisodeView, season int) []domain.Subject {
	var out []domain.Subject
	for _, l := range numbering.Ordered(m, eps) {
		if l.Season == season && l.Subject.ID > 0 {
			out = append(out, l.Subject)
		}
	}
	return out
}

// matchPart finds the one subject that must follow the given parts of a season:
// it has the same name but for the part, and that is the next one.
func matchPart(linked, options []domain.Subject) int {
	names := map[string]bool{}
	for i, sub := range linked {
		for _, name := range append([]string{sub.Title, sub.Original}, sub.Aliases...) {
			key, n := numbering.SplitPart(name)
			if n != 0 && n != i+1 {
				return 0 // a part is missing, or the names disagree
			}
			if key != "" {
				names[key] = true
			}
		}
	}
	if len(names) == 0 {
		return 0
	}
	last, found := linked[len(linked)-1], 0
	for _, sub := range options {
		if sub.ID <= 0 || sub.ID == found || sub.Episodes <= 0 || last.AirDate == "" || sub.AirDate <= last.AirDate || sub.Kind != last.Kind {
			continue
		}
		fits := false
		for _, name := range append([]string{sub.Title, sub.Original}, sub.Aliases...) {
			key, n := numbering.SplitPart(name)
			if n != 0 && n != len(linked)+1 {
				fits = false
				break
			}
			fits = fits || n != 0 && names[key]
		}
		if !fits {
			continue
		}
		if found != 0 {
			return 0
		}
		found = sub.ID
	}
	return found
}

// laterPart says that l still follows the other subjects of its season.
func laterPart(m domain.Metadata, eps []domain.EpisodeView, l domain.SeasonSubject) bool {
	linked := subjectsOf(m, eps, l.Season)
	i := slices.IndexFunc(linked, func(sub domain.Subject) bool { return sub.ID == l.Subject.ID })
	return i > 0 && matchPart(linked[:i], []domain.Subject{l.Subject}) == l.Subject.ID
}

// learned is what a user can see of the other seasons.
func learned(m domain.Metadata) map[int]domain.SeasonSubject {
	out := map[int]domain.SeasonSubject{}
	for _, l := range m.More {
		if l.Subject.ID > 0 {
			l.CheckedAt = time.Time{}
			out[l.Subject.ID] = l
		}
	}
	return out
}

func (a *App) SyncMetadata(ctx context.Context, progress func(done, total int)) (int, error) {
	if a.d.Bangumi == nil {
		return 0, offlineMetadata()
	}
	cards, err := a.Series(ctx, domain.SeriesQuery{})
	if err != nil {
		return 0, err
	}
	type pending struct {
		s   domain.Series
		old domain.Metadata
	}
	var due []pending
	for _, c := range cards {
		m, err := a.Metadata(ctx, c.Series.ID)
		if err != nil {
			if ctx.Err() != nil {
				return 0, err
			}
			a.d.Logger.Warn("read metadata", "series", c.Series.ID, "code", domain.CodeOf(err))
			continue
		}
		eps, err := a.Episodes(ctx, c.Series.ID)
		if err != nil {
			if ctx.Err() != nil {
				return 0, err
			}
			a.d.Logger.Warn("read episodes", "series", c.Series.ID, "code", domain.CodeOf(err))
			continue
		}
		if a.mainDue(c.Series, m, eps) || a.seasonsDue(m, eps) {
			due = append(due, pending{c.Series, m})
		}
	}
	changed, failures := 0, 0
	for i, p := range due {
		saved, err := a.refreshMetadata(ctx, p.s, p.old, false)
		if saved {
			changed++
		}
		if progress != nil {
			progress(i+1, len(due))
		}
		if ctx.Err() != nil {
			if ctx.Err() == context.DeadlineExceeded {
				return changed, domain.E(domain.CodeTimeout, "sync metadata", ctx.Err())
			}
			return changed, domain.E(domain.CodeCanceled, "sync metadata", ctx.Err())
		}
		code := domain.CodeOf(err)
		if err != nil {
			a.d.Logger.Warn("sync metadata", "series", p.s.ID, "code", code)
		}
		if code == domain.CodeUnavailable || code == domain.CodeTimeout {
			failures++
			if failures == 3 {
				return changed, err
			}
		} else {
			failures = 0
		}
	}
	return changed, nil
}

// CompleteEpisodes waits as long as it takes for the episode lists that
// SyncMetadata went on without, one at a time. found is called for each.
func (a *App) CompleteEpisodes(ctx context.Context, found func()) error {
	if a.d.Bangumi == nil {
		return offlineMetadata()
	}
	type key struct {
		series  domain.SeriesID
		subject int
	}
	tried := map[key]bool{}
	for failures := 0; ; {
		// Read again each time: a sync may have added others meanwhile.
		cards, err := a.Series(ctx, domain.SeriesQuery{})
		if err != nil {
			return err
		}
		var next key
		for _, c := range cards {
			m, err := a.Metadata(ctx, c.Series.ID)
			if err != nil {
				return err
			}
			for _, l := range append([]domain.SeasonSubject{{Subject: m.Subject, CheckedAt: m.CheckedAt}}, m.More...) {
				if k := (key{c.Series.ID, l.Subject.ID}); next.subject == 0 && l.Subject.ID > 0 && l.CheckedAt.IsZero() && !tried[k] {
					next = k
				}
			}
			if next.subject != 0 {
				break
			}
		}
		if next.subject == 0 {
			return nil
		}
		tried[next] = true
		wait, cancel := context.WithTimeout(ctx, patient)
		list, err := a.d.Bangumi.Episodes(wait, next.subject)
		cancel()
		if ctx.Err() != nil {
			return domain.E(domain.CodeCanceled, "episode lists", ctx.Err())
		}
		if err != nil {
			a.d.Logger.Warn("episode list", "subject", next.subject, "code", domain.CodeOf(err))
			if failures++; failures == 3 {
				return err
			}
			continue
		}
		failures = 0
		if saved, err := a.saveEpisodes(ctx, next.series, next.subject, list); err != nil {
			return err
		} else if saved && found != nil {
			found()
		}
	}
}

// saveEpisodes does nothing if the subject has been unlinked or completed.
func (a *App) saveEpisodes(ctx context.Context, id domain.SeriesID, subject int, list []domain.SubjectEpisode) (bool, error) {
	for range saveTries {
		old, err := a.Metadata(ctx, id)
		if err != nil {
			return false, err
		}
		m, saved := old, false
		if m.Subject.ID == subject && m.CheckedAt.IsZero() {
			m.Episodes, m.CheckedAt = list, a.d.Clock()
			card, e := a.SeriesByID(ctx, id)
			if e != nil {
				return false, e
			}
			cover := ""
			if a.d.CoverDir != "" && filepath.Dir(card.Series.CoverPath) == filepath.Clean(a.d.CoverDir) {
				cover = card.Series.CoverPath
			}
			saved, err = a.SaveMetadata(ctx, m, cover, &old)
		} else if i := slices.IndexFunc(m.More, func(l domain.SeasonSubject) bool { return l.Subject.ID == subject && l.CheckedAt.IsZero() }); i >= 0 {
			m.More = slices.Clone(m.More)
			m.More[i].Episodes, m.More[i].CheckedAt = list, a.d.Clock()
			saved, err = a.SaveSeasons(ctx, m, old)
		} else {
			return false, nil
		}
		if saved || err != nil {
			return saved, err
		}
	}
	return false, nil
}

// matchSeason finds the one subject that must be a season of s. The year of s is
// that of the season base; others can only be told to come before or after it.
func matchSeason(s domain.Series, season, base int, options []domain.Subject) int {
	names := map[string]bool{}
	for _, name := range append([]string{s.Title, s.OriginalTitle}, s.Aliases...) {
		key, n := numbering.SplitSeason(name)
		if key != "" && (n == 0 || n == season) {
			names[key] = true
		}
	}
	year := s.Year
	if date, err := time.Parse(time.DateOnly, s.AirDate); year == 0 && err == nil {
		year = date.Year()
	}
	best, id := 0, 0
	for _, sub := range options {
		if sub.ID <= 0 {
			continue
		}
		rank := 1
		if s.Kind != "" && s.Kind != domain.SeriesUnknown && sub.Kind != "" && sub.Kind != domain.SeriesUnknown {
			if s.Kind != sub.Kind {
				continue
			}
			rank++
		}
		if date, err := time.Parse(time.DateOnly, sub.AirDate); year != 0 && err == nil {
			switch d := cmp.Compare(date.Year(), year); {
			case season == base && d != 0, season > base && d < 0, season < base && d > 0:
				continue
			case season == base:
				rank++
			}
		}
		fits, explicit := false, 0
		for _, name := range append([]string{sub.Title, sub.Original}, sub.Aliases...) {
			if _, part := numbering.SplitPart(name); part > 1 {
				fits = false
				break
			}
			key, n := numbering.SplitSeason(name)
			if n != 0 {
				if n != season {
					fits = false
					break
				}
				explicit = n
			}
			if names[key] {
				fits = true
			}
		}
		if !fits || season > 1 && explicit != season {
			continue
		}
		if rank > best {
			best, id = rank, sub.ID
		} else if rank == best && id != sub.ID {
			id = 0
		}
	}
	return id
}

// EpisodeTitles overlays only unambiguous regular episode numbers,
// those of every season that has a subject.
func (*App) EpisodeTitles(eps []domain.EpisodeView, m domain.Metadata) map[domain.EpisodeID]domain.SubjectEpisode {
	return EpisodeTitles(eps, m)
}

func EpisodeTitles(eps []domain.EpisodeView, m domain.Metadata) map[domain.EpisodeID]domain.SubjectEpisode {
	out := make(map[domain.EpisodeID]domain.SubjectEpisode)
	for id, p := range numbering.New(m, eps).Episodes(eps) {
		if !p.Doubt {
			out[id] = p.Episode
		}
	}
	return out
}
