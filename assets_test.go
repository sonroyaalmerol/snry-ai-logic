package snrymwp

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
)

var embedded = []string{
	"adapters/agy/README.md",
	"adapters/agy/rules/mwp.md",
	"adapters/pi/bin.ts",
	"adapters/pi/index.ts",
	"adapters/pi/limits.ts",
	"adapters/pi/package.json",
	"adapters/pi/scout.ts",
	"workflows/mwp/CONTEXT.md",
	"workflows/mwp/stages/01_research/CONTEXT.md",
	"workflows/mwp/stages/02_design/CONTEXT.md",
	"workflows/mwp/stages/03_plan/CONTEXT.md",
	"workflows/mwp/stages/04_execute/CONTEXT.md",
	"workflows/mwp/workers/discover.md",
	"workflows/mwp/workers/review.md",
}

func TestFilesEmbedsTheContractsThePiAdapterAndTheAgyBundle(t *testing.T) {
	var got []string
	err := fs.WalkDir(FS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		got = append(got, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, embedded) {
		t.Fatalf("embedded files = %s, want %s", strings.Join(got, " "), strings.Join(embedded, " "))
	}
	for _, path := range embedded {
		info, err := fs.Stat(Files(), path)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			t.Errorf("fs.Stat(Files(), %q) = %+v, %v, want a non-empty regular file", path, info, err)
		}
	}
	for _, path := range []string{"adapters/pi/tests", "adapters/pi/node_modules", "adapters/pi/tsconfig.json", "adapters/agy/plugin.json", "adapters/agy/mcp_config.json", "adapters/agy/hooks.json", "workflows/mwp/runs"} {
		if _, err := fs.Stat(FS, path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("fs.Stat(FS, %q) = %v, want %v", path, err, fs.ErrNotExist)
		}
	}
}
