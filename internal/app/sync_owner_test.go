package app

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

func TestSyncStartupAccountLoss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The worker starts offline. Let the desktop see the saved account
		// before the first refresh invalidates it in that same sync pass.
		refresh, reject := make(chan struct{}), make(chan struct{})
		a := ratingApp(t, func(r *http.Request) (int, string) {
			close(refresh)
			select {
			case <-reject:
			case <-r.Context().Done():
			}
			return 400, `{"error":"invalid_grant"}`
		})
		a.d.Vault = &ratingVault{data: []byte(`{"Account":{"ID":5,"Name":"test"},"Access":"dummy","Refresh":"test"}`)}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		defer func() { cancel(); <-done }()
		offline := make(chan struct{}, 1)
		go func() {
			defer close(done)
			a.RunCollectionSync(ctx, func() {
				if a.currentOwner() == 0 {
					select {
					case offline <- struct{}{}:
					default:
					}
				}
			})
		}()
		select {
		case <-refresh:
		case <-time.After(time.Second):
			t.Fatal("no startup refresh")
		}
		me, _, err := a.Account(ctx)
		followOK(t, err)
		if me.ID != 5 {
			t.Fatal(me)
		}
		close(reject)
		select {
		case <-offline:
		case <-time.After(2 * time.Second):
			t.Fatalf("no sign-out notification after refresh, owner %d", a.currentOwner())
		}
	})
}
