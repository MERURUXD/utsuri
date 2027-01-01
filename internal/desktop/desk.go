// Package desktop is the graphical interface. It talks to the library and to
// playback through internal/app only; its host supplies windows and video.
package desktop

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/schedule"
	"utsuri/internal/settings"
)

// Screen shows the pictures of one engine. Resize asks for pictures of w by h
// pixels.
type Screen interface {
	ui.VideoEngine
	Resize(w, h int)
}

// Host is what the interface needs from the program around it. Its functions
// run on the main thread, except Screen, which runs where a player was opened,
// and Dandanplay.ReadKeychain, which runs on a worker.
type Host struct {
	App        *app.App // online comments here must be Bilibili only
	Dandanplay Dandanplay
	Settings   *settings.Store
	Schedule   *schedule.Client
	Logger     *slog.Logger
	Updates    *SoftwareUpdates // nil for builds that cannot replace themselves

	Screen           func() Screen // of the engine opened last
	NewTransport     TransportFactory
	PickYear         YearPicker // nil without the native helper
	PopupMenu        func(items []*mygo.MenuItem, at ui.Point, closed func())
	PickFolder       func() string // "" when the user cancels
	PickSubtitle     func() string
	Reveal           func(path string)
	ToggleFullScreen func()
	OpenSettings     func()
	OpenBrowser      func(string) error
	ShowMain         func() // brings the main window to the front
	KeepAwake        func() func()
	NowPlaying       func(mygo.NowPlayingInfo)
	ClearPlaying     func()
	OnMediaCommand   func(func(mygo.MediaCommand, time.Duration)) func()
	Notify           func(id, title, body string)
}

type pageKind uint8

const (
	pageHome pageKind = iota
	pageSchedule
	pageExplore
	pageLibrary
	pageHistory
	pageDownloads
	// The pages below open from one above and lead back to it.
	pagePending
	pageFolders
	pageSeries
)

func (k pageKind) nested() bool { return k >= pagePending }

type route struct {
	entry       schedule.Entry
	fromLibrary bool
	page        pageKind
	filter      domain.SeriesFilter
	series      domain.SeriesID // or listed(entry.ID), when the library does not have it
	shelf       string          // where the cover of series was opened
}

// shelf is one reading of the library. It is replaced, never changed.
type shelf struct {
	cards    []domain.SeriesCard // most recently watched first
	added    []domain.SeriesCard
	titles   []app.Title
	hidden   map[domain.SeriesID]bool
	next     []domain.ContinueItem // what to go on with, as the home page orders it
	pending  []domain.AssetView
	roots    []domain.LibraryRoot
	totals   map[domain.RootID]rootTotal
	paths    map[string]domain.SeriesID
	revision int

	unavailable   map[domain.AssetID]domain.FileState
	offlineSeries map[domain.SeriesID]bool // no playable episode left
}

type rootTotal struct{ series, files, pending int }

func (v *shelf) offline() []domain.LibraryRoot {
	return slices.DeleteFunc(slices.Clone(v.roots), func(r domain.LibraryRoot) bool { return r.Online })
}

type scanning struct {
	root             domain.LibraryRoot
	done, discovered int
	path             string
}

// Desk is the state behind the main and the settings window.
type Desk struct{ *desk }

