package main

import "os"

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

// Public address of the project's artwork service.
var artworkURL string
