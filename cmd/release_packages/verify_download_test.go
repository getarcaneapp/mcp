// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// answering is an http.RoundTripper that is one function.
type answering func(req *http.Request) (*http.Response, error)

// RoundTrip answers a request.
func (f answering) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// newTestVerifier is a verifier for its downloads alone.
func newTestVerifier(transport http.RoundTripper) (*verifier, *bytes.Buffer) {
	var printed bytes.Buffer
	return &verifier{call: &call{stdout: &printed}, client: &http.Client{Transport: transport}, largest: 10}, &printed
}

// slowBody is a body that comes in single bytes, with a pause before each. As
// that of the real transport, it ends with the request.
type slowBody struct {
	ctx    context.Context //nolint:containedctx // it is the request's
	pauses []time.Duration
}

// Read waits for a byte.
func (b *slowBody) Read(p []byte) (int, error) {
	if len(b.pauses) == 0 {
		return 0, io.EOF
	}
	select {
	case <-time.After(b.pauses[0]):
		b.pauses = b.pauses[1:]
		p[0] = 'x'
		return 1, nil
	case <-b.ctx.Done():
		return 0, b.ctx.Err()
	}
}

// Close does nothing.
func (*slowBody) Close() error { return nil }

// TestGet_SlowServer_MayBeSlowAndNotSilent: a body may take any time as long
// as something comes, up to the end of the run.
func TestGet_SlowServer_MayBeSlowAndNotSilent(t *testing.T) {
	const almost, long = 59 * time.Second, 61 * time.Second
	for _, c := range []struct {
		name   string
		answer time.Duration // before the answer
		pauses []time.Duration
		hard   time.Duration
		body   string
		err    error
		took   time.Duration
	}{
		{"slow", almost, []time.Duration{almost, almost, almost}, time.Hour, "xxx", nil, 4 * almost},
		{"no answer", long, nil, time.Hour, "", errSilent, time.Minute},
		{"a body that stops", 0, []time.Duration{almost, long}, time.Hour, "", errSilent, almost + time.Minute},
		{"the end of the run, before the answer", almost, nil, 30 * time.Second, "", errHardDeadline, 30 * time.Second},
		{"the end of the run, in the body", 0, []time.Duration{almost, almost}, 100 * time.Second, "", errHardDeadline, 100 * time.Second},
	} {
		synctest.Test(t, func(t *testing.T) {
			v, _ := newTestVerifier(answering(func(req *http.Request) (*http.Response, error) {
				select {
				case <-time.After(c.answer):
					return &http.Response{StatusCode: http.StatusOK, Body: &slowBody{req.Context(), c.pauses}}, nil
				case <-req.Context().Done():
					return nil, req.Context().Err()
				}
			}))
			start := time.Now()
			ctx, cancel := context.WithDeadlineCause(t.Context(), start.Add(c.hard), errHardDeadline)
			defer cancel()
			data, err := v.get(ctx, "http://slow.test/")
			if string(data) != c.body || !errors.Is(err, c.err) || time.Since(start) != c.took {
				t.Errorf("%s: %q and %v after %s, want %q and %v after %s", c.name, data, err, time.Since(start), c.body, c.err, c.took)
			}
		})
	}
	if errSilent.Error() != "the server sent nothing for 1m0s" {
		t.Error(errSilent)
	}
}

func TestGet_Answers_TakenOrRefused(t *testing.T) {
	for _, c := range []struct {
		status    int
		body      string
		want, err string
	}{
		{200, "body", "body", ""},
		{299, "body", "body", ""},
		{200, "", "", ""},
		{200, strings.Repeat("x", 10), "xxxxxxxxxx", ""},
		{200, strings.Repeat("x", 11), "", "it is larger than the limit for one download"},
		{199, "body", "", "HTTP 199"},
		{300, "body", "", "HTTP 300"},
		{404, "body", "", "HTTP 404"},
		{503, "body", "", "HTTP 503"},
	} {
		v, _ := newTestVerifier(answering(func(req *http.Request) (*http.Response, error) {
			if req.Method != http.MethodGet || req.Header.Get("User-Agent") != "arcane-mcp-release-verify" || req.Header.Get("Accept-Encoding") != "identity" {
				t.Errorf("%s with %v", req.Method, req.Header)
			}
			return &http.Response{StatusCode: c.status, Body: io.NopCloser(strings.NewReader(c.body))}, nil
		}))
		data, err := v.get(t.Context(), "http://one.test/")
		if string(data) != c.want || (err == nil) != (c.err == "") || err != nil && err.Error() != c.err {
			t.Errorf("%d with %q: %q and %v, want %q and %q", c.status, c.body, data, err, c.want, c.err)
		}
	}
}