type desk struct {
	Host
	ctx      context.Context
	cancel   context.CancelFunc
	jobs     sync.WaitGroup // for the lifetime of the desk
	requests sync.WaitGroup // finite work started by run
	c        *ui.Context
	gallery  *gallery
	loads    *guard     // a new queue for each account, even on a return to the same ID
	scans    sync.Mutex // one scan at a time

	savingCollection map[int]bool
	syncBusy         *ui.Signal[bool]
	syncRevision     *ui.Signal[int]
	importProblem    *ui.Signal[string] // confirmation may finish while the settings tab is closed
	account          *ui.Signal[accountView]
	expireLogin      func()
	metadata         metadataSync
	artwork          artworkSync
	downloads        downloadView
	follows          followView
	history          *historyView
	calls            detailCalls
	darkHero         *ui.Signal[domain.SeriesID] // whose page has a dark picture under the bar
	artCache         *artAnalysisCache
	backdrops        *ui.Signal[int] // bumped when a cached series backdrop changes

	settingsTab    ui.Signal[int]
	keychain       ui.Signal[danmakuKeychain]
	stopKeychain   context.CancelFunc
	keychainSlot   chan struct{}
	unsavedConsent ui.Signal[bool]

	prefs        *ui.Signal[settings.Settings]
	shades       *ui.Signal[shades] // the accent on show
	preview      *ui.Signal[shades] // a custom color being edited
	accentSource *ui.Signal[string]
	wallColor    *ui.Signal[wallColor]
	at           *ui.Signal[route]
	back         *ui.Signal[int] // depth of trail
	trail        []route
	query        *ui.Signal[string]
	sort         *ui.Signal[domain.SeriesSort]
	rank         *ui.Signal[ranking]
	filter       domain.SeriesFilter // of the library, when it showed last
	shelf        *ui.Signal[*shelf]
	scan         *ui.Signal[*scanning]

	week     *ui.Signal[*week]
	stopWeek context.CancelFunc
	// day is the one the calendar shows, from Monday. unfolded says that it has
	// come in once with all its motion.
	day      *ui.Signal[int]
	unfolded bool
	covers   map[string]*ui.Signal[calendarCover] // of the calendar, by address
	pictures map[domain.SeriesID]*ui.Signal[*domain.Artwork]
	front    front

	player *ui.Signal[*player]
	// under says the player covers the window, so that no page shows.
	under *ui.Signal[bool]
	turn  s.Attr // how the page comes in that opens next
	side  *ui.Animated

	// What a page needs to look as it was left, when it is shown again.
	scrolls    map[string]*ui.ScrollState
	showHidden *ui.Signal[bool]
	collection *ui.Signal[*collected] // of the library page
	details    map[domain.SeriesID]*detail
	find       func() // moves the focus to the search field
	drop       *ui.Signal[bool]

	explore *explorer
}

func New(h Host) *Desk {
	if h.Logger == nil {
		h.Logger = slog.Default()
	}
	d := &desk{
		loads: &guard{}, syncBusy: ui.NewSignal(false), syncRevision: ui.NewSignal(0), importProblem: ui.NewSignal(""),
		account: ui.NewSignal(accountView{}), backdrops: ui.NewSignal(0), artCache: newArtAnalysisCache(), calls: callsOf(h.App), darkHero: ui.NewSignal(domain.SeriesID(0)),
		preview: ui.NewSignal(shades{}), accentSource: ui.NewSignal(""), wallColor: ui.NewSignal(wallColor{}),
		Host: h, prefs: ui.NewSignal(h.Settings.Get()), shades: ui.NewSignal(standard), at: ui.NewSignal(route{}), back: ui.NewSignal(0),
		query: ui.NewSignal(""), sort: ui.NewSignal(domain.SortRecentWatch), rank: ui.NewSignal(byWatchers), shelf: ui.NewSignal[*shelf](nil),
		scan: ui.NewSignal[*scanning](nil), week: ui.NewSignal[*week](nil), day: ui.NewSignal(0), covers: map[string]*ui.Signal[calendarCover]{}, pictures: map[domain.SeriesID]*ui.Signal[*domain.Artwork]{}, player: ui.NewSignal[*player](nil), drop: ui.NewSignal(false), under: ui.NewSignal(false), turn: pageIn, front: newFront(),
		scrolls: map[string]*ui.ScrollState{}, showHidden: ui.NewSignal(false), collection: ui.NewSignal[*collected](nil), details: map[domain.SeriesID]*detail{},
	}
	d.ctx, d.cancel = context.WithCancel(context.Background())
	d.downloads.list = ui.NewSignal(&downloadList{})
	d.follows.list = ui.NewSignal(&followList{})
	d.history = newHistoryView()
	d.gallery = newGallery(d.run)
	d.explore = newExplorer()
	return &Desk{d}
}

// Close stops playback and background work, and waits for both, so that the
// last position is saved before the store closes. Call it off the main thread
// or once the windows are gone.
func (d *Desk) Close() {
	p := d.player.Peek()
	d.cancel()
	if stop := d.downloads.stop; stop != nil {
		d.downloads.once.Do(stop)
	}
	if p != nil {
		p.shut()
	}
	d.follows.runner.Wait()
	d.jobs.Wait()
	d.requests.Wait()
}

// What follows is for the menus of the host. A player covers the pages, so
// there they do nothing.

