// SPDX-License-Identifier: Apache-2.0

// Package ws listens to the LMU interface websocket, topic LiveStandings (the
// whole grid with penalties, which memory and the REST do not give).
//
// The one exception to "SimTap only reads": one subscribe message per
// connection, and the pongs and close the protocol requires. Nothing else is
// sent. Each message is recorded raw, with the gap since the previous one.
package ws

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/fclesio/simtap/internal/netscope"
	"github.com/fclesio/simtap/internal/record"
	"github.com/fclesio/simtap/internal/stats"
)

// URL is the game's websocket.
const URL = "ws://127.0.0.1:6398/websocket/ui"

const (
	topic      = "LiveStandings"
	subscribe  = `{"messageType":"SUB","topic":"LiveStandings"}`
	maxMessage = 16 << 20
	opCont     = 0x0
	opText     = 0x1
	opClose    = 0x8
	opPing     = 0x9
	opPong     = 0xA
)

var retry = []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second}

// Frame builds a client websocket frame.
//
// Always final and masked with a random key, as RFC 6455 §5.3 requires of clients.
//
// Parameters:
//   - op (byte): the opcode (text, close, pong).
//   - payload ([]byte): the payload.
//
// Returns:
//   - []byte: the frame.
func Frame(op byte, payload []byte) []byte {
	b := []byte{0x80 | op}
	n := len(payload)
	switch {
	case n < 126:
		b = append(b, 0x80|byte(n))
	case n < 65536:
		b = append(b, 0x80|126, byte(n>>8), byte(n))
	default:
		b = append(b, 0x80|127)
		b = binary.BigEndian.AppendUint64(b, uint64(n))
	}
	var mask [4]byte
	rand.Read(mask[:])
	b = append(b, mask[:]...)
	for i, c := range payload {
		b = append(b, c^mask[i%4])
	}
	return b
}

// Sink receives records.
type Sink interface{ PutJSON(source uint8, v any) }

// Listener subscribes to LiveStandings and records every message.
type Listener struct {
	URL      string
	Pause    func() bool
	out      Sink
	log      func(string)
	stop     chan struct{}
	done     chan struct{}
	mu       sync.Mutex
	conn     net.Conn
	state    string
	Messages atomic.Int64
	Bytes    atomic.Int64
}

// New makes a listener of the game's interface websocket.
//
// No connection is made until Start.
//
// Parameters:
//   - u (string): the websocket URL, ws://127.0.0.1:6398/websocket/ui.
//   - out (Sink): where messages go.
//   - log (func(string)): the component's log.
//
// Returns:
//   - *Listener: the listener, not started.
//
// Example:
//
//	l := ws.New(ws.URL, out, log)
//	l.Start()
//	defer l.Stop()
func New(u string, out Sink, log func(string)) *Listener {
	return &Listener{URL: u, out: out, log: log, stop: make(chan struct{}), done: make(chan struct{})}
}

// Start connects and listens in the background.
//
// It reconnects on its own when the game closes the socket.
//
// Side effects: starts a goroutine that connects to this PC.
func (l *Listener) Start() { go l.run() }

// Stop closes the connection politely and ends.
//
// A close frame (1000, normal) goes before the socket closes.
//
// Side effects: sends the close frame, closes the connection.
func (l *Listener) Stop() {
	close(l.stop)
	l.mu.Lock()
	if l.conn != nil {
		l.conn.Write(Frame(opClose, []byte{0x03, 0xE8}))
		l.conn.Close()
	}
	l.mu.Unlock()
	select {
	case <-l.done:
	case <-time.After(3 * time.Second):
	}
}

// setState records a change of the websocket's state.
//
// Only a change is recorded; the same state twice does nothing.
//
// Parameters:
//   - state (string): live, waiting or paused.
//   - detail (string): why, or "".
//
// Side effects: sends a STATUS record and logs.
func (l *Listener) setState(state, detail string) {
	if state == l.state {
		return
	}
	l.state = state
	l.out.PutJSON(record.SrcStatus, map[string]any{"source": "ws", "name": l.URL, "state": state, "detail": detail})
	msg := fmt.Sprintf("[WS %s] %s", l.URL, state)
	if detail != "" {
		msg += " — " + detail
	}
	l.log(msg)
}

// wait waits, or returns early on Stop.
//
// Used between connection attempts so Stop is not delayed.
//
// Parameters:
//   - d (time.Duration): how long.
//
// Returns:
//   - bool: false when the listener is stopping.
func (l *Listener) wait(d time.Duration) bool {
	select {
	case <-l.stop:
		return false
	case <-time.After(d):
		return true
	}
}

