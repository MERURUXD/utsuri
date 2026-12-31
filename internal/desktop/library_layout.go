package desktop

import (
	"cmp"
	"fmt"
	"math"
	"slices"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

// wallLook is the measure of the library page. The covers of the season on air
// are larger than the others.
type wallLook struct {
	compact       bool
	oneSeason     bool
	gutter        float32 // for the name of a season, before its covers
	strip         float32 // for the years, behind them
	covers        float32 // what is left
	gap, row      float32
	above, below  float32 // around the covers of a season
	least         float32 // height of a season, for its name
	now, then     coverSize
	pitch, button float32 // of the years
}

type coverSize struct {
	n    int
	w, h float32
}

const (
	wallText     = 48  // under a cover
	compactRoom  = 820 // a narrower page is set tighter
	usualPoster  = 220 // the size that the covers of the design stand for
	wallBottom   = 40
	wallOverscan = 700 // covers this far outside of the view are ready
)

// The titles are ordered by air date, including the undated group at the
// end. Only set aside space for navigation that is actually on screen.
func wallLookOf(room float32, poster int, titles []app.Title) wallLook {
	l := wallLook{gutter: 128, strip: 64, gap: 16, row: 20, above: 20, below: 28, least: 96, pitch: 36, button: 32}
	now, then := float32(152), float32(112)
	if room < compactRoom {
		l = wallLook{compact: true, gutter: 80, strip: 52, gap: 12, row: 16, above: 16, below: 20, least: 80, pitch: 32, button: 28}
		now, then = 120, 100
	}
	if n := len(titles); n > 0 {
		first, last := quarterOf(titles[0].AirDate), quarterOf(titles[n-1].AirDate)
		if first.year == last.year {
			l.strip = 0
		}
		if first == last {
			l.oneSeason = true
			l.gutter, l.above = 0, 8
			now, then = 152, 152
		}
	}
	l.covers = max(room-l.gutter-l.strip, 120)
	k := float32(poster) / usualPoster
	fit := func(want float32) coverSize {
		// Covers fill the row, so they grow or shrink a little to fit.
		n := max(1, int(math.Round(float64((l.covers+l.gap)/(want*k+l.gap)))))
		w := (l.covers - l.gap*float32(n-1)) / float32(n)
		return coverSize{n, w, float32(math.Round(float64(w * 1.5)))}
	}
	l.now, l.then = fit(now), fit(then)
	return l
}

// titleID is the series of a title, or stands for the subject of one without
// files.
func titleID(t app.Title) domain.SeriesID {
	if t.Card.Series.ID == 0 {
		return listed(t.Subject().ID)
	}
	return t.Card.Series.ID
}

type wallItem struct {
	id      domain.SeriesID
	title   app.Title
	caption caption
	current bool // of the season on air
	x, y    float32
	size    coverSize
}

type wallSection struct {
	quarter     quarter
	current     bool
	summary     string
	top, height float32
	items       []wallItem
}

type wallLayout struct {
	wallLook
	sections []wallSection
	height   float32
}

// layWall sets titles, which come newest first, season by season.
func layWall(titles []app.Title, captions func(app.Title) caption, look wallLook, now quarter, filter domain.SeriesFilter) wallLayout {
	out := wallLayout{wallLook: look}
	for _, t := range titles {
		q := quarterOf(t.AirDate)
		if n := len(out.sections); n == 0 || out.sections[n-1].quarter != q {
			out.sections = append(out.sections, wallSection{quarter: q, current: q == now})
		}
		sec := &out.sections[len(out.sections)-1]
		size := look.then
		if sec.current {
			size = look.now
		}
		sec.items = append(sec.items, wallItem{id: titleID(t), title: t, caption: captions(t), current: sec.current, size: size})
	}
	for i := range out.sections {
		sec := &out.sections[i]
		slices.SortStableFunc(sec.items, func(a, b wallItem) int { return cmp.Compare(a.caption.rank, b.caption.rank) })
		fresh, seen := 0, 0
		for n := range sec.items {
			v := &sec.items[n]
			v.x = look.gutter + float32(n%v.size.n)*(v.size.w+look.gap)
			v.y = look.above + float32(n/v.size.n)*(v.size.h+wallText+look.row)
			fresh += int(number01(v.caption.rank == rankFresh))
			seen += int(number01(v.title.Stage == domain.FilterWatched))
		}
		n := len(sec.items)
		switch {
		case sec.current && fresh > 0:
			sec.summary = fmt.Sprintf("%d 部有新集", fresh)
		case seen == n && filter != domain.FilterWatched:
			sec.summary = fmt.Sprintf("%d 部，都看完", n)
		default:
			sec.summary = fmt.Sprintf("%d 部", n)
		}
		last := sec.items[n-1]
		sec.top = out.height
		sec.height = look.above + max(last.y-look.above+last.size.h+wallText, look.least) + look.below
		out.height += sec.height
	}
	return out
}

func (v wallLayout) section(q quarter) (wallSection, bool) {
	i := slices.IndexFunc(v.sections, func(s wallSection) bool { return s.quarter == q })
	if i < 0 {
		return wallSection{}, false
	}
	return v.sections[i], true
}

// years lists what the strip leads to. 0 stands for no date.
func (v wallLayout) years() []int {
	var out []int
	for _, sec := range v.sections {
		if n := len(out); n == 0 || out[n-1] != sec.quarter.year {
			out = append(out, sec.quarter.year)
		}
	}
	return out
}

func (v wallLayout) yearTop(year int) float32 {
	for _, sec := range v.sections {
		if sec.quarter.year == year {
			return sec.top
		}
	}
	return 0
}

// yearAt is the year that shows with the page scrolled to y of end.
func (v wallLayout) yearAt(y, end float32) int {
	year := 0
	for i, sec := range v.sections {
		if i == 0 || sec.top <= y+60 || end > 0 && y >= end-1 {
			year = sec.quarter.year
		}
	}
	return year
}

// beside finds the title that an arrow key leads to: 0 for none.
func (v wallLayout) beside(id domain.SeriesID, dx, dy int) domain.SeriesID {
	type spot struct {
		id   domain.SeriesID
		x, y float32
	}
	var all []spot
	at := -1
	for _, sec := range v.sections {
		for _, it := range sec.items {
			if it.id == id {
				at = len(all)
			}
			all = append(all, spot{it.id, it.x + it.size.w/2, sec.top + it.y})
		}
	}
	if at < 0 {
		return 0
	}
	if dx != 0 {
		if at+dx < 0 || at+dx >= len(all) {
			return 0
		}
		return all[at+dx].id
	}
	from, best := all[at], -1
	for i := at + dy; i >= 0 && i < len(all); i += dy {
		if all[i].y == from.y {
			continue
		}
		if best >= 0 && all[i].y != all[best].y {
			break
		}
		if best < 0 || math.Abs(float64(all[i].x-from.x)) < math.Abs(float64(all[best].x-from.x)) {
			best = i
		}
	}
	if best < 0 {
		return 0
	}
	return all[best].id
}
