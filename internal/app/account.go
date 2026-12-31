package app

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"utsuri/internal/bangumi"
	"utsuri/internal/domain"
)

// Vault.Get returns nil, nil for a missing key. Delete of a missing key succeeds.
type Vault interface {
	Get(key string) ([]byte, error)
	Set(key string, value []byte) error
	Delete(key string) error
}

const accountKey = "bangumi"

type accountState struct {
	// Starting or canceling from the UI must never wait for the keychain.
	login   sync.Mutex
	pending *bangumi.Authorization

	vault      sync.Mutex
	refresh    *tokenRefresh
	owner      atomic.Int64
	generation atomic.Uint64
	session    context.Context
	end        context.CancelFunc
}

type tokenRefresh struct {
	done  chan struct{}
	token string
	err   error
}

type credentials struct {
	Account         domain.Account
	Access, Refresh string
	Expires         time.Time
}

func (a *App) AccountAvailable() bool {
	return a.d.OAuth.ClientID != "" && a.d.OAuth.ClientSecret != "" && a.d.Vault != nil
}

func (a *App) BeginSignIn() (string, error) {
	if !a.AccountAvailable() {
		return "", domain.E(domain.CodeUnavailable, "bangumi sign in", nil)
	}
	s := &a.account
	s.login.Lock()
	defer s.login.Unlock()
	attempt, url := a.d.OAuth.Begin(a.d.Clock())
	s.pending = attempt
	return url, nil
}

// CancelSignIn returns false once the vault write has been claimed.
func (a *App) CancelSignIn() bool {
	s := &a.account
	s.login.Lock()
	defer s.login.Unlock()
	pending := s.pending != nil
	s.pending = nil
	return pending
}

// FinishSignIn returns a zero account and nil error for unrelated or stale URLs.
func (a *App) FinishSignIn(ctx context.Context, callbackURL string) (domain.Account, error) {
	s := &a.account
	s.login.Lock()
	attempt := s.pending
	code, state := attempt.Take(callbackURL, a.d.Clock())
	s.login.Unlock()
	if state == "" {
		// The link holds a credential, so only its shape is logged.
		a.d.Logger.Warn("ignored a sign-in link", "waiting", attempt != nil, "code", strings.Contains(callbackURL, "code="), "state", strings.Contains(callbackURL, "state="))
		return domain.Account{}, nil
	}
	t, id, err := a.d.OAuth.Exchange(ctx, code, state)
	// The name is slow to come, and the code is spent: CompleteAccount gets it.
	me := domain.Account{ID: id}
	if err == nil && id == 0 {
		me, err = a.d.OAuth.Profile(ctx, t.Access)
	}
	s.vault.Lock()
	defer s.vault.Unlock()
	s.login.Lock()
	current := attempt == s.pending
	if current {
		s.pending = nil
	}
	s.login.Unlock()
	if !current {
		return domain.Account{}, nil
	}
	if err != nil {
		return domain.Account{}, err
	}
	if err := a.saveAccount(ctx, me, t); err != nil {
		return domain.Account{}, err
	}
	s.refresh = nil
	return me, nil
}

func (a *App) saveAccount(ctx context.Context, me domain.Account, t bangumi.Tokens) error {
	return a.saveCredentials(ctx, credentials{me, t.Access, t.Refresh, a.d.Clock().Add(time.Duration(t.Seconds) * time.Second)})
}

func (a *App) saveCredentials(ctx context.Context, c credentials) error {
	if ctx.Err() != nil {
		return domain.E(domain.CodeCanceled, "save account", ctx.Err())
	}
	data, err := json.Marshal(c)
	if err != nil || a.d.Vault.Set(accountKey, data) != nil {
		return domain.E(domain.CodeInternal, "save account", nil)
	}
	a.switchOwner(c.Account.ID)
	return nil
}

func (a *App) readAccount(ctx context.Context) (credentials, error) {
	if ctx.Err() != nil {
		return credentials{}, domain.E(domain.CodeCanceled, "read account", ctx.Err())
	}
	if a.d.Vault == nil {
		return credentials{}, nil
	}
	data, err := a.d.Vault.Get(accountKey)
	if err != nil {
		return credentials{}, domain.E(domain.CodeUnavailable, "read account", nil)
	}
	if data == nil {
		return credentials{}, nil
	}
	var c credentials
	if json.Unmarshal(data, &c) != nil || c.Account.ID <= 0 || c.Access == "" || c.Refresh == "" {
		return credentials{}, domain.E(domain.CodeInvalidState, "read account", nil)
	}
	return c, nil
}

func (a *App) currentOwner() int {
	return int(a.account.owner.Load())
}

type intendedAccount struct{}