func (d *Desk) AddFolder()     { d.browse(func() { d.addFolder(d.PickFolder()) }) }
func (d *Desk) Rescan()        { d.browse(d.rescan) }
func (d *Desk) ToggleSidebar() { d.browse(d.toggleSide) }
func (d *Desk) Back()          { d.browse(d.goBack) }
func (d *Desk) Find() {
	d.browse(func() {
		if d.find != nil {
			d.find()
		}
	})
}

func (d *desk) browse(fn func()) {
	if d.c != nil && d.player.Peek() == nil {
		fn()
	}
}

// run does work in the background. What it returns, if anything, then runs on
// the main thread.
func (d *desk) run(work func(context.Context) func()) {
	c := d.c
	d.requests.Go(func() {
		if done := work(d.ctx); done != nil && d.ctx.Err() == nil {
			c.Post(done)
		}
	})
}

// try runs a change and tells the user when it fails.
func (d *desk) try(op string, work func(context.Context) error, then func()) {
	d.run(func(ctx context.Context) func() {
		err := work(ctx)
		if err != nil {
			d.Logger.Error(op, "error", err)
		}
		return func() {
			if err != nil {
				d.fail(failure(err))
				return
			}
			if then != nil {
				then()
			}
		}
	})
}

// change is try followed by a reload of the library.
func (d *desk) change(op string, work func(context.Context) error) { d.try(op, work, d.reload) }

func (d *desk) reload() {
	loads, owner := d.loads, d.account.Peek().me.ID
	if !loads.begin() {
		return
	}
	sort := d.sort.Peek()
	d.run(func(ctx context.Context) func() {
		ctx = app.ForAccount(ctx, owner)
		for {
			imports := d.downloads.importSeq.Load()
			v, err := d.read(ctx, sort)
			if ctx.Err() == nil {
				if err != nil {
					d.Logger.Error("read library", "error", err)
				}
				d.c.Post(func() {
					if ctx.Err() != nil || loads != d.loads || owner != d.account.Peek().me.ID {
						return
					}
					defer d.finishDownloadRefresh(imports)
					if err != nil {
						return
					}
					if old := d.shelf.Peek(); old != nil {
						v.revision = old.revision + 1
					}
					d.shelf.Set(v)
					if d.query.Peek() == "" && (d.collection.Peek() == nil || d.at.Peek().page != pageLibrary) {
						d.collection.Set(&collected{titles: v.titles})
					}
					d.matchWeek()
					d.matchOpen()
				})
			}
			if !loads.again() {
				return nil
			}
		}
	})
}

func (d *desk) read(ctx context.Context, sort domain.SeriesSort) (*shelf, error) {
	v := &shelf{totals: map[domain.RootID]rootTotal{}}
	if d.App.DownloadsAvailable() {
		v.paths = make(map[string]domain.SeriesID)
	}
	var err error
	if v.cards, err = d.App.Series(ctx, domain.SeriesQuery{Sort: domain.SortRecentWatch}); err != nil {
		return nil, err
	}
	if v.added, err = d.App.Series(ctx, domain.SeriesQuery{Sort: domain.SortRecentAdded, Limit: 24}); err != nil {
		return nil, err
	}
	if v.titles, err = d.App.Collection(ctx, "", sort); err != nil {
		return nil, err
	}
	if v.next, err = d.App.UpNext(ctx, leadMax); err != nil {
		return nil, err
	}
	v.hideInactive()
	if v.pending, err = d.App.Pending(ctx); err != nil {
		return nil, err
	}
	if v.roots, err = d.App.Roots(ctx); err != nil {
		return nil, err
	}
	// A disconnected drive does not explain missing files on other drives.
	away := map[domain.RootID]bool{}
	for _, root := range v.roots {
		if !root.Online {
			away[root.ID] = true
		}
	}
	v.unavailable = make(map[domain.AssetID]domain.FileState)
	v.offlineSeries = make(map[domain.SeriesID]bool)
	add := func(a domain.AssetView, seen map[domain.RootID]bool) {
		if a.Path == "" {
			v.unavailable[a.Asset.ID] = domain.FileMissing
		}
		for _, src := range a.Sources {
			if a.Path == "" && away[src.RootID] {
				v.unavailable[a.Asset.ID] = domain.FileOffline
			}
			t := v.totals[src.RootID]
			t.files++
			if a.Asset.Match == domain.MatchPending {
				t.pending++
			}
			if seen != nil && !seen[src.RootID] {
				seen[src.RootID] = true
				t.series++
			}
			v.totals[src.RootID] = t
		}
	}
	counted := map[domain.AssetID]bool{}
	for _, card := range v.cards {
		eps, err := d.App.Episodes(ctx, card.Series.ID)
		if err != nil {
			return nil, err
		}
		seen := map[domain.RootID]bool{}
		for _, ep := range eps {
			for _, a := range ep.Assets {
				if v.paths != nil && a.Path != "" {
					v.paths[a.Path] = card.Series.ID
				}
				if !counted[a.Asset.ID] {
					counted[a.Asset.ID] = true
					add(a, seen)
				}
				if card.Playable == 0 && !ep.Episode.Kind.Extra() && v.unavailable[a.Asset.ID] == domain.FileOffline {
					v.offlineSeries[card.Series.ID] = true
				}
			}
		}
	}
	for _, a := range v.pending {
		if !counted[a.Asset.ID] {
			add(a, nil)
		}
	}
	return v, nil
}

