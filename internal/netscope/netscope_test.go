// SPDX-License-Identifier: Apache-2.0

package netscope

import (
	"net"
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

// TestDatagramsArriveAndAreLogged checks the UDP doors and the event log.
//
// A datagram sent through WriteTo arrives, and the listens and the destination are in the log, which stops after Events.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestDatagramsArriveAndAreLogged(t *testing.T) {
	Record()
	rx, err := ListenUDP("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer rx.Close()
	tx, err := ListenBroadcast()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	to, err := UDPAddr("127.0.0.1", rx.LocalAddr().(*net.UDPAddr).Port)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := WriteTo(tx, []byte("hello"), to); n != 5 || err != nil {
		t.Fatalf("sent %d: %v", n, err)
	}
	rx.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 16)
	n, _, err := rx.ReadFromUDP(buf)
	if err != nil || string(buf[:n]) != "hello" {
		t.Fatalf("got %q: %v", buf[:n], err)
	}
	want := []Event{{"listen", "127.0.0.1:0"}, {"listen", "0.0.0.0:0"}, {"send", to.String()}}
	got := Events()
	if len(got) != len(want) {
		t.Fatalf("events = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d = %v, want %v", i, got[i], want[i])
		}
	}
	WriteTo(tx, []byte("x"), to)
	if len(Events()) != len(want) {
		t.Error("still logging after Events")
	}
}

// TestListenUDPNeverSharesAPort checks that a port in use is refused.
//
// SimTap must not take the port of another program, and a bad address is an error.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestListenUDPNeverSharesAPort(t *testing.T) {
	a, err := ListenUDP("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if b, err := ListenUDP(a.LocalAddr().String()); err == nil {
		b.Close()
		t.Error("the same port opened twice")
	}
	if _, err := ListenUDP("no port"); err == nil {
		t.Error("a bad address accepted")
	}
}

// TestDialLoopbackStaysOnThisPC checks the websocket's door.
//
// This PC connects; another host and a bad address are refused before any connection is tried.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestDialLoopbackStaysOnThisPC(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	Record()
	c, err := DialLoopback(l.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	for _, bad := range []string{"192.168.1.5:6398", "example.com:6398", "127.0.0.1"} {
		if _, err := DialLoopback(bad, time.Second); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	if got := Events(); len(got) != 1 || got[0] != (Event{"dial", l.Addr().String()}) {
		t.Fatalf("events = %v", got)
	}
}

// TestResolveNames checks names and their log entry.
//
// localhost resolves on this PC; an IP is returned without a lookup.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestResolveNames(t *testing.T) {
	Record()
	if got := Resolve("192.168.1.20"); got != "192.168.1.20" {
		t.Errorf("an IP became %q", got)
	}
	if got := Resolve("localhost"); got != "127.0.0.1" {
		t.Errorf("localhost = %q", got)
	}
	if got := Events(); len(got) != 1 || got[0] != (Event{"lookup", "localhost"}) {
		t.Errorf("events = %v", got)
	}
}
