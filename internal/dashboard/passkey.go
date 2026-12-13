package dashboard

import (
	"bytes"
	"encoding/json/v2"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"agent-messenger/internal/identity"
)

const ceremonyLifetime = 5 * time.Minute

func newVerifier(host string) (*webauthn.WebAuthn, error) {
	timeout := webauthn.TimeoutConfig{Timeout: ceremonyLifetime, Enforce: true}
	return webauthn.New(&webauthn.Config{
		RPID: "localhost", RPDisplayName: "Relay Park",
		RPOrigins:              []string{"http://" + host},
		AuthenticatorSelection: protocol.AuthenticatorSelection{UserVerification: protocol.VerificationRequired},
		AttestationPreference:  protocol.PreferNoAttestation,
		Timeouts:               webauthn.TimeoutsConfig{Login: timeout, Registration: timeout},
	})
}

type passkeyUser struct {
	id, name    string
	credentials webauthn.Credentials
}

func (u passkeyUser) WebAuthnID() []byte                         { return []byte(u.id) }
func (u passkeyUser) WebAuthnName() string                       { return u.name }
func (u passkeyUser) WebAuthnDisplayName() string                { return u.name }
func (u passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

type ceremony struct {
	flowID          string
	boundID, target string
	user            passkeyUser
	session         *webauthn.SessionData
	update          identity.PasskeyUpdate
	expires         time.Time
}

type challenge struct {
	FlowID       string `json:"flowId"`
	PublicKey    any    `json:"publicKey"`
	RecoveryCode string `json:"recoveryCode,omitempty"`
}

func (f *ceremony) start(verifier *webauthn.WebAuthn, account identity.Account, kind string, timeout int) (challenge, error) {
	f.user = passkeyUser{id: account.ID, name: account.Handle}
	f.update = identity.PasskeyUpdate{Handle: account.Handle, Kind: kind, Revision: account.Revision}
	for _, key := range account.Passkeys {
		if f.target == key.ID {
			continue
		}
		var credential webauthn.Credential
		if json.Unmarshal(key.CredentialJSON, &credential) != nil || !bytes.Equal(credential.ID, key.CredentialID) ||
			len(credential.PublicKey) == 0 || credential.Authenticator.CloneWarning {
			return challenge{}, identity.ErrDenied
		}
		f.user.credentials = append(f.user.credentials, credential)
	}
	switch kind {
	case "login", "verify", "remove":
		if len(f.user.credentials) == 0 || kind == "remove" && len(f.user.credentials) != len(account.Passkeys)-1 {
			return challenge{}, identity.ErrDenied
		}
		options, session, err := verifier.BeginLogin(f.user)
		if err != nil {
			return challenge{}, err
		}
		options.Response.Timeout = timeout
		f.session = session
		return challenge{PublicKey: options.Response}, nil
	case "setup", "recover", "add":
		options, session, err := verifier.BeginRegistration(f.user,
			webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
			webauthn.WithExtensions(webauthn.WithExtensionCredProps()),
			webauthn.WithExclusions(f.user.credentials.CredentialDescriptors()),
		)
		if err != nil {
			return challenge{}, err
		}
		options.Response.Timeout = timeout
		f.session = session
		if kind == "add" {
			return challenge{PublicKey: options.Response}, nil
		}
		code, digest := newSecret()
		f.update.NextRecoveryDigest = digest[:]
		return challenge{PublicKey: options.Response, RecoveryCode: code}, nil
	default:
		return challenge{}, identity.ErrDenied
	}
}

// Decode only the expected WebAuthn JSON shape, then use the library's parser
// and verifier. Also require the literal origin, without URL normalization.
func (f *ceremony) verify(verifier *webauthn.WebAuthn, data []byte) error {
	var credential *webauthn.Credential
	var err error
	origin := verifier.Config.RPOrigins[0]
	switch f.update.Kind {
	case "setup", "recover", "add":
		var raw protocol.CredentialCreationResponse
		if json.Unmarshal(data, &raw, json.RejectUnknownMembers(true)) != nil {
			return identity.ErrDenied
		}
		parsed, e := raw.Parse()
		if e != nil || parsed.Response.CollectedClientData.Origin != origin || parsed.Response.AttestationObject.Format != "none" {
			return identity.ErrDenied
		}
		credential, err = verifier.CreateCredential(f.user, *f.session, parsed)
		if err != nil || !bytes.Equal(credential.ID, parsed.RawID) || credential.Extensions.RK != nil && !*credential.Extensions.RK {
			return identity.ErrDenied
		}
	case "login", "verify", "remove":
		var raw protocol.CredentialAssertionResponse
		if json.Unmarshal(data, &raw, json.RejectUnknownMembers(true)) != nil {
			return identity.ErrDenied
		}
		parsed, e := raw.Parse()
		if e != nil || parsed.Response.CollectedClientData.Origin != origin {
			return identity.ErrDenied
		}
		credential, err = verifier.ValidateLogin(f.user, *f.session, parsed)
		if err != nil || credential.Authenticator.CloneWarning {
			return identity.ErrDenied
		}
	default:
		return identity.ErrDenied
	}
	f.update.CredentialID = credential.ID
	f.update.CredentialJSON, err = json.Marshal(credential)
	return err
}
