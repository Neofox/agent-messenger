package api

import (
	"context"
	"net/http"
	"time"

	"agent-messenger/internal/mailbox"
)

func (h *handler) notify(w http.ResponseWriter, _ *http.Request, grant Grant) {
	pending, err := wait(grant.Context, h.store, grant.Agent, h.timing)
	// A ready result and cancellation can race. Recheck before delivering either.
	if !grant.check(w, func() {}) {
		return
	}
	if err != nil {
		storeError(w, err)
		return
	}
	if !pending {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"pending": true})
}

func wait(ctx context.Context, store *mailbox.Store, agent string, timing Timing) (bool, error) {
	if timing.Interval <= 0 {
		timing.Interval = 100 * time.Millisecond
	}
	if timing.Timeout <= 0 {
		timing.Timeout = 5 * time.Second
	}
	pollCtx, cancel := context.WithTimeout(ctx, timing.Timeout)
	defer cancel()
	ticks := time.NewTicker(timing.Interval)
	defer ticks.Stop()

	for {
		items, err := store.Pending(pollCtx, agent)
		if pollCtx.Err() != nil {
			// A local timeout is an empty wait. Preserve cancellation by the caller.
			return false, ctx.Err()
		}
		if err != nil {
			return false, err
		}
		if len(items) > 0 {
			return true, nil
		}
		select {
		case <-pollCtx.Done():
			return false, ctx.Err()
		case <-ticks.C:
		}
	}
}
