package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"unsafe"

	"utsuri/internal/domain"
)

// The real reader is never invoked by tests, including on macOS.
func TestDandanplayKeychainForDevOnly(t *testing.T) {
	if devKeychain("") != nil || devKeychain("preview") != nil || devKeychain("dev") == nil {
		t.Fatal("only Dev may offer the login keychain")
	}
}

func TestDandanplayItem(t *testing.T) {
	const valid = `{"secret":"fixture-secret","id":"fixture-id"}`
	for _, tc := range []struct {
		name   string
		data   string
		status int32
		code   domain.Code
	}{
		{"valid", valid, 0, ""},
		{"not found", "", -1, domain.CodeNotFound},
		{"denied", "", -2, domain.CodeCanceled},
		{"too large", "", -3, domain.CodeInvalidArgument},
		{"unavailable", "", 0, domain.CodeUnavailable},
		{"bad length", "", 99999, domain.CodeUnavailable},
		{"broken JSON", `{"id":"fixture-id","secret":fixture-secret}`, 0, domain.CodeInvalidArgument},
		{"missing field", `{"id":"fixture-id"}`, 0, domain.CodeInvalidArgument},
		{"space", `{"id":"fixture id","secret":"fixture-secret"}`, 0, domain.CodeInvalidArgument},
		{"newline", `{"id":"fixture-id","secret":"fixture\nsecret"}`, 0, domain.CodeInvalidArgument},
		{"control", `{"id":"fixture-id","secret":"fixture\u0000secret"}`, 0, domain.CodeInvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buffer []byte
			id, secret, err := readDandanplayItem(t.Context(), func(p *byte, n int32) int32 {
				buffer = unsafe.Slice(p, n)
				if tc.status != 0 {
					return tc.status
				}
				return int32(copy(buffer, tc.data))
			})
			if !bytes.Equal(buffer, make([]byte, len(buffer))) {
				t.Error("reader left bytes in its temporary buffer")
			}
			if domain.CodeOf(err) != tc.code {
				t.Fatalf("got %q, want %q", domain.CodeOf(err), tc.code)
			}
			if err != nil {
				if id != "" || secret != "" || strings.Contains(err.Error(), "fixture") {
					t.Fatal("reader disclosed input on failure")
				}
			} else if id != "fixture-id" || secret != "fixture-secret" {
				t.Fatal("reader did not decode the dev launcher's item")
			}
		})
	}
}

func TestDandanplayItemCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	id, secret, err := readDandanplayItem(ctx, func(p *byte, n int32) int32 {
		cancel()
		return int32(copy(unsafe.Slice(p, n), `{"id":"fixture-id","secret":"fixture-secret"}`))
	})
	if domain.CodeOf(err) != domain.CodeCanceled || id != "" || secret != "" {
		t.Fatal("accepted the prompt's result after cancellation")
	}
	_, _, err = readDandanplayItem(ctx, func(*byte, int32) int32 {
		t.Fatal("read the keychain after cancellation")
		return 0
	})
	if domain.CodeOf(err) != domain.CodeCanceled {
		t.Fatalf("got %q for cancellation", domain.CodeOf(err))
	}
}

func TestDandanplayReleasesNativeRequestWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var starts, waits, releases int
	api := keychainAPI{
		Start: func() uintptr { starts++; return 12 },
		Wait: func(id uintptr, p *byte, n int32) int32 {
			waits++
			if id != 12 || waits > 2 {
				t.Fatal("unexpected native wait")
			}
			if waits == 2 {
				cancel()
			}
			return -4
		},
		Release: func(id uintptr) {
			if id != 12 {
				t.Fatal("unexpected released request")
			}
			releases++
		},
	}
	for range 2 {
		id, secret, err := api.read(ctx)
		if id != "" || secret != "" || domain.CodeOf(err) != domain.CodeCanceled {
			t.Fatal("canceled lookup returned credentials")
		}
	}
	if starts != 1 || waits != 2 || releases != 1 {
		t.Fatalf("native lifecycle %d/%d/%d", starts, waits, releases)
	}
}
