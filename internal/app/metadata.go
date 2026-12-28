package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"utsuri/internal/domain"
	"utsuri/internal/parser"
)

func offlineMetadata() error { return domain.E(domain.CodeUnsupported, "bangumi", nil) }

func (a *App) SearchSubjects(ctx context.Context, text string) ([]domain.Subject, error) {
	if a.d.Bangumi == nil {
		return nil, offlineMetadata()
	}
	return a.d.Bangumi.Search(ctx, text, 20)
}

// Bangumi's episode list can hang while the rest of it answers.
const episodesWait = 15 * time.Second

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
	path := filepath.Join(a.d.CoverDir, fmt.Sprintf("%x", sha256.Sum256([]byte(sub.CoverURL))))
	if st, err := os.Lstat(path); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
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

func (a *App) LinkSubject(ctx context.Context, id domain.SeriesID, subject int) error {
	if a.d.Bangumi == nil {
		return offlineMetadata()
	}
	if subject <= 0 {
		return domain.E(domain.CodeInvalidArgument, "subject id", nil)
	}
	_, err := a.linkSubject(ctx, id, subject, domain.OriginManual, nil)
	return err
}

func (a *App) UnlinkSubject(ctx context.Context, id domain.SeriesID) error {
	_, err := a.linkSubject(ctx, id, 0, domain.OriginManual, nil)
	return err
}

func (a *App) linkSubject(ctx context.Context, id domain.SeriesID, subject int, origin domain.Origin, old *domain.Metadata) (bool, error) {
	var cover string
	m := domain.Metadata{CheckedAt: a.d.Clock()}
	if subject != 0 {
		var err error
		m, err = a.Subject(ctx, subject)
		if err != nil {
			return false, err
		}
		if m.CheckedAt.IsZero() { // the next sync asks again
			known, err := a.Metadata(ctx, id)
			if err != nil {
				return false, err
			}
			if known.Subject.ID == subject {
				m.Episodes = known.Episodes
			}
		}
		if a.d.CoverDir != "" {
			// The pictures live on another host. Without them the rest is
			// still worth having, and SyncMetadata asks again.
			if cover, err = a.SubjectCover(ctx, m.Subject); err != nil {
				if ctx.Err() != nil {
					return false, err
				}
				a.d.Logger.Warn("subject cover", "subject", subject, "code", domain.CodeOf(err))
				if card, e := a.SeriesByID(ctx, id); e == nil && old != nil && old.Subject.ID == subject && filepath.Dir(card.Series.CoverPath) == filepath.Clean(a.d.CoverDir) {
					cover = card.Series.CoverPath
				}
			}
		}
	}
	m.SeriesID, m.Origin = id, origin
	saved, err := a.SaveMetadata(ctx, m, cover, old)
	return saved && (old == nil || !reflect.DeepEqual(old.Subject, m.Subject) || !reflect.DeepEqual(old.Episodes, m.Episodes)), err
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
	_, err = a.refreshMetadata(ctx, card.Series, old)
	return err
}

