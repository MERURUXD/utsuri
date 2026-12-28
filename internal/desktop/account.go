package desktop

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
	"utsuri/internal/settings"
)

type accountView struct {
	me            domain.Account
	waiting, busy bool
}

func (d *desk) accountGroup() {
	if v := d.account.Peek(); !v.busy && !v.waiting {
		v.busy = true
		d.account.Set(v)
		d.run(func(ctx context.Context) func() {
			me, _, err := d.App.Account(ctx)
			return func() {
				if err != nil {
					d.fail("无法读取账号，请重试")
					d.account.Set(accountView{me: v.me})
					return
				}
				d.account.Set(accountView{me: me})
			}
		})
	}
	group("Bangumi", func() {
		ui.DynamicOn(d.account.Get, func(v accountView) {
			label, note, action, do := "账号", "登录后会用番名获取资料", "登录", d.beginSignIn
			if v.waiting {
				label, note, action, do = "等待浏览器授权", "", "取消", d.cancelSignIn
			} else if v.me.ID != 0 {
				label, note, action, do = v.me.Nickname, "", "退出登录", d.signOut
				if label == "" {
					label = v.me.Name
				}
			}
			line(label, note, func() { plainButton(action, nil, do).Disabled(v.busy) })()
		})
	})
}

func (d *desk) beginSignIn() {
	raw, err := d.App.BeginSignIn()
	if err != nil || d.OpenBrowser == nil || d.OpenBrowser(raw) != nil {
		d.App.CancelSignIn()
		d.fail("无法打开浏览器，请重试")
		return
	}
	d.account.Set(accountView{waiting: true})
	d.expireLogin = d.c.After(10*time.Minute, func() {
		if d.App.CancelSignIn() {
			d.account.Set(accountView{})
			d.fail("登录已过期，请重试")
		}
	})
}

func (d *desk) cancelSignIn() {
	if d.App.CancelSignIn() {
		d.expireLogin()
		d.account.Set(accountView{})
	}
}

// OpenURL runs on the main thread. Only this desk can have started a login.
func (d *Desk) OpenURL(raw string) {
	if d.c == nil || d.ctx.Err() != nil || !d.account.Peek().waiting {
		return
	}
	d.run(func(ctx context.Context) func() {
		me, err := d.App.FinishSignIn(ctx, raw)
		if err == nil && me.ID == 0 {
			return nil
		}
		return func() {
			if d.ctx.Err() != nil {
				return
			}
			d.expireLogin()
			d.account.Set(accountView{me: me})
			if err != nil {
				d.fail("登录失败，请重试")
				return
			}
			d.set(func(v *settings.Settings) { v.Metadata, v.MetadataAsked = true, true })
			d.ShowMain()
		}
	})
}

func (d *desk) signOut() {
	v := d.account.Peek()
	d.account.Set(accountView{me: v.me, busy: true})
	d.run(func(ctx context.Context) func() {
		err := d.App.SignOut(ctx)
		return func() {
			if err != nil {
				d.account.Set(v)
				d.fail("退出登录失败，请重试")
				return
			}
			d.account.Set(accountView{})
		}
	})
}
