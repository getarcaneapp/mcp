// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

//go:build e2e

package suite

// The authenticator app (TOTP) of Arcane v3.6.0, the second factor next to
// the passkey: setup, login, step-up and removal. MFA turns on with the
// setup, so every step uses a user of the scenario's own, never the estate
// admin. The codes come from the secret Arcane returns, as an app makes
// them. The throttle after five wrong codes is not reached here: the
// scenario stays under it.

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	totpBadCode = "invalid authenticator code"
	totpNoApp   = "no authenticator app is set up"
	totpPeriod  = 30 // seconds a code lasts
)

// totpApp is an authenticator app that holds one secret. last is the step of
// the newest code it gave: Arcane takes no code of that step or before.
type totpApp struct {
	secret []byte
	last   int64
}

// totpNewApp adds the secret of passkey.totp_registration_begin to an app.
func totpNewApp(t *T, secret string) *totpApp {
	t.Helper()
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil || len(raw) == 0 {
		t.Fatalf("passkey.totp_registration_begin secret is no base32: %v", err)
	}
	return &totpApp{secret: raw}
}

// at returns the code of one step (RFC 6238 with SHA-1 and 6 digits).
func (a *totpApp) at(step int64) string {
	mac := hmac.New(sha1.New, a.secret)
	_ = binary.Write(mac, binary.BigEndian, step)
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[offset:])&0x7fffffff)%1_000_000)
}

// next returns a code that Arcane has not seen. It takes the step before the
// current one, the current one and the next in turn, as Arcane does, so three
// codes need no wait, and then waits for the clock.
func (a *totpApp) next() string {
	// The step before the current one is out of reach once the clock passes
	// to the next: near the end of a step start from the current one.
	oldest := func(now int64) int64 {
		if totpPeriod-now%totpPeriod < 10 {
			return now / totpPeriod
		}
		return now/totpPeriod - 1
	}
	a.last = max(a.last+1, oldest(time.Now().Unix()))
	if wait := time.Until(time.Unix((a.last-1)*totpPeriod, 0)); wait > 0 {
		time.Sleep(wait + time.Second)
	}
	return a.at(a.last)
}

// wrong returns six digits that are no code of the steps around now.
func (a *totpApp) wrong() string {
	step := time.Now().Unix() / totpPeriod
	var near []string
	for s := step - 3; s <= step+3; s++ {
		near = append(near, a.at(s))
	}
	for i := 0; ; i++ {
		if code := fmt.Sprintf("%06d", i); !slices.Contains(near, code) {
			return code
		}
	}
}

// totpV3 is the state TestPasskeyTotpV3_Lifecycle's steps share.
type totpV3 struct {
	pub, as  *T
	u        identityUser
	app      *totpApp
	key      *identityAuthenticator
	keyID    string
	password string // step-up token of passkey.step_up_password
	stepUp   string // step-up token of passkey.step_up_totp
	used     string // the last code Arcane took
}

// TestPasskeyTotpV3_Lifecycle walks one user through every action of the
// authenticator app: the refusals before a setup, the setup that turns MFA
// on, the login with a code, the step-up, the last-factor rule with and
// without a passkey, and passkey.mfa_disable, which removes the app.
func TestPasskeyTotpV3_Lifecycle(t *testing.T) {
	EachSurface(t, func(t *T) {
		u := pkNewUser(t, "totp")
		k := &totpV3{pub: identityAdmin(t), as: identitySession(t, u), u: u, key: identityNewAuthenticator(t)}
		k.fresh(t)
		k.setUp(t)
		k.login(t)
		k.stepUpWithCode(t)
		k.withPasskey(t)
		k.setUpAgain(t)
		k.off(t)
	})
}

