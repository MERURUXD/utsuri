package main

import (
	"context"
	"slices"
	"testing"

	"utsuri/internal/app"
	"utsuri/internal/danmaku"
	"utsuri/internal/domain"
)

func TestDandanplayWiring(t *testing.T) {
	deps := app.Deps{Bilibili: &danmaku.Bilibili{Dir: t.TempDir()}}
	reads := 0
	read := func(context.Context) (string, string, error) {
		reads++
		return "fixture-id", "fixture-secret", nil
	}
	supplied := configureDandanplay(deps, "fixture-id", "fixture-secret", read)
	want := []domain.DanmakuService{domain.Dandanplay, domain.Bilibili}
	if supplied.Supplied == nil || supplied.ReadKeychain != nil || !slices.Equal(supplied.Supplied.DanmakuServices(), want) {
		t.Fatal("expected supplied credentials to take precedence over the keychain")
	}
	keychain := configureDandanplay(deps, "", "", read)
	if keychain.Supplied != nil || keychain.ReadKeychain == nil || reads != 0 {
		t.Fatal("credential discovery accessed the keychain")
	}
	service, err := keychain.ReadKeychain(t.Context())
	if err != nil || reads != 1 || !slices.Equal(service.DanmakuServices(), want) {
		t.Fatal("authorized service must have Dandanplay and the Bilibili fallback")
	}
	if services := app.New(deps).DanmakuServices(); !slices.Equal(services, []domain.DanmakuService{domain.Bilibili}) {
		t.Fatal("activating Dandanplay changed the default service")
	}
	noKeys := configureDandanplay(deps, "", "", nil)
	if noKeys.Supplied != nil || noKeys.ReadKeychain != nil {
		t.Fatal("unexpected Dandanplay service without credentials")
	}
}
