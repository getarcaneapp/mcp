// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package wiring

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// deepCall is a tools/call whose message nests depth levels: the message,
// params and arguments, then arrays. Its id comes before the deep part.
func deepCall(id, depth int) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"whoami","arguments":{"x":%s%s}}}`,
		id, strings.Repeat("[", depth-3), strings.Repeat("]", depth-3))
}

func TestJSONDepth_BatchesAndChunks(t *testing.T) {
	msg := func(depth int) string { return deepCall(1, depth) }
	tests := []struct {
		name string
		body string
		want bool
	}{
		{"a message at the limit", msg(MaxJSONDepth), false},
		{"a message past it", msg(MaxJSONDepth + 1), true},
		{"a batch of messages at the limit", "[" + msg(MaxJSONDepth) + "," + msg(MaxJSONDepth) + "]", false},
		{"a batch with one past it", " \n[" + msg(MaxJSONDepth) + "," + msg(MaxJSONDepth+1) + "]", true},
		{"a batch after every kind of blank", " \t\r\n[" + msg(MaxJSONDepth) + "]", false},
		{"a leading array counts as a batch", strings.Repeat("[", MaxJSONDepth+1), false},
		{"one level more", strings.Repeat("[", MaxJSONDepth+2), true},
		{"brackets in strings", `{"a":"` + strings.Repeat("[", 500) + `"}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := exceedsMessageDepth([]byte(tt.body), MaxJSONDepth); got != tt.want {
				t.Fatalf("whole: %v, want %v", got, tt.want)
			}
			// Fed a byte at a time, the answer is the same.
			d := newJSONDepth(MaxJSONDepth)
			got := false
			for i := range len(tt.body) {
				got = d.scan([]byte{tt.body[i]})
			}
			if got != tt.want {
				t.Fatalf("by bytes: %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLeadingID(t *testing.T) {
	tests := []struct {
		head string
		want any
	}{
		{`{"jsonrpc":"2.0","id":7,"method":"x","params":{"a":[[[`, json.Number("7")},
		{`{"jsonrpc":"2.0","id":"abc","params":[[`, "abc"},
		{`{"jsonrpc":"2.0","meta":{"k":[1,2]},"id":-3.5,"params":[[`, json.Number("-3.5")},
		{`{"jsonrpc":"2.0","params":[[[`, nil},
		{`{"id":null}`, nil},
		{`{"id":{"x":1}}`, nil},
		{`[{"id":1}]`, nil},
		{`["id",7,[[[`, nil},
		{`not json`, nil},
		{`{"id"`, nil},
		{`{"a":`, nil},
		{`{"id":true}`, nil},
	}
	for _, tt := range tests {
		if got := leadingID([]byte(tt.head)); got != tt.want {
			t.Errorf("leadingID(%s) = %#v, want %#v", tt.head, got, tt.want)
		}
	}
}

// However the body is read, only its first maxIDProbeBytes are kept.
func TestDepthBody_KeepsTheProbeOnly(t *testing.T) {
	body := `{"id":1,"pad":"` + strings.Repeat("x", 3*maxIDProbeBytes) + `"}`
	for _, size := range []int{1000, maxIDProbeBytes, len(body)} {
		b := &depthBody{ReadCloser: httptestBody(body), depth: newJSONDepth(MaxJSONDepth)}
		// Without its ReadFrom, io.Discard leaves the size of a read to the buffer.
		read, err := io.CopyBuffer(struct{ io.Writer }{io.Discard}, struct{ io.Reader }{b}, make([]byte, size))
		if err != nil || read != int64(len(body)) {
			t.Fatalf("reads of %d: %d bytes, %v", size, read, err)
		}
		if string(b.head) != body[:maxIDProbeBytes] {
			t.Errorf("reads of %d: %d bytes kept, want the first %d", size, len(b.head), maxIDProbeBytes)
		}
	}
}

// A POST past MaxJSONDepth is refused with 400 and -40000, its id kept, on
// the stateful and the stateless transport, with or without the rate limit
// (whose look ahead reads the body first); at the limit it reaches the
// server.
func TestHTTPHandler_DeepBodyRefused(t *testing.T) {
	tests := []depthLimitCase{
		{"stateful", HTTPOptions{}},
		{"stateful with a rate limit", HTTPOptions{RateLimitRPS: 100, RateLimitBurst: 100}},
		{"stateless", HTTPOptions{Stateless: true}},
		{"stateless with a rate limit", HTTPOptions{Stateless: true, RateLimitRPS: 100, RateLimitBurst: 100}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.check)
	}
}

// depthLimitCase is a handler whose limit on JSON depth is tested.
type depthLimitCase struct {
	name string
	opts HTTPOptions
}

// check sends a call and a batch past the limit, which are refused, and then
// at it, which are not.
func (tt depthLimitCase) check(t *testing.T) {
	_, url := newTestHandler(t, newTestBackend(), tt.opts)
	header := keyHeader("a")
	if tt.opts.Stateless {
		header["MCP-Protocol-Version"] = protocolVersion
	} else {
		header = on(header, open(t, url, header))
	}
	deep := send(t, http.MethodPost, url, deepCall(7, MaxJSONDepth+1), header)
	if deep.status != http.StatusBadRequest || deep.errorCode(t) != -40000 || deep.rpc(t)["id"] != float64(7) ||
		!strings.Contains(deep.body, "deeper than 100 levels") {
		t.Fatalf("deep call: %d %q", deep.status, deep.body)
	}
	batch := send(t, http.MethodPost, url, "["+deepCall(8, MaxJSONDepth+1)+"]", header)
	if batch.status != http.StatusBadRequest || batch.errorCode(t) != -40000 || batch.rpc(t)["id"] != nil {
		t.Fatalf("deep batch: %d %q", batch.status, batch.body)
	}
	ok := send(t, http.MethodPost, url, deepCall(9, MaxJSONDepth), header)
	if strings.Contains(ok.body, "-40000") {
		t.Fatalf("a call at the limit was refused: %d %q", ok.status, ok.body)
	}
	okBatch := send(t, http.MethodPost, url, "["+deepCall(10, MaxJSONDepth)+"]", maps.Clone(header))
	if strings.Contains(okBatch.body, "-40000") {
		t.Fatalf("a batch at the limit was refused: %d %q", okBatch.status, okBatch.body)
	}
}

// The refusal closes the connection (the rest of the body is not read), and
// limitDepth leaves bodiless requests alone.
func TestRefuseTooDeep_ClosesAndLimitDepthSkips(t *testing.T) {
	rec := httptest.NewRecorder()
	refuseTooDeep(rec, &depthBody{head: []byte(`{"id":"q","params":[[`)})
	if rec.Code != http.StatusBadRequest || rec.Header().Get("Connection") != "close" || !strings.Contains(rec.Body.String(), `"id":"q"`) {
		t.Fatalf("%d %v %s", rec.Code, rec.Header(), rec.Body.String())
	}
	for _, r := range []*http.Request{
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp", http.NoBody),
		httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody),
	} {
		if limitDepth(r) != r {
			t.Errorf("%s with no body was wrapped", r.Method)
		}
		if _, deep := tooDeep(r); deep {
			t.Errorf("%s is too deep", r.Method)
		}
	}
	// A read after the bound was passed keeps failing.
	b := &depthBody{ReadCloser: httptestBody(strings.Repeat("[", MaxJSONDepth+2)), depth: newJSONDepth(MaxJSONDepth)}
	buf := make([]byte, 4096)
	if _, err := b.Read(buf); !errors.Is(err, errBodyTooDeep) {
		t.Fatalf("first read: %v", err)
	}
	if _, err := b.Read(buf); !errors.Is(err, errBodyTooDeep) {
		t.Fatalf("second read: %v", err)
	}
}

// The refusal echoes the id only when the cut head names a string or
// number id at the top level of one object; anything else is null.
func TestRefuseTooDeep_EchoesOnlyALeadingID(t *testing.T) {
	tests := []struct {
		name, head, id string
	}{
		{"string id", `{"jsonrpc":"2.0","id":"q","params":[[`, `"q"`},
		{"number id after a skipped member", `{"jsonrpc":"2.0","method":"tools/call","id":12,"params":[[`, `12`},
		{"id after the cut", `{"jsonrpc":"2.0","params":[[[`, `null`},
		{"object id", `{"id":{"a":[[`, `null`},
		{"id cut at its value", `{"id":`, `null`},
		{"null id", `{"id":null,"params":[[`, `null`},
		{"a batch", `[{"id":1,"params":[[`, `null`},
		{"not a key", `{1:[[`, `null`},
		{"one object without an id, then more", `{"method":"x"}[[[`, `null`},
		{"not JSON", `}`, `null`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			refuseTooDeep(rec, &depthBody{head: []byte(tt.head)})
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"id":`+tt.id+`,`) {
				t.Fatalf("%d %s, want id %s", rec.Code, rec.Body.String(), tt.id)
			}
		})
	}
}

// httptestBody is a ReadCloser over s.
func httptestBody(s string) *closer { return &closer{Reader: strings.NewReader(s)} }

type closer struct{ *strings.Reader }

func (*closer) Close() error { return nil }
