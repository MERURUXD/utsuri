package desktop

import (
	"slices"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

func collectionName(kind domain.CollectionType) string {
	switch kind {
	case domain.Wish:
		return "想看"
	case domain.Doing:
		return "在看"
	case domain.Done:
		return "看过"
	case domain.OnHold:
		return "搁置"
	case domain.Dropped:
		return "抛弃"
	}
	return ""
}

// The newest collected season represents a title on the wall.
func titleKind(t app.Title) domain.CollectionType {
	if len(t.Collections) > 0 {
		return t.Collections[0].Type
	}
	return domain.Uncollected
}

func hiddenTitle(t app.Title) bool {
	k := titleKind(t)
	return k == domain.OnHold || k == domain.Dropped
}

// Keep the full catalog for lookups, but omit paused and dropped titles
// from the home page, including the continue-watching queue.
func (v *shelf) hideInactive() {
	for _, t := range v.titles {
		if id := t.Card.Series.ID; id > 0 && hiddenTitle(t) {
			if v.hidden == nil {
				v.hidden = make(map[domain.SeriesID]bool)
			}
			v.hidden[id] = true
		}
	}
	if len(v.hidden) == 0 {
		return
	}
	v.added = slices.DeleteFunc(v.added, func(c domain.SeriesCard) bool { return v.hidden[c.Series.ID] })
	v.next = slices.DeleteFunc(v.next, func(it domain.ContinueItem) bool { return it.Series != nil && v.hidden[it.Series.ID] })
}
