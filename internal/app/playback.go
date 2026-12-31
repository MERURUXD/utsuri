package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"golang.org/x/text/language"
	"utsuri/internal/domain"
	"utsuri/internal/playback"
	"utsuri/internal/subtitle"
	"utsuri/internal/watch"
)

// Playback owns the engine and an update stream subscribed before the first open.
// Close releases unread updates and waits for the last durable checkpoint.
type Playback struct {
	*playback.Player
	Updates     <-chan playback.Update
	unsubscribe func()
	app         *App
	wg          sync.WaitGroup
	trackErr    error
	mu          sync.Mutex
	configured  playback.Generation
	external    map[playback.TrackID]string
	override    string
	noNext      bool
	noResume    bool
	subs, audio []string
	silent      bool // no subtitles unless a file has a saved choice
}

func (a *App) OpenPlayer(ctx context.Context, r PlayRequest) (*Playback, error) {
	d := a.d
	if d.Engine == nil || d.Store == nil || a.Catalog == nil {
		return nil, domain.E(domain.CodeInvalidArgument, "playback dependencies", nil)
	}
	if err := d.Policy.Validate(); err != nil {
		return nil, err
	}
	list, err := a.playlist(ctx, r)
	if err != nil {
		return nil, err
	}
	if r.From != 0 || r.StartOver {
		list[0].Start = r.From
	}
	if _, err = d.Store.RecoverHistory(ctx); err != nil {
		return nil, err
	}
	b, err := d.Engine()
	if err != nil {
		return nil, err
	}
	player := playback.New(b, playback.Options{AutoAdvance: !r.Manual, Owner: a.currentOwner})
	// Load can reach the first unpause before OpenPlayer returns. Set the
	// controls while idle, before any subscriber sees the opening snapshot.
	if s := r.Initial; s != nil {
		tier := s.Upscale
		if tier == "" || !player.Capabilities().Shaders {
			tier = playback.UpscaleOff
		}
		if err := errors.Join(player.SetVolume(ctx, s.Volume), player.SetMuted(ctx, s.Muted),
			player.SetSpeed(ctx, s.Speed), player.SetUpscale(ctx, tier)); err != nil {
			return nil, errors.Join(err, player.Close())
		}
	}
	p := &Playback{Player: player, app: a, override: r.Subtitle, noNext: r.NoNext, noResume: r.NoResume, silent: r.NoSubtitles}
	p.audio = slices.Clone(r.AudioLanguages)
	if p.subs = slices.Clone(r.SubtitleLanguages); len(p.subs) == 0 {
		p.subs = d.PreferredLanguages
	}
	p.Updates, p.unsubscribe = p.Subscribe()
	progress, release := p.Subscribe()
	settings, stop := p.Subscribe()
	tracker := watch.New(d.Store, d.Policy, d.Clock, assetID)
	tracker.OnError = func(err error) {
		d.Logger.Error("checkpoint", "error", err)
		p.trackErr = err
	}
	// Cancellation of the opening request must not discard queued updates.
	life := context.WithoutCancel(ctx)
	p.wg.Go(func() {
		defer release()
		if err := tracker.Run(life, progress); err != nil {
			p.trackErr = err
		}
	})
	p.wg.Go(func() {
		defer stop()
		for u := range settings {
			s := u.Snapshot
			if u.Kind == playback.UpdateState && (s.State == playback.StatePlaying || s.State == playback.StatePaused) {
				p.mu.Lock()
				if err := p.configure(life, s); err != nil && p.Snapshot().Generation == s.Generation {
					d.Logger.Warn("track preferences", "error", err)
				}
				p.mu.Unlock()
			}
		}
	})
	if err = p.Load(ctx, list, 0); err != nil {
		return nil, errors.Join(err, p.Close())
	}
	return p, nil
}

func (p *Playback) Close() error {
	err := p.Player.Close()
	p.unsubscribe()
	p.wg.Wait()
	return errors.Join(err, p.trackErr)
}

// Sidecars lists the subtitle files that belong to the current item. Add one
// with AddSubtitle.
func (p *Playback) Sidecars() ([]domain.SubtitleTrack, error) {
	return subtitle.Discover(p.Snapshot().Item.Path)
}

// Identify returns the episode and series an item belongs to, nil for a video
// the library does not know.
func (p *Playback) Identify(ctx context.Context, item playback.Item) (*domain.EpisodeView, *domain.Series, error) {
	id, ok := assetID(item)
	if !ok {
		return nil, nil, nil
	}
	eps, err := p.app.d.Store.EpisodesOfAsset(ctx, id)
	if err != nil || len(eps) == 0 {
		return nil, nil, err
	}
	v, err := p.app.EpisodeByID(ctx, eps[0].ID)
	if err != nil {
		return nil, nil, err
	}
	card, err := p.app.SeriesByID(ctx, v.Episode.SeriesID)
	if err != nil {
		return nil, nil, err
	}
	return &v, &card.Series, nil
}

