package desktop

import (
	"context"
	"slices"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
)

// artNeed is a picture that a page shows of a series: the still of an episode,
// or with episode 0 what stands for the series as a whole.
type artNeed struct {
	series  domain.SeriesID
	episode domain.EpisodeID
}

func (d *desk) picturesOf(id domain.SeriesID) *ui.Signal[*domain.Artwork] {
	v := d.pictures[id]
	if v == nil {
		v = ui.NewSignal(&domain.Artwork{})
		d.pictures[id] = v
	}
	return v
}

// artOf is the artwork of a series for pages other than its own. It holds what
// followArt has found so far; never change it.
func (d *desk) artOf(id domain.SeriesID) *domain.Artwork { return d.picturesOf(id).Get() }

// followArt finds the pictures a page needs while it shows, the first ones
// first. Local ones come at once; others are fetched while the user agrees.
func (d *desk) followArt(needs func() []artNeed) {
	type key struct {
		needs    []artNeed
		on       bool
		revision int // another subject may be linked by now
	}
	ui.WatchFunc(func() key {
		p := d.prefs.Get()
		k := key{needs: needs(), on: p.Metadata && p.Artwork && d.calls.artworkAvailable()}
		if v := d.shelf.Get(); v != nil {
			k.revision = v.revision
		}
		return k
	}, func(k, _ key) {
		ctx, cancel := context.WithCancel(d.ctx)
		ui.OnCleanup(cancel)
		var online context.Context
		if k.on && d.artwork.ctx != nil {
			online, cancel = context.WithCancel(d.artwork.ctx)
			ui.OnCleanup(cancel)
		}
		d.findArt(ctx, online, k.needs)
	}, func(a, b key) bool {
		return a.on == b.on && a.revision == b.revision && slices.Equal(a.needs, b.needs)
	})
}

// findArt reads and, unless online is nil, fetches. Both contexts end when the
// page no longer needs the pictures, and online also when the user withdraws.
func (d *desk) findArt(ctx, online context.Context, needs []artNeed) {
	var order []domain.SeriesID
	episodes := map[domain.SeriesID][]domain.EpisodeID{}
	for _, n := range needs {
		if n.series <= 0 {
			continue
		}
		if !slices.Contains(order, n.series) {
			order = append(order, n.series)
		}
		if n.episode != 0 {
			episodes[n.series] = append(episodes[n.series], n.episode)
		}
	}
	var next atomic.Int32
	for range min(3, len(order)) {
		d.run(func(context.Context) func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= len(order) || ctx.Err() != nil {
					return nil
				}
				d.findSeriesArt(ctx, online, order[i], episodes[order[i]])
			}
		})
	}
}

func (d *desk) findSeriesArt(ctx, online context.Context, id domain.SeriesID, episodes []domain.EpisodeID) {
	var art domain.Artwork
	show := func() {
		v := art
		d.c.Post(func() {
			if ctx.Err() == nil {
				d.picturesOf(id).Set(&v)
			}
		})
	}
	read := func() bool {
		found, err := d.calls.artwork(ctx, id)
		if err != nil {
			if ctx.Err() == nil {
				d.Logger.Warn("read artwork", "series", id, "code", domain.CodeOf(err))
			}
			return false
		}
		art = found
		show()
		return true
	}
	if !read() || online == nil {
		return
	}
	changed, err := d.calls.fetchArtwork(online, id)
	if err != nil && online.Err() == nil {
		d.Logger.Warn("fetch artwork", "series", id, "code", domain.CodeOf(err))
	}
	if changed && !read() {
		return
	}
	for _, ep := range episodes {
		if online.Err() != nil {
			return
		}
		if art.Stills[ep].File != "" {
			continue
		}
		st, err := d.calls.fetchStill(online, id, ep)
		if err != nil {
			if online.Err() == nil {
				d.Logger.Warn("fetch still", "series", id, "episode", ep, "code", domain.CodeOf(err))
			}
			continue
		}
		if st.File != "" {
			art.Stills = with(art.Stills, ep, st)
			show()
		}
	}
}
