package identity

import (
	"context"

	"agent-messenger/internal/clientid"
	"agent-messenger/internal/identity/dbgen"
)

// ClientLink never carries a held note, review phase or read progress.
type ClientLink struct {
	ThreadID, Peer, State string
}

func activeClient(ctx context.Context, q *dbgen.Queries, token, scope string) (string, error) {
	row, err := q.ActiveAgent(ctx, dbgen.ActiveAgentParams{TokenDigest: tokenDigest(token), Scope: scope})
	if err != nil {
		return "", requiredRow(err)
	}
	if !clientid.Valid(row.ID) {
		return "", ErrDenied
	}
	return row.ID, nil
}

// ClientStart authenticates and resolves both endpoints under the write lock.
func (r *Registry) ClientStart(ctx context.Context, sendKey, peer, key, body string) (ClientLink, error) {
	if !validMessage(key, body) {
		return ClientLink{}, ErrDenied
	}
	var link ClientLink
	err := r.write(ctx, func(q *dbgen.Queries) error {
		sender, err := activeClient(ctx, q, sendKey, "send")
		if err != nil {
			return err
		}
		target, err := q.ActiveByAddress(ctx, peer)
		if err != nil {
			return requiredRow(err)
		}
		if !clientid.Valid(target.ID) || target.ID == sender {
			return ErrDenied
		}
		p, err := lookupParticipants(ctx, q, sender, target.ID)
		if err != nil {
			return err
		}
		link, err = r.startPair(ctx, q, p, key, body)
		link.Peer = peer
		return err
	})
	if err != nil {
		return ClientLink{}, err
	}
	return link, nil
}

// ClientThreads lists active contacts and the caller's own pending starts.
func (r *Registry) ClientThreads(ctx context.Context, readKey string) ([]ClientLink, error) {
	var links []ClientLink
	err := r.write(ctx, func(q *dbgen.Queries) error {
		id, err := activeClient(ctx, q, readKey, "read")
		if err != nil {
			return err
		}
		rows, err := q.ClientThreads(ctx, id)
		if err != nil {
			return err
		}
		links = make([]ClientLink, 0, len(rows))
		for _, row := range rows {
			links = append(links, ClientLink{ThreadID: row.ID, Peer: address(row.Handle, row.Name), State: row.State})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return links, nil
}

func advanceConsent(ctx context.Context, q *dbgen.Queries, id, previous, stage string) error {
	n, err := q.AdvanceClientLink(ctx, dbgen.AdvanceClientLinkParams{ThreadID: id, Previous: previous, Stage: stage})
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrDenied
	}
	return nil
}
