package bangumi

import (
	"bytes"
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

// HTTPError preserves the status of a failed collection request without
// retaining a response body, account name or credentials.
type HTTPError struct {
	StatusCode int
}

func (e *HTTPError) Error() string { return fmt.Sprintf("HTTP status %d", e.StatusCode) }

func collectionStatus(status int) error {
	code := domain.CodeUnavailable
	switch {
	case status == 401 || status == 403:
		code = domain.CodeInvalidState
	case status == 404:
		code = domain.CodeNotFound
	case status == 429:
		// Rate limiting is temporary, unlike request validation errors.
	case status >= 400 && status < 500:
		code = domain.CodeInvalidArgument
	}
	return domain.E(code, "bangumi collection", &HTTPError{StatusCode: status})
}

func (o OAuth) do(req *http.Request, out any) error {
	req.Header.Set("User-Agent", "utsuri")
	client := http.Client{Transport: o.Transport, Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// Transport errors and response bodies can contain credentials, so an error
	// names only the endpoint, the status and a known reason.
	op := "bangumi " + req.URL.Path
	collection := strings.HasPrefix(req.URL.Path, "/v0/users/")
	if collection {
		op = "bangumi collection"
	}
	failed := func(code domain.Code, reason string) error {
		return domain.E(code, op, errors.New(reason))
	}
	if err := req.Context().Err(); err != nil {
		return networkError(err)
	}
	res, err := client.Do(req)
	if err != nil {
		if req.Context().Err() != nil {
			return networkError(req.Context().Err())
		}
		var late interface{ Timeout() bool }
		if errors.As(err, &late) && late.Timeout() {
			return failed(domain.CodeTimeout, "no answer in time")
		}
		return failed(domain.CodeUnavailable, "no connection")
	}
	defer res.Body.Close()
	limit := int64(64 << 10)
	if collection {
		if out == nil && res.StatusCode == http.StatusNoContent {
			return nil
		}
		if out == nil || res.StatusCode != http.StatusOK {
			return collectionStatus(res.StatusCode)
		}
		// A page of subjects or episodes includes metadata for every entry.
		limit = 8 << 20
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if req.Context().Err() != nil {
		return networkError(req.Context().Err())
	}
	if err != nil || int64(len(data)) > limit {
		return failed(domain.CodeUnavailable, "unreadable answer")
	}
	var rejection struct{ Error string }
	if req.URL.Path == "/oauth/access_token" && (res.StatusCode == 400 || res.StatusCode == 401 || res.StatusCode == 200) && json.Unmarshal(data, &rejection) == nil {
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

func (o OAuth) collectionRequest(ctx context.Context, access, method, path string, payload, out any) error {
	if strings.TrimSpace(access) == "" {
		return domain.E(domain.CodeInvalidArgument, "collection access", nil)
	}
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return domain.E(domain.CodeInvalidArgument, "collection payload", err)
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://api.bgm.tv/v0/users/"+path, body)
	if err != nil {
		return domain.E(domain.CodeInvalidArgument, "collection request", nil)
	}
	req.Header.Set("Authorization", "Bearer "+access)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return o.do(req, out)
}

func validUsername(username string) bool {
	return strings.TrimSpace(username) != "" && username != "." && username != ".."
}

func (o OAuth) Rating(ctx context.Context, access, username string, subject int) (int, error) {
	if !validUsername(username) || subject <= 0 {
		return 0, domain.E(domain.CodeInvalidArgument, "collection", nil)
	}
	path := fmt.Sprintf("%s/collections/%d", url.PathEscape(username), subject)
	var answer struct{ Rate *int }
	if err := o.collectionRequest(ctx, access, http.MethodGet, path, nil, &answer); domain.CodeOf(err) == domain.CodeNotFound {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	if answer.Rate == nil || *answer.Rate < 0 || *answer.Rate > 10 {
		return 0, domain.E(domain.CodeUnavailable, "collection rating", nil)
	}
	return *answer.Rate, nil
}

// A type is sent only when creating a missing collection.
func (o OAuth) SetRating(ctx context.Context, access string, subject, score, kind int) error {
	method := http.MethodPatch
	if kind != 0 {
		method = http.MethodPost
	}
	if subject <= 0 || score < 0 || score > 10 || kind != 0 && (score == 0 || kind != 2 && kind != 3) {
		return domain.E(domain.CodeInvalidArgument, "collection", nil)
	}
	body := struct {
		Rate int `json:"rate"`
		Type int `json:"type,omitempty"`
	}{score, kind}
	return o.collectionRequest(ctx, access, method, fmt.Sprintf("-/collections/%d", subject), body, nil)
}
