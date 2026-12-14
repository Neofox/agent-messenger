package identity

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"math"
	"strings"
	"time"

	"agent-messenger/internal/clientid"
	"agent-messenger/internal/identity/dbgen"
	"agent-messenger/internal/inbox"
)

// ClaimClient binds an exact invitation address to the client's initial grants.
// Only digests reach the registry. Approval is a separate owner action.
func (r *Registry) ClaimClient(ctx context.Context, invitation, claimedAddress string, digests clientid.Digests) (Agent, error) {
	id, err := digests.ID()
	if err != nil {
		return Agent{}, ErrDenied
	}
	grants := make(map[string][]byte, 3)
	for scope, encoded := range map[string]string{"read": digests.Read, "send": digests.Send, "listen": digests.Listen} {
		digest, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
		if err != nil {
			return Agent{}, ErrDenied
		}
		grants[scope] = digest
	}
	var agent Agent
	err = r.write(ctx, func(q *dbgen.Queries) error {
		// IDs remain reserved even when every grant has been replaced.
		if _, err := q.AgentByID(ctx, id); err == nil {
			return ErrDenied
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		for _, digest := range grants {
			used, err := q.ReservedDigest(ctx, digest)
			if err != nil {
				return err
			}
			if used != 0 {
				return ErrDenied
			}
		}
		var err error
		agent, err = r.enroll(ctx, q, invitation, id, &claimedAddress, grants)
		return err
	})
	if err != nil {
		return Agent{}, err
	}
	return agent, nil
}

// ClientConversation orients one open terminal link toward the viewing owner.
type ClientConversation struct {
	Local, Peer     string
	LocalID, PeerID string
	Thread          Thread
	Delegation      *TaskList
	BlockedTypes    []string
	TextOnly        bool `json:"textOnly,omitempty"`
}

// ClientConversations includes pending owner reviews and accepted conversations.
func (r *Registry) ClientConversations(ctx context.Context, ownerToken string) ([]ClientConversation, error) {
	var views []ClientConversation
	err := r.write(ctx, func(q *dbgen.Queries) error {
		owner, err := lookupOwner(ctx, q, ownerToken)
		if err != nil {
			return err
		}
		pairs, err := q.OpenClientPairs(ctx, owner.ID)
		if err != nil {
			return err
		}
		views = make([]ClientConversation, 0, len(pairs))
		for _, pair := range pairs {
			local, peer := address(pair.SenderHandle, pair.SenderName), address(pair.ReceiverHandle, pair.ReceiverName)
			localID, peerID := pair.InitiatorID, pair.RecipientID
			if owner.ID != pair.SenderOwner || strings.HasPrefix(pair.SenderName, "guest-") {
				local, peer = peer, local
				localID, peerID = peerID, localID
			}
			thread, err := threadView(ctx, q, pair.ID, pair.State, pair.InitiatorID, localID, peerID)
			if err != nil {
				return err
			}
			view := ClientConversation{TextOnly: pair.TextOnly != 0, Local: local, Peer: peer, LocalID: localID, PeerID: peerID, Thread: thread}
			if pair.State == "active" {
				view.BlockedTypes, err = q.BlockedMessageTypes(ctx, dbgen.BlockedMessageTypesParams{ThreadID: pair.ID, OwnerID: owner.ID})
				if err != nil {
					return err
				}
			}
			if pair.State == "active" && pair.SenderOwner == pair.ReceiverOwner {
				contact, err := q.TaskContactByID(ctx, pair.ID)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				if err == nil {
					list, err := taskList(ctx, q, contact, false)
					if err != nil {
						return err
					}
					view.Delegation = &list
				}
			}
			views = append(views, view)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return views, nil
}

// ClientMessage carries incoming metadata. Only ClientRead populates Body.
type ClientMessage struct {
	Attachment                        string `json:"attachment,omitempty"`
	ThreadID, ID, From, ReplyTo, Body string
	Kind, Origin, Type                string
	At                                time.Time
}

// InboxPage contains queued incoming metadata in commit order. Next identifies
// the last returned message only when more queued messages follow it.
type InboxPage struct {
	Items     []ClientMessage
	Next      string
	Remaining int
}

// ClientInbox lists one page of received messages without acknowledging them.
// Anchor lookup, queue count and page selection share one transaction.
func (r *Registry) ClientInbox(ctx context.Context, readKey, view, after string) (InboxPage, error) {
	if !inbox.ValidView(view) || view == "system" {
		return InboxPage{}, ErrDenied
	}
	var page InboxPage
	err := r.write(ctx, func(q *dbgen.Queries) error {
		clientID, err := activeClient(ctx, q, readKey, "read")
		if err != nil {
			return err
		}
		params := dbgen.ClientIncomingParams{ClientID: clientID, InboxView: view}
		if after != "" {
			anchor, err := incomingTarget(ctx, q, clientID, view, after)
			if err != nil {
				return err
			}
			params.AfterSequence = anchor.Sequence
		}
		rows, err := q.ClientIncoming(ctx, params)
		if err != nil {
			return err
		}
		page.Items = make([]ClientMessage, 0, len(rows))
		for _, row := range rows {
			page.Items = append(page.Items, incomingMetadata(row))
		}
		if len(rows) > 0 {
			page.Remaining, page.Next, err = pageContinuation(rows[0].Total, len(rows), rows[len(rows)-1].ID)
		}
		return err
	})
	if err != nil {
		return InboxPage{}, err
	}
	return page, nil
}

// pageContinuation checks the count for the authorized, filtered rows.
func pageContinuation(total int64, count int, lastID string) (int, string, error) {
	if total < int64(count) || total > math.MaxInt {
		return 0, "", errStore
	}
	if int(total) == count {
		return 0, "", nil
	}
	return int(total) - count, lastID, nil
}

// ClientRead retrieves one incoming message on a still-active link.
func (r *Registry) ClientRead(ctx context.Context, readKey, threadID, id string) (ClientMessage, error) {
	var message ClientMessage
	err := r.write(ctx, func(q *dbgen.Queries) error {
		_, row, err := clientThreadMessage(ctx, q, readKey, threadID, id)
		if err != nil {
			return err
		}
		message = incomingMetadata(row)
		message.Body, err = q.ClientMessageBody(ctx, row.Sequence)
		return err
	})
	if err != nil {
		return ClientMessage{}, err
	}
	return message, nil
}

func incomingMetadata(row dbgen.ClientIncomingRow) ClientMessage {
	return ClientMessage{
		ThreadID: row.ThreadID, ID: row.ID, From: address(row.Handle, row.Name),
		At: time.Unix(0, row.AtNs).UTC(), ReplyTo: row.ReplyTo, Kind: row.Kind, Type: row.MessageType, Origin: row.Origin, Attachment: row.Attachment,
	}
}

// Anchors, reads and acknowledgements require live incoming history, even
// when a previous acknowledgement has removed the target from the queue.
func incomingTarget(ctx context.Context, q *dbgen.Queries, clientID, view, id string) (dbgen.ClientIncomingRow, error) {
	rows, err := q.ClientIncoming(ctx, dbgen.ClientIncomingParams{ClientID: clientID, InboxView: view, MessageID: id})
	if err != nil {
		return dbgen.ClientIncomingRow{}, err
	}
	if len(rows) != 1 {
		return dbgen.ClientIncomingRow{}, ErrDenied
	}
	return rows[0], nil
}

func clientThreadMessage(ctx context.Context, q *dbgen.Queries, readKey, threadID, id string) (string, dbgen.ClientIncomingRow, error) {
	if threadID == "" || id == "" {
		return "", dbgen.ClientIncomingRow{}, ErrDenied
	}
	clientID, err := activeClient(ctx, q, readKey, "read")
	if err != nil {
		return "", dbgen.ClientIncomingRow{}, err
	}
	row, err := incomingTarget(ctx, q, clientID, "all", id)
	if err != nil {
		return "", dbgen.ClientIncomingRow{}, err
	}
	if row.ThreadID != threadID {
		return "", dbgen.ClientIncomingRow{}, ErrDenied
	}
	return clientID, row, nil
}
