package worker_test

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/worker"
)

func TestExecRunnerKillsAfterStdioClosed(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not found")
	}
	started := time.Now()
	res, err := worker.ExecRunner{}.Run(context.Background(), "sh", []string{"-c", "exec >&- 2>&-; sleep 5"}, worker.RunOpts{Timeout: 200 * time.Millisecond}, nil)
	must(t, err)
	if !res.Killed || res.Code == 0 {
		t.Fatalf("result = %+v, want killed with nonzero code", res)
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("kill took %s", elapsed)
	}
}
