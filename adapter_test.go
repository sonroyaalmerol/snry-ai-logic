package snrymwp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

const smokeTimeout = 8 * time.Minute

func TestPiAdapterSmoke(t *testing.T) {
	if testing.Short() {
		t.Skip("skipped in short mode")
	}
	for _, tool := range []string{"node", "pi"} {
		if _, err := exec.LookPath(tool); err != nil {
			if os.Getenv("SNRY_MWP_REQUIRE_PI") != "" {
				t.Fatalf("%s not found: %v", tool, err)
			}
			t.Skipf("%s not found: %v", tool, err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), smokeTimeout)
	defer cancel()
	bin := filepath.Join(t.TempDir(), "snry-mwp")
	build := exec.CommandContext(ctx, goBin(), "build", "-o", bin, "./cmd/snry-mwp")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	smoke := exec.CommandContext(ctx, "node", "adapters/pi/tests/smoke.mjs")
	smoke.Dir = "."
	smoke.Env = append(os.Environ(), "SNRY_MWP_BIN="+bin)
	smoke.WaitDelay = 10 * time.Second
	out, err := smoke.CombinedOutput()
	if err != nil {
		t.Fatalf("node adapters/pi/tests/smoke.mjs: %v\n%s", err, out)
	}
	t.Log(string(out))
}

func goBin() string {
	if path, err := exec.LookPath("go"); err == nil {
		return path
	}
	return filepath.Join(runtime.GOROOT(), "bin", "go")
}
