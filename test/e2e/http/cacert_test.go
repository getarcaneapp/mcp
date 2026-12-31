// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

//go:build httpe2e

package httpe2e

import (
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/tlsfixture"
	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// TestCACert_ServersArcaneAndClientsArcane: over HTTP, with ARCANE_CA_CERT
// the server's own Arcane is ready and answers calls, and so does the
// Arcane a client names in endpoint mode; without it neither does.
func TestCACert_ServersArcaneAndClientsArcane(t *testing.T) {
	cert := tlsfixture.New(t, tlsfixture.Options{})
	file := tlsfixture.File(t, cert.PEM())
	f := fake(t)
	mux := http.NewServeMux()
	mux.Handle("/", f.Config.Handler)
	mux.HandleFunc("/api/health", func(http.ResponseWriter, *http.Request) {}) // the fake has no health route
	url := tlsfixture.NewServer(t, cert, mux).URL
	client := http.Header{"X-Arcane-URL": {url}, "X-Arcane-API-Key": {clientKeyA}}
	initialize := map[string]string{"X-Arcane-URL": url, "X-Arcane-API-Key": clientKeyA}

	trusting := harness.ServerConfig{ArcaneURL: url, APIKey: testKey, Extra: map[string]string{"ARCANE_CA_CERT": file}}
	p := start(t, trusting)
	if got := do(t, http.MethodGet, p.Base+"/readyz", "", nil); got.Status != http.StatusOK {
		t.Errorf("/readyz with the file: %d %s", got.Status, got.Body)
	}
	listOn(t, connect(t, p, "dynamic", nil))
	listOn(t, connect(t, start(t, endpointConfig("ARCANE_CA_CERT", file)), "dynamic", client))

	reached := len(f.Requests())
	trusting.Extra = nil
	p = start(t, trusting)
	if got := do(t, http.MethodGet, p.Base+"/readyz", "", nil); got.Status != http.StatusServiceUnavailable || !strings.Contains(got.Body, "arcane is unreachable") {
		t.Errorf("/readyz without the file: %d %s", got.Status, got.Body)
	}
	p = start(t, endpointConfig())
	if got := do(t, http.MethodPost, p.URL, initBody(), initialize); got.Status == http.StatusOK {
		t.Errorf("a client's Arcane was accepted without the file: %s", got.Body)
	}
	if got := len(f.Requests()); got != reached {
		t.Errorf("%d requests reached an Arcane whose certificate is not trusted", got-reached)
	}
}
