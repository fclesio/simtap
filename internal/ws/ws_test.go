// SPDX-License-Identifier: Apache-2.0

package ws

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/fclesio/simtap/internal/record"
)

// chanSink passes the recorded websocket messages to the test.
type chanSink chan map[string]any

// PutJSON passes a WS_UI record on and drops the state records.
//
// The channel must have room, or the listener waits for the test.
//
// Parameters:
//   - source (uint8): the record's source.
//   - v (any): the record.
func (c chanSink) PutJSON(source uint8, v any) {
	if source == record.SrcWSUI {
		c <- v.(map[string]any)
	}
}

// serve plays the game's websocket on this PC.
//
// Each connection gets the handshake and then goes to handle; it closes when
// handle returns.
//
// Parameters:
//   - t (*testing.T): the test handle; it fails when the port cannot open.
//   - handle (func(net.Conn, *bufio.Reader)): what the game does with one connection.
//
// Returns:
//   - string: the websocket URL.
//
// Side effects: listens on 127.0.0.1 until the test ends.
func serve(t *testing.T, handle func(net.Conn, *bufio.Reader)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				br := bufio.NewReader(c)
				if _, err := http.ReadRequest(br); err != nil {
					return
				}
				c.Write([]byte("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\n\r\n"))
				handle(c, br)
			}()
		}
	}()
	return "ws://" + ln.Addr().String() + "/websocket/ui"
}

// next waits for one recorded message.
//
// The wait is long enough for a slow CI machine.
//
// Parameters:
//   - t (*testing.T): the test handle; it fails after 3 s without a message.
//   - c (chanSink): the sink.
//
// Returns:
//   - map[string]any: the record.
func next(t *testing.T, c chanSink) map[string]any {
	t.Helper()
	select {
	case m := <-c:
		return m
	case <-time.After(3 * time.Second):
		t.Fatal("no message in 3 s")
		return nil
	}
}

// TestFrameRoundTrip checks frames of the three length forms of RFC 6455.
//
// A client frame must be masked and read back exactly.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestFrameRoundTrip(t *testing.T) {
	for _, n := range []int{0, 125, 126, 65535, 65536} {
		want := bytes.Repeat([]byte("ab"), n/2+1)[:n]
		f := Frame(opText, want)
		if f[1]&0x80 == 0 {
			t.Fatalf("%d bytes: the frame is not masked", n)
		}
		fin, op, got, err := readFrame(bufio.NewReader(bytes.NewReader(f)))
		if err != nil || !fin || op != opText || !bytes.Equal(got, want) {
			t.Fatalf("%d bytes: fin %v, op %d, %d bytes back, %v", n, fin, op, len(got), err)
		}
	}
}

// TestFrameTooLarge checks that a huge frame is refused before memory is taken.
//
// Only the header is sent: reading the payload would fail with another error.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestFrameTooLarge(t *testing.T) {
	h := binary.BigEndian.AppendUint64([]byte{0x80 | opText, 127}, maxMessage+1)
	if _, _, _, err := readFrame(bufio.NewReader(bytes.NewReader(h))); err == nil || !strings.Contains(err.Error(), "frame of") {
		t.Fatalf("got %v", err)
	}
}

// TestSession checks one connection from the subscription to the close.
//
// SimTap subscribes, answers a ping with its payload, joins a message sent in
// two frames, gives a gap only from the second message on, and closes politely.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestSession(t *testing.T) {
	type frame struct {
		op   byte
		data string
	}
	got := make(chan frame, 10)
	u := serve(t, func(c net.Conn, br *bufio.Reader) {
		_, op, data, _ := readFrame(br)
		got <- frame{op, string(data)}
		c.Write([]byte{0x80 | opPing, 2, 'h', 'i'})
		c.Write([]byte{opText, 3, 'a', 'b', 'c'}) // not final
		c.Write([]byte{0x80 | opCont, 2, 'd', 'e'})
		c.Write([]byte{0x80 | opText, 2, 'o', 'k'})
		for {
			_, op, data, err := readFrame(br)
			if err != nil {
				return
			}
			got <- frame{op, string(data)}
		}
	})
	sink := make(chanSink, 10)
	l := New(u, sink, func(string) {})
	l.Start()
	first, second := next(t, sink), next(t, sink)
	l.Stop()
	if first["body"] != "abcde" || first["bytes"] != 5 || first["gap_ms"].(*float64) != nil {
		t.Fatalf("first message: %v", first)
	}
	if second["body"] != "ok" || second["gap_ms"].(*float64) == nil {
		t.Fatalf("second message: %v", second)
	}
	for _, want := range []frame{{opText, subscribe}, {opPong, "hi"}, {opClose, "\x03\xe8"}} {
		select {
		case f := <-got:
			if f != want {
				t.Fatalf("SimTap sent %v, want %v", f, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("SimTap did not send %v", want)
		}
	}
	if l.Messages.Load() != 2 || l.Bytes.Load() != 7 {
		t.Fatalf("%d messages, %d bytes", l.Messages.Load(), l.Bytes.Load())
	}
}

// TestReconnectsSoonAfterLive checks that a session that worked resets the wait.
//
// The game closes the socket between sessions of a race weekend; each time the
// wait must start again from the first step, not grow to 30 s.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestReconnectsSoonAfterLive(t *testing.T) {
	old := retry
	retry = []time.Duration{10 * time.Millisecond, time.Hour}
	defer func() { retry = old }()
	conns := make(chan struct{}, 100)
	u := serve(t, func(c net.Conn, br *bufio.Reader) {
		readFrame(br) // the subscription, then the game closes
		conns <- struct{}{}
	})
	l := New(u, make(chanSink, 10), func(string) {})
	l.Start()
	defer l.Stop()
	for i := 1; i <= 3; i++ {
		select {
		case <-conns:
		case <-time.After(3 * time.Second):
			t.Fatalf("connection %d never came", i)
		}
	}
}
