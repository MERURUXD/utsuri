package mpv

import "testing"

func TestLoadfileSyntax(t *testing.T) {
	for v, want := range map[string]bool{"mpv 0.37.0": false, "mpv v0.37.0": false, "mpv 0.38.0": true, "mpv v0.42.0": true, "mpv v1.0.0": true, "mpv git-abc": true} {
		if indexed(v) != want {
			t.Error(v)
		}
	}
}
