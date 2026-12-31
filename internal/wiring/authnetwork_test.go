// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package wiring

import (
	"fmt"
	"math"
	"net/http"
	"testing"
	"time"
)

// networkBudgetFactor is ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR's default.
const networkBudgetFactor = 10

// TestAuthGate_TokenMode_A48FloodLocksNobodyElseOut: one IPv6 /48 holds
// 65,536 /64s, each a budget of its own. Rotating through them used to fill
// the address table and spend the shared overflow record, after which every
// new client was refused, the right token included. The /48 aggregate blocks
// the /48 after networkBudgetFactor budgets' worth of refused credentials,
// so the flood stops counting there and the table keeps room.
func TestAuthGate_TokenMode_A48FloodLocksNobodyElseOut(t *testing.T) {
	g, _ := newTestGate(t, AuthOptions{Mode: AuthModeToken, Token: "secret", MaxFailures: 2, FailureWindow: time.Minute, NetworkFactor: networkBudgetFactor})
	for i := range maxTrackedAuthSources + 2*2 {
		remote := fmt.Sprintf("[2001:db8:1:%x::1]:5000", i)
		if w := call(t, g, remote, bearer("guess")); w.Code != http.StatusUnauthorized && w.Code != http.StatusTooManyRequests {
			t.Fatalf("flood request %d: %d", i, w.Code)
		}
	}
	for _, remote := range []string{"192.0.2.9:5000", "[2001:db8:2::1]:5000"} {
		if w := call(t, g, remote, bearer("secret")); w.Code != http.StatusOK {
			t.Fatalf("a new client with the right token from %s after a /48 flood: %d", remote, w.Code)
		}
	}
	if n, limit := g.budget.size(), networkBudgetFactor*2; n > limit {
		t.Fatalf("the flood holds %d address records, want at most %d", n, limit)
	}
}

func TestNetworkOf(t *testing.T) {
	tests := []struct{ key, want string }{
		{"2001:db8:1:2::/64", "2001:db8:1::/48"},
		{"2001:db8:1:ffff::/64", "2001:db8:1::/48"},
		{"192.0.2.1", ""},
		{"unix", ""},
		{"2001:db8::/48", ""},
		{"10.0.0.0/8", ""},
		{"192.0.2.0/24", ""},
		{"2001:db8:1:2::/63", ""},
		{"not an address", ""},
	}
	for _, tt := range tests {
		if got := networkOf(tt.key); got != tt.want {
			t.Errorf("networkOf(%q) = %q, want %q", tt.key, got, tt.want)
		}
	}
}

func sixtyFour(network, i int) string { return fmt.Sprintf("2001:db8:%x:%x::/64", network, i) }

func TestAuthBudget_NetworkAggregate(t *testing.T) {
	b, clock := newTestBudget(t, 5)
	limit := networkBudgetFactor * 5
	failUpToTheLimit(t, b, limit)
	clock.advance(20 * time.Second)
	if !b.failNetwork(sixtyFour(1, 7)) {
		t.Fatal("the last failure did not block the /48")
	}
	if b.failNetwork(sixtyFour(1, 200)) {
		t.Fatal("a blocked /48 was blocked again")
	}
	blocked, left := b.blocked(sixtyFour(1, 300))
	if !blocked || left != 40*time.Second {
		t.Fatalf("another /64 of the /48: blocked = %v for %v, want 40s", blocked, left)
	}
	checkOnlyTheNetworkBlocked(t, b, limit)
	clock.advance(40 * time.Second)
	if blocked, _ = b.blocked(sixtyFour(1, 300)); blocked {
		t.Fatal("still blocked after the window")
	}
	if b.networkCount() != 0 {
		t.Fatalf("a lapsed /48 is kept (%d)", b.networkCount())
	}
	// A new window counts afresh.
	if b.failNetwork(sixtyFour(1, 0)) {
		t.Fatal("one failure blocked a new window")
	}
}

// failUpToTheLimit charges network 1 with one failure less than limit and
// checks that none of them blocks it.
func failUpToTheLimit(t *testing.T, b *authBudget, limit int) {
	t.Helper()
	// One refused credential from each of many /64s is far from the limit:
	// clients of a carrier that hands out one /64 per device in a shared
	// /48 do not block each other with a stale credential each.
	for i := range 2 * networkBudgetFactor {
		if b.failNetwork(sixtyFour(1, i)) {
			t.Fatalf("blocked after %d /64s with one failure each", i+1)
		}
	}
	// Failures count wherever in the /48 they come from, a repeated /64
	// included.
	for i := 2 * networkBudgetFactor; i < limit-1; i++ {
		if b.failNetwork(sixtyFour(1, i%3)) {
			t.Fatalf("blocked after %d failures", i+1)
		}
	}
	if blocked, _ := b.blocked(sixtyFour(1, 100)); blocked {
		t.Fatal("blocked before the limit")
	}
}

// checkOnlyTheNetworkBlocked checks, with network 1 blocked, that another
// /48, an IPv4 address and the unix peer are not, and that the last two do
// not add up to a network however often they fail.
func checkOnlyTheNetworkBlocked(t *testing.T, b *authBudget, limit int) {
	t.Helper()
	for _, other := range []string{sixtyFour(2, 0), "192.0.2.1", "unix"} {
		if blocked, _ := b.blocked(other); blocked {
			t.Fatalf("%s is blocked", other)
		}
	}
	// IPv4 addresses and the unix peer are not aggregated.
	for i := range 2 * limit {
		if b.failNetwork(fmt.Sprintf("192.0.2.%d", i%256)) || b.failNetwork("unix") {
			t.Fatal("a non-IPv6 key was aggregated")
		}
	}
}