func (p *Playback) SwitchVersion(ctx context.Context, id domain.AssetID) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.Snapshot()
	old, ok := assetID(s.Item)
	if !ok || id <= 0 || s.State != playback.StatePlaying && s.State != playback.StatePaused {
		return domain.E(domain.CodeInvalidState, "switch version", nil)
	}
	eps, err := p.app.d.Store.EpisodesOfAsset(ctx, old)
	if err != nil {
		return err
	}
	for n, ep := range eps {
		view, err := p.app.EpisodeByID(ctx, ep.ID)
		if err != nil {
			return err
		}
		for _, a := range view.Assets {
			if a.Asset.ID != id || a.Path == "" {
				continue
			}
			list := p.Playlist()
			now := p.Snapshot()
			if now.Generation != s.Generation || now.Index < 0 {
				return domain.E(domain.CodeInvalidState, "switch version", nil)
			}
			list[s.Index] = p.app.item(a, domain.EpisodeWatch{}, p.noResume)
			list[s.Index].Start = now.Position
			tail := slices.DeleteFunc(list[s.Index+1:], func(i playback.Item) bool {
				v, _ := assetID(i)
				return v == id
			})
			rest, err := p.remaining(ctx, eps[n+1:], old, id)
			if err != nil {
				return err
			}
			list = slices.Concat(list[:s.Index+1], rest, tail)
			return p.Load(ctx, list, s.Index)
		}
	}
	return domain.E(domain.CodeNotFound, "episode version", nil)
}

// remaining lists the later episodes of a combined file that the version
// replacing it does not contain, so that switching never skips one.
func (p *Playback) remaining(ctx context.Context, eps []domain.Episode, old, id domain.AssetID) ([]playback.Item, error) {
	var items []playback.Item
	if p.noNext {
		return nil, nil
	}
	for _, ep := range eps {
		view, err := p.app.EpisodeByID(ctx, ep.ID)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(view.Assets, func(a domain.AssetView) bool { return a.Asset.ID == id }) {
			continue
		}
		// Without a version of its own, the episode is in the combined file.
		pick := -1
		for i, a := range view.Assets {
			if a.Path != "" && (pick < 0 || view.Assets[pick].Asset.ID == old) {
				pick = i
			}
		}
		if pick >= 0 {
			item := p.app.item(view.Assets[pick], view.Watch, p.noResume)
			if !slices.ContainsFunc(items, func(i playback.Item) bool { return i.Key == item.Key }) {
				items = append(items, item)
			}
		}
	}
	return items, nil
}

// The catalog may persist explicit choices atomically for the asset and its
// season. Catalogs without season support still remember individual files.
type seasonTrackStore interface {
	SeasonTracks(context.Context, domain.AssetID) (domain.SeasonTracks, error)
	SaveAudioChoice(context.Context, domain.AssetID, string) error
	SaveSubtitleChoice(context.Context, domain.AssetPrefs) error
}

// Choose only among requested languages so an unrelated sidecar cannot
// displace an embedded match or the file's default.
func choose(tracks []domain.SubtitleTrack, langs []string) int {
	i := subtitle.Choose(tracks, langs)
	if i < 0 {
		return -1
	}
	tag, err := language.Parse(tracks[i].Language)
	if err != nil || tag == language.Und {
		return -1
	}
	b, _, _ := tag.Raw()
	for _, l := range langs {
		t, err := language.Parse(l)
		base, _, _ := t.Raw()
		if err == nil && base == b {
			return i
		}
	}
	return -1
}

func embedded(ts []playback.Track, k playback.TrackKind, langs []string) playback.TrackID {
	var choices []domain.SubtitleTrack
	var ids []playback.TrackID
	for _, t := range ts {
		if t.Kind == k && !t.External {
			choices = append(choices, domain.SubtitleTrack{Language: t.Language})
			ids = append(ids, t.ID)
		}
	}
	if i := choose(choices, langs); i >= 0 {
		return ids[i]
	}
	return ""
}

