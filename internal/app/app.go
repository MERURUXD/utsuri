package app

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"utsuri/internal/danmaku"
	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/parser"
	"utsuri/internal/playback"
	"utsuri/internal/probe"
	"utsuri/internal/subtitle"
	"utsuri/internal/watch"
)

type Deps struct {
	Catalog            Catalog
	Store              watch.Store
	Scanner            *library.Scanner
	Prober             probe.Prober
	Engine             func() (playback.Backend, error)
	Clock              func() time.Time
	Logger             *slog.Logger
	Policy             watch.Policy
	PreferredLanguages []string
	Danmaku            *danmaku.Client // nil keeps danmaku offline
}

// App exposes the catalog operations alongside the composed use cases.
type App struct {
	Catalog
	d Deps
}

func New(d Deps) *App {
	if d.Clock == nil {
		d.Clock = time.Now
	}
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.Policy == (watch.Policy{}) {
		d.Policy = watch.DefaultPolicy()
	}
	d.PreferredLanguages = slices.Clone(d.PreferredLanguages)
	return &App{d.Catalog, d}
}

func (a *App) AddRoot(ctx context.Context, path string) (domain.LibraryRoot, error) {
	return a.Catalog.AddRoot(ctx, path, a.d.Clock())
}

func (a *App) Scan(ctx context.Context, id domain.RootID, progress func(library.Progress)) (library.Report, error) {
	if a.d.Scanner == nil {
		return library.Report{}, domain.E(domain.CodeUnavailable, "scanner", nil)
	}
	r, err := a.d.Scanner.Scan(ctx, id, progress)
	missing := false
	r.Problems = slices.DeleteFunc(r.Problems, func(p library.Problem) bool {
		if domain.CodeOf(p.Err) != domain.CodeBackendUnavailable {
			return false
		}
		duplicate := missing
		missing = true
		return duplicate
	})
	return r, err
}

func (a *App) Search(ctx context.Context, text string) ([]domain.SeriesCard, error) {
	return a.Series(ctx, domain.SeriesQuery{Text: text})
}

func (a *App) SetWatched(ctx context.Context, id domain.EpisodeID, v bool) error {
	return a.d.Store.SetWatched(ctx, id, v, a.d.Clock())
}

func (a *App) Assign(ctx context.Context, id domain.AssetID, e domain.Episode, season *int) error {
	if _, err := a.AssetByID(ctx, id); err != nil {
		return err
	}
	ep, err := a.EnsureEpisode(ctx, e, season)
	if err != nil {
		return err
	}
	return a.AssignAsset(ctx, id, []domain.EpisodeID{ep})
}

// AssignByTitle reuses a unique exact match, including a title saved by a rename.
func (a *App) AssignByTitle(ctx context.Context, id domain.AssetID, title string, e domain.Episode, season *int) error {
	if _, err := a.AssetByID(ctx, id); err != nil {
		return err
	}
	cards, err := a.Search(ctx, title)
	if err != nil {
		return err
	}
	key := parser.MatchKey(title)
	matches := func(name string) bool { return name != "" && parser.MatchKey(name) == key }
	e.SeriesID = 0
	for _, card := range cards {
		s := card.Series
		if matches(s.Title) || matches(s.OriginalTitle) || slices.ContainsFunc(s.Aliases, matches) {
			if e.SeriesID != 0 {
				return domain.E(domain.CodeConflict, "ambiguous series title", nil)
			}
			e.SeriesID = s.ID
		}
	}
	if e.SeriesID == 0 {
		e.SeriesID, err = a.CreateSeries(ctx, title, domain.SeriesUnknown)
		if err != nil {
			return err
		}
	}
	return a.Assign(ctx, id, e, season)
}

type Inspection struct {
	Parsed    parser.Result
	Info      domain.MediaInfo
	Subtitles []domain.SubtitleTrack
}

func (a *App) Inspect(ctx context.Context, path string) (Inspection, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return Inspection{}, domain.E(domain.CodeInvalidArgument, "path", err)
	}
	parsed, err := a.parse(ctx, path)
	if err != nil {
		return Inspection{}, err
	}
	v := Inspection{Parsed: parsed}
	v.Subtitles, err = subtitle.Discover(path)
	if err != nil {
		return v, err
	}
	if a.d.Prober == nil {
		return v, domain.E(domain.CodeBackendUnavailable, "probe", nil)
	}
	v.Info, err = a.d.Prober.Probe(ctx, path)
	return v, err
}

// parse reads a name in the context of the folders below its library root.
// Outside the library only the nearest folder is trusted, and its parent when
// that says nothing ("Title/Season 2"), since "Users" is never a title.
func (a *App) parse(ctx context.Context, path string) (parser.Result, error) {
	dir, name := filepath.Split(path)
	dir = filepath.Clean(dir)
	if a.Catalog != nil {
		roots, err := a.Roots(ctx)
		if err != nil {
			return parser.Result{}, err
		}
		for _, r := range roots {
			if rel, err := filepath.Rel(r.Path, dir); err == nil && filepath.IsLocal(rel) {
				var dirs []string
				if rel != "." {
					dirs = strings.Split(filepath.ToSlash(rel), "/")
				}
				return parser.Parse(name, dirs), nil
			}
		}
	}
	r := parser.Parse(name, []string{filepath.Base(dir)})
	if r.Title == "" {
		r = parser.Parse(name, []string{filepath.Base(filepath.Dir(dir)), filepath.Base(dir)})
	}
	return r, nil
}
