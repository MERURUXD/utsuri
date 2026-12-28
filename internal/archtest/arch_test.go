// Package archtest enforces the dependency rules of AGENTS.md.
package archtest

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const module = "utsuri/"

// allowed lists the internal packages each package may import in non-test code.
var allowed = map[string][]string{
	"internal/domain":           {},
	"internal/testmedia":        {},
	"internal/parser":           {"internal/domain"},
	"internal/numbering":        {"internal/domain", "internal/parser"},
	"internal/probe":            {"internal/domain"},
	"internal/subtitle":         {"internal/domain"},
	"internal/danmaku":          {"internal/domain"},
	"internal/artwork":          {"internal/domain"},
	"internal/bangumi":          {"internal/domain"},
	"internal/playback":         {"internal/domain"},
	"internal/playback/mpv":     {"internal/domain", "internal/playback"},
	"internal/library":          {"internal/domain", "internal/parser", "internal/probe"},
	"internal/watch":            {"internal/domain", "internal/playback"},
	"internal/store/sqlite":     {"internal/domain", "internal/library", "internal/watch", "internal/numbering", "internal/parser"},
	"internal/schedule":         {"internal/domain"},
	"internal/release":          {"internal/domain"},
	"internal/download":         {"internal/domain"},
	"internal/settings":         {"internal/domain"},
	"internal/follow":           {"internal/domain", "internal/parser"},
	"internal/app":              {"internal/artwork", "internal/bangumi", "internal/danmaku", "internal/domain", "internal/follow", "internal/library", "internal/numbering", "internal/parser", "internal/playback", "internal/probe", "internal/subtitle", "internal/watch"},
	"internal/desktop/glass":    {},
	"internal/desktop/lineicon": {},
	"internal/desktop":          {"internal/app", "internal/desktop/glass", "internal/desktop/lineicon", "internal/domain", "internal/library", "internal/playback", "internal/schedule", "internal/settings"},
}

// restricted maps third-party import prefixes to the only packages allowed to use them.
var restricted = map[string][]string{
	"github.com/ebitengine/purego": {"internal/playback/mpv"},
	"modernc.org/sqlite":           {"internal/store/sqlite"},
	"github.com/anacrolix":         {"internal/download"},
	"github.com/egoist/mygo":       {"internal/desktop", "internal/desktop/glass", "cmd/utsuri-desktop"},
}

func TestDependencyDirection(t *testing.T) {
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && strings.HasPrefix(d.Name(), ".") && path != root {
			return filepath.SkipDir
		}
		if d.IsDir() && path != root {
			// A nested module, such as the UI samples, has rules of its own.
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
				return filepath.SkipDir
			}
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		pkg := filepath.ToSlash(rel)
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			name, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			if name == "C" {
				t.Errorf("%s: cgo is not allowed", path)
			}
			for prefix, owners := range restricted {
				if strings.HasPrefix(name, prefix) && !slices.Contains(owners, pkg) {
					t.Errorf("%s imports %s, reserved for %s", path, name, strings.Join(owners, ", "))
				}
			}
			rules, known := allowed[pkg]
			if inner, ok := strings.CutPrefix(name, module); ok && known && !slices.Contains(rules, inner) {
				t.Errorf("%s must not import %s", path, name)
			}
		}
		if _, known := allowed[pkg]; !known && strings.HasPrefix(pkg, "internal/") && pkg != "internal/archtest" {
			t.Errorf("%s: package has no dependency rule; add one", pkg)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