func (a *App) refreshMetadata(ctx context.Context, s domain.Series, old domain.Metadata) (bool, error) {
	if old.Origin == domain.OriginManual {
		if old.Subject.ID == 0 {
			return false, nil
		}
		return a.linkSubject(ctx, s.ID, old.Subject.ID, old.Origin, &old)
	}
	eps, err := a.Episodes(ctx, s.ID)
	if err != nil {
		return false, err
	}
	// A search that misses once must not take back what was right.
	if id := old.Subject.ID; id != 0 && matchSubject(s, eps, []domain.Subject{old.Subject}) == id {
		return a.linkSubject(ctx, s.ID, id, domain.OriginAuto, &old)
	}
	candidates, err := a.SearchSubjects(ctx, s.Title)
	if err != nil {
		return false, err
	}
	return a.linkSubject(ctx, s.ID, matchSubject(s, eps, candidates), domain.OriginAuto, &old)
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
	now := a.d.Clock().Truncate(time.Millisecond)
	for _, c := range cards {
		m, err := a.Metadata(ctx, c.Series.ID)
		if err != nil {
			if ctx.Err() != nil {
				return 0, err
			}
			a.d.Logger.Warn("read metadata", "series", c.Series.ID, "code", domain.CodeOf(err))
			continue
		}
		age := 14 * 24 * time.Hour
		if m.Subject.ID == 0 {
			if m.Origin == domain.OriginManual {
				continue
			}
			age = 7 * 24 * time.Hour
		} else if m.Subject.CoverURL != "" && c.Series.CoverPath == "" {
			age = 24 * time.Hour
		}
		if m.SeriesID == 0 || now.Sub(m.CheckedAt) > age {
			due = append(due, pending{c.Series, m})
		}
	}
	changed, failures := 0, 0
	for i, p := range due {
		saved, err := a.refreshMetadata(ctx, p.s, p.old)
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

func seasonOf(v domain.EpisodeView) int {
	if v.Season != nil && v.Season.Number != nil {
		return *v.Season.Number
	}
	return 0
}

func subjectSeason(eps []domain.EpisodeView) int {
	season := 1
	for i, v := range eps {
		n := seasonOf(v)
		if n <= 1 || i > 0 && n != season {
			return 1
		}
		season = n
	}
	return season
}

var seasonSuffix = regexp.MustCompile(`(?i)(?:第\s*([0-9一二三四五六七八九十]+)\s*[季期]|\b([0-9]+)(?:st|nd|rd|th)[ ._-]*season|\b(?:season|s)[ ._-]*([0-9]+)|\b(X|IX|IV|V?I{1,3}|V))\s*$`)

func splitSeason(name string) (string, int) {
	name = strings.TrimSpace(norm.NFKC.String(name))
	m := seasonSuffix.FindStringSubmatch(name)
	if m == nil || m[0] == name {
		return parser.MatchKey(name), 0
	}
	token := strings.ToUpper(cmp.Or(m[1], m[2], m[3], m[4]))
	n, err := strconv.Atoi(token)
	if err != nil {
		for i, r := range []string{"I", "II", "III", "IV", "V", "VI", "VII", "VIII", "IX", "X"} {
			if token == r || token == string([]rune("一二三四五六七八九十")[i]) {
				n = i + 1
				break
			}
		}
	}
	if n == 0 {
		return parser.MatchKey(name), -1
	}
	return parser.MatchKey(strings.TrimSpace(strings.TrimSuffix(name, m[0]))), n
}

func matchSubject(s domain.Series, eps []domain.EpisodeView, options []domain.Subject) int {
	season := subjectSeason(eps)
	names := map[string]bool{}
	for _, name := range append([]string{s.Title, s.OriginalTitle}, s.Aliases...) {
		key, n := splitSeason(name)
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
			if year != date.Year() {
				continue
			}
			rank++
		}
		fits, explicit := false, 0
		for _, name := range append([]string{sub.Title, sub.Original}, sub.Aliases...) {
			key, n := splitSeason(name)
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

// EpisodeTitles overlays only unambiguous regular episode numbers.
func (*App) EpisodeTitles(eps []domain.EpisodeView, m domain.Metadata) map[domain.EpisodeID]domain.SubjectEpisode {
	return EpisodeTitles(eps, m)
}

func EpisodeTitles(eps []domain.EpisodeView, m domain.Metadata) map[domain.EpisodeID]domain.SubjectEpisode {
	season := subjectSeason(eps)
	numbers, absolute := map[float64]int{}, map[float64]int{}
	add := func(index map[float64]int, n float64, i int) {
		if n <= 0 {
			return
		}
		if index[n] != 0 {
			index[n] = -1
		} else {
			index[n] = i + 1
		}
	}
	count := m.Subject.Episodes
	for i, e := range m.Episodes {
		if e.Kind != domain.EpisodeRegular {
			continue
		}
		add(numbers, cmp.Or(e.Number, e.Sort), i)
		add(absolute, e.Sort, i)
		if m.Subject.Episodes == 0 {
			count++
		}
	}
	out := make(map[domain.EpisodeID]domain.SubjectEpisode)
	used := map[int]domain.EpisodeID{}
	for _, v := range eps {
		e := v.Episode
		if n := seasonOf(v); e.Kind != domain.EpisodeRegular || n != 0 && n != season {
			continue
		}
		var index int
		if e.Number != nil {
			index = numbers[*e.Number]
			if index == 0 && *e.Number > float64(count) {
				index = absolute[*e.Number]
			}
		}
		if e.Absolute != nil && *e.Absolute > float64(count) {
			other := absolute[*e.Absolute]
			if index == 0 {
				index = other
			} else if other != 0 && other != index {
				continue
			}
		}
		if index <= 0 {
			continue
		}
		if prior, ok := used[index]; ok {
			delete(out, prior)
			continue
		}
		used[index] = e.ID
		out[e.ID] = m.Episodes[index-1]
	}
	return out
}