// TestGet_Failures_WithTheirReason: the message has the reason once, and the
// address is for the caller to say.
func TestGet_Failures_WithTheirReason(t *testing.T) {
	v, _ := newTestVerifier(answering(func(*http.Request) (*http.Response, error) { return nil, errors.New("connection refused") }))
	if _, err := v.get(t.Context(), "http://down.test/"); err == nil || err.Error() != "connection refused" {
		t.Error(err)
	}
	if _, err := v.get(t.Context(), "http://a\x01b/"); err == nil || !strings.HasPrefix(err.Error(), "the request cannot be made: ") {
		t.Error(err)
	}
	// A body shorter than the server said is no body.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "9")
		_, _ = w.Write([]byte("cut"))
	}))
	defer server.Close()
	v, _ = newTestVerifier(http.DefaultTransport)
	if data, err := v.get(t.Context(), server.URL); !errors.Is(err, io.ErrUnexpectedEOF) || data != nil {
		t.Errorf("%q, %v", data, err)
	}
}

func TestFetch_Attempts_WhileTheAllowanceLasts(t *testing.T) {
	const minute = time.Minute
	for _, c := range []struct {
		name         string
		fails        int // the attempts that find nothing
		body         string
		until, pause time.Duration
		hard         time.Duration
		err          string
		waits        int
		took         time.Duration
	}{
		{"at once", 0, "body", 0, 0, time.Hour, "", 0, 0},
		{"no allowance", 1, "body", 0, 20 * time.Second, time.Hour, "http://a.test/: HTTP 404 (still failing after 1 attempt(s))", 0, 0},
		{"no pause", 1, "body", minute, 0, time.Hour, "http://a.test/: HTTP 404 (still failing after 1 attempt(s))", 0, 0},
		{"to the last second", 3, "body", minute, 20 * time.Second, time.Hour, "", 3, minute},
		{"too late", 4, "body", minute, 20 * time.Second, time.Hour, "http://a.test/: HTTP 404 (still failing after 4 attempt(s))", 3, minute},
		{"a pause that ends too late", 3, "body", minute - 1, 20 * time.Second, time.Hour, "http://a.test/: HTTP 404 (still failing after 3 attempt(s))", 2, 40 * time.Second},
		{"the end of the run", 9, "body", minute, 20 * time.Second, 30 * time.Second, "http://a.test/: HTTP 404 (still failing after 2 attempt(s))", 1, 30 * time.Second},
		{"too large", 0, "more than ten", minute, 20 * time.Second, time.Hour, "http://a.test/: it is larger than the limit for one download (still failing after 1 attempt(s))", 0, 0},
	} {
		synctest.Test(t, func(t *testing.T) {
			fails := c.fails
			v, printed := newTestVerifier(answering(func(*http.Request) (*http.Response, error) {
				fails--
				if fails >= 0 {
					return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(c.body))}, nil
			}))
			start := time.Now()
			ctx, cancel := context.WithTimeout(t.Context(), c.hard)
			defer cancel()
			retry := &allowance{until: start.Add(c.until), pause: c.pause}
			data, err := v.fetch(ctx, "http://a.test/", retry)
			said := ""
			if err != nil {
				said = err.Error()
			}
			if said != c.err || (string(data) == c.body) != (c.err == "") || retry.waits != c.waits || time.Since(start) != c.took {
				t.Errorf("%s: %q and %v after %d waits and %s", c.name, data, err, retry.waits, time.Since(start))
			}
			if got := strings.Count(printed.String(), "  .. http://a.test/: HTTP 404; retrying (attempt "); got != c.waits {
				t.Errorf("%s: printed\n%s", c.name, printed)
			}
		})
	}
}
