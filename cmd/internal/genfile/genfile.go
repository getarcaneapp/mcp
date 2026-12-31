// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Package genfile makes the text of the files the repository's commands
// generate. A value or a source that has no text is an error that names the
// file, so a command stops before it writes one that is wrong.
package genfile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/format"
)

// JSON is v as the JSON of the file name: indented by indent, with <, > and
// & escaped, and ended by a newline.
func JSON(name string, v any, indent string) ([]byte, error) {
	return encode(name, v, indent, true)
}

// PlainJSON is JSON with <, > and & written as they are.
func PlainJSON(name string, v any, indent string) ([]byte, error) {
	return encode(name, v, indent, false)
}

func encode(name string, v any, indent string, escapeHTML bool) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(escapeHTML)
	enc.SetIndent("", indent)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("encode %s: %w", name, err)
	}
	return b.Bytes(), nil
}

// Go is src, the source of the file name, as gofmt writes it.
func Go(name string, src []byte) ([]byte, error) {
	out, err := format.Source(src)
	if err != nil {
		return nil, fmt.Errorf("format %s: %w", name, err)
	}
	return out, nil
}
