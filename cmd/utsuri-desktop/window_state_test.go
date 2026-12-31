package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
)

func TestWindowStateDataDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("AppData", home)
	t.Cleanup(func() {
		mygo.App.SetName("")
		mygo.App.SetPath(mygo.PathUserData, "")
	})

	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	check := func(data, want string) {
		t.Helper()
		configureApp(data)
		got, err := mygo.App.Path(mygo.PathUserData)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("-data %q: window-state.json directory = %q, want %q", data, got, want)
		}
	}
	check("", filepath.Join(config, "Utsuri"))
	data := t.TempDir()
	check(data, data)
}
