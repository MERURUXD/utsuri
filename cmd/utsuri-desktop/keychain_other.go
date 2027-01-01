//go:build !darwin

package main

func devKeychain(string) keychainReader { return nil }
