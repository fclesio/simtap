// SPDX-License-Identifier: Apache-2.0

package output

import (
	"bufio"
	"bytes"
	"net"
	"os"
	"sync/atomic"
	"time"

	"github.com/fclesio/simtap/internal/files"
	"github.com/fclesio/simtap/internal/netscope"
	"github.com/fclesio/simtap/internal/record"
)

// Port is where a receiver listens for records (UDP).
const Port = 5607

// FileSink writes whole records in sequence, flushed every second.
type FileSink struct {
	f       *os.File
	w       *bufio.Writer
	last    time.Time
	Written atomic.Int64
}

// NewFileSink creates the recording file.
//
// The file goes through the disk gate, so it can only be created inside SimTap's folders.
//
// Parameters:
//   - path (string): the file, inside SimTap's folders.
//
// Returns:
//   - *FileSink: the sink, with a 1 MB buffer.
//   - error: an error if the file cannot be created, otherwise nil.
//
// Side effects: creates the file.
func NewFileSink(path string) (*FileSink, error) {
	f, err := files.Create(path)
	if err != nil {
		return nil, err
	}
	return &FileSink{f: f, w: bufio.NewWriterSize(f, 1<<20), last: time.Now()}, nil
}

// Write appends one whole record.
//
// The buffer is flushed at least every second, so a crash loses at most a second.
//
// Parameters:
//   - r (*record.Record): the record.
//
// Returns:
//   - error: an error from the disk, otherwise nil.
//
// Side effects: writes to the file.
func (s *FileSink) Write(r *record.Record) error {
	b := record.Encode(r)
	_, err := s.w.Write(b)
	s.Written.Add(int64(len(b)))
	if time.Since(s.last) >= time.Second {
		s.w.Flush()
		s.last = time.Now()
	}
	return err
}

// Close flushes and closes the file.
//
// Everything still in the buffer reaches the disk before the file closes.
//
// Returns:
//   - error: an error from the disk, otherwise nil.
func (s *FileSink) Close() error {
	s.w.Flush()
	return s.f.Close()
}

// UDPSink sends records as datagrams of at most 1200 bytes to the receiver and
// answers the ping of `simtap listen`. With no address, nothing is sent (the
// local recording goes on).
type UDPSink struct {
	conn      *net.UDPConn
	addr      atomic.Pointer[net.UDPAddr]
	Datagrams atomic.Int64
	Bytes     atomic.Int64
	Errors    atomic.Int64
	Pongs     atomic.Int64
	stop      chan struct{}
	done      chan struct{}
}

// NewUDPSink opens the socket that sends records and answers pings.
//
// The socket uses any free port; the same socket sends records and answers pings.
//
// Parameters:
//   - addr (*net.UDPAddr): the receiver, or nil until discovery finds one.
//
// Returns:
//   - *UDPSink: the sink.
//   - error: an error if the socket cannot be opened, otherwise nil.
//
// Side effects: opens a socket and starts the goroutine that answers pings.
func NewUDPSink(addr *net.UDPAddr) (*UDPSink, error) {
	c, err := netscope.ListenUDP("0.0.0.0:0")
	if err != nil {
		return nil, err
	}
	c.SetReadBuffer(64 << 10)
	s := &UDPSink{conn: c, stop: make(chan struct{}), done: make(chan struct{})}
	s.addr.Store(addr)
	go s.answerPings()
	return s, nil
}

// SetAddr changes where records go.
//
// Safe from any goroutine; nil stops sending (recording goes on).
//
// Parameters:
//   - a (*net.UDPAddr): the receiver, or nil.
func (s *UDPSink) SetAddr(a *net.UDPAddr) { s.addr.Store(a) }

// Addr is where records go now.
//
// Safe to call from any goroutine.
//
// Returns:
//   - *net.UDPAddr: the receiver, or nil.
func (s *UDPSink) Addr() *net.UDPAddr { return s.addr.Load() }

// Write sends one record as datagrams of at most 1200 bytes.
//
// With no receiver nothing is sent. Send errors are counted, never returned, so
// a network problem never stops the recording.
//
// Parameters:
//   - r (*record.Record): the record.
//
// Returns:
//   - error: always nil.
//
// Side effects: sends on the network.
func (s *UDPSink) Write(r *record.Record) error {
	a := s.addr.Load()
	if a == nil {
		return nil
	}
	frags, err := record.Fragments(r)
	if err != nil {
		s.Errors.Add(1)
		return nil
	}
	for _, d := range frags {
		if _, err := netscope.WriteTo(s.conn, d, a); err != nil {
			s.Errors.Add(1)
			continue
		}
		s.Datagrams.Add(1)
		s.Bytes.Add(int64(len(d)))
	}
	return nil
}

// answerPings answers the ping of a receiver that measures the round trip.
//
// STPP becomes STPQ (LDEP becomes LDEQ) with the same 8-byte nonce. On Windows a
// "port unreachable" of an earlier send shows up as a read error and is ignored.
//
// Side effects: reads from and sends on the socket until Close.
func (s *UDPSink) answerPings() {
	defer close(s.done)
	buf := make([]byte, 64)
	for {
		select {
		case <-s.stop:
			return
		default:
		}
		s.conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		n, from, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			// on Windows an ICMP "port unreachable" of an earlier send shows up here
			if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
				time.Sleep(50 * time.Millisecond)
			}
			continue
		}
		if n != record.PingSize {
			continue
		}
		var pong []byte
		switch {
		case bytes.Equal(buf[:4], record.Ping):
			pong = append(append([]byte{}, record.Pong...), buf[4:n]...)
		case bytes.Equal(buf[:4], record.LegacyPing):
			pong = append(append([]byte{}, record.LegacyPong...), buf[4:n]...)
		default:
			continue
		}
		if _, err := netscope.WriteTo(s.conn, pong, from); err == nil {
			s.Pongs.Add(1)
		} else {
			s.Errors.Add(1)
		}
	}
}

// Close stops answering pings and closes the socket.
//
// It waits for the goroutine that answers pings before closing.
//
// Returns:
//   - error: an error from the network, otherwise nil.
func (s *UDPSink) Close() error {
	close(s.stop)
	<-s.done
	return s.conn.Close()
}
