package identity

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"time"

	"agent-messenger/internal/clientid"
	"agent-messenger/internal/identity/dbgen"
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

// ClientTarget resolves an exact address only for an approved, active client.
func (r *Registry) ClientTarget(ctx context.Context, target string) (Agent, error) {
	row, err := r.queries.ActiveByAddress(ctx, target)
	if err != nil {
		return Agent{}, storeError(requiredRow(err))
	}
	if !clientid.Valid(row.ID) {
		return Agent{}, ErrDenied
	}
	return Agent{ID: row.ID, OwnerID: row.OwnerID, Address: target}, nil
}

// ClientConversation orients one open Muse/client link toward the viewing owner.
type ClientConversation struct {
	Local, Peer string
	Thread      Thread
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
			if !clientid.Valid(pair.ClientID) {
				continue
			}
			local, peer := address(pair.ClientHandle, pair.Name), address(pair.MuseHandle, "muse")
			localID, peerID := pair.ClientID, pair.MuseID
			if owner.ID != pair.ClientOwner {
				local, peer = peer, local
				localID, peerID = peerID, localID
			}
			thread, err := threadView(ctx, q, pair.ID, pair.State, pair.InitiatorID, localID, peerID)
			if err != nil {
				return err
			}
			views = append(views, ClientConversation{Local: local, Peer: peer, Thread: thread})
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
	ThreadID, ID, From, ReplyTo, Body string
	At                                time.Time
}

// ClientInbox lists received messages in commit order without acknowledging them.
func (r *Registry) ClientInbox(ctx context.Context, readKey string) ([]ClientMessage, error) {
	return r.clientIncoming(ctx, readKey, "", "")
}

// ClientRead retrieves one incoming message on a still-active link.
func (r *Registry) ClientRead(ctx context.Context, readKey, threadID, id string) (ClientMessage, error) {
	if threadID == "" || id == "" {
		return ClientMessage{}, ErrDenied
	}
	messages, err := r.clientIncoming(ctx, readKey, threadID, id)
	if err != nil {
		return ClientMessage{}, err
	}
	if len(messages) != 1 {
		return ClientMessage{}, ErrDenied
	}
	return messages[0], nil
}

func (r *Registry) clientIncoming(ctx context.Context, readKey, threadID, id string) ([]ClientMessage, error) {
	var messages []ClientMessage
	err := r.write(ctx, func(q *dbgen.Queries) error {
		_, rows, err := clientIncomingRows(ctx, q, readKey, threadID, id)
		if err != nil {
			return err
		}
		messages = make([]ClientMessage, 0, len(rows))
		for _, row := range rows {
			messages = append(messages, ClientMessage{
				ThreadID: row.ThreadID, ID: row.ID, From: address(row.Handle, "muse"),
				At: time.Unix(0, row.AtNs).UTC(), ReplyTo: row.ReplyTo, Body: row.Body,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return messages, nil
}

// Use the same live credential and link checks for the inbox, exact reads
// and acknowledgements. The caller holds the write transaction throughout.
func clientIncomingRows(ctx context.Context, q *dbgen.Queries, readKey, threadID, id string) (string, []dbgen.ClientIncomingRow, error) {
	client, err := q.ActiveAgent(ctx, dbgen.ActiveAgentParams{TokenDigest: tokenDigest(readKey), Scope: "read"})
	if err != nil {
		return "", nil, requiredRow(err)
	}
	if !clientid.Valid(client.ID) {
		return "", nil, ErrDenied
	}
	rows, err := q.ClientIncoming(ctx, dbgen.ClientIncomingParams{
		OwnerID: client.OwnerID, ClientID: client.ID, ThreadID: threadID, MessageID: id,
	})
	return client.ID, rows, err
}
