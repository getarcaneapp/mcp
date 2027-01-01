// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package passkey

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// stepUpNote describes the step-up token every passkey management and
// MFA change takes. Arcane v3.2.1 reads it from the X-Step-Up-Token header
// (passkey/handler.go:126-161) and accepts a completed step-up transaction
// of the same user and session that has not expired
// (VerifyStepUpToken, passkey/service.go:772-791), so it is reusable. The
// authenticator app gives one too since v3.6.0 (CreateTOTPStepUpGrant,
// passkey/totp.go:194-202).
const stepUpNote = "Step-up token from `passkey.step_up_password`, `passkey.step_up_finish` or, since Arcane v3.6.0, `passkey.step_up_totp`, proving a fresh re-authentication of this session. Reusable until it expires, 5 minutes after the re-authentication started. Needed: without a valid one Arcane answers 401 'fresh step-up authentication is required'."

// Sentences several usages share.
const (
	// stepUpSources closes "Needs stepUpToken from" in the usages.
	stepUpSources = "passkey.step_up_password, passkey.step_up_finish or passkey.step_up_totp"
	// ownAccountNote: the session-only actions act on the account of the
	// session they use, which is this server's own, and a password login of
	// it then answers mfa_required, which this server cannot complete
	// (internal/arcane/client.go).
	ownAccountNote = "That account is the one this server logs in with (ARCANE_USERNAME), and with MFA on its next password login stops at mfa_required, which this server cannot complete: after a restart, or once its session ends, every action that needs a session fails, passkey.mfa_disable included, until MFA is turned off in the web UI or with the manager's `arcane admin reset-mfa` command. Tell the user before calling it. "
	// totpCodeRules: verifyTOTP (passkey/totp.go:232-271) counts the attempt
	// before it checks the code, and lets one a minute through after five.
	totpCodeRules = "Each code works once, the one that finished the setup included, and using one refuses the older ones too: wait for the next code. A wrong or used code answers 400 'invalid authenticator code', and an account without an authenticator app 409. After 5 wrong codes in a row Arcane accepts one try a minute (429) until a right one. It also allows 5 calls per minute per client IP on this route (429)."
	// totpCodeNote describes the code an app shows (validateTOTPCode,
	// passkey/totp.go:273-283).
	totpCodeNote = "The 6-digit code the authenticator app shows now, asked from the user. Spaces do not matter, the code just before and the one just after are accepted too, and each code works once."
)

// stepUpRefused is the 401 every action taking a stepUpToken answers when
// the token is missing, expired or of another session
// (passkeyHTTPError, passkey/handler.go:533 at v3.4.2, for
// ErrPasskeyStepUpRequired of VerifyStepUpToken and ensureActiveSession,
// passkey/service.go). Arcane gives it after accepting the session, so it
// is final: renewing the session and replaying would refuse the token
// again, and a renewal that falls back to a fresh login (when the refresh
// fails) starts a new session and voids every token of the old one.
var stepUpRefused = toolutil.ArgumentRefusal{
	Detail: "fresh step-up authentication is required",
	Hint:   "Arcane accepted this server's session and refused the stepUpToken: it is missing, expired (5 minutes after its re-authentication began) or was made in an earlier session of this server, or Arcane has just ended that session. Get a new one with passkey.step_up_password (which also renews an ended session), passkey.step_up_totp or passkey.step_up_finish and repeat the call with it. This server sends such a refused call once, without renewing its session.",
}

// sessionOnly closes the usage of the routes that need the caller's own
// session: Arcane v3.2.1 answers 403 without one
// (requireInteractiveSession, passkey/handler.go:508-518), and this server
// refuses such a call itself when it has only an API key.
const sessionOnly = "Needs a logged-in session (ARCANE_USERNAME/ARCANE_PASSWORD), an API key alone is refused."

// Actions of the auth domain that a passkey login starts from and hands on
// to. A domain package imports no other one, so their IDs are written here.
const (
	actionAuthLogin   = "auth.login"
	actionAuthRefresh = "auth.refresh"
)

// Example values the examples share. Each has the shape Arcane v3.2.1
// issues or accepts (backend/internal/passkey/service.go) and is none of a
// real instance: IDs are random version 4 UUIDs (uuid.New), the step-up
// token 43 base64url characters (kit.RandomString(43)) that say what they
// are, a recovery code 16 random bytes in unpadded base32, grouped by four,
// and the PKCE pair the example of RFC 7636 appendix B (a 32-byte verifier
// and its S256 challenge, as Arcane checks them). exampleTotpCode has the 6
// digits of an authenticator app's code. exampleRawID is what the
// authenticator calls the passkey, the id and rawId of its answers: 16
// bytes in base64url.
const (
	exampleEnrolledID    = "090ccc36-4f47-463f-83d5-cdc8229692d6"
	exampleRawID         = "bxa7ZyhUA-HchOHr6ZyYsQ"
	exampleStepUpToken   = "example-step-up-token-of-43-characters-only"
	exampleCeremonyID    = "795afdde-a7f3-4124-b8ae-0c6ad54fe083"
	exampleTransactionID = "6864a977-095c-4a17-b4cd-b49207836dd4"
	exampleRecoveryCode  = "YH2M-PN34-4KA5-CJSJ-OUQP-23BL-AQ"
	exampleTotpCode      = "492039"
	exampleCodeVerifier  = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	exampleCodeChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	examplePasskeyName   = "Work laptop"
	examplePassword      = "Example-Password-42!"
)