func (p *Playback) configure(ctx context.Context, s playback.Snapshot) error {
	if p.configured >= s.Generation || p.Snapshot().Generation != s.Generation {
		return nil
	}
	// A canceled foreground change can race the initial state update. Let
	// that update configure the item if we never reached the engine.
	if ctx.Err() != nil {
		return domain.E(domain.CodeCanceled, "track preferences", ctx.Err())
	}
	p.external = make(map[playback.TrackID]string)
	var prefs domain.AssetPrefs
	var season domain.SeasonTracks
	if id, ok := assetID(s.Item); ok {
		v, err := p.app.Prefs(ctx, id)
		if err != nil {
			return err
		}
		prefs = v
		if db, ok := p.app.Catalog.(seasonTrackStore); ok {
			season, err = db.SeasonTracks(ctx, id)
			if err != nil {
				p.app.d.Logger.Warn("season tracks", "error", err)
				season = domain.SeasonTracks{}
			}
		}
	}
	subs, err := subtitle.Discover(s.Item.Path)
	if err != nil {
		p.app.d.Logger.Warn("subtitle discovery", "error", err)
	}
	if p.Snapshot().Generation != s.Generation {
		return nil
	}
	item := p.For(s.Generation)
	tracks, err := item.Tracks(ctx)
	if err != nil {
		return err
	}
	if err = item.SetSubtitleDelay(ctx, prefs.SubtitleDelay); err != nil {
		return err
	}
	p.configured = s.Generation
	audio := prefs.AudioLang
	if audio == "" {
		audio = season.AudioLang
	}
	id := embedded(tracks, playback.TrackAudio, []string{audio})
	if id == "" {
		id = embedded(tracks, playback.TrackAudio, p.audio)
	}
	if id != "" {
		if err = item.SelectTrack(ctx, playback.TrackAudio, id); err != nil {
			return err
		}
	}
	if s.Generation == 1 && p.override != "" {
		path, err := filepath.Abs(p.override)
		if err != nil {
			return domain.E(domain.CodeInvalidArgument, "subtitle path", err)
		}
		var lang string
		for _, sub := range subs {
			if sub.Path == path {
				lang = sub.Language
				break
			}
		}
		if err = p.add(ctx, item, path, filepath.Base(path), lang, true); err != nil {
			return err
		}
		if id, ok := assetID(s.Item); ok {
			prefs.AssetID = id
			prefs.SubtitlePath, prefs.SubtitleLang, prefs.SubtitleOff = path, lang, false
			prefs.SubtitleIndex = 0
			return p.app.SavePrefs(ctx, prefs)
		}
		return nil
	}
	return p.restoreSubtitles(ctx, s.Generation, tracks, subs, prefs, season)
}

// Track IDs are generation-specific. Only embedded subtitle order is
// stable across opens of the same asset, even when sidecars change.
func embeddedSubtitleIDs(tracks []playback.Track) []playback.TrackID {
	var ids []playback.TrackID
	for _, t := range tracks {
		if t.Kind == playback.TrackSubtitle && !t.External {
			ids = append(ids, t.ID)
		}
	}
	return ids
}

func (p *Playback) restoreSubtitles(ctx context.Context, g playback.Generation, tracks []playback.Track, subs []domain.SubtitleTrack, prefs domain.AssetPrefs, season domain.SeasonTracks) error {
	item := p.For(g)
	// A saved path can only be used on its own asset. An inherited external
	// preference must find a new matching sidecar for this episode.
	lang, path, off := prefs.SubtitleLang, prefs.SubtitlePath, prefs.SubtitleOff
	preferExternal := path != ""
	if !off && lang == "" && path == "" {
		if i := prefs.SubtitleIndex; i > 0 {
			if ids := embeddedSubtitleIDs(tracks); i <= len(ids) {
				return item.SelectTrack(ctx, playback.TrackSubtitle, ids[i-1])
			}
		}
		off = p.silent || season.SubtitleOff
		lang, preferExternal = season.SubtitleLang, season.SubtitleExternal
	}
	if off {
		return item.SelectTrack(ctx, playback.TrackSubtitle, "")
	}
	if path != "" {
		if err := p.add(ctx, item, path, filepath.Base(path), lang, true); err == nil || p.Snapshot().Generation != g || ctx.Err() != nil {
			return err
		} else {
			p.app.d.Logger.Warn("subtitle path", "error", err)
		}
	}
	failed := -1
	tryExternal := func(langs []string) bool {
		i := choose(subs, langs)
		if i < 0 || i == failed || subs[i].Path == path {
			return false
		}
		sub := subs[i]
		if err := p.add(ctx, item, sub.Path, sub.Title, sub.Language, true); err != nil {
			if p.Snapshot().Generation != g || ctx.Err() != nil {
				return false
			}
			failed = i
			p.app.d.Logger.Warn("subtitle file", "error", err)
			return false
		}
		return true
	}
	if lang != "" {
		preferred := []string{lang}
		id := embedded(tracks, playback.TrackSubtitle, preferred)
		if (preferExternal || id == "") && tryExternal(preferred) {
			return nil
		}
		if id != "" {
			return item.SelectTrack(ctx, playback.TrackSubtitle, id)
		}
	}
	if tryExternal(p.subs) {
		return nil
	}
	if id := embedded(tracks, playback.TrackSubtitle, p.subs); id != "" {
		return item.SelectTrack(ctx, playback.TrackSubtitle, id)
	}
	return nil
}