// begin starts a setup and checks its answer: the secret, the same secret as
// an attached PNG and five minutes to finish.
func (k *totpV3) begin(t *T, stepUp string) (ceremonyID string, app *totpApp) {
	t.Helper()
	png, data := coreBlob(k.as, "passkey.totp_registration_begin", map[string]any{"stepUpToken": stepUp})
	if _, inline := data["qrCode"]; inline || !bytes.HasPrefix(png, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("passkey.totp_registration_begin attached %d bytes, want a PNG and no qrCode in the data (there: %t)", len(png), inline)
	}
	exp, err := time.Parse(time.RFC3339Nano, Str(data, "expiresAt"))
	if left := time.Until(exp); err != nil || left < 4*time.Minute || left > 6*time.Minute {
		t.Fatalf("passkey.totp_registration_begin expires in %s (%v), want about 5 minutes", left, err)
	}
	if ceremonyID = Str(data, "ceremonyId"); ceremonyID == "" {
		t.Fatal("passkey.totp_registration_begin returned no ceremonyId")
	}
	return ceremonyID, totpNewApp(t, Str(data, "secret"))
}

// fresh: without an app nothing steps up with a code or is removed, and an
// account with a password sets the first one up only with a step-up token.
func (k *totpV3) fresh(t *T) {
	as := k.as
	pkStatus(t, as, "of a new user", "false", "0")
	pkFails(as, "passkey.step_up_totp", map[string]any{"code": "000000"}, false, totpNoApp)
	pkFails(as, "passkey.totp_registration_begin", map[string]any{}, false, pkNoStepUp)
	k.password = Str(as.Must("passkey.step_up_password", map[string]any{"password": k.u.Password}), "token")
	pkFails(as, "passkey.totp_delete", map[string]any{}, true, pkNoStepUp)
	pkFails(as, "passkey.totp_delete", map[string]any{"stepUpToken": k.password}, true, totpNoApp)
}

// setUp: a wrong code leaves the setup open, a right one turns MFA on with
// ten recovery codes and cancels the other pending setup.
func (k *totpV3) setUp(t *T) {
	as := k.as
	pending, other := k.begin(t, k.password)
	ceremony, app := k.begin(t, k.password)
	pkStatus(t, as, "after a setup only started", "false", "0")
	pkFails(as, "passkey.totp_registration_finish", map[string]any{"ceremonyId": "00000000-0000-0000-0000-000000000000", "code": app.at(0)},
		false, pkSpent)
	pkFails(as, "passkey.totp_registration_finish", map[string]any{"ceremonyId": ceremony, "code": app.wrong()}, false, totpBadCode)
	k.app, k.used = app, app.next()
	codes := identityCodes(t, as.Must("passkey.totp_registration_finish", map[string]any{"ceremonyId": ceremony, "code": k.used}))
	if len(codes) != 10 || !pkRecoveryCode.MatchString(codes[0]) {
		t.Fatalf("passkey.totp_registration_finish returned %d recovery codes, want 10 of the usual form", len(codes))
	}
	pkStatusTotp(t, as, "after the setup", "true", "10", "true")
	pkCaps(t, as, "with an authenticator app only", map[string]string{
		"passkeyCount": "0", "passkeyMfaEnabled": "true", "canEnrollWithActiveSession": "false",
		"canDeleteLastPasskey": "false", "requiresStepUp": "true",
	})
	pkFails(as, "passkey.totp_registration_finish", map[string]any{"ceremonyId": pending, "code": other.next()}, false, pkSpent)
	pkFails(as, "passkey.totp_registration_begin", map[string]any{"stepUpToken": k.password}, false, "an authenticator app is already set up")
	pkFails(as, "passkey.mfa_enable", map[string]any{"stepUpToken": k.password}, false, "no passkeys are registered")
}

// passwordLogin logs in with the password, checks which second factors the
// answer offers, and returns the transaction.
func (k *totpV3) passwordLogin(t *T, method, methods string, options bool) string {
	t.Helper()
	login := k.pub.Must("auth.login", map[string]any{"username": k.u.Username, "password": k.u.Password})
	k.challenge(t, "auth.login", login, "mfa.", method, methods, options)
	if Str(login, "status") != "mfa_required" || Str(login, "token") != "" {
		t.Fatalf("auth.login with MFA on: status %q, want mfa_required and no token", Str(login, "status"))
	}
	return Str(login, "mfa.transactionId")
}