// TestAuthBudget_NetworkAggregate_BoundedFailingOpen: at the cap a new /48
// is not aggregated (its /64s keep their own budgets) rather than charged to
// a shared record that would block every IPv6 client; lapsed /48s make room.
func TestAuthBudget_NetworkAggregate_BoundedFailingOpen(t *testing.T) {
	b, clock := newTestBudget(t, 5)
	for n := range maxTrackedAuthSources {
		b.failNetwork(sixtyFour(n, 0))
	}
	for i := range networkBudgetFactor * 5 {
		if b.failNetwork(sixtyFour(0xffff, i)) {
			t.Fatal("an untracked /48 was blocked")
		}
	}
	if blocked, _ := b.blocked(sixtyFour(0xffff, 0)); blocked {
		t.Fatal("an untracked /48 is blocked")
	}
	if b.networkCount() != maxTrackedAuthSources {
		t.Fatalf("networks = %d", b.networkCount())
	}
	clock.advance(time.Minute)
	b.failNetwork(sixtyFour(0xffff, 0))
	if b.networkCount() != 1 {
		t.Fatalf("networks = %d, want the lapsed ones swept and the new one tracked", b.networkCount())
	}
	var nilBudget *authBudget
	if nilBudget.failNetwork(sixtyFour(1, 1)) {
		t.Fatal("a nil budget blocked")
	}
}

// TestAuthGate_NetworkAggregate_ChargesOnlyRefusedCredentials: requests
// without a credential from many /64s do not count; one refused token from
// each of many /64s does not block the /48 either; ten budgets' worth of
// refused tokens across it do, the right token included (as an address
// block does in token mode), and nobody outside it.
func TestAuthGate_NetworkAggregate_ChargesOnlyRefusedCredentials(t *testing.T) {
	const maxFailures = 5
	g, clock := newTestGate(t, AuthOptions{Mode: AuthModeToken, Token: "secret", MaxFailures: maxFailures, FailureWindow: time.Minute, NetworkFactor: networkBudgetFactor})
	remote := func(network, i int) string { return fmt.Sprintf("[2001:db8:%x:%x::1]:5000", network, i) }
	for i := range 3 * networkBudgetFactor {
		checkRefusal(t, call(t, g, remote(1, i), nil), http.StatusUnauthorized, "WWW-Authenticate", "Bearer")
	}
	if w := call(t, g, remote(1, 999), bearer("secret")); w.Code != http.StatusOK {
		t.Fatalf("requests without a credential blocked the /48: %d", w.Code)
	}
	// One stale credential on each of 2×factor devices: still open.
	for i := range 2 * networkBudgetFactor {
		checkRefusal(t, call(t, g, remote(1, i), bearer("guess")), http.StatusUnauthorized, "WWW-Authenticate", "Bearer")
	}
	if w := call(t, g, remote(1, 999), bearer("secret")); w.Code != http.StatusOK {
		t.Fatalf("one refused credential per /64 blocked the /48: %d", w.Code)
	}
	// The rest of the /48's budget, spread so that no /64 spends its own.
	for i := 2 * networkBudgetFactor; i < networkBudgetFactor*maxFailures; i++ {
		checkRefusal(t, call(t, g, remote(1, 100+i%40), bearer("guess")), http.StatusUnauthorized, "WWW-Authenticate", "Bearer")
	}
	clock.advance(10 * time.Second)
	checkRefusal(t, call(t, g, remote(1, 999), bearer("secret")), http.StatusTooManyRequests, "Retry-After", "50")
	if w := call(t, g, remote(2, 0), bearer("secret")); w.Code != http.StatusOK {
		t.Fatalf("another /48: %d", w.Code)
	}
	clock.advance(50 * time.Second)
	if w := call(t, g, remote(1, 999), bearer("secret")); w.Code != http.StatusOK {
		t.Fatalf("after the window: %d", w.Code)
	}
}

// failuresToBlock charges a /48 with one failure from each of up to tries
// /64s and returns how many blocked it, 0 for none.
func failuresToBlock(b *authBudget, tries int) int {
	for i := range tries {
		// Each /64 fails once: no address budget is spent.
		b.fail(sixtyFour(1, i))
		if b.failNetwork(sixtyFour(1, i)) {
			return i + 1
		}
	}
	return 0
}

// TestAuthBudget_NetworkFactor: the /48 aggregate follows the factor: 0
// turns it off (each /64 keeps its own budget), 1 blocks a /48 after one
// budget's worth, the default after ten; a factor that would overflow
// saturates.
func TestAuthBudget_NetworkFactor(t *testing.T) {
	tests := []struct {
		name         string
		factor       int
		blockedAfter int // refused credentials across the /48; 0: never
	}{
		{name: "off", factor: 0},
		{name: "one budget", factor: 1, blockedAfter: 5},
		{name: "default", factor: networkBudgetFactor, blockedAfter: networkBudgetFactor * 5},
		{name: "negative is off", factor: -3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newAuthBudget(5, time.Minute, tt.factor)
			if got := failuresToBlock(b, networkBudgetFactor*5+10); got != tt.blockedAfter {
				t.Fatalf("blocked after %d refused credentials, want %d", got, tt.blockedAfter)
			}
			blocked, _ := b.blocked(sixtyFour(1, 9999))
			if blocked != (tt.blockedAfter > 0) {
				t.Fatalf("a fresh /64 of the /48 blocked = %v", blocked)
			}
			if tt.blockedAfter == 0 && b.networkCount() != 0 {
				t.Fatalf("the aggregate is off but tracks %d /48s", b.networkCount())
			}
		})
	}
	if got := newAuthBudget(2, time.Minute, math.MaxInt).networkMax(); got != math.MaxInt {
		t.Fatalf("networkMax = %d, want it saturated", got)
	}
}
