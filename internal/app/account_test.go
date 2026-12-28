package app_test

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"utsuri/internal/app"
	"utsuri/internal/bangumi"
)

type accountVault struct{ data []byte }

func (v *accountVault) Get(string) ([]byte, error)   { return v.data, nil }
func (v *accountVault) Set(_ string, b []byte) error { v.data = b; return nil }
func (v *accountVault) Delete(string) error          { v.data = nil; return nil }

type accountAPI struct {
	calls   int
	refresh []string
	failure string
	block   chan struct{}
}

func (f *accountAPI) RoundTrip(r *http.Request) (*http.Response, error) {
	f.calls++
	status := 200
	body := `{"access_token":"first","refresh_token":"old","expires_in":172800,"user_id":42}`
	if r.Method == "GET" {
		body = `{"id":42,"username":"test","nickname":"sky"}`
	} else if r.FormValue("grant_type") == "refresh_token" {
		if r.PostForm.Get("redirect_uri") != "utsuri://bangumi/callback" {
			return nil, errors.New("missing callback")
		}
		f.refresh = append(f.refresh, r.PostForm.Get("refresh_token"))
		if f.block != nil {
			<-f.block
		}
		body = `{"access_token":"second","refresh_token":"new","expires_in":172800,"user_id":42}`
	}
	switch f.failure {
	case "network":
		return nil, errors.New("sensitive")
	case "rejected":
		status, body = 400, `{"error":"invalid_grant","error_description":"sensitive"}`
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func accountCallback(t *testing.T, a *app.App) string {
	t.Helper()
	raw, err := a.BeginSignIn()
	u, e := url.Parse(raw)
	if err != nil || e != nil {
		t.Fatal("begin")
	}
	return "utsuri://bangumi/callback?code=sensitive&state=" + u.Query().Get("state")
}

func accountDeps(api *accountAPI) app.Deps {
	return app.Deps{Vault: &accountVault{}, OAuth: bangumi.OAuth{ClientID: "id", ClientSecret: "sensitive", Transport: api}}
}

func TestAccountCallbacks(t *testing.T) {
	ctx := t.Context()
	api := &accountAPI{}
	d := accountDeps(api)
	now := time.Now()
	d.Clock = func() time.Time { return now }
	var logs bytes.Buffer
	d.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	a := app.New(d)
	ignore := func(raw string) {
		t.Helper()
		before := api.calls
		if me, err := a.FinishSignIn(ctx, raw); err != nil || me.ID != 0 || api.calls != before {
			t.Fatal("callback not ignored")
		}
	}
	old := accountCallback(t, a)
	current := accountCallback(t, a)
	ignore(old)
	ignore(current + "x")
	ignore(strings.Replace(current, "callback", "other", 1))
	a.CancelSignIn()
	ignore(current)
	current = accountCallback(t, a)
	now = now.Add(10 * time.Minute)
	ignore(current)
	current = accountCallback(t, a)
	api.failure = "rejected"
	_, err := a.FinishSignIn(ctx, current)
	if err == nil || strings.Contains(err.Error(), "sensitive") || strings.Contains(logs.String(), "sensitive") {
		t.Fatal("unsafe or missing exchange error")
	}
	ignore(current)
	if _, ok, err := a.Account(ctx); ok || err != nil {
		t.Fatal("failed exchange saved")
	}
	api.failure = ""
	current = accountCallback(t, a)
	me, err := a.FinishSignIn(ctx, current)
	if err != nil || me.ID != 42 {
		t.Fatal("login")
	}
	ignore(current)
	a = app.New(d)
	if got, ok, err := a.Account(ctx); err != nil || !ok || got != me || api.calls != 2 {
		t.Fatal("offline restore")
	}
	if tok, err := a.Token(ctx); err != nil || tok != "first" || api.calls != 2 {
		t.Fatal("early refresh")
	}
	api.failure = "network"
	if got, err := a.CompleteAccount(ctx); err == nil || got != me {
		t.Fatal("a missing name cost the login")
	}
	api.failure = ""
	if got, err := a.CompleteAccount(ctx); err != nil || got.ID != 42 || got.Nickname != "sky" {
		t.Fatal("name", got, err)
	}
	if got, _, _ := a.Account(ctx); got.Nickname != "sky" {
		t.Fatal("name not saved")
	}
	now = now.Add(24 * time.Hour)
	api.failure = "network"
	if _, err := a.Token(ctx); err == nil || strings.Contains(err.Error(), "sensitive") {
		t.Fatal("network error")
	}
	if _, ok, _ := a.Account(ctx); !ok {
		t.Fatal("transient failure signed out")
	}
	api.failure = ""
	if tok, err := a.Token(ctx); err != nil || tok != "second" {
		t.Fatal("refresh")
	}
	now = now.Add(24 * time.Hour)
	api.failure = "rejected"
	if _, err := a.Token(ctx); err == nil {
		t.Fatal("rejection ignored")
	}
	if _, ok, _ := a.Account(ctx); ok {
		t.Fatal("rejected account retained")
	}
	if strings.Join(api.refresh, ",") != "old,old,new" {
		t.Fatal("wrong rotation")
	}
}

func TestAccountConcurrentRefresh(t *testing.T) {
	for _, signOut := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			api := &accountAPI{block: make(chan struct{})}
			d := accountDeps(api)
			now := time.Now()
			d.Clock = func() time.Time { return now }
			a := app.New(d)
			ctx := t.Context()
			if _, err := a.FinishSignIn(ctx, accountCallback(t, a)); err != nil {
				t.Fatal(err)
			}
			now = now.Add(24 * time.Hour)
			var wg sync.WaitGroup
			for range 8 {
				wg.Go(func() {
					tok, err := a.Token(ctx)
					if signOut && (err == nil || tok != "") || !signOut && (err != nil || tok != "second") {
						t.Error("unexpected refresh result")
					}
				})
			}
			synctest.Wait()
			if signOut {
				if err := a.SignOut(ctx); err != nil {
					t.Fatal(err)
				}
			}
			close(api.block)
			wg.Wait()
			if len(api.refresh) != 1 {
				t.Fatal("refresh count")
			}
			if _, ok, err := a.Account(ctx); err != nil || ok == signOut {
				t.Fatal("wrong account after refresh")
			}
		})
	}
}
