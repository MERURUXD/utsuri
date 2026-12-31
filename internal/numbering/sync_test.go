package numbering

import (
	"slices"
	"testing"

	"utsuri/internal/domain"
)

func checkTarget(t *testing.T, places Map, v domain.EpisodeView, subject, episode int) {
	t.Helper()
	s, e, ok := places.SyncTarget(v)
	if ok != (subject != 0) || s != subject || e != episode {
		t.Fatalf("local %d: got (%d,%d,%t), want (%d,%d)", v.Episode.ID, s, e, ok, subject, episode)
	}
}

func TestSyncTarget(t *testing.T) {
	m := series(2, link(2, 7, 2, 3, "2020-01-01"), link(2, 8, 2, 1, "2021-01-01"))
	m.More[1].Episodes[0].ID = 801
	v := episode(4, 2, 3)
	v.Episode.Origin = domain.OriginManual
	v.Assets = make([]domain.AssetView, 2)
	checkTarget(t, New(m, []domain.EpisodeView{v}), v, 0, 0) // also the first of season two
	v.Episode.Absolute = new(5.0)
	places := New(m, []domain.EpisodeView{v, v})
	checkTarget(t, places, v, 8, 801)
	if p := places.Episodes([]domain.EpisodeView{v, v})[4]; p.Subject != 8 {
		t.Fatalf("multiple versions lost the title: %+v", p)
	}
	checkTarget(t, places, episode(5, 2, 1), 0, 0) // not in the snapshot
	*v.Episode.Number = 1
	checkTarget(t, places, v, 0, 0) // since corrected
	v = episode(6, 0, 5)
	checkTarget(t, New(m, []domain.EpisodeView{v}), v, 8, 801)
	v.Episode.Number, v.Episode.Absolute = nil, new(3.0)
	checkTarget(t, New(m, []domain.EpisodeView{v}), v, 7, 1)
}

func TestSyncTargetUnknownSeasonLength(t *testing.T) {
	m := series(3, link(2, 7, 2, 1, "2021-01-01"))
	m.Subject.Episodes = 0 // Only the first three episodes are listed so far.
	v := episode(4, 0, 4)
	places := New(m, []domain.EpisodeView{v})
	checkTarget(t, places, v, 0, 0)
	if got := places.Whole(7, 1); got != 0 {
		t.Fatalf("inferred season two starts at %v", got)
	}

	first := m
	first.More = nil
	if got := Missing(first, []domain.EpisodeView{v}); got != 0 {
		t.Fatalf("inferred missing season %d", got)
	}

	local := episode(5, 2, 1)
	checkTarget(t, New(m, []domain.EpisodeView{local}), local, 7, 1)
	m.More[0].Episodes = list(2, 4) // Explicit series numbering is still usable.
	checkTarget(t, New(m, []domain.EpisodeView{v}), v, 7, 1)
}

func TestSyncTargetRejectsSharedClaims(t *testing.T) {
	m := series(2, link(2, 7, 2, 3, ""))
	for _, other := range []domain.EpisodeView{episode(2, 2, 1), episode(2, 2, 3), episode(2, 0, 3)} {
		eps := []domain.EpisodeView{episode(1, 2, 1), other, episode(3, 2, 2)}
		for range 2 {
			places := New(m, eps)
			for _, v := range eps {
				if v.Episode.ID == 3 {
					checkTarget(t, places, v, 7, 2)
				} else {
					checkTarget(t, places, v, 0, 0)
				}
			}
			slices.Reverse(eps)
		}
	}
	// A doubtful episode can claim either reading.
	m = series(2, link(2, 7, 4, 3, ""))
	eps := []domain.EpisodeView{episode(1, 2, 3), episode(2, 2, 1), episode(3, 0, 5)}
	places := New(m, eps)
	for _, v := range eps {
		checkTarget(t, places, v, 0, 0)
	}
}

func TestSyncTargetRequiresKnownRegularEpisode(t *testing.T) {
	for name, alter := range map[string]func(*domain.Metadata, *domain.EpisodeView){
		"no local ID":         func(_ *domain.Metadata, v *domain.EpisodeView) { v.Episode.ID = 0 },
		"no subject":          func(m *domain.Metadata, _ *domain.EpisodeView) { m.Subject.ID = 0 },
		"no episode":          func(m *domain.Metadata, _ *domain.EpisodeView) { m.Episodes[0].ID = 0 },
		"duplicate remote ID": func(m *domain.Metadata, _ *domain.EpisodeView) { m.Episodes[1].ID = 1 },
		"duplicate number":    func(m *domain.Metadata, _ *domain.EpisodeView) { m.Episodes[1].Number = 1 },
		"remote extra":        func(m *domain.Metadata, _ *domain.EpisodeView) { m.Episodes[0].Kind = domain.EpisodeSpecial },
		"local extra":         func(_ *domain.Metadata, v *domain.EpisodeView) { v.Episode.Kind = domain.EpisodeOAD },
		"another series":      func(m *domain.Metadata, v *domain.EpisodeView) { m.SeriesID = 1; v.Episode.SeriesID = 2 },
		"season zero":         func(_ *domain.Metadata, v *domain.EpisodeView) { v.Season.Number = new(0) },
		"broken season reference": func(_ *domain.Metadata, v *domain.EpisodeView) {
			v.Season, v.Episode.SeasonID = nil, new(domain.SeasonID(4))
		},
		"unlinked season": func(m *domain.Metadata, v *domain.EpisodeView) {
			m.Origin = domain.OriginManual
			v.Season.Number, v.Episode.Absolute = new(3), new(1.0)
		},
		"contradiction": func(_ *domain.Metadata, v *domain.EpisodeView) { v.Episode.Absolute = new(2.0) },
	} {
		t.Run(name, func(t *testing.T) {
			m, v := series(2), episode(1, 1, 1)
			alter(&m, &v)
			checkTarget(t, New(m, []domain.EpisodeView{v}), v, 0, 0)
		})
	}
}