func (p *Playback) add(ctx context.Context, item playback.Controls, path, title, lang string, selected bool) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return domain.E(domain.CodeInvalidArgument, "subtitle path", err)
	}
	if err = item.AddSubtitle(ctx, abs, title, lang, selected); err != nil {
		return err
	}
	ts, err := item.Tracks(ctx)
	if err != nil {
		return err
	}
	for i := len(ts) - 1; i >= 0; i-- {
		t := ts[i]
		if t.External && t.Kind == playback.TrackSubtitle {
			p.external[t.ID] = abs
			break
		}
	}
	return nil
}

func (p *Playback) change(ctx context.Context, f func(playback.Controls, domain.AssetPrefs) error) error {
	// The episode may advance while we wait for configuration or a write.
	s := p.Snapshot()
	if s.State != playback.StatePlaying && s.State != playback.StatePaused {
		return domain.E(domain.CodeInvalidState, "track change", nil)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.Snapshot().Generation != s.Generation {
		return domain.E(domain.CodeInvalidState, "track change", nil)
	}
	if err := p.configure(ctx, s); err != nil {
		return err
	}
	var v domain.AssetPrefs
	if id, known := assetID(s.Item); known {
		var err error
		v, err = p.app.Prefs(ctx, id)
		if err != nil {
			return err
		}
		v.AssetID = id
	}
	return f(p.For(s.Generation), v)
}

// Only explicit selections can change the season. Restoring a file on
// replay or wake must never promote its settings to the entire season.
func (p *Playback) saveChoice(ctx context.Context, v domain.AssetPrefs, kind playback.TrackKind) error {
	if v.AssetID == 0 {
		return nil
	}
	if db, ok := p.app.Catalog.(seasonTrackStore); ok {
		switch kind {
		case playback.TrackAudio:
			return db.SaveAudioChoice(ctx, v.AssetID, v.AudioLang)
		case playback.TrackSubtitle:
			return db.SaveSubtitleChoice(ctx, v)
		}
	}
	return p.app.SavePrefs(ctx, v)
}

func (p *Playback) SetSubtitleDelay(ctx context.Context, d time.Duration) error {
	return p.change(ctx, func(item playback.Controls, v domain.AssetPrefs) error {
		if err := item.SetSubtitleDelay(ctx, d); err != nil || v.AssetID == 0 {
			return err
		}
		v.SubtitleDelay = d
		return p.app.SavePrefs(ctx, v)
	})
}

func (p *Playback) AddSubtitle(ctx context.Context, path, title, lang string, selected bool) error {
	return p.change(ctx, func(item playback.Controls, v domain.AssetPrefs) error {
		abs, err := filepath.Abs(path)
		if err != nil {
			return domain.E(domain.CodeInvalidArgument, "subtitle path", err)
		}
		if err := p.add(ctx, item, abs, title, lang, selected); err != nil || !selected {
			return err
		}
		v.SubtitlePath, v.SubtitleLang, v.SubtitleOff = abs, lang, false
		v.SubtitleIndex = 0
		return p.saveChoice(ctx, v, playback.TrackSubtitle)
	})
}

func (p *Playback) SelectTrack(ctx context.Context, k playback.TrackKind, id playback.TrackID) error {
	return p.change(ctx, func(item playback.Controls, v domain.AssetPrefs) error {
		tracks, err := item.Tracks(ctx)
		if err != nil {
			return err
		}
		var lang string
		for _, t := range tracks {
			if t.Kind == k && t.ID == id {
				lang = t.Language
				break
			}
		}
		if err := item.SelectTrack(ctx, k, id); err != nil {
			return err
		}

		switch k {
		case playback.TrackAudio:
			v.AudioLang = lang
		case playback.TrackSubtitle:
			v.SubtitleLang = lang
			v.SubtitleOff = id == ""
			v.SubtitlePath = p.external[id]
			v.SubtitleIndex = 0
			if !v.SubtitleOff && v.SubtitlePath == "" {
				if tag, err := language.Parse(lang); err != nil || tag == language.Und {
					v.SubtitleLang = ""
					v.SubtitleIndex = slices.Index(embeddedSubtitleIDs(tracks), id) + 1
				}
			}
		default:
			return nil
		}
		return p.saveChoice(ctx, v, k)
	})
}
