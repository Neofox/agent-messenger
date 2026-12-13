package dashboard

import (
	"net/http"
	"time"

	"agent-messenger/internal/identity"
)

type manageRequest struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
}

// Only the session holder sees these opaque management IDs and dates.
// Neither stored credential data nor the recovery digest goes to the UI.
type passkeySummary struct {
	ID      string    `json:"id"`
	Created time.Time `json:"created"`
	Used    time.Time `json:"used"`
}

type managementResult struct {
	status  int
	options challenge
	secret  string
	keys    []passkeySummary
}

func (result managementResult) write(a *accounts, w http.ResponseWriter) {
	switch {
	case result.status != 0:
		w.WriteHeader(result.status)
	case result.secret != "":
		a.setCookie(w, "flow-"+result.options.FlowID, result.secret, int(ceremonyLifetime.Seconds()))
		writeJSON(w, result.options)
	default:
		writeJSON(w, struct {
			Keys  []passkeySummary `json:"keys"`
			Limit int              `json:"limit"`
		}{result.keys, identity.MaxPasskeys})
	}
}

// A new credential can only be registered after a fresh assertion for this
// exact session. Removing a key requires proof from a different enrolled key.
// Neither operation receives an owner name or rotates the offline code.
func (a *accounts) manage(r *http.Request, req manageRequest, verified *ceremony) managementResult {
	a.mu.Lock()
	defer a.mu.Unlock()
	s, err := a.boundSession(r)
	if err != nil {
		return managementResult{status: authStatus(err)}
	}
	var account identity.Account
	var result managementResult
	if verified != nil {
		if verified.boundID != s.ID || verified.update.Handle != s.Handle || !a.now().Before(verified.expires) {
			return managementResult{status: http.StatusUnauthorized}
		}
		account, err = a.registry.ManagePasskey(r.Context(), verified.update, a.cookie(r, "session"), s.ID, verified.target)
		if err != nil {
			return managementResult{status: authStatus(err)}
		}
		if verified.update.Kind == "verify" {
			f := &ceremony{boundID: s.ID, expires: verified.expires}
			result.options, result.secret, result.status = a.issue(f, account, "add")
			return result
		}
	} else {
		account, err = a.registry.Account(r.Context(), s.Handle)
		if err != nil {
			return managementResult{status: authStatus(err)}
		}
		f := &ceremony{boundID: s.ID, expires: a.now().Add(ceremonyLifetime), target: req.Target}
		switch req.Kind {
		case "list":
		case "add":
			if len(account.Passkeys) >= identity.MaxPasskeys {
				return managementResult{status: http.StatusConflict}
			}
			result.options, result.secret, result.status = a.issue(f, account, "verify")
			return result
		case "remove":
			result.options, result.secret, result.status = a.issue(f, account, "remove")
			return result
		default:
			return managementResult{status: http.StatusBadRequest}
		}
	}
	for _, k := range account.Passkeys {
		result.keys = append(result.keys, passkeySummary{ID: k.ID, Created: k.Created, Used: k.Used})
	}
	return result
}
