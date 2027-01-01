// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package harness

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"testing/iotest"
)

// endReader is a request body that tells when a reader has met its end.
type endReader struct {
	io.Reader
	ended bool
}

func (r *endReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if errors.Is(err, io.EOF) {
		r.ended = true
	}
	return n, err
}

func (r *endReader) Close() error { return nil }

// A manager that answers before the transport has met the end of a request's
// body lost its answer, so the proxy meets that end before it sends anything.
func TestXFFProxy_ReadsTheBodyBeforeItSendsTheRequest(t *testing.T) {
	target, err := url.Parse("http://arcane.invalid")
	if err != nil {
		t.Fatal(err)
	}
	rp, ok := newXFFProxy(target).srv.Handler.(*httputil.ReverseProxy)
	if !ok {
		t.Fatal("the proxy's handler is not a ReverseProxy")
	}
	in := &endReader{Reader: strings.NewReader(`{"a":1}`)}
	sent := ""
	rp.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		if !in.ended {
			t.Error("the request was sent before the end of its body was read")
		}
		body, readErr := io.ReadAll(req.Body)
		sent = string(body)
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Header: http.Header{}}, readErr
	})
	rec := httptest.NewRecorder()
	rp.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/x", in))
	if rec.Code != http.StatusNoContent || sent != `{"a":1}` {
		t.Errorf("status %d with body %q sent, want 204 and the client's body", rec.Code, sent)
	}
}

// A request without a body stays so, and one whose body breaks fails with
// the body's own error and is not sent short.
func TestReadBodyFirst_NoBodyAndABrokenOne(t *testing.T) {
	none := &http.Request{}
	readBodyFirst(none)
	if none.Body != nil {
		t.Errorf("a request without a body got %v", none.Body)
	}

	broken := errors.New("the client went away")
	req := &http.Request{Body: io.NopCloser(io.MultiReader(strings.NewReader("half"), iotest.ErrReader(broken)))}
	readBodyFirst(req)
	if _, err := io.ReadAll(req.Body); !errors.Is(err, broken) {
		t.Errorf("reading the body of a broken request = %v, want %v", err, broken)
	}
}
