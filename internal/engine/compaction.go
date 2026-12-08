package engine

import (
	"context"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/compaction"
)

type (
	CompactionEvent  = compaction.Event
	CompactionResult = compaction.Result
)

func (e *Engine) OnBeforeCompact(ctx context.Context, ev CompactionEvent) CompactionResult {
	return compaction.BeforeCompact(ctx, e.host, e.doer, e.cfg.Endpoints, e.cfg.Models.Compaction, ev)
}
