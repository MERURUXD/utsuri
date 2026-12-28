package bangumi

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"utsuri/internal/domain"
)

type oauthTransport func(*http.Request) (*http.Response, error)

func (f oauthTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func oauthReply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func TestOAuthAuthorization(t *testing.T) {
	o := OAuth{ClientID: "example"}
	now := time.Now()
	a, raw := o.Begin(now)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "bgm.tv" || u.Path != "/oauth/authorize" {
		t.Fatal("authorization endpoint")
	}
	q := u.Query()
	if len(q) != 4 || q.Get("client_id") != "example" || q.Get("response_type") != "code" || q.Get("redirect_uri") != oauthCallback || len(q.Get("state")) < 20 {
		t.Fatal("authorization parameters")
	}
	callback := oauthCallback + "?code=test&state=" + q.Get("state")
	for _, bad := range []string{callback + "x", callback + "&state=x", strings.Replace(callback, "callback", "other", 1), strings.Replace(callback, "utsuri", "https", 1)} {
		if _, state := a.Take(bad, now); state != "" {
			t.Fatal("accepted unrelated URL")
		}
	}
	if code, state := a.Take(callback, now); code != "test" || state != q.Get("state") {
		t.Fatal("valid callback ignored")
	}
	if _, state := a.Take(callback, now); state != "" {
		t.Fatal("replay")
	}
	a, _ = o.Begin(now)
	if _, state := a.Take(oauthCallback+"?code=test&state="+a.state, now.Add(10*time.Minute)); state != "" {
		t.Fatal("expired")
	}
}

func TestOAuthExchange(t *testing.T) {
	calls := 0
	o := OAuth{ClientID: "id", ClientSecret: "private", Transport: oauthTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.UserAgent() != "utsuri" {
			t.Error("user agent")
		}
		if _, ok := r.Context().Deadline(); !ok {
			t.Error("missing timeout")
		}
		if calls == 1 {
			if r.Method != "POST" || r.URL.String() != "https://bgm.tv/oauth/access_token" || r.ParseForm() != nil {
				t.Fatal("token request")
			}
			for k, v := range map[string]string{"client_id": "id", "client_secret": "private", "grant_type": "authorization_code", "redirect_uri": oauthCallback, "code": "a+b", "state": "s"} {
				if r.PostForm.Get(k) != v {
					t.Errorf("wrong field %s", k)
				}
			}
			return oauthReply(200, `{"access_token":"one","refresh_token":"two","expires_in":3600,"user_id":"3"}`), nil
		}
		if r.Method != "GET" || r.URL.String() != "https://api.bgm.tv/v0/me" || r.Header.Get("Authorization") != "Bearer one" {
			t.Error("profile request")
		}
		return oauthReply(200, `{"id":3,"username":"name","nickname":"nick","avatar":{}}`), nil
	})}
	tokens, id, err := o.Exchange(t.Context(), "a+b", "s")
	if err != nil || id != 3 {
		t.Fatal("exchange")
	}
	me, err := o.Profile(t.Context(), tokens.Access)
	if err != nil || me.ID != 3 || me.Name != "name" || me.Nickname != "nick" || calls != 2 {
		t.Fatal("exchange")
	}
}

func TestOAuthReasons(t *testing.T) {
	for body, want := range map[string]domain.Code{
		`{"error":"invalid_grant"}`:  domain.CodeInvalidState,
		`{"error":"invalid_client"}`: domain.CodeInvalidArgument,
		`{"error":"code=secret"}`:    domain.CodeUnavailable,
	} {
		o := OAuth{Transport: oauthTransport(func(*http.Request) (*http.Response, error) { return oauthReply(400, body), nil })}
		_, _, err := o.Exchange(t.Context(), "code", "state")
		if domain.CodeOf(err) != want || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v", body, err)
		}
	}
}

func TestOAuthFailures(t *testing.T) {
	for _, mode := range []string{"redirect", "profile redirect", "transport", "body", "oversized"} {
		t.Run(mode, func(t *testing.T) {
			o := OAuth{ClientSecret: "sensitive", Transport: oauthTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "elsewhere.invalid" {
					t.Fatal("followed redirect")
				}
				switch mode {
				case "transport":
					return nil, errors.New("sensitive")
				case "body":
					return oauthReply(400, `{"error_description":"sensitive"}`), nil
				case "oversized":
					return oauthReply(200, strings.Repeat(" ", 65536)+`{"access_token":"sensitive","refresh_token":"sensitive","expires_in":1,"user_id":1}`), nil
				case "profile redirect":
					if r.Method == "POST" {
						return oauthReply(200, `{"access_token":"sensitive","refresh_token":"sensitive","expires_in":1,"user_id":1}`), nil
					}
				}
				rsp := oauthReply(307, "")
				rsp.Header.Set("Location", "https://elsewhere.invalid/")
				return rsp, nil
			})}
			tokens, _, err := o.Exchange(t.Context(), "sensitive", "sensitive")
			if mode == "profile redirect" && err == nil {
				_, err = o.Profile(t.Context(), tokens.Access)
			}
			if err == nil || strings.Contains(err.Error(), "sensitive") {
				t.Fatal("unsafe or missing error")
			}
		})
	}
}

func TestCollectionReplies(t *testing.T) {
	ctx := t.Context()
	status, body := 404, ""
	o := OAuth{Transport: oauthTransport(func(r *http.Request) (*http.Response, error) {
		return oauthReply(status, body), nil
	})}
	if score, err := o.Rating(ctx, "test", "user", 5); err != nil || score != 0 {
		t.Fatal(score, err)
	}
	status = 200
	for _, body = range []string{`{}`, `{"rate":11}`, `{"rate":null}`} {
		if _, err := o.Rating(ctx, "test", "user", 5); err == nil {
			t.Fatal(body)
		}
	}
	status, body = 400, `{"error":"invalid_grant","detail":"private"}`
	if err := o.SetRating(ctx, "test", 5, 8, 2); domain.CodeOf(err) != domain.CodeInvalidArgument || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
}
