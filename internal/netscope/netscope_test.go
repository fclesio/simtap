// SPDX-License-Identifier: Apache-2.0

package netscope

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestLocalAddresses checks which addresses count as local.
//
// Loopback, private ranges, link-local, CGNAT and broadcast are local; public and documentation addresses are not.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestLocalAddresses(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "192.168.1.20", "10.0.0.5", "172.16.3.4", "169.254.1.1",
		"100.101.102.103", "255.255.255.255", "192.168.1.255", "::1"} {
		if !IsLocalIP(ip) {
			t.Errorf("%s should be local", ip)
		}
	}
	for _, ip := range []string{"8.8.8.8", "1.1.1.1", "203.0.113.9", "not-an-ip"} {
		if IsLocalIP(ip) {
			t.Errorf("%s should not be local", ip)
		}
	}
}

// TestGameAPIIsLoopbackOnly checks that only this PC passes as the game's API.
//
// A LAN address or a name on the internet is refused.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestGameAPIIsLoopbackOnly(t *testing.T) {
	if !LoopbackURL("http://127.0.0.1:6397") || !LoopbackURL("ws://localhost:6398/websocket/ui") {
		t.Fatal("loopback refused")
	}
	if LoopbackURL("http://192.168.1.5:6397") || LoopbackURL("http://example.com:6397") {
		t.Fatal("a remote game API accepted")
	}
}

// TestReceiverWarning checks the warning for a receiver on the internet.
//
// Local and VPN receivers get no warning; a public one does.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestReceiverWarning(t *testing.T) {
	if ReceiverWarning("192.168.1.20") != "" || ReceiverWarning("100.101.102.103") != "" {
		t.Fatal("a local receiver warned")
	}
	if !strings.Contains(ReceiverWarning("203.0.113.9"), "internet") {
		t.Fatal("a receiver on the internet without a warning")
	}
}

// TestLoopbackHTTPRefusesOtherHostsAndMethods checks the game API client.
//
// A GET on this PC works; a POST and a GET to another host never leave.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestLoopbackHTTPRefusesOtherHostsAndMethods(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	defer srv.Close()
	c := LoopbackHTTP(time.Second)
	if r, err := c.Get(srv.URL); err != nil || r.StatusCode != 200 {
		t.Fatalf("GET on loopback: %v", err)
	}
	if _, err := c.Post(srv.URL, "text/plain", strings.NewReader("x")); err == nil {
		t.Fatal("a POST went out")
	}
	if _, err := c.Get("http://203.0.113.9:6397/"); err == nil {
		t.Fatal("a GET to another host went out")
	}
}
