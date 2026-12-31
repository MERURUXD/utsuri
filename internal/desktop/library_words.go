package desktop

import (
	"fmt"
	"strconv"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

type captionTone uint8

const (
	captionQuiet captionTone = iota
	captionCall              // something to watch or to choose
	captionTrouble
)

// Titles of one season stand in this order.
const (
	rankFresh = iota // a new episode can be watched
	rankOffer        // releases wait for a choice
	rankAwaited
	rankRest
)

// caption is the line under a cover: the one thing there is to know now.
type caption struct {
	text string
	tone captionTone
	rank int
	play string // on the button over the cover, "" when nothing is left to play
}

func (d *desk) captionOf(t app.Title) caption {
	out := d.captionText(t)
	c := t.Card
	if c.Playable > 0 {
		switch {
		case t.Stage == domain.FilterWatched:
			out.play = "重看"
		case len(t.Ready) > 0 && c.Next != nil:
			out.play = episodeName(*c.Next)
		}
	}
	return out
}

func (d *desk) captionText(t app.Title) caption {
	c := t.Card
	if hiddenTitle(t) || c.Series.ID == 0 && t.Follow == nil {
		if label := collectionName(titleKind(t)); label != "" {
			return caption{text: label, rank: rankRest}
		}
	}
	if n := len(t.Ready); n > 0 && (t.Upcoming != nil || t.Follow != nil && !t.Follow.Paused && t.Stage == domain.FilterWatching) {
		text := fmt.Sprintf("%d 集可以看", n)
		if n == 1 {
			text = episodeName(t.Ready[0]) + "可以看"
		}
		return caption{text: text, tone: captionCall, rank: rankFresh}
	}
	if t.Follow != nil {
		if v, ok := d.followCaption(*t.Follow); ok {
			return v
		}
	}
	if e := t.Upcoming; e != nil {
		return caption{text: airsOn(e.Number, e.AirDate), rank: rankAwaited}
	}
	switch {
	case t.Stage == domain.FilterWatched:
		year := c.Series.Year
		if q := quarterOf(t.AirDate); q.known() {
			year = q.year
		}
		if year == 0 {
			return caption{text: "看完", rank: rankRest}
		}
		return caption{text: "看完　" + strconv.Itoa(year), rank: rankRest}
	case c.Episodes == 0:
		return caption{text: "等待更新", rank: rankAwaited}
	case t.Stage == domain.FilterUnwatched:
		return caption{text: "未看", rank: rankRest}
	}
	return caption{text: fmt.Sprintf("%d / %d", c.Watched, c.Episodes+t.Missing), rank: rankRest}
}

// followCaption has nothing to say of a follow that knows of no episode to
// come.
func (d *desk) followCaption(f domain.Follow) (caption, bool) {
	if f.Paused {
		return caption{text: "已暂停", rank: rankAwaited}, true
	}
	if o := d.offerOf(f); o != nil {
		text := "有资源待选择"
		switch {
		case o.corrected:
			text = "第 " + number(o.episode) + " 集有修正版"
		case o.episode > 0:
			text = "第 " + number(o.episode) + " 集待选择"
		}
		return caption{text: text, tone: captionCall, rank: rankOffer}, true
	}
	// A disk that is away shows on the covers, and is no failure of a check.
	if f.Code != "" && f.Code != domain.CodeOpenFailed && !d.awayRoot(f) {
		return caption{text: "检查更新失败", tone: captionTrouble, rank: rankAwaited}, true
	}
	for _, v := range []struct {
		is   func(domain.FollowEpisode) bool
		text func(domain.FollowEpisode) string
	}{
		{d.App.FollowLate, func(e domain.FollowEpisode) string { return "第 " + number(e.Number) + " 集迟迟未更新" }},
		{d.App.FollowAired, func(e domain.FollowEpisode) string { return "等待发布第 " + number(e.Number) + " 集" }},
		{func(e domain.FollowEpisode) bool { return followAirDate(e.AirDate) != "" }, func(e domain.FollowEpisode) string { return airsOn(e.Number, e.AirDate) }},
	} {
		if e, ok := firstFollowEpisode(f.Episodes, func(e domain.FollowEpisode) bool { return e.State == domain.FollowWaiting && v.is(e) }); ok {
			return caption{text: v.text(e), rank: rankAwaited}, true
		}
	}
	return caption{}, false
}

func airsOn(n float64, date string) string {
	return "第 " + number(n) + " 集　" + followAirDate(date)
}

// offerOf finds what a follow leaves to the user, whatever else there is to
// say of it.
func (d *desk) offerOf(f domain.Follow) *followOffer {
	f.Paused, f.Code = false, ""
	return d.followStatus(f, nil).offer
}

func (d *desk) awayRoot(f domain.Follow) bool {
	v := d.shelf.Get()
	if v == nil || f.Root == "" {
		return false
	}
	root, ok := downloadRoot(v.roots, f.Root)
	return ok && !root.Online
}