// exampleAttestation and exampleAssertion are the PublicKeyCredential JSON
// a platform authenticator returns (navigator.credentials.create and .get,
// serialized), for a relying party at https://arcane.example.com: binary
// fields in unpadded base64url, a "none" attestation with a P-256 key, and
// an assertion signed by that key for the user handle of a user ID. Both
// parse and verify (against the challenges they carry) with
// go-webauthn/webauthn v0.18.2, the library Arcane v3.2.1 decodes them
// with (backend/go.mod). The key was made for these examples and thrown
// away.
var (
	exampleAttestation = map[string]any{
		"id": exampleRawID, "rawId": exampleRawID, "type": "public-key",
		"authenticatorAttachment": "platform",
		"response": map[string]any{
			"clientDataJSON":    "eyJ0eXBlIjoid2ViYXV0aG4uY3JlYXRlIiwiY2hhbGxlbmdlIjoiSzVrQVJJa095bmdGNWlMeFBUUy1PN00zSnBETzdEZlMyZUEwS1hOS0pQQSIsIm9yaWdpbiI6Imh0dHBzOi8vYXJjYW5lLmV4YW1wbGUuY29tIiwiY3Jvc3NPcmlnaW4iOmZhbHNlfQ",
			"attestationObject": "o2NmbXRkbm9uZWdhdHRTdG10oGhhdXRoRGF0YViUXIsurXbg-wLFm2WSHqpRaYJFyRG1ZWtpu4WE9-ccUmFFAAAAAAAAAAAAAAAAAAAAAAAAAAAAEG8Wu2coVAPh3ITh6-mcmLGlAQIDJiABIVgg4zuXN73SXMBSjGaw-uBwIKrKZTsNDLyvwGdj9HrT2ZkiWCBSROGajD9rjycy8djK_2ZI6ssAzK-iNRgPLNb9YrFCng",
			"transports":        []any{"internal", "hybrid"},
		},
		"clientExtensionResults": map[string]any{},
	}
	exampleAssertion = map[string]any{
		"id": exampleRawID, "rawId": exampleRawID, "type": "public-key",
		"authenticatorAttachment": "platform",
		"response": map[string]any{
			"clientDataJSON":    "eyJ0eXBlIjoid2ViYXV0aG4uZ2V0IiwiY2hhbGxlbmdlIjoiWHVOaHBvU3RqS3Z6NmI5QWlIUDNZYW5sWTRmaWh4MU1seUZLeVBTVzYwWSIsIm9yaWdpbiI6Imh0dHBzOi8vYXJjYW5lLmV4YW1wbGUuY29tIiwiY3Jvc3NPcmlnaW4iOmZhbHNlfQ",
			"authenticatorData": "XIsurXbg-wLFm2WSHqpRaYJFyRG1ZWtpu4WE9-ccUmEFAAAAAQ",
			"signature":         "MEUCICaLGtrCk-zzoMtaVEMMT8eT1CUNCr1e8F6RV6JDTbCMAiEAtLg9DMMoHaICCZxWNsw_AXEHgUm8IiUE4UUHYB-hDCM",
			"userHandle":        "N2MxZTlmNDItM2I4ZC00YTZlLTlmMDUtMmQ0YzhiMWE2ZTkz",
		},
		"clientExtensionResults": map[string]any{},
	}
)

// attestationNote and assertionNote describe the credential an
// authenticator returns, for registration and for the assertions (login,
// step-up and MFA).
const (
	attestationNote = "The authenticator's answer to the creation options, the PublicKeyCredential that navigator.credentials.create returns, serialized as JSON: id, rawId, type public-key and response with clientDataJSON and attestationObject, binary fields in base64url."
	assertionNote   = "The passkey's answer to the assertion options, the PublicKeyCredential that navigator.credentials.get returns, serialized as JSON: id, rawId, type public-key and response with clientDataJSON, authenticatorData, signature and userHandle, binary fields in base64url."
)

