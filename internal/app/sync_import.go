package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"time"

	"utsuri/internal/domain"
)

// The preview binds consent to this account and exactly the offline values
// shown. It never treats a downloaded file as a collection or an absent watch
// as an explicit request to clear progress.
func (a *App) importPlan(ctx context.Context) (domain.ImportPreview, []domain.SyncRecord, error) {
	var p domain.ImportPreview
	me, ok, err := a.Account(ctx)
	if err != nil || !ok {
		return p, nil, err
	}
	state, err := a.SyncState(ctx, me.ID)
	if err != nil || state.Imported || state.Full.IsZero() {
		return p, nil, err
	}
	if _, err = a.collectWatch(ctx, 0, domain.SyncOptions{}); err != nil {
		return p, nil, err
	}
	local, err := a.SyncRecords(ctx, 0, false)
	if err != nil {
		return p, nil, err
	}
	p.Account = me.ID
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, r := range local {
		if err = enc.Encode(r); err != nil {
			return p, nil, err
		}
		other, err := a.SyncRecord(ctx, me.ID, r.Subject.ID)
		if err != nil {
			return p, nil, err
		}
		if r.Status.Value != 0 && r.Status.Value != other.Status.Value {
			p.Subjects++
			if other.Status.Value != 0 && !r.Status.Auto {
				p.Conflicts++
			}
		}
		if r.Score.Value != 0 && r.Score.Value != other.Score.Value {
			p.Ratings++
			if other.Score.Value != 0 {
				p.Conflicts++
			}
		}
		for id, ep := range r.Episodes {
			if dst := other.Episodes[id]; ep.Value == 2 && (dst == nil || dst.Value != 2) {
				p.Episodes++
			}
		}
	}
	copy(p.Digest[:], h.Sum(nil))
	return p, local, nil
}

func (a *App) ImportPreview(ctx context.Context) (domain.ImportPreview, error) {
	p, _, err := a.importPlan(ctx)
	return p, err
}

func importField(dst *domain.SyncValue, src domain.SyncValue, now time.Time) {
	if src.Value == 0 || dst.Value == src.Value || dst.Dirty {
		return
	}
	if dst.Value != 0 && src.Auto {
		return
	}
	old := dst.Value
	setValue(dst, src.Value, src.Auto, now)
	if old != 0 {
		dst.Conflict = &old
	}
}

func (a *App) ConfirmImport(ctx context.Context, preview domain.ImportPreview, accept bool) error {
	select {
	case a.syncGate <- struct{}{}:
		defer func() { <-a.syncGate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	p, rows, err := a.importPlan(ctx)
	if err != nil {
		return err
	}
	if p.Account == 0 || preview != p {
		return domain.E(domain.CodeConflict, "import preview changed", nil)
	}
	if accept {
		byID := map[int]domain.SyncRecord{}
		var ids []int
		for _, r := range rows {
			ids = append(ids, r.Subject.ID)
			byID[r.Subject.ID] = r
		}
		now := a.d.Clock()
		err = a.EditSync(ctx, p.Account, ids, 0, func(r *domain.SyncRecord) {
			src := byID[r.Subject.ID]
			if r.Subject.Title == "" {
				r.Subject = src.Subject
			}
			importField(&r.Status, src.Status, now)
			importField(&r.Score, src.Score, now)
			for id, e := range src.Episodes {
				if e.Value != 2 {
					continue
				}
				dst := r.Episodes[id]
				if dst == nil {
					dst = &domain.SyncedEpisode{}
					r.Episodes[id] = dst
				}
				if !dst.Dirty {
					dst.Local = e.Local
				}
				importField(&dst.SyncValue, e.SyncValue, now)
			}
		})
		if err != nil {
			return err
		}
	}
	err = a.updateStatus(ctx, p.Account, func(s *domain.SyncStatus) { s.Imported = true })
	if err == nil {
		a.wakeSync()
	}
	return err
}
