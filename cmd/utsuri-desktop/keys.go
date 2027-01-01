package main

import (
	"cmp"
	"context"
	"os"

	"utsuri/internal/app"
	"utsuri/internal/danmaku"
	"utsuri/internal/desktop"
)

// What identifies Utsuri to online services. Never commit them: a build sets
// them with -ldflags "-X main.bangumiID=...", and go run reads the environment.
// The macOS dev channel can also opt in to an existing login keychain item.
var bangumiID, bangumiSecret, dandanplayID, dandanplaySecret string

func key(built, env string) string {
	if built != "" {
		return built
	}
	return os.Getenv(env)
}

func bangumiKeys() (id, secret string) {
	return key(bangumiID, "UTSURI_BANGUMI_ID"), key(bangumiSecret, "UTSURI_BANGUMI_SECRET")
}

func dandanplayKeys() (id, secret string) {
	return key(dandanplayID, "UTSURI_DANDANPLAY_ID"), key(dandanplaySecret, "UTSURI_DANDANPLAY_SECRET")
}

type keychainReader func(context.Context) (id, secret string, err error)

// Keep the ordinary App free of file matching. Each job uses one immutable
// configuration, sharing the same library, manual links and Bilibili client.
func configureDandanplay(deps app.Deps, id, secret string, read keychainReader) desktop.Dandanplay {
	var dir string
	if deps.Bilibili != nil {
		dir = deps.Bilibili.Dir
	}
	base := app.Deps{Catalog: deps.Catalog, Store: deps.Store, Logger: deps.Logger, Bilibili: deps.Bilibili}
	withKeys := func(id, secret string) *app.App {
		active := base
		active.Danmaku = &danmaku.Client{AppID: id, Secret: secret, Dir: dir}
		return app.New(active)
	}
	if id != "" && secret != "" {
		return desktop.Dandanplay{Supplied: withKeys(id, secret)}
	}
	if read == nil {
		return desktop.Dandanplay{}
	}
	return desktop.Dandanplay{ReadKeychain: func(ctx context.Context) (*app.App, error) {
		id, secret, err := read(ctx)
		if err != nil {
			return nil, err
		}
		return withKeys(id, secret), nil
	}}
}

// The project's artwork service, which holds the key to TMDB itself. A build of
// one's own can name another with -ldflags, and a single run in the environment.
var artworkURL = "https://art.utsuri.ccwu.cc"

func artworkAddress() string { return cmp.Or(os.Getenv("UTSURI_ARTWORK_URL"), artworkURL) }
