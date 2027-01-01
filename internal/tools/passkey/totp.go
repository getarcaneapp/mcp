// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package passkey

import (
	"context"
	"encoding/base64"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// totpRegistrationBegin runs passkey.totp_registration_begin and attaches
// the QR code as a PNG, as a download is, instead of its base64 in the text
// and the structured content: about 3,200 characters a model cannot use. It
// holds the same secret as the secret field, which stays.
func totpRegistrationBegin(ctx context.Context, deps *toolutil.Deps, spec *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
	res, err := toolutil.ExecuteREST(ctx, deps, spec, args)
	if err != nil {
		return nil, err
	}
	attachQRCode(res)
	return res, nil
}

// attachQRCode moves the qrCode of res to an embedded PNG. A value that is
// no base64 stays where it is, so that nothing Arcane sent is lost.
func attachQRCode(res *toolutil.Result) {
	code, _ := res.Data["qrCode"].(string)
	png, err := base64.StdEncoding.DecodeString(code)
	if err != nil || len(png) == 0 {
		return
	}
	delete(res.Data, "qrCode")
	res.Extra = append(res.Extra, &mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
		URI:      "arcane://download/authenticator-qr.png",
		MIMEType: "image/png",
		Blob:     png,
	}})
}
