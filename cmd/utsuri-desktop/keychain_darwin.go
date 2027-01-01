package main

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ffi"

	"utsuri/internal/domain"
)

const keychainOp = "read dandanplay credentials"

// Each lookup owns one native request. The system can leave a permission
// prompt open indefinitely, so Wait only blocks for a short interval.
type keychainAPI struct {
	Start   func() uintptr                    `ffi:"utsuri_dandanplay_start"`
	Wait    func(uintptr, *byte, int32) int32 `ffi:"utsuri_dandanplay_wait"`
	Release func(uintptr)                     `ffi:"utsuri_dandanplay_release"`
}

// The dev launcher's login keychain item is never queried at discovery
// time or by another channel. Binding is lazy too.
func devKeychain(channel string) keychainReader {
	if channel != "dev" {
		return nil
	}
	bind := sync.OnceValues(func() (keychainAPI, error) {
		var api keychainAPI
		err := ffi.New("UtsuriTransport", nil).Bind(&api)
		return api, err
	})
	return func(ctx context.Context) (string, string, error) {
		api, err := bind()
		if err != nil {
			return "", "", domain.E(domain.CodeUnsupported, keychainOp, nil)
		}
		return api.read(ctx)
	}
}

func (a keychainAPI) read(ctx context.Context) (string, string, error) {
	return readDandanplayItem(ctx, func(p *byte, n int32) int32 {
		const pending = -4
		request := a.Start()
		if request == 0 {
			return 0
		}
		defer a.Release(request)
		for ctx.Err() == nil {
			if code := a.Wait(request, p, n); code != pending {
				return code
			}
		}
		return -2
	})
}

// Only sanitized status codes cross into UI state. Neither the item nor a
// decoder error (which may include input) belongs in a log or preference.
func readDandanplayItem(ctx context.Context, read func(*byte, int32) int32) (string, string, error) {
	fail := func(code domain.Code) (string, string, error) {
		return "", "", domain.E(code, keychainOp, nil)
	}
	if ctx.Err() != nil {
		return fail(domain.CodeCanceled)
	}
	const limit = 16 << 10
	buf := make([]byte, limit)
	defer clear(buf)
	n := read(&buf[0], limit)
	if ctx.Err() != nil {
		return fail(domain.CodeCanceled)
	}
	switch n {
	case -1:
		return fail(domain.CodeNotFound)
	case -2:
		return fail(domain.CodeCanceled)
	case -3:
		return fail(domain.CodeInvalidArgument)
	}
	if n <= 0 || n > limit {
		return fail(domain.CodeUnavailable)
	}
	var pair struct {
		ID     string `json:"id"`
		Secret string `json:"secret"`
	}
	invalid := func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || r == utf8.RuneError
	}
	if json.Unmarshal(buf[:n], &pair) != nil || pair.ID == "" || pair.Secret == "" ||
		strings.ContainsFunc(pair.ID, invalid) || strings.ContainsFunc(pair.Secret, invalid) {
		return fail(domain.CodeInvalidArgument)
	}
	return pair.ID, pair.Secret, nil
}
