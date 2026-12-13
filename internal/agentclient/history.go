package agentclient

import "context"

type historyItem struct {
	messageMetadata
	From string `json:"from"`
	To   string `json:"to"`
}

func (c client) history(ctx context.Context, key, thread, before string) (any, error) {
	const threadLimit = 50
	in := struct {
		ThreadID string `json:"threadId"`
		Before   string `json:"before,omitzero"`
	}{ThreadID: thread, Before: before}
	var page pageResponse[historyItem]
	if err := c.post(ctx, "history", key, in, &page); err != nil {
		return nil, err
	}
	maximum := threadLimit
	if before != "" {
		maximum--
	}
	var peer string
	return page.validate(before, maximum, func(m historyItem) (string, bool) {
		if m.ThreadID != thread || !m.messageMetadata.valid() {
			return "", false
		}
		other := m.From
		if m.From == c.local {
			other = m.To
		} else if m.To != c.local {
			return "", false
		}
		if !c.validPeer(other) || peer != "" && peer != other {
			return "", false
		}
		peer = other
		return m.ID, true
	})
}

func (c client) sent(ctx context.Context, key, thread, id string) (any, error) {
	var out struct {
		historyItem
		Body string `json:"body"`
	}
	if err := c.post(ctx, "sent", key, messageTarget{ThreadID: thread, ID: id}, &out); err != nil {
		return nil, err
	}
	if out.ThreadID != thread || out.ID != id || out.From != c.local || !c.validPeer(out.To) ||
		!out.messageMetadata.valid() || !out.Attachment.validBody(out.Body) {
		return nil, errUnavailable
	}
	return out, nil
}