func (d *desk) set(change func(*settings.Settings)) {
	before := d.prefs.Peek()
	var online bool
	var source string
	err := d.Settings.Update(func(v *settings.Settings) {
		// An earlier revocation can be stricter than what is on disk.
		if d.unsavedConsent.Peek() {
			v.DanmakuOnline, v.Dandanplay = before.DanmakuOnline, before.Dandanplay
		}
		change(v)
		online, source = v.DanmakuOnline, v.Dandanplay
		if v.Metadata != before.Metadata {
			v.MetadataAsked = true
		}
		if v.Artwork != before.Artwork {
			v.ArtworkAsked = true
		}
	})
	v := d.Settings.Get()
	if err != nil {
		d.Logger.Error("save settings", "error", err)
		d.fail("设置未保存，请检查磁盘空间")
		// A failed write must neither grant permission nor undo a revoke.
		saved := v
		v.DanmakuOnline = before.DanmakuOnline && online
		v.Dandanplay = before.Dandanplay
		if !v.DanmakuOnline || source != before.Dandanplay {
			v.Dandanplay = ""
		}
		d.unsavedConsent.Set(v.DanmakuOnline != saved.DanmakuOnline || v.Dandanplay != saved.Dandanplay)
	} else {
		d.unsavedConsent.Set(false)
	}
	// First, for the pages that see the new settings ask for its context.
	if (before.Metadata && before.Artwork) != (v.Metadata && v.Artwork) {
		d.artworkConsent(v.Metadata && v.Artwork)
	}
	d.prefs.Set(v)
	if (before.DanmakuOnline && !v.DanmakuOnline) || (before.Dandanplay == settings.DandanplayKeychain && v.Dandanplay != before.Dandanplay) {
		d.clearDanmakuKeychain()
	}
	if before.Metadata != v.Metadata {
		d.metadataConsent(v.Metadata, true)
	}
}

func (d *desk) open(r route) {
	if r == d.at.Peek() {
		return
	}
	switch now := d.at.Peek(); {
	case r.page == pageSeries:
		d.turn = pageIn // its cover brings it in
		if now.page == pageHome && d.front.at.Peek().series == r.series {
			d.turn = s.Of() // its picture is there already
		}
	case r.page == now.page:
		way := float32(16) // along the filters
		if slices.Index(filters, r.filter) < slices.Index(filters, now.filter) {
			way = -way
		}
		d.turn = from(way, 0)
	case r.page.nested():
		d.turn = from(16, 0)
	case r.page > now.page:
		d.turn = from(0, 20)
	default:
		d.turn = from(0, -20)
	}
	if r.page == pageLibrary {
		if r.filter != d.filter {
			d.scroll("library").ScrollTo(0, 0)
		}
		d.filter = r.filter
	}
	if r.page == pageSchedule {
		_, today := weekOf(time.Now())
		d.day.Set(today)
		if !d.unfolded {
			d.turn = pageIn // the days bring it in
		}
	}
	if r.page.nested() {
		d.trail = append(d.trail, d.at.Peek())
	} else {
		d.trail = nil
		if r.page != pageLibrary {
			d.query.Set("")
		}
		d.explore.seek("")
	}
	d.back.Set(len(d.trail))
	d.at.Set(r)
}