// ForAccount binds work queued by an account-specific view to the login
// visible at the time of the action, including the signed-out library.
func ForAccount(ctx context.Context, id int) context.Context {
	return context.WithValue(ctx, intendedAccount{}, id)
}

func (a *App) Account(ctx context.Context) (domain.Account, bool, error) {
	a.account.vault.Lock()
	defer a.account.vault.Unlock()
	c, err := a.readAccount(ctx)
	if err == nil {
		a.switchOwner(c.Account.ID)
		if id, bound := ctx.Value(intendedAccount{}).(int); bound && id != c.Account.ID {
			return domain.Account{}, false, domain.E(domain.CodeCanceled, "account changed", nil)
		}
	}
	return c.Account, c.Account.ID != 0, err
}

// CompleteAccount fills in the names of an account that was saved without them.
func (a *App) CompleteAccount(ctx context.Context) (domain.Account, error) {
	me, ok, err := a.Account(ctx)
	if err != nil || !ok || me.Name != "" {
		return me, err
	}
	token, err := a.Token(ctx)
	if err != nil {
		return me, err
	}
	full, err := a.d.OAuth.Profile(ctx, token)
	if err != nil {
		return me, err
	}
	s := &a.account
	s.vault.Lock()
	defer s.vault.Unlock()
	c, err := a.readAccount(ctx)
	// Another login or a sign-out may have come first.
	if err != nil || c.Account != me || full.ID != me.ID {
		return c.Account, err
	}
	return full, a.saveCredentials(ctx, credentials{full, c.Access, c.Refresh, c.Expires})
}

func (a *App) SignOut(ctx context.Context) error {
	a.CancelSignIn()
	a.account.vault.Lock()
	defer a.account.vault.Unlock()
	if ctx.Err() != nil {
		return domain.E(domain.CodeCanceled, "sign out", ctx.Err())
	}
	return a.deleteAccount()
}

func (a *App) deleteAccount() error {
	if a.d.Vault != nil && a.d.Vault.Delete(accountKey) != nil {
		return domain.E(domain.CodeUnavailable, "delete account", nil)
	}
	a.account.refresh = nil
	a.switchOwner(0)
	return nil
}

func (a *App) Token(ctx context.Context) (string, error) {
	s := &a.account
	s.vault.Lock()
	if f := s.refresh; f != nil {
		s.vault.Unlock()
		select {
		case <-f.done:
			return f.token, f.err
		case <-ctx.Done():
			return "", domain.E(domain.CodeCanceled, "refresh account", ctx.Err())
		}
	}
	c, err := a.readAccount(ctx)
	if err == nil {
		a.switchOwner(c.Account.ID)
	}
	if err != nil || c.Account.ID == 0 || !a.AccountAvailable() {
		s.vault.Unlock()
		if err == nil {
			err = domain.E(domain.CodeNotFound, "bangumi account", nil)
		}
		return "", err
	}
	if c.Expires.After(a.d.Clock().Add(24 * time.Hour)) {
		s.vault.Unlock()
		return c.Access, nil
	}
	f := &tokenRefresh{done: make(chan struct{})}
	s.refresh = f
	s.vault.Unlock()

	t, err := a.d.OAuth.Refresh(ctx, c.Refresh)
	s.vault.Lock()
	defer s.vault.Unlock()
	defer close(f.done)
	// Sign-out or a new login retired this flight during the request.
	if s.refresh != f {
		f.err = domain.E(domain.CodeCanceled, "refresh account", nil)
		return "", f.err
	}
	s.refresh = nil
	f.err = err
	switch {
	case domain.CodeOf(err) == domain.CodeInvalidState:
		if e := a.deleteAccount(); e != nil {
			f.err = e
		}
	case err == nil:
		// The old refresh token is already spent, even if the caller left.
		f.err = a.saveAccount(context.WithoutCancel(ctx), c.Account, t)
		if f.err == nil {
			f.token = t.Access
		}
	}
	return f.token, f.err
}

// Called under account.vault. A token captured by a job is never exchanged for
// another user's token. Retiring the session also cancels in-flight requests.
func (a *App) switchOwner(owner int) {
	s := &a.account
	if owner == a.currentOwner() && s.session != nil {
		return
	}
	s.refresh = nil
	s.renew()
	if owner != a.currentOwner() {
		s.owner.Store(int64(owner))
		s.generation.Add(1)
	}
	if a.Catalog != nil {
		a.SetSyncOwner(owner)
	}
	a.wakeSync()
}

// Called under vault. Retire jobs using the old privacy policy, too.
func (s *accountState) renew() {
	if s.end != nil {
		s.end()
	}
	s.session, s.end = context.WithCancel(context.Background())
}

func (a *App) wakeSync() {
	select {
	case a.syncWake <- struct{}{}:
	default:
	}
}
