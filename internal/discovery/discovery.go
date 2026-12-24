// SPDX-License-Identifier: Apache-2.0

// Package discovery finds a receiver on the local network by itself.
//
// Without --receiver, SimTap broadcasts {"simtap":"hello","version","run_id"}
// to UDP 5609 every 2 s. A receiver answers the sender (unicast) with
// {"receiver","name","port","status"}. The first to answer becomes the UDP
// destination. Once found the hello goes every 5 s; with no answer for 10 s the
// receiver is said to be gone and the search starts again, but records keep
// going to its last address: on Wi-Fi a broadcast has no acknowledgement and is
// often lost, and sending to a receiver that closed costs nothing, while
// stopping loses the race. Once found, the hello goes straight to the receiver
// (unicast, acknowledged on Wi-Fi), not to the broadcast. The answer arrives on
// the socket that sent the hello, so the Windows firewall lets it in without asking.
package discovery

import (
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/fclesio/simtap/internal/netscope"
	"github.com/fclesio/simtap/internal/output"
)

// Port is where receivers listen for the hello.
const Port = 5609

const (
	searchEvery = 2 * time.Second
	keepEvery   = 5 * time.Second
	// LostAfter without an answer, the receiver is gone.
	LostAfter = 10 * time.Second
)

// Found is a receiver that answered.
type Found struct {
	IP, Name, Status, Version string
	Port                      int
}

// Target is where the hello goes; nil means the broadcasts of the local networks.
type Target *net.UDPAddr

// Discovery searches for a receiver and keeps sink pointed at it.
type Discovery struct {
	sink     *output.UDPSink
	onChange func(*Found)
	target   *net.UDPAddr
	hello    []byte
	conn     *net.UDPConn
	log      func(string)
	every    [2]time.Duration
	lost     time.Duration

	mu        sync.Mutex
	found     *Found
	from      *net.UDPAddr // where the receiver's last answer came from: the unicast hello goes there
	lastReply time.Time
	stop      chan struct{}
	done      chan struct{}
}

// New prepares a search for a receiver.
//
// It opens a UDP socket that may broadcast and builds the hello. Nothing is sent
// until Start.
//
// Parameters:
//   - sink (*output.UDPSink): the UDP sink to point at the receiver found.
//   - runID (uint32): this run's id, sent in the hello.
//   - version (string): SimTap's version, sent in the hello.
//   - target (*net.UDPAddr): one address to send the hello to, or nil to broadcast.
//   - onChange (func(*Found)): called when a receiver appears, changes status or goes away (nil).
//   - log (func(string)): the component's log.
//
// Returns:
//   - *Discovery: the search, not started.
//   - error: an error if the socket cannot be opened, otherwise nil.
//
// Example:
//
//	d, err := discovery.New(udp, runID, "0.1.0", nil, onFound, log)
//	if err == nil {
//		d.Start()
//		defer d.Close()
//	}
func New(sink *output.UDPSink, runID uint32, version string, target *net.UDPAddr, onChange func(*Found), log func(string)) (*Discovery, error) {
	c, err := netscope.ListenBroadcast()
	if err != nil {
		return nil, err
	}
	hello, _ := json.Marshal(map[string]any{"simtap": "hello", "version": version, "run_id": runID})
	return &Discovery{sink: sink, onChange: onChange, target: target, hello: hello, conn: c, log: log,
		every: [2]time.Duration{searchEvery, keepEvery}, lost: LostAfter,
		stop: make(chan struct{}), done: make(chan struct{})}, nil
}

// Start runs the search in the background.
//
// The hello goes every 2 s until a receiver answers, then every 5 s.
//
// Returns:
//   - *Discovery: the same search, for chaining.
//
// Side effects: starts a goroutine that sends hellos on the local network.
func (d *Discovery) Start() *Discovery { go d.run(); return d }

// Found is the receiver in use.
//
// It is safe to call from any goroutine.
//
// Returns:
//   - *Found: the receiver, or nil while none answers.
func (d *Discovery) Found() *Found {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.found
}