// run keeps a session open until Stop.
//
// Each failed try waits longer (2, 5, 10, then 30 s); a session that got through
// starts the waits again. While another game is live it does not connect.
//
// Side effects: connects to this PC and records messages.
func (l *Listener) run() {
	defer close(l.done)
	fails := 0
	for {
		select {
		case <-l.stop:
			return
		default:
		}
		if l.Pause != nil && l.Pause() {
			l.setState("paused", "another game is live: the LMU websocket is not opened")
			if !l.wait(5 * time.Second) {
				return
			}
			continue
		}
		err := l.session()
		select {
		case <-l.stop:
			return
		default:
		}
		if l.state == "live" { // it had connected: start again from the shortest wait
			fails = 0
		}
		fails++
		w := retry[min(fails, len(retry))-1]
		l.setState("waiting", fmt.Sprintf("%v; again in %.0f s", err, w.Seconds()))
		if !l.wait(w) {
			return
		}
	}
}

// session is one websocket connection.
//
// Handshake, one subscription to LiveStandings, then every message is recorded
// whole with the gap since the previous one. Pings get a pong; anything else
// SimTap never sends.
//
// Returns:
//   - error: why the session ended (the game closed it, a network error).
//
// Side effects: connects to this PC, sends the subscription, records messages.
func (l *Listener) session() error {
	u, err := url.Parse(l.URL)
	if err != nil {
		return err
	}
	host := u.Host
	if u.Port() == "" {
		host += ":80"
	}
	c, err := netscope.DialLoopback(host, time.Second)
	if err != nil {
		return err
	}
	l.mu.Lock()
	l.conn = c
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		l.conn = nil
		l.mu.Unlock()
		c.Close()
	}()
	var key [16]byte
	rand.Read(key[:])
	path := u.RequestURI()
	req := "GET " + path + " HTTP/1.1\r\nHost: " + host + "\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Key: " + base64.StdEncoding.EncodeToString(key[:]) + "\r\nSec-WebSocket-Version: 13\r\n\r\n"
	c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.Write([]byte(req)); err != nil {
		return err
	}
	br := bufio.NewReaderSize(c, 64<<10)
	status, err := br.ReadString('\n')
	if err != nil {
		return errors.New("handshake without an answer")
	}
	if !strings.Contains(status, " 101 ") {
		return errors.New(strings.TrimSpace(status))
	}
	for { // the rest of the response headers
		line, err := br.ReadString('\n')
		if err != nil {
			return err
		}
		if line == "\r\n" {
			break
		}
	}
	c.SetDeadline(time.Time{})
	if _, err := c.Write(Frame(opText, []byte(subscribe))); err != nil {
		return err
	}
	l.setState("live", "subscribed to "+topic)
	var prev time.Time
	var msg []byte
	for {
		fin, op, data, err := readFrame(br)
		if err != nil {
			return err
		}
		switch op {
		case opPing:
			c.Write(Frame(opPong, data))
			continue
		case opPong:
			continue
		case opClose:
			return errors.New("the game closed the websocket")
		}
		msg = append(msg, data...)
		if !fin {
			continue
		}
		now := time.Now()
		var gap *float64
		if !prev.IsZero() {
			g := stats.Round(float64(now.Sub(prev).Microseconds())/1000, 2)
			gap = &g
		}
		prev = now
		body := string(msg)
		if !utf8.ValidString(body) {
			body = strings.ToValidUTF8(body, "�")
		}
		l.Messages.Add(1)
		l.Bytes.Add(int64(len(msg)))
		l.out.PutJSON(record.SrcWSUI, map[string]any{"gap_ms": gap, "bytes": len(msg), "body": body})
		msg = nil
	}
}

// readFrame reads one websocket frame.
//
// Frames over 16 MB are refused.
//
// Parameters:
//   - r (*bufio.Reader): the connection.
//
// Returns:
//   - fin (bool): the last frame of a message.
//   - op (byte): the opcode.
//   - data ([]byte): the payload, unmasked.
//   - err (error): an error reading, or a frame too large, otherwise nil.
func readFrame(r *bufio.Reader) (fin bool, op byte, data []byte, err error) {
	var h [2]byte
	if _, err = io.ReadFull(r, h[:]); err != nil {
		return
	}
	n := uint64(h[1] & 0x7F)
	switch n {
	case 126:
		var b [2]byte
		if _, err = io.ReadFull(r, b[:]); err != nil {
			return
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err = io.ReadFull(r, b[:]); err != nil {
			return
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	if n > maxMessage {
		return false, 0, nil, fmt.Errorf("frame of %d bytes", n)
	}
	var mask [4]byte
	masked := h[1]&0x80 != 0
	if masked {
		if _, err = io.ReadFull(r, mask[:]); err != nil {
			return
		}
	}
	data = make([]byte, n)
	if _, err = io.ReadFull(r, data); err != nil {
		return
	}
	if masked {
		for i := range data {
			data[i] ^= mask[i%4]
		}
	}
	return h[0]&0x80 != 0, h[0] & 0x0F, data, nil
}
