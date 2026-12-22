// Package scheduler fires routines when they come due.
package scheduler

import (
	"context"
	"log/slog"
	"time"

	"github.com/anirudh-janga/agenda/internal/core"
)

// interval is how often to look. Schedules are precise to the minute, and
// looking often means changes made by other processes need no signal.
const interval = 5 * time.Second

// Run fires due routines until ctx is cancelled. What came due while nothing
// was running fires at once.
func Run(ctx context.Context, store *core.Store, log *slog.Logger) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		switch n, err := store.FireDue(ctx); {
		case ctx.Err() != nil:
			return
		case err != nil:
			log.Error("could not fire routines", "error", err)
		case n > 0:
			log.Info("fired routines", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