// Close ends the search.
//
// It waits for the background goroutine and closes the socket.
//
// Side effects: stops sending hellos.
func (d *Discovery) Close() {
	close(d.stop)
	<-d.done
	d.conn.Close()
}

// send sends one hello to every target.
//
// See targets for where it goes. A failed send (no network) is tried again next time.
//
// Side effects: sends UDP datagrams.
func (d *Discovery) send() {
	for _, t := range d.targets() {
		netscope.WriteTo(d.conn, d.hello, t) // no network: try again next time
	}
}

// targets lists where the next hello goes.
//
// With a receiver found, only to it (unicast: on Wi-Fi it is acknowledged and
// resent, unlike a broadcast). While searching, to the pinned target or the
// broadcast of every local network, plus the last receiver's own address, if
// there was one.
//
// Returns:
//   - []*net.UDPAddr: the destinations.
func (d *Discovery) targets() []*net.UDPAddr {
	d.mu.Lock()
	found, from := d.found, d.from
	d.mu.Unlock()
	if found != nil && from != nil {
		return []*net.UDPAddr{from}
	}
	var out []*net.UDPAddr
	if d.target != nil {
		out = append(out, d.target)
	} else {
		for _, b := range Broadcasts() {
			out = append(out, &net.UDPAddr{IP: net.ParseIP(b), Port: Port})
		}
	}
	if from != nil {
		out = append(out, from)
	}
	return out
}

// run is the search loop.
//
// It sends the hello on schedule, reads answers, and after LostAfter without an
// answer says the receiver is gone and searches again, while records keep going
// to its last address.
//
// Side effects: sends and receives on the network, changes the sink's address,
// calls onChange.
func (d *Discovery) run() {
	defer close(d.done)
	buf := make([]byte, 2048)
	var nextHello time.Time
	for {
		select {
		case <-d.stop:
			return
		default:
		}
		now := time.Now()
		if !now.Before(nextHello) {
			d.send()
			if d.Found() != nil {
				nextHello = now.Add(d.every[1])
			} else {
				nextHello = now.Add(d.every[0])
			}
		}
		d.conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		n, from, err := d.conn.ReadFromUDP(buf)
		if err == nil {
			d.reply(buf[:n], from)
		} else if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
			time.Sleep(50 * time.Millisecond) // Windows: ICMP of a closed port shows up here
		}
		d.mu.Lock()
		gone := d.found != nil && time.Since(d.lastReply) > d.lost
		if gone {
			d.log(fmt.Sprintf("the receiver on %s (%s) has not answered for %.0f s: searching again, "+
				"still sending to it", d.found.Name, d.found.IP, d.lost.Seconds()))
			d.found = nil
		}
		d.mu.Unlock()
		if gone {
			// the sink keeps the last address: a lost hello must never stop the data
			d.onChange(nil)
			nextHello = time.Time{}
		}
	}
}

// reply handles one answer to the hello.
//
// An answer is JSON with "receiver" (its version), "name", "port" and "status".
// The first receiver to answer is kept; answers from others are ignored. A new
// receiver points the UDP sink at it.
//
// Parameters:
//   - data ([]byte): the datagram.
//   - addr (*net.UDPAddr): who sent it (its address is where the unicast hello goes).
//
// Side effects: may change the sink's address and call onChange.
func (d *Discovery) reply(data []byte, addr *net.UDPAddr) {
	ip := addr.IP.String()
	var r map[string]any
	if json.Unmarshal(data, &r) != nil {
		return
	}
	version := str(r["receiver"])
	if version == "" {
		return
	}
	port := num(r["port"])
	if port == 0 {
		port = output.Port
	}
	name := str(r["name"])
	if name == "" {
		name = ip
	}
	f := &Found{IP: ip, Port: port, Name: name, Status: str(r["status"]), Version: version}
	d.mu.Lock()
	if d.found != nil && d.found.IP != ip {
		d.mu.Unlock()
		return // the first to answer stays
	}
	d.lastReply = time.Now()
	same := d.found != nil && *d.found == *f
	first := d.found == nil
	d.found = f
	d.from = &net.UDPAddr{IP: addr.IP, Port: addr.Port}
	d.mu.Unlock()
	if same {
		return
	}
	if first {
		d.log(fmt.Sprintf("receiver %s on %s (%s:%d)", f.Version, f.Name, f.IP, f.Port))
		dst := &net.UDPAddr{IP: net.ParseIP(f.IP), Port: f.Port}
		if cur := d.sink.Addr(); cur == nil || !cur.IP.Equal(dst.IP) || cur.Port != dst.Port {
			d.sink.SetAddr(dst)
		}
	}
	d.onChange(f)
}

