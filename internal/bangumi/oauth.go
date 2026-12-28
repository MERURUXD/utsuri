package bangumi

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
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
	Access  string          `json:"access_token"`
	Refresh string          `json:"refresh_token"`
	Seconds int64           `json:"expires_in"`
	User    json.RawMessage `json:"user_id"` // a number or a string
}

// Exchange also returns the ID of the user, 0 when the service left it out.
func (o OAuth) Exchange(ctx context.Context, code, state string) (Tokens, int, error) {
	if code == "" {
		return Tokens{}, 0, domain.E(domain.CodeCanceled, "bangumi authorization", nil)
	}
	t, err := o.token(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "state": {state}})
	if err != nil {
		return Tokens{}, 0, err
	}
	id, _ := strconv.Atoi(strings.Trim(string(t.User), `"`))
	return t, max(id, 0), nil
}

// Profile can take half a minute: the service is slow to check a token.
func (o OAuth) Profile(ctx context.Context, access string) (domain.Account, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.bgm.tv/v0/me", nil)
	req.Header.Set("Authorization", "Bearer "+access)
	var me struct {
		ID                 int
		Username, Nickname string
	}
	if err := o.do(req, &me); err != nil {
		return domain.Account{}, err
	}
	if me.ID <= 0 {
		return domain.Account{}, domain.E(domain.CodeUnavailable, "bangumi profile", nil)
	}
	return domain.Account{ID: me.ID, Name: cmp.Or(me.Username, strconv.Itoa(me.ID)), Nickname: me.Nickname}, nil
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
		return Tokens{}, domain.E(domain.CodeUnavailable, "bangumi token", errors.New("incomplete answer"))
	}
	return t, nil
}

func (o OAuth) do(req *http.Request, out any) error {
	req.Header.Set("User-Agent", "utsuri")
	client := http.Client{Transport: o.Transport, Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// Transport errors and response bodies can contain credentials, so an error
	// names only the endpoint, the status and a known reason.
	failed := func(code domain.Code, reason string) error {
		return domain.E(code, "bangumi "+req.URL.Path, errors.New(reason))
	}
	res, err := client.Do(req)
	if err != nil {
		var late interface{ Timeout() bool }
		if errors.As(err, &late) && late.Timeout() {
			return failed(domain.CodeTimeout, "no answer in time")
		}
		return failed(domain.CodeUnavailable, "no connection")
	}
	defer res.Body.Close()
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(data) > limit {
		return failed(domain.CodeUnavailable, "unreadable answer")
	}
	var rejection struct{ Error string }
	if req.Method == http.MethodPost && (res.StatusCode == 400 || res.StatusCode == 401 || res.StatusCode == 200) && json.Unmarshal(data, &rejection) == nil {
		switch rejection.Error {
		case "invalid_grant":
			return failed(domain.CodeInvalidState, rejection.Error)
		case "invalid_client", "invalid_request", "unauthorized_client", "redirect_uri_mismatch", "unsupported_grant_type":
			return failed(domain.CodeInvalidArgument, rejection.Error)
		}
	}
	if res.StatusCode != http.StatusOK {
		return failed(domain.CodeUnavailable, fmt.Sprintf("status %d", res.StatusCode))
	}
	if json.Unmarshal(data, out) != nil {
		return failed(domain.CodeUnavailable, "unexpected answer")
	}
	return nil
}
