package desktop

import (
	"context"
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"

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

func (d *desk) seriesSubject(id domain.SeriesID) domain.Subject {
	if v := d.shelf.Peek(); v != nil && id > 0 {
		for _, t := range v.titles {
			if t.Card.Series.ID == id {
				return t.Subject()
			}
		}
	}
	return domain.Subject{}
}

func (d *desk) collectedAs(id int) domain.CollectionType {
	if v := d.shelf.Peek(); v != nil {
		for _, t := range v.titles {
			for _, c := range t.Collections {
				if c.Subject.ID == id {
					return c.Type
				}
			}
		}
	}
	return domain.Uncollected
}

func (d *desk) showMenu(v *ui.Store[show]) func(*ui.Menu) {
	return func(m *ui.Menu) {
		var actions actionMenu
		d.collectionItems(&actions, func() domain.Subject { return entrySubject(v.Peek().entry) })
		actions.appendTo(m)
	}
}

func (d *desk) seasonCollectionMenu(m *actionMenu, v *detail, tab int) {
	if tab < 0 || tab >= len(v.seasons) {
		d.collectionMenu(m, v.meta.Subject)
		return
	}
	parts := v.seasons[tab].Subjects
	// A split season can have independent marks, just like separate seasons.
	for i, sub := range parts {
		if len(parts) == 1 {
			d.collectionMenu(m, sub)
			return
		}
		m.submenu(fmt.Sprintf("第 %d 部分 · %s", i+1, sub.Title), func(m *actionMenu) {
			d.collectionItems(m, func() domain.Subject { return sub })
		})
	}
}

func (d *desk) collectionMenu(m *actionMenu, sub domain.Subject) {
	if sub.ID <= 0 {
		return
	}
	m.submenu("收藏状态", func(m *actionMenu) {
		d.collectionItems(m, func() domain.Subject { return sub })
	}).note = collectionName(d.collectedAs(sub.ID))
}

func (d *desk) collectionItems(m *actionMenu, subject func() domain.Subject) {
	id := subject().ID
	current := d.collectedAs(id)
	account := d.account.Peek().me.ID
	for _, kind := range []domain.CollectionType{domain.Wish, domain.Doing, domain.Done, domain.OnHold, domain.Dropped} {
		label := collectionName(kind)
		m.choice(label, current == kind, d.savingCollection[id], func() {
			// Details can finish loading while the menu is open.
			sub := subject()
			if sub.ID == id && d.account.Peek().me.ID == account && !d.savingCollection[id] && kind != current {
				d.markCollection(sub, kind)
			}
		})
	}
}

func (d *desk) markCollection(sub domain.Subject, kind domain.CollectionType) {
	if d.savingCollection == nil {
		d.savingCollection = make(map[int]bool)
	}
	d.savingCollection[sub.ID] = true
	owner, loads := d.account.Peek().me.ID, d.loads
	d.run(func(ctx context.Context) func() {
		err := d.App.SetCollection(app.ForAccount(ctx, owner), sub, kind)
		return func() {
			if loads != d.loads || owner != d.account.Peek().me.ID {
				return
			}
			delete(d.savingCollection, sub.ID)
			if err != nil {
				d.Logger.Warn("set collection", "code", domain.CodeOf(err))
				d.fail(failure(err))
				return
			}
			d.reloadCollections()
		}
	})
}
