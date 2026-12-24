// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"encoding/json"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fclesio/simtap/internal/output"
)

// fakeReceiver answers the hello like a receiver, and can stop answering.
type fakeReceiver struct {
	conn    *net.UDPConn
	answer  atomic.Bool
	hellos  atomic.Int64
	dataPrt int
}

// startReceiver opens a fake receiver on this PC that answers every hello.
//
// It answers with its name and a data port, as a real receiver does.
//
// Parameters:
//   - t (*testing.T): the test handle; the receiver closes when the test ends.
//
// Returns:
//   - *fakeReceiver: the receiver, answering.
//
// Side effects: listens on a local UDP port.
func startReceiver(t *testing.T) *fakeReceiver {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Skip(err)
	}
	r := &fakeReceiver{conn: c, dataPrt: 59990}
	r.answer.Store(true)
	t.Cleanup(func() { c.Close() })
	go func() {
		buf := make([]byte, 2048)
		for {
			n, from, err := c.ReadFromUDP(buf)
			if err != nil {
				return
			}
			var h map[string]any
			if json.Unmarshal(buf[:n], &h) != nil || h["simtap"] != "hello" {
				continue
			}
			r.hellos.Add(1)
			if r.answer.Load() {
				b, _ := json.Marshal(map[string]any{"receiver": "test 1", "name": "test-mac", "port": r.dataPrt})
				c.WriteToUDP(b, from)
			}
		}
	}()
	return r
}

// TestSilentReceiverKeepsGettingData checks that unanswered hellos never stop the data.
//
// On Wi-Fi hellos are lost; a race once lost two minutes of data because the
// receiver was dropped after 10 s of silence. Now the receiver is said to be
// gone, but the data keeps going to its address, and the search finds it again.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestSilentReceiverKeepsGettingData(t *testing.T) {
	r := startReceiver(t)
	sink, err := output.NewUDPSink(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sink.Close()
	var mu sync.Mutex
	var changes []*Found
	d, err := New(sink, 1, "test", r.conn.LocalAddr().(*net.UDPAddr), func(f *Found) {
		mu.Lock()
		changes = append(changes, f)
		mu.Unlock()
	}, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	d.every = [2]time.Duration{50 * time.Millisecond, 100 * time.Millisecond}
	d.lost = 300 * time.Millisecond
	d.Start()
	defer d.Close()

	waitFor(t, func() bool { return sink.Addr() != nil }, "the receiver was not found")
	want := *sink.Addr()
	if want.Port != r.dataPrt {
		t.Fatalf("data goes to port %d, want %d", want.Port, r.dataPrt)
	}
	if ts := d.targets(); len(ts) != 1 || ts[0].String() != r.conn.LocalAddr().String() {
		t.Fatalf("once found, the hello must go only to the receiver: %v", ts)
	}

	r.answer.Store(false) // the receiver goes silent (lost hellos, or it closed)
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(changes) > 0 && changes[len(changes)-1] == nil
	}, "a silent receiver was never reported")
	if a := sink.Addr(); a == nil || a.String() != want.String() {
		t.Fatalf("the data stopped (sink address %v): a silent receiver must keep getting it", a)
	}

	r.answer.Store(true) // it answers again
	waitFor(t, func() bool { return d.Found() != nil }, "the receiver was not found again")
	if a := sink.Addr(); a == nil || a.String() != want.String() {
		t.Fatalf("the data moved to %v", a)
	}
}

// waitFor waits up to 3 s for a condition.
//
// It checks every 10 ms and fails the test with the message when time runs out.
//
// Parameters:
//   - t (*testing.T): the test handle.
//   - ok (func() bool): the condition.
//   - msg (string): the failure message.
func waitFor(t *testing.T, ok func() bool, msg string) {
	t.Helper()
	end := time.Now().Add(3 * time.Second)
	for time.Now().Before(end) {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal(msg)
}
