//go:build !darwin

package main

import "utsuri/internal/desktop"

func newTransport(*windows) desktop.TransportFactory { return nil }
