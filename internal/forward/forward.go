// SPDX-License-Identifier: Apache-2.0

// Package forward passes a game's UDP on to the driver's other apps
// (--forward-udp PORT=HOST:PORT[,HOST:PORT]): SimTap listens on the game's port
// and sends every packet, unchanged, to each target. It never takes a port
// another program already uses (no address reuse).
package forward

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fclesio/simtap/internal/netscope"
)

// Target is one host and port.
type Target struct {
	Host string
	Port int
}

// Parse reads a --forward-udp option.
//
// Hosts may be names or addresses; each target needs a port.
//
// Parameters:
//   - spec (string): "PORT=HOST:PORT[,HOST:PORT]", for example "5606=192.168.0.20:5606,127.0.0.1:5616".
//
// Returns:
//   - int: the port to listen on.
//   - []Target: where each packet goes.
//   - error: an error if the option is malformed, otherwise nil.
//
// Example:
//
//	port, targets, err := forward.Parse("5606=127.0.0.1:5616")
func Parse(spec string) (int, []Target, error) {
	port, rest, ok := strings.Cut(spec, "=")
	p, err := strconv.Atoi(port)
	if !ok || rest == "" || err != nil {
		return 0, nil, fmt.Errorf("--forward-udp %q: use PORT=HOST:PORT[,HOST:PORT]", spec)
	}
	var out []Target
	for _, t := range strings.Split(rest, ",") {
		h, tp, err := net.SplitHostPort(strings.TrimSpace(t))
		n, err2 := strconv.Atoi(tp)
		if err != nil || err2 != nil || h == "" {
			return 0, nil, fmt.Errorf("--forward-udp target %q: use HOST:PORT", t)
		}
		out = append(out, Target{h, n})
	}
	return p, out, nil
}

// Forwarder listens on a port and passes every packet on.
type Forwarder struct {
	Port    int
	Targets []Target
	Packets atomic.Int64
	Errors  atomic.Int64
	in, out *net.UDPConn
	addrs   []*net.UDPAddr
	stop    chan struct{}
	done    chan struct{}
}

// Start turns forwarding on.
//
// It listens on the game's port without address reuse, so it never shares a
// port another program already uses; then it resolves the targets.
//
// Returns:
//   - error: an error if the port is taken or a target does not resolve (nothing started), otherwise nil.
//
// Side effects: opens two UDP sockets and starts a goroutine.
func (f *Forwarder) Start() error {
	in, err := netscope.ListenUDP(fmt.Sprintf("0.0.0.0:%d", f.Port))
	if err != nil {
		return err
	}
	out, err := netscope.ListenUDP("0.0.0.0:0")
	if err != nil {
		in.Close()
		return err
	}
	for _, t := range f.Targets {
		a, err := netscope.UDPAddr(t.Host, t.Port)
		if err != nil {
			in.Close()
			out.Close()
			return err
		}
		f.addrs = append(f.addrs, a)
	}
	f.in, f.out, f.stop, f.done = in, out, make(chan struct{}), make(chan struct{})
	go f.run()
	return nil
}

// run passes every packet on, unchanged, to each target.
//
// It counts packets and send errors until Stop.
//
// Side effects: receives and sends UDP datagrams.
func (f *Forwarder) run() {
	defer close(f.done)
	buf := make([]byte, 65535)
	for {
		select {
		case <-f.stop:
			return
		default:
		}
		f.in.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		n, _, err := f.in.ReadFromUDP(buf)
		if err != nil {
			continue
		}
		f.Packets.Add(1)
		for _, a := range f.addrs {
			if _, err := netscope.WriteTo(f.out, buf[:n], a); err != nil {
				f.Errors.Add(1)
			}
		}
	}
}

// Stop ends forwarding and closes the sockets.
//
// Calling it on a forwarder that never started does nothing.
//
// Side effects: closes the sockets.
func (f *Forwarder) Stop() {
	if f.stop == nil {
		return
	}
	close(f.stop)
	<-f.done
	f.in.Close()
	f.out.Close()
}
