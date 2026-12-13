package identity

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"

	"agent-messenger/internal/identity/dbgen"
)

// InboxCounts totals a terminal's unacknowledged incoming deliveries.
type InboxCounts struct {
	Direct int `json:"direct"`
	Group  int `json:"group"`
}

// InboxSignal reveals only whether anything is pending and an opaque
// comparison token for this listen credential's current queue.
type InboxSignal struct {
	Pending bool   `json:"pending"`
	Cursor  string `json:"cursor"`
}

// Enforce retention, the requested grant and both queues in one transaction.
// The owner identifier stays inside the registry as a stable cursor salt.
func (r *Registry) pendingDeliveries(ctx context.Context, key, scope string) ([]dbgen.PendingDeliveriesRow, string, error) {
	var ownerID string
	var rows []dbgen.PendingDeliveriesRow
	err := r.write(ctx, func(q *dbgen.Queries) error {
		client, err := activeClientRow(ctx, q, key, scope)
		if err != nil {
			return err
		}
		ownerID = client.OwnerID
		rows, err = q.PendingDeliveries(ctx, client.ID)
		return err
	})
	if err != nil {
		return nil, "", err
	}
	return rows, ownerID, nil
}

// InboxCounts reads both totals without advancing progress.
func (r *Registry) InboxCounts(ctx context.Context, readKey string) (InboxCounts, error) {
	rows, _, err := r.pendingDeliveries(ctx, readKey, "read")
	if err != nil {
		return InboxCounts{}, err
	}
	var counts InboxCounts
	for _, row := range rows {
		if row.Grouped != 0 {
			counts.Group++
		} else {
			counts.Direct++
		}
	}
	return counts, nil
}

// InboxSignal changes even when another delivery replaces an acknowledged one.
func (r *Registry) InboxSignal(ctx context.Context, listenKey string) (InboxSignal, error) {
	rows, ownerID, err := r.pendingDeliveries(ctx, listenKey, "listen")
	if err != nil {
		return InboxSignal{}, err
	}
	mac := hmac.New(sha256.New, []byte(listenKey))
	// The random owner ID is stable across restarts and absent from the
	// terminal API. A listen key and known delivery IDs alone are insufficient
	// to reproduce candidate cursors outside the registry.
	mac.Write([]byte("agent-messenger/inbox/v1\x00"))
	mac.Write([]byte(ownerID))
	mac.Write([]byte{0})
	// The SQL order is stable. Frame every ID with its namespace and length.
	var header [9]byte
	for _, row := range rows {
		header[0] = byte(row.Grouped)
		binary.BigEndian.PutUint64(header[1:], uint64(len(row.ID)))
		mac.Write(header[:])
		mac.Write([]byte(row.ID))
	}
	return InboxSignal{Pending: len(rows) > 0, Cursor: base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}, nil
}