// str reads a JSON string value.
//
// Values of another type read as empty.
//
// Parameters:
//   - v (any): a decoded JSON value.
//
// Returns:
//   - string: the string, or "" when v is not a string.
func str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// num reads a JSON number, or a number written as text.
//
// Anything else reads as 0.
//
// Parameters:
//   - v (any): a decoded JSON value.
//
// Returns:
//   - int: the number, or 0.
func num(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(x)
		return n
	}
	return 0
}

// virtual adapters (Hyper-V, WSL, VMs, Docker, VPNs): their broadcast never reaches the receiver.
var virtual = regexp.MustCompile(`(?i)vethernet|hyper-v|\bwsl\b|virtualbox|vmware|docker|\bvpn\b|tap-windows|wintun|wireguard|tailscale|zerotier|hamachi|npcap loopback|bluetooth`)

// Broadcasts lists where the hello is broadcast.
//
// 255.255.255.255 plus the broadcast address of each private network of this
// PC's physical adapters: with several adapters the limited broadcast goes out of
// one only, which may not be the receiver's. Virtual adapters (Hyper-V, WSL,
// VMs, Docker, VPNs) are skipped.
//
// Returns:
//   - []string: the broadcast addresses, without duplicates.
func Broadcasts() []string {
	out := []string{"255.255.255.255"}
	ifs, err := netscope.Interfaces()
	if err != nil {
		return out
	}
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || virtual.MatchString(i.Name) {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip := n.IP.To4()
			if ip == nil || !ip.IsPrivate() {
				continue
			}
			mask := n.Mask
			if len(mask) == 16 {
				mask = mask[12:]
			}
			bc := make(net.IP, 4)
			for k := range bc {
				bc[k] = ip[k] | ^mask[k]
			}
			s := bc.String()
			dup := false
			for _, o := range out {
				dup = dup || o == s
			}
			if !dup {
				out = append(out, s)
			}
		}
	}
	return out
}

// LocalIPs lists this PC's IPv4 addresses.
//
// The send diagnosis uses them to tell "not on a network" apart from "receiver silent".
//
// Returns:
//   - []string: the addresses, loopback included.
func LocalIPs() []string {
	var out []string
	ifs, _ := netscope.Interfaces()
	for _, i := range ifs {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
				out = append(out, n.IP.String())
			}
		}
	}
	return out
}

// Probe sends one hello and waits for the first answer.
//
// doctor uses it to say whether a receiver is reachable, and collect to check
// that a pinned receiver answers.
//
// Parameters:
//   - timeout (time.Duration): how long to wait.
//   - target (*net.UDPAddr): one address to ask, or nil to broadcast.
//
// Returns:
//   - *Found: the receiver that answered, or nil.
//
// Side effects: sends hellos on the network for up to timeout.
//
// Example:
//
//	if f := discovery.Probe(3*time.Second, nil); f != nil {
//		fmt.Println("receiver on", f.Name)
//	}
func Probe(timeout time.Duration, target *net.UDPAddr) *Found {
	sink, err := output.NewUDPSink(nil)
	if err != nil {
		return nil
	}
	defer sink.Close()
	got := make(chan *Found, 1)
	d, err := New(sink, 0, "doctor", target, func(f *Found) {
		if f != nil {
			select {
			case got <- f:
			default:
			}
		}
	}, func(string) {})
	if err != nil {
		return nil
	}
	d.every[0] = time.Second
	d.Start()
	defer d.Close()
	select {
	case f := <-got:
		return f
	case <-time.After(timeout):
		return nil
	}
}
