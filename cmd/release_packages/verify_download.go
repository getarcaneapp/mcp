// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	// silenceLimit is how long a server may send nothing: before its answer,
	// and between two pieces of a body. A slow body has no other limit than
	// the end of the run.
	silenceLimit = time.Minute
	// largestDownload is the most that is read of one answer or one archive.
	// The largest file of a release is far below it.
	largestDownload = 512 << 20
	// userAgent is what the registries see.
	userAgent = "arcane-mcp-release-verify"
)

// Why a download ended before the server was done.
var (
	errHardDeadline = errors.New("the run's hard deadline passed")
	errSilent       = fmt.Errorf("the server sent nothing for %s", silenceLimit)
	errTooLarge     = errors.New("it is larger than the limit for one download")
)

// allowance is how long some downloads may be tried again: until an instant
// that is fixed when the run starts, whatever the time was spent on.
type allowance struct {
	until time.Time
	pause time.Duration // between two attempts
	waits int           // the pauses made
}

// wait makes the pause before another attempt. It says whether there may be
// one: a pause that would end too late is not made, and the end of the run
// ends one.
func (a *allowance) wait(ctx context.Context) bool {
	if a.pause <= 0 || time.Until(a.until) < a.pause {
		return false
	}
	select {
	case <-time.After(a.pause):
		a.waits++
		return true
	case <-ctx.Done():
		return false
	}
}

// fetch reads what an address serves, and tries again while the allowance has
// time: minutes after an upload, a 404 is a registry that has not finished.
// An answer in hand is never asked for again, so what it says is reported at
// once.
func (v *verifier) fetch(ctx context.Context, address string, retry *allowance) ([]byte, error) {
	for attempt := 1; ; attempt++ {
		data, err := v.get(ctx, address)
		if err == nil {
			return data, nil
		}
		if errors.Is(err, errTooLarge) || !retry.wait(ctx) {
			return nil, fmt.Errorf("%s: %w (still failing after %d attempt(s))", address, err, attempt)
		}
		v.printf("  .. %s: %v; retrying (attempt %d)\n", address, err, attempt+1)
	}
}

// get makes one request, which ends when the server is silent for too long or
// the run is over.
func (v *verifier) get(ctx context.Context, address string) ([]byte, error) {
	ctx, end := context.WithCancelCause(ctx)
	defer end(nil)
	silence := time.AfterFunc(silenceLimit, func() { end(errSilent) })
	defer silence.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("the request cannot be made: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	// The bytes as they are stored: without this header the client asks for
	// gzip and undoes it, which would change a file served that way.
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := v.client.Do(req)
	if err != nil {
		// The client's error repeats the address, and has the reason inside.
		return nil, cmp.Or(context.Cause(ctx), errors.Unwrap(err)) //nolint:wrapcheck // fetch says of what
	}
	silence.Reset(silenceLimit)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(&bounded{from: heard{resp.Body, silence}, left: v.largest})
	if err != nil {
		return nil, cmp.Or(context.Cause(ctx), err) //nolint:wrapcheck // fetch says of what
	}
	return data, nil
}

// heard reads a body and starts the count of the silence again after each
// piece of it.
type heard struct {
	from    io.Reader
	silence *time.Timer
}

// Read reads from the body.
func (h heard) Read(p []byte) (int, error) {
	n, err := h.from.Read(p)
	h.silence.Reset(silenceLimit)
	return n, err //nolint:wrapcheck // io.EOF has to stay what it is
}

// bounded reads up to a number of bytes and fails on more. A body that was cut
// there instead would be reported as another file.
type bounded struct {
	from io.Reader
	left int64
}

// Read reads from the source.
func (b *bounded) Read(p []byte) (int, error) {
	n, err := b.from.Read(p)
	b.left -= int64(n)
	if b.left < 0 {
		return 0, errTooLarge
	}
	return n, err //nolint:wrapcheck // io.EOF has to stay what it is
}