// challenge checks the second step data has under prefix.
func (k *totpV3) challenge(t *T, id string, data map[string]any, prefix, method, methods string, options bool) {
	t.Helper()
	if Str(data, prefix+"transactionId") == "" || Str(data, prefix+"method") != method || Str(data, prefix+"methods") != methods ||
		(Str(data, prefix+"options") != "") != options {
		t.Fatalf("%s: second step of a user = %v, want method %s, methods %s and options %v", id, data, method, methods, options)
	}
}

// login: with only an app the login offers totp and no passkey options. A
// used and a wrong code leave the transaction open, a new one completes it.
func (k *totpV3) login(t *T) {
	pub := k.pub
	tx := k.passwordLogin(t, "totp", `["totp"]`, false)
	k.challenge(t, "passkey.mfa_begin", pub.Must("passkey.mfa_begin", map[string]any{"transactionId": tx}), "", "totp", `["totp"]`, false)
	pkFails(pub, "passkey.totp_use", map[string]any{"transactionId": "00000000-0000-0000-0000-000000000000", "code": k.used}, false, pkSpent)
	pkFails(pub, "passkey.totp_use", map[string]any{"transactionId": tx, "code": k.used}, false, totpBadCode)
	pkFails(pub, "passkey.totp_use", map[string]any{"transactionId": tx, "code": k.app.wrong()}, false, totpBadCode)
	k.used = k.app.next()
	done := pub.Must("passkey.totp_use", map[string]any{"transactionId": tx, "code": k.used[:3] + " " + k.used[3:]})
	if Str(done, "status") != "authenticated" || Str(done, "token") == "" || Str(done, "refreshToken") == "" || Str(done, "user.id") != k.u.ID {
		t.Fatalf("passkey.totp_use: status %q for user %q, want authenticated with tokens", Str(done, "status"), Str(done, "user.id"))
	}
	pkFails(pub, "passkey.totp_use", map[string]any{"transactionId": tx, "code": k.app.at(k.app.last)}, false, pkSpent)
	// The new session is live.
	if ref := pub.Must("auth.refresh", map[string]any{"refreshToken": Str(done, "refreshToken")}); Str(ref, "refreshToken") == "" {
		t.Fatal("auth.refresh of the session passkey.totp_use opened returned no refreshToken")
	}
}

// stepUpWithCode: the code gives a token the other actions take, and the app
// cannot go while it is the only second factor.
func (k *totpV3) stepUpWithCode(t *T) {
	as := k.as
	pkFails(as, "passkey.step_up_totp", map[string]any{"code": k.used}, false, totpBadCode)
	k.used = k.app.next()
	grant := as.Must("passkey.step_up_totp", map[string]any{"code": k.used})
	exp, err := time.Parse(time.RFC3339Nano, Str(grant, "expiresAt"))
	if left := time.Until(exp); err != nil || left < 4*time.Minute || left > 6*time.Minute || Str(grant, "token") == "" {
		t.Fatalf("passkey.step_up_totp expires in %s (%v), want a token of about 5 minutes", left, err)
	}
	k.stepUp = Str(grant, "token")
	if n := len(identityCodes(t, as.MustConfirm("passkey.recovery_codes_regenerate", map[string]any{"stepUpToken": k.stepUp}))); n != 10 {
		t.Fatalf("passkey.recovery_codes_regenerate with an authenticator app returned %d codes, want 10", n)
	}
	pkRefused(as, "passkey.totp_delete", map[string]any{"stepUpToken": k.stepUp}, "Arcane forgets the authenticator app at once")
	pkFails(as, "passkey.totp_delete", map[string]any{"stepUpToken": k.stepUp}, true, pkLastFactor)
	pkStatusTotp(t, as, "after a refused removal", "true", "10", "true")
}

