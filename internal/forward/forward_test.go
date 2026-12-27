// SPDX-License-Identifier: Apache-2.0

package forward

import (
	"net"
	"reflect"
	"testing"
	"time"
)

// TestParse checks the --forward-udp option, good and bad.
//
// Every malformed option must be an error, never a target with an empty host.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestParse(t *testing.T) {
	port, targets, err := Parse("5606=192.168.0.20:5606, localhost:5616,[::1]:5617")
	want := []Target{{"192.168.0.20", 5606}, {"localhost", 5616}, {"::1", 5617}}
	if err != nil || port != 5606 || !reflect.DeepEqual(targets, want) {
		t.Fatalf("got %d %v %v", port, targets, err)
	}
	for _, bad := range []string{"", "5606", "5606=", "x=127.0.0.1:1", "5606=127.0.0.1", "5606=:5616", "5606=127.0.0.1:x", "5606=127.0.0.1:1,"} {
		if _, _, err := Parse(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

// receiver opens a UDP socket on this PC that plays another app.
//
// It closes when the test ends.
//
// Parameters:
//   - t (*testing.T): the test handle; it fails when the socket cannot open.
//
// Returns:
//   - *net.UDPConn: the socket.
//   - Target: its address.
//
// Side effects: opens a UDP port on 127.0.0.1.
func receiver(t *testing.T) (*net.UDPConn, Target) {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, Target{"127.0.0.1", c.LocalAddr().(*net.UDPAddr).Port}
}

// TestForwardsUnchanged checks that every target gets the same bytes.
//
// Principle 19: the game's UDP is passed on unchanged.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestForwardsUnchanged(t *testing.T) {
	a, ta := receiver(t)
	b, tb := receiver(t)
	f := &Forwarder{Targets: []Target{ta, tb}} // port 0: any free one
	if err := f.Start(); err != nil {
		t.Fatal(err)
	}
	defer f.Stop()
	want := []byte{0, 1, 0xFF, 'x', 0}
	game, _ := receiver(t)
	to := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: f.in.LocalAddr().(*net.UDPAddr).Port}
	if _, err := game.WriteToUDP(want, to); err != nil {
		t.Fatal(err)
	}
	for _, c := range []*net.UDPConn{a, b} {
		buf := make([]byte, 100)
		c.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, _, err := c.ReadFromUDP(buf)
		if err != nil || !reflect.DeepEqual(buf[:n], want) {
			t.Fatalf("got %v %v, want %v", buf[:n], err, want)
		}
	}
	if f.Packets.Load() != 1 || f.Errors.Load() != 0 {
		t.Fatalf("%d packets, %d errors", f.Packets.Load(), f.Errors.Load())
	}
}

// TestPortTaken checks that a port in use is never shared.
//
// Start must fail, and Stop after it must do nothing.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestPortTaken(t *testing.T) {
	other, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	f := &Forwarder{Port: other.LocalAddr().(*net.UDPAddr).Port}
	if err := f.Start(); err == nil {
		f.Stop()
		t.Fatal("took a port another program uses")
	}
	f.Stop()
}
