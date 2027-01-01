package desktop

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

// The same season can be split across several independently published
// Bangumi subjects. Never send the first subject's aliases for another part.
func (v *detail) downloadPart(sub domain.Subject) domain.SeasonSubject {
	season := v.meta.Season
	// A calendar entry has no local season. Its presentation uses a
	// single tab numbered one even for titles like "Sky 第二季". Leave
	// that case to the same title-based lookup used by the header.
	if season == 0 && v.entry == nil {
		for _, sn := range v.seasons {
			if slices.ContainsFunc(sn.Subjects, func(s domain.Subject) bool { return s.ID == sub.ID }) {
				season = sn.Number
				break
			}
		}
	}
	if sub.ID == v.meta.Subject.ID {
		sub.Title = cmp.Or(sub.Title, v.card.Series.Title)
		sub.Original = cmp.Or(sub.Original, v.card.Series.OriginalTitle)
		if len(sub.Aliases) == 0 {
			sub.Aliases = v.card.Series.Aliases
		}
		return domain.SeasonSubject{Season: season, Subject: sub, Episodes: v.meta.Episodes}
	}
	for _, part := range v.meta.More {
		if part.Subject.ID == sub.ID {
			return part
		}
	}
	return domain.SeasonSubject{Subject: sub}
}

func (d *desk) seasonDownloadButton(v *detail, index int) {
	var parts []domain.Subject
	switch {
	case v.meta.Subject.ID > 0 && (len(v.seasons) == 0 || v.meta.Subject.Kind == domain.SeriesMovie && len(v.seasons) == 1):
		parts = []domain.Subject{v.meta.Subject}
	case index >= 0 && index < len(v.seasons):
		parts = v.seasons[index].Subjects
	}
	switch len(parts) {
	case 0:
		return
	case 1:
		iconButton("下载", iconDownload, 44, func() { d.showDownloadChoices(v.downloadPart(parts[0]), 0) })
	default:
		iconButton("下载", iconDownload, barHeight, nil).Menu(func(m *ui.Menu) {
			for i, sub := range parts {
				label := fmt.Sprintf("第 %d 部分 · %s", i+1, sub.Title)
				m.Item(label).OnClick(func() { d.showDownloadChoices(v.downloadPart(sub), 0) })
			}
		})
	}
}

func (d *desk) episodeDownloadButton(v *detail, ep app.SeasonEpisode, a *domain.AssetView) {
	id := ep.Online.ID
	if a != nil || !ep.Aired || id <= 0 || ep.Online.Kind != domain.EpisodeRegular || d.App == nil || !d.App.DownloadsAvailable() {
		return
	}
	if ep.Local != nil && len(ep.Local.Assets) > 0 && slices.ContainsFunc(ep.Local.Assets, func(asset domain.AssetView) bool {
		shelf := d.shelf.Peek()
		return shelf == nil || shelf.unavailable[asset.Asset.ID] != domain.FileMissing
	}) {
		return
	}
	var target domain.SeasonSubject
	for _, season := range v.seasons {
		for _, sub := range season.Subjects {
			part := v.downloadPart(sub)
			for _, e := range part.Episodes {
				if e.ID != id {
					continue
				}
				if target.Subject.ID != 0 {
					return
				}
				target = part
			}
		}
	}
	if target.Subject.ID <= 0 {
		return
	}
	queued := func() bool {
		return slices.ContainsFunc(d.downloads.list.Get().items, func(dl domain.Download) bool {
			return dl.Subject == target.Subject.ID && dl.EpisodeID == id && !dl.FailedTransfer()
		})
	}
	label := "下载" + episodeDisplayName(ep)
	iconButton(label, iconDownload, 32, func() { d.showDownloadChoices(target, id) }).Disabled(queued).Description(func() string {
		if queued() {
			return "已在下载列表中"
		}
		return episodeDisplayTitle(ep, v)
	})
}