// withPasskey: with MFA on the first passkey needs a step-up, the login then
// offers both factors, and the app can go.
func (k *totpV3) withPasskey(t *T) {
	as := k.as
	pkFails(as, "passkey.registration_begin", map[string]any{}, false, pkNoStepUp)
	k.keyID = k.register(t)
	pkCaps(t, as, "with a passkey and an authenticator app", map[string]string{"passkeyCount": "1", "canDeleteLastPasskey": "true"})
	pkFails(as, "passkey.mfa_enable", map[string]any{"stepUpToken": k.stepUp}, false, ": MFA is already enabled")
	k.passwordLogin(t, "passkey", `["passkey","totp"]`, true)

	res := as.MustConfirm("passkey.totp_delete", map[string]any{"stepUpToken": k.stepUp})
	if Str(res, "message") != "Authenticator app removed" {
		t.Fatalf("passkey.totp_delete = %v", res)
	}
	pkStatusTotp(t, as, "after the app is gone", "true", "10", "false")
	pkCaps(t, as, "with a passkey only", map[string]string{"canDeleteLastPasskey": "false"})
	tx := k.passwordLogin(t, "passkey", `["passkey"]`, true)
	pkFails(k.pub, "passkey.totp_use", map[string]any{"transactionId": tx, "code": k.app.at(k.app.last)}, false, totpNoApp)
}

// register adds a passkey of k.key with the step-up token of the app.
func (k *totpV3) register(t *T) string {
	t.Helper()
	begin := k.as.Must("passkey.registration_begin", map[string]any{"stepUpToken": k.stepUp})
	id := Str(k.as.Must("passkey.registration_finish", map[string]any{
		"ceremonyId": Str(begin, "ceremonyId"), "credential": k.key.Register(t, begin),
	}), "id")
	if id == "" {
		t.Fatal("passkey.registration_finish returned no id")
	}
	return id
}

// setUpAgain: a finished passkey cancels a pending app, an app added with
// MFA on returns no recovery codes, and then the last passkey can go.
func (k *totpV3) setUpAgain(t *T) {
	as := k.as
	pending, other := k.begin(t, k.stepUp)
	first := k.key
	k.key = identityNewAuthenticator(t)
	second := k.register(t)
	k.key = first
	pkFails(as, "passkey.totp_registration_finish", map[string]any{"ceremonyId": pending, "code": other.next()}, false, pkSpent)
	as.MustConfirm("passkey.delete", map[string]any{"id": second, "stepUpToken": k.stepUp})

	ceremony, app := k.begin(t, k.stepUp)
	k.app, k.used = app, app.next()
	fin := as.Must("passkey.totp_registration_finish", map[string]any{"ceremonyId": ceremony, "code": k.used})
	if Str(fin, "codes") != "[]" {
		t.Fatalf("passkey.totp_registration_finish with MFA on: codes = %s, want an empty list", Str(fin, "codes"))
	}
	pkStatusTotp(t, as, "after the second setup", "true", "10", "true")
	as.MustConfirm("passkey.delete", map[string]any{"id": k.keyID, "stepUpToken": k.stepUp})
	pkStatusTotp(t, as, "after the last passkey is gone", "true", "10", "true")
	k.passwordLogin(t, "totp", `["totp"]`, false)
}

// off: turning MFA off removes the app and the codes with it.
func (k *totpV3) off(t *T) {
	as := k.as
	pkRefused(as, "passkey.mfa_disable", map[string]any{"stepUpToken": k.stepUp}, "removes its authenticator app")
	as.MustConfirm("passkey.mfa_disable", map[string]any{"stepUpToken": k.stepUp})
	pkStatusTotp(t, as, "after MFA is off", "false", "0", "false")
	pkFails(as, "passkey.step_up_totp", map[string]any{"code": k.used}, false, totpNoApp)
	pkCaps(t, as, "after MFA is off", map[string]string{"canEnrollWithActiveSession": "true", "requiresStepUp": "false"})
	login := k.pub.Must("auth.login", map[string]any{"username": k.u.Username, "password": k.u.Password})
	if s := Str(login, "status"); s != "authenticated" || strings.Contains(Str(login, "mfa"), "transactionId") {
		t.Fatalf("password login after MFA is off: status %q, want authenticated", s)
	}
}
