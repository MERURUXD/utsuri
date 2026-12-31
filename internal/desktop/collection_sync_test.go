package desktop

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/bangumi"
	"utsuri/internal/domain"
)

func TestSettingsImportPreviewChanged(t *testing.T) {
	ctx := t.Context()
	r := newRig(t)
	d := r.desk
	drainDownloads(r)
	// Keep the offline library open to change it behind the displayed preview.
	add := func(id int, title string) {
		t.Helper()
		if err := r.app.SetCollection(ctx, domain.Subject{ID: id, Title: title}, domain.Wish); err != nil {
			t.Fatal(err)
		}
	}
	add(52, "云海")
	f := &accountFake{data: []byte(`{"Account":{"ID":42,"Name":"晴空"},"Access":"test","Refresh":"test"}`)}
	d.App = app.New(app.Deps{Catalog: r.app.Catalog, Vault: f, OAuth: bangumi.OAuth{ClientID: "id", ClientSecret: "test", Transport: f}})
	for _, owner := range []int{42, 43} {
		if err := d.App.SaveSyncState(ctx, owner, domain.SyncStatus{Full: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	w := ui.NewTester(d.SettingsView, 560, 480)
	defer w.Close()
	draw := func() {
		for range 4 {
			d.requests.Wait()
			r.Advance(100 * time.Millisecond)
			w.Advance(100 * time.Millisecond)
		}
	}
	draw()
	tab := func(name string) {
		t.Helper()
		if err := w.Click(name); err != nil {
			t.Fatal(err)
		}
		draw()
		if _, ok := w.AccessByRole(ui.RoleTabPanel, name); !ok {
			t.Fatalf("missing settings tab %q", name)
		}
	}
	choose := func(name string) {
		t.Helper()
		button, ok := w.AccessByRole(ui.RoleButton, name)
		if !ok || button.Disabled {
			t.Fatalf("cannot confirm with %q: %+v", name, button)
		}
		w.Scroll(ui.Point{X: 280, Y: 320}, 0, button.UnclippedBounds.Y-300)
		draw()
		if err := w.Click(name); err != nil {
			t.Fatal(err)
		}
	}
	add(53, "星空")
	choose("合并")
	draw()
	const changed = "本机记录已变化，请重新确认"
	alert, ok := w.AccessByRole(ui.RoleAlert, changed)
	keep, _ := w.AccessByRole(ui.RoleButton, "保留在本机")
	if !ok || alert.Offscreen || alert.Bounds.X+alert.Bounds.W > keep.Bounds.X || !w.HasText("2 部收藏") ||
		r.HasText("有多部同名番剧") || d.collectedAs(52) != domain.Uncollected {
		t.Fatalf("stale preview should prompt in settings without importing: %v, main: %v", w.Texts(), r.Texts())
	}
	d.refreshSyncSettings()
	draw()
	if !w.HasText(changed) {
		t.Fatal("refresh lost the request for confirmation")
	}
	tab("播放")
	f.data = []byte(`{"Account":{"ID":43,"Name":"月光"},"Access":"test","Refresh":"test"}`)
	d.loadAccount(true)
	draw()
	tab("通用")
	if w.HasText(changed) || !w.HasText("月光") || !w.HasText("2 部收藏") {
		t.Fatalf("import feedback crossed accounts: %v", w.Texts())
	}
	add(54, "山谷")
	choose("保留在本机")
	// Leave before the main window delivers the failed confirmation.
	tab("播放")
	tab("通用")
	if !w.HasText(changed) || !w.HasText("3 部收藏") {
		t.Fatalf("stale decline discarded the new choice: %v", w.Texts())
	}
	choose("合并")
	if w.HasText(changed) {
		t.Fatal("retry kept the previous import error")
	}
	draw()
	if w.HasText(changed) || w.HasText("保留在本机") || d.collectedAs(54) != domain.Wish || f.calls != 0 {
		t.Fatalf("reconfirmation did not apply just the new preview: %v", w.Texts())
	}
	if len(w.Untracked())+len(w.StaticEffects()) != 0 {
		t.Fatal(w.Untracked(), w.StaticEffects())
	}
}

// Hold one collection snapshot after SQLite has finished reading it, without
// blocking a subsequent request or keeping a transaction open.
type delayedCollection struct {
	app.Catalog
	passes  atomic.Int32
	hold    atomic.Bool
	started chan context.Context
	release chan struct{}
}

func (c *delayedCollection) SyncRecords(ctx context.Context, owner int, pending bool) ([]domain.SyncRecord, error) {
	rows, err := c.Catalog.SyncRecords(ctx, owner, pending)
	if !pending && err == nil && c.hold.Swap(false) {
		c.started <- ctx
		select {
		case <-c.release:
		case <-ctx.Done():
		}
	}
	return rows, err
}

func (c *delayedCollection) WatchChanges(ctx context.Context, owner int) ([]domain.WatchChange, error) {
	if owner == 42 {
		c.passes.Add(1)
	}
	return c.Catalog.WatchChanges(ctx, owner)
}

func signedInLibrary(t *testing.T, names ...string) (*rig, *delayedCollection) {
	t.Helper()
	f := &accountFake{data: []byte(`{"Account":{"ID":42,"Name":"晴空"},"Access":"test","Refresh":"test"}`)}
	c := &delayedCollection{started: make(chan context.Context, 1), release: make(chan struct{})}
	r := newRigWith(t, func(deps *app.Deps, _ string) {
		deps.Vault = f
		deps.OAuth = bangumi.OAuth{ClientID: "id", ClientSecret: "test", Transport: f}
		c.Catalog, deps.Catalog = deps.Catalog, c
		if err := c.SaveSyncState(t.Context(), 42, domain.SyncStatus{Options: domain.SyncOptions{Disabled: true}}); err != nil {
			t.Fatal(err)
		}
	}, names...)
	r.until("signed-in library", func() bool {
		return r.desk.account.Peek().me.ID == 42 && r.desk.shelf.Peek() != nil
	})
	drainDownloads(r)
	return r, c
}

func TestCollectionWorkerLosesAccountDuringReload(t *testing.T) {
	r, c := signedInLibrary(t)
	d := r.desk
	// Ensure the worker has observed the login, regardless of whether the
	// first account lookup ran before or after the worker started.
	r.until("first sync", func() bool { return c.passes.Load() > 0 })
	if err := r.app.SetSyncOptions(t.Context(), domain.SyncOptions{Disabled: true}); err != nil {
		t.Fatal(err)
	}
	r.until("next sync", func() bool { return c.passes.Load() > 1 })
	d.markCollection(domain.Subject{ID: 71, Title: "星海"}, domain.Wish)
	r.until("online wish", func() bool { return d.collectedAs(71) == domain.Wish })
	r.press("追番")
	r.until("online title", func() bool { return r.shows("星海，想看") })
	r.press("星海，想看")
	r.see("在 Bangumi 查看")
	drainDownloads(r)
	c.hold.Store(true)
	d.reload()
	r.until("old snapshot", func() bool { return len(c.started) != 0 })
	// No desktop sign-out or manual reload. Only the sync worker tells the
	// window that its login has gone away.
	if err := r.app.SignOut(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := r.app.SetCollection(t.Context(), domain.Subject{ID: 72, Title: "云岛"}, domain.Doing); err != nil {
		t.Fatal(err)
	}
	r.until("offline library before the old request finishes", func() bool {
		return d.account.Peek().me.ID == 0 && d.at.Peek().page == pageLibrary && r.shows("云岛，在看")
	})
	close(c.release)
	drainDownloads(r)
	if d.collectedAs(71) != domain.Uncollected || d.collectedAs(72) != domain.Doing ||
		d.details[listed(71)] != nil || r.shows("星海，想看") || !r.shows("云岛，在看") {
		t.Fatal(r.Texts())
	}
	if len(r.StaticEffects()) != 0 {
		t.Fatal(r.StaticEffects())
	}
}

func TestCollectionSearchEndsWithPage(t *testing.T) {
	c := &delayedCollection{started: make(chan context.Context, 1), release: make(chan struct{})}
	r := newRigWith(t, func(deps *app.Deps, _ string) {
		c.Catalog, deps.Catalog = deps.Catalog, c
	}, "云岛", "星海")
	drainDownloads(r)
	r.rest()
	r.press("追番")
	drainDownloads(r)
	c.hold.Store(true)
	r.desk.query.Set("星海")
	r.until("search snapshot", func() bool { return len(c.started) != 0 })
	search := <-c.started
	r.press("首页")
	r.rest()
	if search.Err() == nil {
		t.Fatal("leaving the library kept the search alive")
	}
	r.press("追番")
	drainDownloads(r)
	if !r.shows("全部 2") || r.desk.collection.Peek().text != "" {
		t.Fatal(r.Texts())
	}
}

func TestWatchedWhileDesktopStillShowsPreviousAccount(t *testing.T) {
	r, _ := signedInLibrary(t, "云岛")
	id := r.desk.shelf.Peek().cards[0].Series.ID
	eps, err := r.app.Episodes(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.app.SignOut(t.Context()); err != nil {
		t.Fatal(err)
	}
	// The new account is active in the app but its notification is still
	// queued on the main thread. Neither action may write to that account.
	r.desk.watched(true, eps[0].Episode.ID)
	r.desk.watchAll(id, true)
	r.desk.requests.Wait()
	if changes, err := r.app.WatchChanges(t.Context(), 0); err != nil || len(changes) != 0 {
		t.Fatal(changes, err)
	}
}

func TestWatchAllUndoAfterSignOut(t *testing.T) {
	r, _ := signedInLibrary(t, "云岛")
	r.desk.watchAll(r.desk.shelf.Peek().cards[0].Series.ID, true)
	r.see("3 集标记为看过")
	r.desk.signOut()
	r.until("signed out", func() bool { return r.desk.account.Peek().me.ID == 0 })
	r.rest()
	r.press("撤销")
	drainDownloads(r)
	if changes, err := r.app.WatchChanges(t.Context(), 0); err != nil || len(changes) != 0 {
		t.Fatal(changes, err)
	}
}

func TestCollectionEditRefreshesFollow(t *testing.T) {
	f := awaitedFollow(71, "星海", 2, 3)
	r := newFollowRig(t, followRigOpts{follows: []domain.Follow{*f}})
	for _, kind := range []domain.CollectionType{domain.OnHold, domain.Doing} {
		r.desk.markCollection(f.Subject, kind)
		drainDownloads(r.rig)
		got, ok := r.desk.follows.list.Peek().byID[71]
		if !ok || got.SyncPaused != (kind == domain.OnHold) || got.Paused {
			t.Fatalf("after %v: found=%t sync pause=%t manual pause=%t", kind, ok, got.SyncPaused, got.Paused)
		}
	}
}

func TestCollectionWorkerRefreshesFollowEpisodes(t *testing.T) {
	f := awaitedFollow(100, "云岛", 1, -1)
	f.Strategy, f.Episodes[0].ID = domain.FollowNormal, 1
	r := wallRig(t, []wallShow{{name: "云岛", follow: f}})
	id := r.desk.shelf.Peek().cards[0].Series.ID
	eps, err := r.app.Episodes(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	for _, watched := range []bool{true, false} {
		r.desk.watched(watched, eps[0].Episode.ID)
		r.until("synced episode in the follow list", func() bool {
			got := r.desk.follows.list.Peek().byID[100]
			return len(got.Episodes) == 1 && got.Episodes[0].RemoteWatched == watched
		})
	}
}
