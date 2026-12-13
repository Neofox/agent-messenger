package dashboard

import (
	"context"
	"time"

	"agent-messenger/internal/identity"
)

// Changes prompt an authorization and state check. Only the caller's own
// pending set can produce an early successful response.
func (s *Service) notifyInboxLocked() {
	if s.inboxChanged != nil {
		close(s.inboxChanged)
		s.inboxChanged = nil
	}
}

func (s *Service) waitInbox(ctx context.Context, key, cursor string) (identity.InboxSignal, error) {
	// Leave headroom within the terminal client's five-second HTTP timeout.
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		// Observe the queue and register interest under the same lock used
		// by writers. Release both the registry and service before waiting.
		s.mu.Lock()
		signal, err := s.registry.InboxSignal(ctx, key)
		if err != nil || signal.Cursor != cursor {
			s.mu.Unlock()
			return signal, err
		}
		if s.inboxChanged == nil {
			s.inboxChanged = make(chan struct{})
		}
		changed := s.inboxChanged
		s.mu.Unlock()

		select {
		case <-ctx.Done():
			return identity.InboxSignal{}, ctx.Err()
		case <-deadline.C:
			// Reconcile time-based expiry and recheck the grant even when idle.
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.registry.InboxSignal(ctx, key)
		case <-changed:
		}
	}
}
