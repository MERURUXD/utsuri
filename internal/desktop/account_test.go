package desktop

import (
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/bangumi"
)

type accountFake struct {
	data   []byte
	calls  int
	reject bool
}

func (v *accountFake) Get(string) ([]byte, error)   { return v.data, nil }
func (v *accountFake) Set(_ string, b []byte) error { v.data = b; return nil }
func (v *accountFake) Delete(string) error          { v.data = nil; return nil }
func (v *accountFake) RoundTrip(r *http.Request) (*http.Response, error) {
	v.calls++
	status := 200
	body := `{"access_token":"first","refresh_token":"old","expires_in":172800,"user_id":42}`
	if v.reject {
		status, body = 400, `{"error":"invalid_grant"}`
	} else if r.Method == "GET" {
		body = `{"id":42,"username":"test","nickname":"晴空"}`
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestAccountSettings(t *testing.T) {
	r := newRig(t)
	early := New(Host{App: r.app, Settings: r.prefs})
	early.OpenURL("utsuri://bangumi/callback?code=test&state=unknown")
	early.Close()
	d := r.desk
	d.jobs.Wait()
	r.rest()
	w := ui.NewTester(d.SettingsView, 560, 620)
	if slices.Contains(w.Texts(), "Bangumi") || slices.Contains(w.Texts(), "登录") {
		t.Fatal("group visible without keys")
	}
	w.Close()

	f := &accountFake{}
	d.App = app.New(app.Deps{Catalog: r.app.Catalog, Vault: f, OAuth: bangumi.OAuth{ClientID: "id", ClientSecret: "private", Transport: f}})
	var callback string
	d.OpenBrowser = func(raw string) error {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal("browser URL")
		}
		callback = "utsuri://bangumi/callback?code=test&state=" + u.Query().Get("state")
		return nil
	}
	shown := false
	d.OpenSettings = func() { shown = true }
	d.ShowMain = func() { t.Error("the main window covered the settings") }
	w = ui.NewTester(d.SettingsView, 560, 620)
	defer func() { w.Close() }()
	draw := func() {
		d.jobs.Wait()
		r.rest()
		w.Advance(time.Second)
	}
	click := func(label string) {
		t.Helper()
		if err := w.Click(label); err != nil {
			t.Fatal(err)
		}
		draw()
	}
	draw()
	w.Scroll(ui.Point{X: 300, Y: 440}, 0, 600)
	draw()
	if !w.HasText("登录后会用番名获取资料") {
		t.Fatal("missing privacy note")
	}
	click("登录")
	if !w.HasText("等待浏览器授权") || callback == "" {
		t.Fatal("missing waiting state")
	}
	click("取消")
	d.OpenURL(callback)
	draw()
	if f.calls != 0 || !slices.Contains(w.Texts(), "登录") {
		t.Fatal("late callback")
	}
	f.reject = true
	click("登录")
	d.OpenURL("utsuri://bangumi/callback?code=test&state=other")
	draw()
	if !w.HasText("等待浏览器授权") {
		t.Fatal("a stray link ended the login")
	}
	d.OpenURL(callback)
	draw()
	if !w.HasText("授权已失效，请重新登录") || !r.HasText("登录失败，请重试") || !slices.Contains(w.Texts(), "登录") || r.prefs.Get().Metadata {
		t.Fatal("failed login")
	}
	f.reject = false
	click("登录")
	w.Close()
	d.OpenURL(callback)
	d.jobs.Wait()
	r.rest()
	w = ui.NewTester(d.SettingsView, 560, 620)
	draw()
	w.Scroll(ui.Point{X: 300, Y: 440}, 0, 600)
	draw()
	if !w.HasText("晴空") || !shown || !r.prefs.Get().Metadata || !r.prefs.Get().MetadataAsked {
		t.Fatal("login")
	}
	click("退出登录")
	if !slices.Contains(w.Texts(), "登录") || f.data != nil || !r.prefs.Get().Metadata {
		t.Fatal("sign out")
	}
	click("登录")
	d.Close()
	d.OpenURL(callback)
	if f.data != nil {
		t.Fatal("callback after close")
	}
}
