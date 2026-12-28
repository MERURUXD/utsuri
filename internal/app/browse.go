package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"utsuri/internal/domain"
)

const (
	browseAge    = 12 * time.Hour
	browseOldAge = 7 * 24 * time.Hour   // of a season long over, where little moves
	browseRecent = 100 * 24 * time.Hour // how long a season is not over
)

// Browse asks Bangumi anew, for count subjects or a few more.
func (a *App) Browse(ctx context.Context, q domain.SubjectQuery, count int) (domain.SubjectList, error) {
	if a.d.Bangumi == nil {
		return domain.SubjectList{}, offlineMetadata()
	}
	list := domain.SubjectList{}
	for offset := 0; ; offset = list.Next {
		page, err := a.d.Bangumi.Browse(ctx, q, offset)
		if err != nil {
			return domain.SubjectList{}, err
		}
		list = joined(list, page)
		if list.Next == 0 || len(list.Items) >= count {
			break
		}
	}
	list.FetchedAt = a.d.Clock()
	a.saveBrowsed(q, list)
	return list, nil
}

// BrowseMore reads the page after list. When the answer changed since, the
// places moved: then all of it is read again, so that nothing is left out.
func (a *App) BrowseMore(ctx context.Context, q domain.SubjectQuery, list domain.SubjectList) (domain.SubjectList, error) {
	if a.d.Bangumi == nil {
		return list, offlineMetadata()
	}
	if list.Next == 0 {
		return list, nil
	}
	page, err := a.d.Bangumi.Browse(ctx, q, list.Next)
	if err != nil {
		return list, err
	}
	if page.Total != list.Total {
		fresh, err := a.Browse(ctx, q, len(list.Items)+1)
		if err != nil {
			return list, err
		}
		return fresh, nil
	}
	out := joined(list, page)
	out.FetchedAt = list.FetchedAt
	a.saveBrowsed(q, out)
	return out, nil
}

// joined appends what is new in page.
func joined(list, page domain.SubjectList) domain.SubjectList {
	out := domain.SubjectList{Next: page.Next, Total: page.Total}
	seen := map[int]bool{}
	for _, items := range [][]domain.SubjectBrief{list.Items, page.Items} {
		for _, v := range items {
			if !seen[v.ID] {
				seen[v.ID] = true
				out.Items = append(out.Items, v)
			}
		}
	}
	return out
}

// Browsed is the last answer to q, without asking anyone. What the user
// searched for is not kept.
func (a *App) Browsed(q domain.SubjectQuery) (domain.SubjectList, bool) {
	path := a.browseFile(q)
	if path == "" {
		return domain.SubjectList{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return domain.SubjectList{}, false
	}
	var list domain.SubjectList
	if err := json.Unmarshal(data, &list); err != nil || list.FetchedAt.IsZero() {
		return domain.SubjectList{}, false
	}
	return list, true
}

// BrowseDue says that list is worth reading again.
func (a *App) BrowseDue(q domain.SubjectQuery, list domain.SubjectList) bool {
	now, age := a.d.Clock(), browseAge
	if until, err := time.Parse(time.DateOnly, q.Until); err == nil && now.Sub(until) > browseRecent {
		age = browseOldAge
	}
	return now.Sub(list.FetchedAt) > age
}

func (a *App) browseFile(q domain.SubjectQuery) string {
	if a.d.BrowseDir == "" || q.Text != "" {
		return ""
	}
	key, err := json.Marshal(q)
	if err != nil {
		return ""
	}
	return filepath.Join(a.d.BrowseDir, fmt.Sprintf("%x.json", sha256.Sum256(key)))
}

// What could not be saved is only asked for again another time.
func (a *App) saveBrowsed(q domain.SubjectQuery, list domain.SubjectList) {
	path := a.browseFile(q)
	if path == "" {
		return
	}
	data, err := json.Marshal(list)
	if err == nil {
		err = writeCover(path, data)
	}
	if err != nil {
		a.d.Logger.Warn("save season", "error", err)
	}
}