// overlay refines the generated declarations of the passkey domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionCapabilities: {
		// GetCapabilities (passkey/service.go:829-856 at v3.6.0).
		Usage: "What the caller's own account can do with passkeys: passkeyCount, passkeyMfaEnabled (MFA is on, with a passkey or an authenticator app), hasLocalPassword, hasOidcFallback (OIDC is on and the account is linked to an OIDC identity), " +
			"canEnrollWithActiveSession (true only with no passkey yet and MFA off, so the first registration needs no step-up), canDeleteLastPasskey (exactly one passkey, a password or OIDC login left, and MFA off or an authenticator app set up) and requiresStepUp (true once a passkey exists or MFA is on). " +
			"It does not say whether an authenticator app is set up: passkey.mfa_status does. " +
			"Counts only the passkeys of the WebAuthn domain of Arcane's APP_URL. " + sessionOnly,
		RelatedActions: []string{ActionList, ActionMfaStatus, ActionRegistrationBegin, ActionStepUpPassword},
		NextSteps:      []string{"To add a passkey, start with `passkey.registration_begin` (with a stepUpToken from `passkey.step_up_password` when requiresStepUp is true)."},
	},
	ActionList: {
		Usage: "Lists the caller's own passkeys, oldest first, only those of the WebAuthn domain (rpId) of Arcane's current APP_URL: id (the id for passkey.rename and passkey.delete), name, rpId, aaguid (the authenticator model), authenticatorAttachment, transports, " +
			"backupEligible, backupState, cloneWarning (true once an assertion was refused because its signature counter went backwards, a sign of a cloned authenticator), createdAt, updatedAt and lastUsedAt. " +
			"Other users' passkeys are not visible. " + sessionOnly,
		Aliases:        []string{"my security keys", "my webauthn credentials"},
		RelatedActions: []string{ActionRename, ActionDelete, ActionRegistrationBegin, ActionCapabilities},
		NextSteps:      []string{"Pass a passkey's id to `passkey.rename` or `passkey.delete`, each with a stepUpToken from `passkey.step_up_password`."},
	},
	ActionRename: {
		Usage: "Renames one of the caller's passkeys: id from passkey.list, name 1-128 characters (spaces around it are trimmed). " +
			"Always needs stepUpToken from " + stepUpSources + ", without which Arcane answers 401 'fresh step-up authentication is required'. " +
			"An id that is not one of the caller's passkeys answers 404. Returns the updated passkey summary. " + sessionOnly,
		RelatedActions:   []string{ActionList, ActionStepUpPassword, ActionStepUpFinish},
		ArgumentRefusals: []toolutil.ArgumentRefusal{stepUpRefused},
		Params: map[string]toolutil.ParamNote{
			"id":          {Description: "ID of the passkey to rename, from `passkey.list`.", Example: exampleEnrolledID},
			"name":        {Description: "New display name of the passkey, 1 to 128 characters.", Example: examplePasskeyName},
			"stepUpToken": {Description: stepUpNote, Example: exampleStepUpToken},
		},
		Example:     map[string]any{"id": exampleEnrolledID, "name": examplePasskeyName, "stepUpToken": exampleStepUpToken},
		NoNextSteps: "The answer is the renamed passkey's summary, which already shows the new name.",
	},
	ActionDelete: {
		Usage: "Permanently removes one of the caller's passkeys (id from passkey.list). Always needs stepUpToken from " + stepUpSources + " (401 'fresh step-up authentication is required' without a valid one). " +
			"The last passkey is refused with 409 while MFA is on and no authenticator app is set up (run passkey.mfa_disable first) or when the account has neither a local password nor a linked OIDC login with OIDC enabled, and passkey.capabilities reports canDeleteLastPasskey. " +
			"Arcane checks this before it looks the id up, so with one passkey left an unknown id gets the same 409, otherwise 404. " + sessionOnly,
		Aliases:          []string{"remove passkey", "revoke security key"},
		RelatedActions:   []string{ActionList, ActionStepUpPassword, ActionCapabilities, ActionMfaDisable},
		ArgumentRefusals: []toolutil.ArgumentRefusal{stepUpRefused},
		Params: map[string]toolutil.ParamNote{
			"id":          {Description: "ID of the passkey to delete, from `passkey.list`.", Example: exampleEnrolledID},
			"stepUpToken": {Description: stepUpNote, Example: exampleStepUpToken},
		},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Arcane forgets the passkey at once: it can no longer sign in, step up or answer MFA for this account, and only a new registration brings it back (the credential left on the authenticator stays unusable).",
		},
		Example:     map[string]any{"id": exampleEnrolledID, "stepUpToken": exampleStepUpToken},
		NoNextSteps: "The answer is only a confirmation message: the passkey is gone and nothing carries over.",
	},
	ActionRegistrationBegin: {
		// authorizeEnrollment (passkey/service.go:1235-1248) and
		// discardPendingEnrollments (:1251-1256) at v3.6.0.
		Usage: "Starts enrolling a new passkey for the caller. The first passkey of an account with MFA off needs no stepUpToken. Once a passkey or an authenticator app is set up, pass stepUpToken from " + stepUpSources + " (401 'fresh step-up authentication is required' without it). " +
			"Returns ceremonyId, expiresAt and options, the WebAuthn creation options (valid 5 minutes) a WebAuthn authenticator must answer: Arcane asks for a discoverable credential with user verification, excludes the caller's existing passkeys and accepts only an answer made for the origin of its APP_URL. " +
			"Send the credential to passkey.registration_finish. " + sessionOnly,
		Aliases:          []string{"add passkey", "register security key"},
		RelatedActions:   []string{ActionRegistrationFinish, ActionCapabilities, ActionStepUpPassword},
		ArgumentRefusals: []toolutil.ArgumentRefusal{stepUpRefused},
		Params: map[string]toolutil.ParamNote{
			"stepUpToken": {Description: "Step-up token from `passkey.step_up_password`, `passkey.step_up_finish` or, since Arcane v3.6.0, `passkey.step_up_totp`. Needed once the account has a passkey or an authenticator app, not for the first one of them.", Example: exampleStepUpToken},
		},
		Example:   map[string]any{"stepUpToken": exampleStepUpToken},
		NextSteps: []string{"Have a WebAuthn authenticator answer the returned options within 5 minutes, then send its credential and the ceremonyId to `passkey.registration_finish`."},
	},
	ActionRegistrationFinish: {
		Usage: "Completes enrolment: ceremonyId from passkey.registration_begin (same session, within 5 minutes, single use even when the credential is refused, so begin again after a failure) and credential, the authenticator's WebAuthn attestation response as a JSON object. " +
			"Optional name (up to 128 characters, trimmed) defaults to '<authenticator model> Passkey' when Arcane knows the authenticator's AAGUID, else 'New Passkey'. " +
			"A credential already registered, by any user, is refused with 409, and a wrong, expired or spent attempt with 400. Finishing one setup, of a passkey or of an authenticator app, cancels every other one still pending for the account, which then answers 400 too. Returns the stored passkey summary with its id. " + sessionOnly,
		RelatedActions: []string{ActionRegistrationBegin, ActionList, ActionMfaEnable},
		Params: map[string]toolutil.ParamNote{
			"ceremonyId": {Description: "Ceremony ID that `passkey.registration_begin` returned. Single use, from the same session, within 5 minutes.", Example: exampleCeremonyID},
			"credential": {Description: attestationNote},
			"name":       {Description: "Display name of the new passkey, up to 128 characters. Defaults to the authenticator's model followed by Passkey when Arcane knows it, else New Passkey.", Example: examplePasskeyName},
		},
		Example:   map[string]any{"ceremonyId": exampleCeremonyID, "credential": exampleAttestation, "name": examplePasskeyName},
		NextSteps: []string{"To require a second factor at every password login, turn on MFA with `passkey.mfa_enable` (it takes a stepUpToken), unless an authenticator app has turned it on already."},
	},
	ActionStepUpPassword: {
		Usage: "Re-authenticates with the caller's own password and returns a step-up token (token, expiresAt 5 minutes ahead), reusable until it expires but bound to this server's session: after a fresh login of this server the token is refused with 401 'fresh step-up authentication is required', so run this again. " +
			"Pass it as stepUpToken to passkey.rename, passkey.delete, passkey.registration_begin, passkey.mfa_enable, passkey.mfa_disable, passkey.recovery_codes_regenerate, passkey.totp_registration_begin and passkey.totp_delete. " +
			"A wrong password answers 401 'password is incorrect', and an account without a local password 400 (use passkey.step_up_begin or passkey.step_up_totp instead). " +
			"Arcane allows 5 calls per minute per client IP (429 'rate limit exceeded'), and this server sends a call refused for a wrong password once, without renewing its session. " + sessionOnly,
		Aliases:        []string{"reauthenticate", "sudo mode"},
		RelatedActions: []string{ActionStepUpBegin, ActionStepUpTotp, ActionMfaEnable, ActionDelete, ActionRename},
		// PasswordStepUp (passkey/handler.go:430-432 at v3.4.2) answers a
		// wrong password with this 401 after the session was accepted.
		// The route's other 401, 'fresh step-up authentication is
		// required' for a session Arcane no longer holds, still renews.
		ArgumentRefusals: []toolutil.ArgumentRefusal{{
			Detail: "password is incorrect",
			Hint:   "Arcane accepted this server's session and refused the password passed: it is not the present password of the account this server is logged in as. Ask the user for that password and repeat the call (Arcane allows 5 calls per minute per client IP, and this server sends such a refused call once, without renewing its session).",
		}},
		Params: map[string]toolutil.ParamNote{
			"password": {Description: "The caller's own account password (the account this server is logged in as)."},
		},
		Example:   map[string]any{"password": examplePassword},
		NextSteps: []string{"Pass the returned token as stepUpToken within 5 minutes, for example to `passkey.registration_begin`, `passkey.totp_registration_begin` or `passkey.mfa_enable`."},
	},
	ActionStepUpBegin: {
		Usage: "Starts re-authentication with one of the caller's passkeys, the alternative to passkey.step_up_password and passkey.step_up_totp. Needs at least one registered passkey (409 'no passkeys are registered' otherwise). " +
			"Returns transactionId (for passkey.step_up_finish), ceremonyId, expiresAt and options, the WebAuthn assertion options (valid 5 minutes) listing the caller's passkeys, for an authenticator to answer. " + sessionOnly,
		RelatedActions: []string{ActionStepUpFinish, ActionStepUpPassword},
		NextSteps:      []string{"Have one of the caller's passkeys answer the returned options within 5 minutes, then send its credential and the transactionId to `passkey.step_up_finish`."},
	},
	ActionStepUpFinish: {
		Usage: "Completes passkey re-authentication: transactionId from passkey.step_up_begin (same session) and credential, the authenticator's WebAuthn assertion as a JSON object. " +
			"Returns the step-up token (token, expiresAt) to pass as stepUpToken to passkey management and MFA actions. It is reusable until it expires, which is 5 minutes after passkey.step_up_begin, not after this call. " +
			"A refused assertion spends the attempt (400), so start again with passkey.step_up_begin. " + sessionOnly,
		RelatedActions: []string{ActionStepUpBegin, ActionRename, ActionDelete, ActionMfaEnable},
		Params: map[string]toolutil.ParamNote{
			"transactionId": {Description: "Transaction ID that `passkey.step_up_begin` returned, from the same session, within 5 minutes.", Example: exampleTransactionID},
			"credential":    {Description: assertionNote},
		},
		Example:   map[string]any{"transactionId": exampleTransactionID, "credential": exampleAssertion},
		NextSteps: []string{"Pass the returned token as stepUpToken before it expires, for example to `passkey.rename`, `passkey.delete` or `passkey.mfa_enable`."},
	},
	ActionMfaStatus: {
		Usage:          "Whether MFA is on for the caller's own account (enabled), with passkeyCount, totpEnabled (since Arcane v3.6.0, whether an authenticator app is set up) and recoveryCodesRemaining (unused recovery codes, 0 while MFA is off). " + sessionOnly,
		RelatedActions: []string{ActionMfaEnable, ActionTotpRegistrationBegin, ActionMfaDisable, ActionRecoveryCodesRegenerate, ActionCapabilities},
		NextSteps:      []string{"When recoveryCodesRemaining runs low, issue a fresh set with `passkey.recovery_codes_regenerate` (it takes a stepUpToken)."},
	},
	ActionMfaEnable: {
		Usage: "Turns on MFA for the caller with a passkey as the second factor: from then on a password or OIDC login answers status mfa_required and is completed with passkey.mfa_finish or passkey.recovery_code_use (or passkey.totp_use when an authenticator app is set up later), while a passkey login already counts as both factors. Sessions already open stay open. " +
			ownAccountNote +
			"Needs at least one registered passkey (409 'no passkeys are registered'), stepUpToken from " + stepUpSources + ", and MFA off (409 otherwise). An authenticator app needs no call to this: setting one up turns MFA on. " +
			"Returns codes, 10 recovery codes shown only this once, so store them. A user left without second factor and codes needs the manager's `arcane admin reset-mfa` command. " + sessionOnly,
		Aliases:          []string{"enable 2fa", "turn on two-factor"},
		RelatedActions:   []string{ActionStepUpPassword, ActionRegistrationBegin, ActionTotpRegistrationBegin, ActionMfaStatus, ActionRecoveryCodesRegenerate},
		ArgumentRefusals: []toolutil.ArgumentRefusal{stepUpRefused},
		Params: map[string]toolutil.ParamNote{
			"stepUpToken": {Description: stepUpNote, Example: exampleStepUpToken},
		},
		Example:   map[string]any{"stepUpToken": exampleStepUpToken},
		NextSteps: []string{"Store the 10 recovery codes now, they are not shown again. `passkey.mfa_status` shows how many remain."},
	},
	ActionMfaDisable: {
		Usage: "Turns off MFA for the caller, deletes all their recovery codes, removes their authenticator app and revokes every other session of the account (this server's session stays). The passkeys stay registered. " +
			"Needs stepUpToken from " + stepUpSources + ". Refused with 409 when MFA is off. " + sessionOnly,
		Aliases:          []string{"disable 2fa", "turn off two-factor"},
		RelatedActions:   []string{ActionStepUpPassword, ActionMfaStatus, ActionMfaEnable},
		ArgumentRefusals: []toolutil.ArgumentRefusal{stepUpRefused},
		Params: map[string]toolutil.ParamNote{
			"stepUpToken": {Description: stepUpNote, Example: exampleStepUpToken},
		},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Besides turning MFA off, this deletes every recovery code of the account, removes its authenticator app (only a new setup, with a new secret, brings one back) and signs it out of all its other sessions at once (this server's own session stays).",
		},
		Example:     map[string]any{"stepUpToken": exampleStepUpToken},
		NoNextSteps: "The answer is only a confirmation message: MFA is off, and the recovery codes and the authenticator app are gone.",
	},
	ActionRecoveryCodesRegenerate: {
		Usage: "Replaces all of the caller's MFA recovery codes with 10 new ones (codes), returned only this once. Every earlier code, used or not, is deleted. " +
			"Only while MFA is on, with a passkey or an authenticator app (409 otherwise). Needs stepUpToken from " + stepUpSources + ". " + sessionOnly,
		Aliases:          []string{"new backup codes"},
		RelatedActions:   []string{ActionMfaStatus, ActionStepUpPassword, ActionRecoveryCodeUse},
		ArgumentRefusals: []toolutil.ArgumentRefusal{stepUpRefused},
		Params: map[string]toolutil.ParamNote{
			"stepUpToken": {Description: stepUpNote, Example: exampleStepUpToken},
		},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Every recovery code issued before stops working at once, and the 10 new ones are shown only in this answer.",
		},
		Example:   map[string]any{"stepUpToken": exampleStepUpToken},
		NextSteps: []string{"Store the new codes now, the old ones no longer work. `passkey.mfa_status` shows how many remain."},
	},
	ActionMfaBegin: {
		// beginMFAForTransaction and BeginMFAForTransaction
		// (passkey/service.go:315-398 at v3.6.0).
		Usage: "Second step of a login that answered status mfa_required (auth.login) for a user with a passkey: auth.login already returns mfa.options, so call this only for a fresh challenge, for example after a refused passkey.mfa_finish. " +
			"Pass mfa.transactionId to get new WebAuthn assertion options (transactionId, method, methods, options, expiresAt), which invalidates the earlier options of that transaction. " +
			"Answer them with the user's passkey and call passkey.mfa_finish, or use passkey.totp_use or passkey.recovery_code_use instead. Needs no credentials. " +
			"Since Arcane v3.6.0 methods lists what the user can use, passkey, totp or both: with only an authenticator app, method is totp and there are no options, so go to passkey.totp_use. Skip this call there, and also when Arcane's APP_URL cannot be used for passkeys, which answers 409. " +
			"The transaction expires 5 minutes after the login, after which this answers 400. Arcane allows 5 calls per minute per client IP (429).",
		RelatedActions: []string{actionAuthLogin, ActionMfaFinish, ActionTotpUse, ActionRecoveryCodeUse},
		Params: map[string]toolutil.ParamNote{
			"transactionId": {Description: "The login's MFA transaction ID, mfa.transactionId in the answer of `auth.login` that said mfa_required. It expires 5 minutes after the login.", Example: exampleTransactionID},
		},
		Example:   map[string]any{"transactionId": exampleTransactionID},
		NextSteps: []string{"Have the user's passkey answer the new options, then call `passkey.mfa_finish` with the same transactionId.", "Without the passkey, pass the same transactionId to `passkey.totp_use` when methods has totp, or to `passkey.recovery_code_use`."},
	},
	ActionMfaFinish: {
		Usage: "Completes an mfa_required login: transactionId from auth.login (mfa.transactionId) and credential, the passkey's WebAuthn assertion to the latest options (mfa.options from auth.login, or from passkey.mfa_begin if it was called). " +
			"Returns status authenticated with token, refreshToken, expiresAt and user. The tokens are only returned, this server keeps its own credentials. " +
			"A refused assertion spends those options (400): get new ones with passkey.mfa_begin, the transaction stays usable until it expires. Since Arcane v3.3.0 an account disabled after the password step fails with 403 'user account is disabled'. Arcane allows 5 calls per minute per client IP (429).",
		RelatedActions: []string{ActionMfaBegin, ActionTotpUse, ActionRecoveryCodeUse, actionAuthLogin, actionAuthRefresh},
		Params: map[string]toolutil.ParamNote{
			"transactionId": {Description: "The login's MFA transaction ID, mfa.transactionId in the answer of `auth.login` that said mfa_required.", Example: exampleTransactionID},
			"credential":    {Description: "The passkey's answer to the latest MFA options (mfa.options from `auth.login`, or the options of `passkey.mfa_begin` if it was called), serialized as for any assertion: id, rawId, type public-key and response with clientDataJSON, authenticatorData, signature and userHandle, in base64url."},
		},
		Example:   map[string]any{"transactionId": exampleTransactionID, "credential": exampleAssertion},
		NextSteps: []string{"The returned token and refreshToken belong to the user who logged in. Renew them with `auth.refresh`, this server keeps its own credentials."},
	},
	ActionRecoveryCodeUse: {
		Usage: "Completes an mfa_required login without the passkey or the authenticator app: transactionId from auth.login (mfa.transactionId) and one unused recovery code (dashes and case are ignored). Each code works once. " +
			"Returns status authenticated with token, refreshToken, expiresAt and user. A wrong or used code answers 401 'invalid recovery code' and leaves the transaction usable. Since Arcane v3.3.0 an account disabled after the password step fails with 403 'user account is disabled'. " +
			"Rate-limited to 5 attempts per minute per client IP (429).",
		Aliases:        []string{"backup code"},
		RelatedActions: []string{actionAuthLogin, ActionMfaBegin, ActionTotpUse, ActionRecoveryCodesRegenerate, ActionMfaStatus},
		Params: map[string]toolutil.ParamNote{
			"transactionId": {Description: "The login's MFA transaction ID, mfa.transactionId in the answer of `auth.login` that said mfa_required.", Example: exampleTransactionID},
			"code":          {Description: "One unused recovery code from `passkey.mfa_enable`, `passkey.totp_registration_finish` or `passkey.recovery_codes_regenerate`: 26 letters and digits in groups of four. Dashes, spaces around it and letter case do not matter, and each code works once.", Example: exampleRecoveryCode},
		},
		Example:   map[string]any{"transactionId": exampleTransactionID, "code": exampleRecoveryCode},
		NextSteps: []string{"One code is spent: `passkey.mfa_status` shows how many remain, and `passkey.recovery_codes_regenerate` issues a fresh set."},
	},
	// The authenticator-app actions follow Arcane v3.6.0's
	// backend/internal/passkey/totp.go and its error table
	// (passkey/handler.go:592-637).
	ActionStepUpTotp: {
		Usage: "Re-authenticates with a code of the caller's authenticator app and returns a step-up token (token, expiresAt 5 minutes ahead), as passkey.step_up_password does with the password, for the same actions. " +
			"It is reusable until it expires but bound to this server's session. An account without a local password can use this one or a passkey. " +
			totpCodeRules + " " + sessionOnly,
		Aliases:        []string{"reauthenticate with authenticator app"},
		RelatedActions: []string{ActionStepUpPassword, ActionStepUpBegin, ActionMfaDisable, ActionTotpDelete},
		Params: map[string]toolutil.ParamNote{
			"code": {Description: totpCodeNote, Example: exampleTotpCode},
		},
		Example:   map[string]any{"code": exampleTotpCode},
		NextSteps: []string{"Pass the returned token as stepUpToken within 5 minutes, for example to `passkey.recovery_codes_regenerate`, `passkey.totp_delete` or `passkey.mfa_disable`."},
	},
	ActionTotpRegistrationBegin: {
		Usage: "Starts the setup of an authenticator app (TOTP codes) for the caller. Returns secret (the text to type into the app), ceremonyId and expiresAt (5 minutes ahead), with the QR code to scan, which holds the same secret, attached as a PNG. " +
			"Whoever sees the secret can make every later code: give it only to the user, do not repeat it, and note that Arcane does not show it again. " +
			"Nothing is saved until passkey.totp_registration_finish, which turns MFA on. " + ownAccountNote +
			"Needs stepUpToken from " + stepUpSources + " (401 without a valid one), except for an account without a local password, passkey or MFA. " +
			"Refused with 409 when an app is already set up: remove it first with passkey.totp_delete or passkey.mfa_disable. Unlike a passkey it also works when Arcane's APP_URL has no domain name. " + sessionOnly,
		Handler:          totpRegistrationBegin,
		Aliases:          []string{"set up authenticator app", "add google authenticator", "enable totp"},
		RelatedActions:   []string{ActionTotpRegistrationFinish, ActionStepUpPassword, ActionMfaStatus, ActionTotpDelete},
		ArgumentRefusals: []toolutil.ArgumentRefusal{stepUpRefused},
		Params: map[string]toolutil.ParamNote{
			"stepUpToken": {Description: "Step-up token from `passkey.step_up_password`, `passkey.step_up_finish` or `passkey.step_up_totp`. Needed even for the first second factor of an account with a local password. Only an account without password (LDAP or OIDC), passkey and MFA may leave it out.", Example: exampleStepUpToken},
		},
		Example:   map[string]any{"stepUpToken": exampleStepUpToken},
		NextSteps: []string{"Give the user the secret to add to the app, ask for the code the app then shows, and send that code with the ceremonyId to `passkey.totp_registration_finish` within 5 minutes."},
	},
	ActionTotpRegistrationFinish: {
		Usage: "Saves the authenticator app that passkey.totp_registration_begin prepared, with its ceremonyId (same session, within 5 minutes) and a code the app shows, which proves the app has the secret. " +
			"With MFA off this turns it on, and codes holds 10 recovery codes shown only this once. With MFA on already, codes is empty and the earlier recovery codes stay valid. " + ownAccountNote +
			"From then on a password or OIDC login is completed with passkey.totp_use. " +
			"A wrong code answers 400 'invalid authenticator code' and the setup stays open for another try. An expired or finished one, or one cancelled because another passkey or app was set up meanwhile, answers 400 'invalid or expired authentication attempt'. " +
			"The code passed here is spent: the next use of the app needs the next code. " + sessionOnly,
		RelatedActions: []string{ActionTotpRegistrationBegin, ActionMfaStatus, ActionMfaDisable, ActionTotpUse},
		Params: map[string]toolutil.ParamNote{
			"ceremonyId": {Description: "Ceremony ID that `passkey.totp_registration_begin` returned, from the same session, within 5 minutes. A wrong code does not spend it.", Example: exampleCeremonyID},
			"code":       {Description: totpCodeNote, Example: exampleTotpCode},
		},
		Example:   map[string]any{"ceremonyId": exampleCeremonyID, "code": exampleTotpCode},
		NextSteps: []string{"Store the recovery codes in the answer now, they are not shown again. `passkey.mfa_status` shows how many remain."},
	},
	ActionTotpDelete: {
		Usage: "Removes the caller's authenticator app while MFA stays on with a passkey, and the recovery codes stay valid. Needs stepUpToken from " + stepUpSources + " (401 without a valid one). " +
			"Refused with 409 when no app is set up, and when the account has no passkey, since the app is then its only second factor: use passkey.mfa_disable instead, which removes the app and turns MFA off. " + sessionOnly,
		Aliases:          []string{"remove authenticator app", "delete google authenticator"},
		RelatedActions:   []string{ActionMfaDisable, ActionMfaStatus, ActionStepUpTotp, ActionTotpRegistrationBegin},
		ArgumentRefusals: []toolutil.ArgumentRefusal{stepUpRefused},
		Params: map[string]toolutil.ParamNote{
			"stepUpToken": {Description: stepUpNote, Example: exampleStepUpToken},
		},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Arcane forgets the authenticator app at once: its codes no longer sign in or step up, and only a new setup, with a new secret, brings one back. MFA stays on with the passkeys.",
		},
		Example:     map[string]any{"stepUpToken": exampleStepUpToken},
		NoNextSteps: "The answer is only a confirmation message: the app is gone from Arcane, and MFA goes on with the passkeys.",
	},
	ActionTotpUse: {
		Usage: "Completes an mfa_required login with an authenticator app: transactionId from auth.login (mfa.transactionId) and the code the app shows, for a user whose mfa.methods has totp. Needs no credentials. " +
			"Returns status authenticated with token, refreshToken, expiresAt and user. The tokens are only returned, this server keeps its own credentials. " +
			"A wrong or used code leaves the transaction usable until it expires, 5 minutes after the login, and an expired or finished transaction answers 400 'invalid or expired authentication attempt'. An account disabled after the password step fails with 403. " +
			totpCodeRules,
		Aliases:        []string{"authenticator app code", "totp login", "2fa code"},
		RelatedActions: []string{actionAuthLogin, ActionRecoveryCodeUse, ActionMfaBegin, actionAuthRefresh},
		Params: map[string]toolutil.ParamNote{
			"transactionId": {Description: "The login's MFA transaction ID, mfa.transactionId in the answer of `auth.login` that said mfa_required.", Example: exampleTransactionID},
			"code":          {Description: totpCodeNote, Example: exampleTotpCode},
		},
		Example:   map[string]any{"transactionId": exampleTransactionID, "code": exampleTotpCode},
		NextSteps: []string{"The returned token and refreshToken belong to the user who logged in. Renew them with `auth.refresh`, this server keeps its own credentials."},
	},
	ActionLoginAvailability: {
		Usage: "Public check (no credentials) whether any passkey is registered on this Arcane instance's WebAuthn domain (the host of its APP_URL), i.e. whether a passkey login can work at all. It does not say which user, and it is not rate-limited. " +
			"It is also false (not an error) when Arcane's APP_URL cannot be used for passkeys, such as one with an IP address instead of a domain name. Then registering, renaming, deleting and signing in or stepping up with a passkey fail with 409 and a reason that names ARCANE_APP_URL, while passkey.list, passkey.capabilities, MFA with an authenticator app, the password step-up and recovery codes work. " +
			"On an Arcane older than v3.6.0 every other passkey action fails there (with 500 'passkey service is unavailable' before v3.5.1).",
		RelatedActions: []string{ActionLoginBegin},
		NextSteps:      []string{"When available is true, a passkey login starts with `passkey.login_begin`."},
	},
	ActionLoginBegin: {
		Usage: "Starts a username-less (discoverable) passkey login. Needs no credentials. Returns ceremonyId, expiresAt and WebAuthn assertion options (valid 5 minutes, single use, with user verification required) for an authenticator to answer. " +
			"Send the result to passkey.login_finish, or to passkey.mobile_login_finish for the mobile-app flow. For password login use auth.login. " +
			"Arcane allows 5 calls per minute per client IP on this route, and as many on each of the other public passkey login and MFA routes (429 'rate limit exceeded').",
		RelatedActions: []string{ActionLoginFinish, ActionMobileLoginFinish, ActionLoginAvailability, actionAuthLogin},
		NextSteps:      []string{"Have a passkey answer the returned options within 5 minutes, then send its credential and the ceremonyId to `passkey.login_finish` (or `passkey.mobile_login_finish` for the mobile app)."},
	},
	ActionLoginFinish: {
		Usage: "Completes a passkey login: ceremonyId from passkey.login_begin and credential, the authenticator's WebAuthn assertion as a JSON object. " +
			"Returns status authenticated with token, refreshToken, expiresAt and the user the passkey belongs to. A passkey login counts as both factors, so it never stops at mfa_required. The tokens are only returned, this server keeps its own credentials. " +
			"The ceremony is spent even when the assertion is refused (400), and a disabled account fails with 403 'user account is disabled' (500 'authentication failed' before Arcane v3.3.0). Arcane allows 5 calls per minute per client IP (429).",
		RelatedActions: []string{ActionLoginBegin, actionAuthRefresh},
		Params: map[string]toolutil.ParamNote{
			"ceremonyId": {Description: "Ceremony ID that `passkey.login_begin` returned. Single use, within 5 minutes.", Example: exampleCeremonyID},
			"credential": {Description: assertionNote},
			"name":       {Description: "Not read by the login: Arcane's request body is shared with `passkey.registration_finish`, where it names a new passkey. Leave it out."},
		},
		Example:   map[string]any{"ceremonyId": exampleCeremonyID, "credential": exampleAssertion},
		NextSteps: []string{"The returned token and refreshToken belong to the user who logged in. Renew them with `auth.refresh`, this server keeps its own credentials."},
	},
	ActionMobileLoginFinish: {
		Usage: "Browser half of the mobile-app passkey login: ceremonyId from passkey.login_begin, credential (the WebAuthn assertion) and codeChallenge, the 43-character base64url SHA-256 of the app's PKCE code verifier. " +
			"Issues no tokens and opens no session. Returns a one-time transactionId and its expiresAt (5 minutes) that the app redeems with passkey.mobile_login_exchange. " +
			"A malformed codeChallenge or a refused assertion answers 400. Arcane allows 5 calls per minute per client IP (429).",
		RelatedActions: []string{ActionLoginBegin, ActionMobileLoginExchange},
		Params: map[string]toolutil.ParamNote{
			"ceremonyId":    {Description: "Ceremony ID that `passkey.login_begin` returned. Single use, within 5 minutes.", Example: exampleCeremonyID},
			"credential":    {Description: assertionNote},
			"codeChallenge": {Description: "The app's PKCE code challenge: the unpadded base64url SHA-256 of its code verifier, 43 characters.", Example: exampleCodeChallenge},
		},
		Example:   map[string]any{"ceremonyId": exampleCeremonyID, "credential": exampleAssertion, "codeChallenge": exampleCodeChallenge},
		NextSteps: []string{"Hand the returned transactionId to the app, which redeems it with its code verifier through `passkey.mobile_login_exchange` within 5 minutes."},
	},
	ActionMobileLoginExchange: {
		Usage: "App half of the mobile passkey login: transactionId from passkey.mobile_login_finish and codeVerifier, the PKCE verifier (exactly 32 random bytes, unpadded base64url, 43 characters) whose SHA-256 was sent as codeChallenge. " +
			"Single use. Returns status authenticated with token, refreshToken, expiresAt and user (no cookie). " +
			"A wrong verifier answers 400 and leaves the transaction usable until it expires. Arcane allows 5 calls per minute per client IP (429).",
		RelatedActions: []string{ActionMobileLoginFinish, actionAuthRefresh},
		Params: map[string]toolutil.ParamNote{
			"transactionId": {Description: "One-time transaction ID that `passkey.mobile_login_finish` returned, valid 5 minutes.", Example: exampleTransactionID},
			"codeVerifier":  {Description: "The app's PKCE code verifier: 32 random bytes as unpadded base64url, 43 characters, whose SHA-256 was sent as codeChallenge.", Example: exampleCodeVerifier},
		},
		Example:   map[string]any{"transactionId": exampleTransactionID, "codeVerifier": exampleCodeVerifier},
		NextSteps: []string{"The returned token and refreshToken belong to the user who logged in. Renew them with `auth.refresh`."},
	},
}

// Specs returns the passkey domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
