// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package passkey_test

import (
	"context"
	"net/http"
	"reflect"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/passkey"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// beginTotp runs the handler of passkey.totp_registration_begin against an
// Arcane that answers the begin route with answer.
func beginTotp(t *testing.T, answer string) (*toolutil.Result, error) {
	t.Helper()
	var got seen
	c := arcaneAt(t, http.MethodPost, "/api/auth/me/mfa/totp/begin", answer, &got)
	return passkey.TotpRegistrationBegin(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"},
		lookup(t, passkey.ActionTotpRegistrationBegin), map[string]any{})
}

// TestTotpRegistrationBegin_AttachesTheQRCode: the picture leaves the data,
// where it would cost the model thousands of characters, and is attached as
// a PNG. The secret and the ceremony stay.
func TestTotpRegistrationBegin_AttachesTheQRCode(t *testing.T) {
	res, err := beginTotp(t, `{"success":true,"data":{"ceremonyId":"c1","secret":"JBSWY3DP","qrCode":"iVBORw==","expiresAt":"2026-11-09T06:05:00Z"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"ceremonyId": "c1", "secret": "JBSWY3DP", "expiresAt": "2026-11-09T06:05:00Z"}; !reflect.DeepEqual(res.Data, want) {
		t.Errorf("data = %v, want %v", res.Data, want)
	}
	want := []mcp.Content{&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
		URI: "arcane://download/authenticator-qr.png", MIMEType: "image/png", Blob: []byte{0x89, 'P', 'N', 'G'},
	}}}
	if !reflect.DeepEqual(res.Extra, want) {
		t.Errorf("extra = %v, want %v", res.Extra, want)
	}
}

// TestTotpRegistrationBegin_KeepsWhatIsNoPicture: a qrCode that is missing,
// empty, no text or no base64 leaves the answer as Arcane sent it.
func TestTotpRegistrationBegin_KeepsWhatIsNoPicture(t *testing.T) {
	for name, tc := range map[string]struct {
		answer string
		want   map[string]any
	}{
		"missing":   {`{"secret":"JBSWY3DP"}`, map[string]any{"secret": "JBSWY3DP"}},
		"empty":     {`{"qrCode":""}`, map[string]any{"qrCode": ""}},
		"no text":   {`{"qrCode":true}`, map[string]any{"qrCode": true}},
		"no base64": {`{"qrCode":"iVBORw==?"}`, map[string]any{"qrCode": "iVBORw==?"}},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := beginTotp(t, `{"success":true,"data":`+tc.answer+`}`)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(res.Data, tc.want) || len(res.Extra) != 0 {
				t.Errorf("data = %v, extra = %v, want %v and none", res.Data, res.Extra, tc.want)
			}
		})
	}
}

// TestTotpRegistrationBegin_KeepsTheRefusal: a failed call comes back as an
// error, without a result.
func TestTotpRegistrationBegin_KeepsTheRefusal(t *testing.T) {
	res, err := beginTotp(t, `{"success":false,"error":"an authenticator app is already set up"}`)
	if err == nil || res != nil {
		t.Fatalf("result = %v, error = %v, want an error only", res, err)
	}
}
