package main

import (
	"cmp"
	"os"
)

// What identifies Utsuri to online services. Never commit them: a build sets
// them with -ldflags "-X main.bangumiID=...", and go run reads the environment.
// Without them, the features that need them stay hidden.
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

// The project's artwork service, which holds the key to TMDB itself. A build of
// one's own can name another with -ldflags, and a single run in the environment.
var artworkURL = "https://art.utsuri.ccwu.cc"

func artworkAddress() string { return cmp.Or(os.Getenv("UTSURI_ARTWORK_URL"), artworkURL) }
