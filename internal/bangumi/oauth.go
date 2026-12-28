package bangumi

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"utsuri/internal/domain"
)

const oauthCallback = "utsuri://bangumi/callback"

type OAuth struct {
	ClientID, ClientSecret string
	Transport              http.RoundTripper
}

type Authorization struct {
	state string
	until time.Time
}

func (o OAuth) Begin(now time.Time) (*Authorization, string) {
	a := &Authorization{rand.Text(), now.Add(10 * time.Minute)}
	q := url.Values{"client_id": {o.ClientID}, "response_type": {"code"}, "redirect_uri": {oauthCallback}, "state": {a.state}}
	return a, "https://bgm.tv/oauth/authorize?" + q.Encode()
}

// Take runs under the caller's lock. An unrelated URL leaves the attempt intact.
func (a *Authorization) Take(raw string, now time.Time) (code, state string) {
	if a == nil || !now.Before(a.until) || !strings.HasPrefix(raw, oauthCallback+"?") || strings.Contains(raw, "#") {
		return "", ""
	}
	q, err := url.ParseQuery(raw[len(oauthCallback)+1:])
	if err != nil || len(q["state"]) != 1 || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(a.state)) != 1 {
		return "", ""
	}
	state, a.state = a.state, ""
	if len(q["code"]) == 1 && !q.Has("error") {
		code = q.Get("code")
	}
	return code, state
}

type Tokens struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Seconds int64  `json:"expires_in"`
}

func (o OAuth) Exchange(ctx context.Context, code, state string) (Tokens, domain.Account, error) {
	if code == "" {
		return Tokens{}, domain.Account{}, domain.E(domain.CodeCanceled, "bangumi authorization", nil)
	}
	t, err := o.token(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "state": {state}})
	if err != nil {
		return Tokens{}, domain.Account{}, err
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.bgm.tv/v0/me", nil)
	req.Header.Set("Authorization", "Bearer "+t.Access)
	var me struct {
		ID                 int
		Username, Nickname string
	}
	if err := o.do(req, &me); err != nil {
		return Tokens{}, domain.Account{}, err
	}
	if me.ID <= 0 || me.Username == "" {
		return Tokens{}, domain.Account{}, domain.E(domain.CodeInvalidState, "bangumi profile", nil)
	}
	return t, domain.Account{ID: me.ID, Name: me.Username, Nickname: me.Nickname}, nil
}

// Refresh reports CodeInvalidState only for an explicit invalid_grant.
func (o OAuth) Refresh(ctx context.Context, token string) (Tokens, error) {
	return o.token(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}})
}

func (o OAuth) token(ctx context.Context, form url.Values) (Tokens, error) {
	form.Set("client_id", o.ClientID)
	form.Set("client_secret", o.ClientSecret)
	form.Set("redirect_uri", oauthCallback)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://bgm.tv/oauth/access_token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var t Tokens
	if err := o.do(req, &t); err != nil {
		return Tokens{}, err
	}
	if t.Access == "" || t.Refresh == "" || t.Seconds <= 0 || t.Seconds > (1<<63-1)/int64(time.Second) {
		return Tokens{}, domain.E(domain.CodeUnavailable, "bangumi token", nil)
	}
	return t, nil
}

func (o OAuth) do(req *http.Request, out any) error {
	req.Header.Set("User-Agent", "utsuri")
	client := http.Client{Transport: o.Transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// Both transport errors and response bodies can contain credentials.
	failed := domain.E(domain.CodeUnavailable, "bangumi request", nil)
	res, err := client.Do(req)
	if err != nil {
		return failed
	}
	defer res.Body.Close()
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(data) > limit {
		return failed
	}
	var rejection struct{ Error string }
	if req.Method == http.MethodPost && (res.StatusCode == 400 || res.StatusCode == 401 || res.StatusCode == 200) && json.Unmarshal(data, &rejection) == nil && rejection.Error == "invalid_grant" {
		return domain.E(domain.CodeInvalidState, "bangumi grant", nil)
	}
	if res.StatusCode != http.StatusOK || json.Unmarshal(data, out) != nil {
		return failed
	}
	return nil
}