func (d *desk) openSeries(id domain.SeriesID, shelf string) {
	d.open(route{page: pageSeries, series: id, shelf: shelf})
}

// listed stands for a subject that is not in the library where a series is asked
// for. The library itself only gives out positive numbers.
func listed(subject int) domain.SeriesID { return -domain.SeriesID(subject) }

func (d *desk) openListed(e schedule.Entry) {
	d.open(route{page: pageSeries, series: listed(e.ID), entry: e})
}

func (d *desk) scroll(name string) *ui.ScrollState {
	v := d.scrolls[name]
	if v == nil {
		v = ui.NewScrollState()
		d.scrolls[name] = v
	}
	return v
}

// A card can move in two scroll views at once. Use layout destinations,
// excluding the sidebar and toolbar, rather than the animated positions.
type cardSpan struct {
	scroll              *ui.ScrollState
	axis                ui.Orientation
	start, length, room float32
}

func (v cardSpan) reveal(onlyHidden bool) bool {
	if v.scroll == nil || v.room <= 0 || v.start < 0 {
		return false
	}
	offset := v.scroll.X
	if v.axis == ui.Vertical {
		offset = v.scroll.Y
	}
	at := offset()
	if mid := v.start + v.length/2 - at; onlyHidden && mid >= 0 && mid <= v.room {
		return false
	}
	to := min(v.start, max(at, v.start+v.length-v.room))
	if v.axis == ui.Horizontal {
		v.scroll.ScrollTo(to, 0)
	} else {
		v.scroll.ScrollTo(0, to)
	}
	return true
}

// Follow keyboard focus through reflow. Manual scrolling leaves focus
// alone. The first press brings a hidden action back on both axes.
func keepCardVisible(card ui.Element, axes ...func() cardSpan) {
	for _, measure := range axes {
		ui.Watch(func() cardSpan {
			if card.FocusVisible() {
				return measure()
			}
			return cardSpan{}
		}, func(v, _ cardSpan) { v.reveal(false) })
	}
	card.OnKey(func(e ui.KeyEvent) bool {
		if e.Key != ui.KeyEnter && e.Key != ui.KeySpace {
			return false
		}
		revealed := false
		for _, measure := range axes {
			if ui.Untrack(measure).reveal(true) {
				revealed = true
			}
		}
		return revealed || e.Repeat
	})
}

func (d *desk) goBack() {
	if n := len(d.trail); n > 0 {
		r := d.trail[n-1]
		d.trail = d.trail[:n-1]
		d.back.Set(n - 1)
		d.turn = from(-16, 0)
		if d.at.Peek().page == pageSeries {
			d.turn = pageIn // the cover flies back
			if r.page == pageHome {
				d.front.back = true
				if d.front.at.Peek().series == d.at.Peek().series {
					d.turn = s.Of()
				}
			}
		}
		d.at.Set(r)
	}
}

func (d *desk) addFolder(path string) {
	if path == "" {
		return
	}
	d.run(func(ctx context.Context) func() {
		root, err := d.App.AddRoot(ctx, path)
		return func() {
			if err != nil {
				d.Logger.Error("add folder", "error", err)
				d.fail(failure(err))
				return
			}
			d.reload()
			d.scanRoots([]domain.LibraryRoot{root})
		}
	})
}

func (d *desk) scanRoots(roots []domain.LibraryRoot) {
	d.run(func(ctx context.Context) func() {
		d.scans.Lock()
		defer d.scans.Unlock()
		var incomplete, probeFailed bool
		var scanErr error
		for _, root := range roots {
			r, err := d.scanRoot(ctx, root)
			if ctx.Err() != nil {
				return nil
			}
			if err != nil {
				scanErr = err
				d.Logger.Error("scan", "root", root.Path, "error", err)
			}
			for _, p := range r.Problems {
				d.Logger.Warn("scan", "path", p.Path, "error", p.Err)
				if r.Offline {
					continue // the folder already has a persistent notice in the library
				}
				if p.Probe {
					probeFailed = true
				} else {
					incomplete = true
				}
			}
			d.c.Post(d.reload)
		}
		return func() {
			d.scan.Set(nil)
			d.syncMetadata(false)
			d.reload()
			const id = "scan-problem"
			var text string
			switch {
			case scanErr != nil:
				text = failure(scanErr)
			case incomplete:
				text = "部分文件扫描失败，请检查后重新扫描"
			case probeFailed:
				text = "扫描完成，部分文件无法读取时长"
			default:
				d.c.CloseToast(id)
				return
			}
			d.c.AddToast(ui.Toast{ID: id, Title: text, Type: failed, Timeout: failLife})
		}
	})
}

