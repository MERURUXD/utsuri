package app

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"utsuri/internal/artwork"
	"utsuri/internal/bangumi"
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
	Bangumi            *bangumi.Client // nil keeps metadata offline
	Artwork            *artwork.Client
	ArtworkDir         string
	CoverDir           string // for downloaded covers
	BrowseDir          string // for lists of a season, "" keeps none
	OAuth              bangumi.OAuth
	Vault              Vault
	Danmaku            *danmaku.Client   // nil leaves out dandanplay
	Bilibili           *danmaku.Bilibili // nil leaves out its danmaku
	Releases           Releases          // nil, or without Downloads, leaves out downloads
	Downloads          Downloader
	Follows            FollowStore // nil, or without Bangumi or downloads, leaves out follows
}

// App exposes the catalog operations alongside the composed use cases.
type App struct {
	Catalog
	d         Deps
	account   accountState
	follows   followState
	syncGate  chan struct{}
	syncWake  chan struct{}
	statusMu  sync.Mutex
	art       artworkState
	coverGate chan struct{}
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
	return &App{
		Catalog: d.Catalog, d: d, coverGate: make(chan struct{}, 4),
		syncGate: make(chan struct{}, 1), syncWake: make(chan struct{}, 1), art: newArtworkState(),
		follows: followState{active: make(map[int]*followWork), recheck: make(map[int]bool), creating: make(map[int]bool)},
	}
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
	// Keep the view's account stable through the short local transaction.
	if owner, bound := ctx.Value(intendedAccount{}).(int); bound {
		a.account.vault.Lock()
		defer a.account.vault.Unlock()
		if owner != a.currentOwner() {
			return domain.E(domain.CodeCanceled, "watch account changed", nil)
		}
	}
	err := a.d.Store.SetWatched(ctx, id, v, a.d.Clock())
	if err == nil {
		a.wakeSync()
	}
	return err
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

// Match finds the series with any of the given names, 0 where there is none.
// Each element of names lists the names one work goes by.
func (a *App) Match(ctx context.Context, names [][]string) ([]domain.SeriesID, error) {
	cards, err := a.Series(ctx, domain.SeriesQuery{})
	if err != nil {
		return nil, err
	}
	ids := map[string]domain.SeriesID{}
	for _, c := range cards {
		for _, n := range append([]string{c.Series.Title, c.Series.OriginalTitle}, c.Series.Aliases...) {
			if n != "" {
				ids[parser.MatchKey(n)] = c.Series.ID
			}
		}
	}
	out := make([]domain.SeriesID, len(names))
	for i, list := range names {
		for _, n := range list {
			if id := ids[parser.MatchKey(n)]; n != "" && id != 0 {
				out[i] = id
				break
			}
		}
	}
	return out, nil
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