// The caller holds scans until any follow-up library change is complete.
func (d *desk) scanRoot(ctx context.Context, root domain.LibraryRoot) (library.Report, error) {
	var last time.Time
	d.c.Post(func() { d.scan.Set(&scanning{root: root}) })
	return d.App.Scan(ctx, root.ID, func(p library.Progress) {
		// Only what a person can follow reaches the window.
		if now := time.Now(); now.Sub(last) > 80*time.Millisecond {
			last = now
			d.c.Post(func() {
				if d.scan.Peek() != nil {
					d.scan.Set(&scanning{root, p.Processed, p.Discovered, p.Path})
				}
			})
		}
	})
}

// week is the online schedule next to what the library has of it.
type week struct {
	schedule.Week
	owned       map[int]domain.SeriesID
	airing      map[int]app.SeasonEpisode // this week's, of what is owned
	failed      error
	busy        bool
	provisional bool // disk cache during the first refresh, before it can place a shelf on Home
}

func (d *desk) loadWeek(force bool) {
	if !d.prefs.Peek().Schedule {
		if d.stopWeek != nil {
			d.stopWeek()
			d.stopWeek = nil
		}
		d.week.Set(nil)
		return
	}
	var current week
	if old := d.week.Peek(); old != nil {
		if old.busy {
			return
		}
		current = *old
	}
	current.busy = true
	d.week.Set(&current)
	ctx, cancel := context.WithCancel(d.ctx)
	d.stopWeek = cancel
	d.run(func(context.Context) func() {
		w := current.Week
		if w.FetchedAt.IsZero() {
			w, _ = d.Schedule.Cached()
		}
		var failure error
		fetched := false
		if force || !w.Complete() || time.Since(w.FetchedAt) > 12*time.Hour {
			// Keep the last usable calendar on screen while the network catches up.
			if current.FetchedAt.IsZero() && hasBroadcasts(w) {
				cached := d.libraryWeek(ctx, w)
				cached.busy, cached.provisional = true, true
				files := d.cachedCovers(w)
				d.c.Post(func() {
					if ctx.Err() == nil {
						d.takeCovers(files, false)
						d.week.Set(cached)
					}
				})
			}
			fresh, err := d.Schedule.Fetch(ctx)
			if ctx.Err() != nil {
				return nil
			}
			if err == nil {
				w, fetched = fresh, true
			} else {
				d.Logger.Warn("schedule", "error", err)
				failure = err
			}
		}
		v := d.libraryWeek(ctx, w)
		v.failed = failure
		files := d.cachedCovers(w)
		return func() {
			if ctx.Err() != nil {
				return
			}
			cancel()
			d.stopWeek = nil
			d.takeCovers(files, fetched)
			d.week.Set(v)
			d.matchListed(v.owned)
			if force && v.failed != nil && !v.FetchedAt.IsZero() { // else the page itself says so
				d.failAgain("刷新失败，请检查网络", func() { d.loadWeek(true) })
			}
		}
	})
}

func (d *desk) libraryWeek(ctx context.Context, w schedule.Week) *week {
	owned := d.owned(ctx, w)
	return &week{Week: w, owned: owned, airing: d.airings(ctx, w, owned)}
}

func (d *desk) owned(ctx context.Context, w schedule.Week) map[int]domain.SeriesID {
	var names [][]string
	var ids []int
	for _, day := range w.Days {
		for _, e := range day {
			names, ids = append(names, []string{e.Title, e.Original}), append(ids, e.ID)
		}
	}
	out, err := d.App.SeriesOfSubjects(ctx, ids)
	if err != nil {
		d.Logger.Warn("match subjects", "code", domain.CodeOf(err))
		out = map[int]domain.SeriesID{}
	}
	n := 0
	for i, id := range ids {
		if out[id] == 0 {
			ids[n], names[n] = id, names[i]
			n++
		}
	}
	if n == 0 {
		return out
	}
	found, err := d.App.Match(ctx, names[:n])
	if err != nil {
		return out
	}
	for i, id := range found {
		if id != 0 {
			out[ids[i]] = id
		}
	}
	return out
}
