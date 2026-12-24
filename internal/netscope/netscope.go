// SPDX-License-Identifier: Apache-2.0

// Package netscope is the only door to the network. SimTap talks to this PC
// (the game's API on 127.0.0.1) and to the local network (discovery and the
// receiver), never to the internet on its own. Every socket SimTap opens is
// opened here, and every destination is logged so a test can check the promise
// (TRUST.md). A receiver the driver pins outside the local network is allowed,
// with a warning: the stream would cross the internet unencrypted.
package netscope

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"
)

var local = mustNets(
	"127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16",
	"100.64.0.0/10", // CGNAT: private overlay networks (Tailscale and similar) live here
	"::1/128", "fe80::/10", "fc00::/7",
)

// mustNets parses the address ranges of the local network.
//
// It panics on a bad range: they are constants of this file.
//
// Parameters:
//   - cidrs (...string): ranges such as "192.168.0.0/16".
//
// Returns:
//   - []*net.IPNet: the parsed ranges.
func mustNets(cidrs ...string) []*net.IPNet {
	out := make([]*net.IPNet, len(cidrs))
	for i, c := range cidrs {
		_, n, err := net.ParseCIDR(c)
		if err != nil {
			panic(err)
		}
		out[i] = n
	}
	return out
}

// IsLocalIP reports whether an address is this PC or the local network.
//
// Loopback, the private ranges (10/8, 172.16/12, 192.168/16), link-local, CGNAT
// (100.64/10, where private overlay networks such as Tailscale live), the IPv6
// equivalents and the limited broadcast. Documentation ranges do not count.
//
// Parameters:
//   - s (string): an IP address.
//
// Returns:
//   - bool: true when local; false for the internet or a non-address.
func IsLocalIP(s string) bool {
	ip := net.ParseIP(s)
	if ip == nil {
		return false
	}
	if ip.Equal(net.IPv4bcast) {
		return true
	}
	for _, n := range local {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// IsLoopbackHost reports whether a host is this PC.
//
// Names other than localhost are not resolved here: only an explicit loopback counts.
//
// Parameters:
//   - h (string): "localhost" or an IP.
//
// Returns:
//   - bool: true for localhost and loopback addresses.
func IsLoopbackHost(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// LoopbackURL reports whether a URL points to this PC.
//
// The game's REST and websocket are always local; any other host is refused.
//
// Parameters:
//   - raw (string): the URL.
//
// Returns:
//   - bool: true when its host is this PC.
//
// Example:
//
//	netscope.LoopbackURL("http://127.0.0.1:6397") // true
func LoopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && IsLoopbackHost(u.Hostname())
}

// Resolve gives the IPv4 address of a host.
//
// An IP is returned as it is; a name is looked up (and the lookup logged).
//
// Parameters:
//   - host (string): an IP or a name.
//
// Returns:
//   - string: the IPv4 address, or "" when it does not resolve.
//
// Side effects: may ask the system's resolver.
func Resolve(host string) string {
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	addrs, err := net.LookupIP(host)
	logEvent("lookup", host)
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		if v4 := a.To4(); v4 != nil {
			return v4.String()
		}
	}
	return ""
}

// ReceiverWarning is the warning for a receiver outside the local network.
//
// Such a receiver is the driver's choice (it may be a VPN address) and is
// allowed, but the stream would cross the internet unencrypted, so SimTap says so.
//
// Parameters:
//   - host (string): the receiver's host.
//
// Returns:
//   - string: the warning, or "" when the receiver is local or does not resolve.
func ReceiverWarning(host string) string {
	ip := Resolve(host)
	if ip == "" || IsLocalIP(ip) {
		return ""
	}
	return "the receiver at " + host + " is outside your local network: the race data would cross " +
		"the internet unencrypted. Use a private network or a local address."
}

// ---- the log of every destination (for the tests) ----

// Event is one network action.
type Event struct {
	Kind string // listen, send, dial, http, lookup
	Dest string // host or host:port; "" for listen
}

var (
	mu     sync.Mutex
	events []Event
	record bool
)

// Record starts logging every network action (tests).
//
// Every later listen, send, dial, HTTP connection and lookup is kept until Events.
//
// Side effects: clears and turns on the event log.
func Record() {
	mu.Lock()
	record, events = true, nil
	mu.Unlock()
}

// Events stops logging and returns what was seen.
//
// Logging stops, so a test reads a stable list.
//
// Returns:
//   - []Event: every listen, send, dial, HTTP connection and lookup, in order.
func Events() []Event {
	mu.Lock()
	defer mu.Unlock()
	record = false
	return append([]Event(nil), events...)
}

// logEvent adds one network action to the log while Record is on.
//
// Outside tests nothing is kept.
//
// Parameters:
//   - kind (string): listen, send, dial, http or lookup.
//   - dest (string): the host or host:port.
//
// Side effects: appends to the event log.
func logEvent(kind, dest string) {
	mu.Lock()
	if record {
		events = append(events, Event{kind, dest})
	}
	mu.Unlock()
}

// ---- the doors ----

// ListenUDP opens a UDP socket.
//
// It never sets address reuse, so it never shares a port another program uses.
//
// Parameters:
//   - addr (string): "ip:port", "0.0.0.0:0" for any port.
//
// Returns:
//   - *net.UDPConn: the socket.
//   - error: an error if the address is bad or the port is taken, otherwise nil.
//
// Side effects: opens a socket.
func ListenUDP(addr string) (*net.UDPConn, error) {
	a, err := net.ResolveUDPAddr("udp4", addr)
	if err != nil {
		return nil, err
	}
	logEvent("listen", addr)
	return net.ListenUDP("udp4", a)
}

// ListenBroadcast opens a UDP socket on any port that may send broadcasts.
//
// Discovery needs SO_BROADCAST to reach 255.255.255.255 and the networks' broadcast addresses.
//
// Returns:
//   - *net.UDPConn: the socket.
//   - error: an error if it cannot be opened or configured, otherwise nil.
//
// Side effects: opens a socket.
func ListenBroadcast() (*net.UDPConn, error) {
	c, err := ListenUDP("0.0.0.0:0")
	if err != nil {
		return nil, err
	}
	if err := setBroadcast(c); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// WriteTo sends one datagram and logs its destination.
//
// Every datagram SimTap sends goes through here.
//
// Parameters:
//   - c (*net.UDPConn): the socket.
//   - b ([]byte): the datagram.
//   - to (*net.UDPAddr): the destination.
//
// Returns:
//   - int: the bytes sent.
//   - error: an error from the network, otherwise nil.
//
// Side effects: sends on the network.
func WriteTo(c *net.UDPConn, b []byte, to *net.UDPAddr) (int, error) {
	logEvent("send", to.String())
	return c.WriteToUDP(b, to)
}

// UDPAddr resolves a destination for sending.
//
// Names are resolved through Resolve, so the lookup is logged.
//
// Parameters:
//   - host (string): an IP or a name.
//   - port (int): the port.
//
// Returns:
//   - *net.UDPAddr: the address.
//   - error: an error if the host does not resolve, otherwise nil.
func UDPAddr(host string, port int) (*net.UDPAddr, error) {
	ip := Resolve(host)
	if ip == "" {
		return nil, &net.DNSError{Err: "does not resolve", Name: host}
	}
	return &net.UDPAddr{IP: net.ParseIP(ip), Port: port}, nil
}

// DialLoopback opens a TCP connection to this PC only (the game's websocket).
//
// Any other host is refused before dialling.
//
// Parameters:
//   - hostport (string): "127.0.0.1:6398".
//   - timeout (time.Duration): how long to wait.
//
// Returns:
//   - net.Conn: the connection.
//   - error: an error if the host is not this PC or nothing answers, otherwise nil.
//
// Side effects: connects (and logs it).
func DialLoopback(hostport string, timeout time.Duration) (net.Conn, error) {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		return nil, err
	}
	if !IsLoopbackHost(host) {
		return nil, &net.AddrError{Err: "not this PC", Addr: hostport}
	}
	logEvent("dial", hostport)
	return net.DialTimeout("tcp", hostport, timeout)
}

// LoopbackHTTP is the HTTP client for the game's REST.
//
// It connects to this PC only, sends GET only, uses no proxy, follows no
// redirect and asks for no compression.
//
// Parameters:
//   - timeout (time.Duration): the timeout of a whole request.
//
// Returns:
//   - *http.Client: the client.
//
// Example:
//
//	c := netscope.LoopbackHTTP(500 * time.Millisecond)
//	resp, err := c.Get("http://127.0.0.1:6397/rest/watch/standings")
func LoopbackHTTP(timeout time.Duration) *http.Client {
	tr := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			if !IsLoopbackHost(host) {
				return nil, &net.AddrError{Err: "not this PC", Addr: addr}
			}
			logEvent("http", addr)
			d := net.Dialer{Timeout: timeout}
			return d.DialContext(ctx, network, addr)
		},
		MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second, DisableCompression: true,
	}
	return &http.Client{Transport: getOnly{tr}, Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

type getOnly struct{ rt http.RoundTripper }

// RoundTrip sends a request only if it is a GET.
//
// It wraps the transport of LoopbackHTTP, so a request other than GET never reaches the network.
//
// Parameters:
//   - r (*http.Request): the request.
//
// Returns:
//   - *http.Response: the response.
//   - error: an error for any method but GET, or a network error, otherwise nil.
func (g getOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodGet {
		return nil, &url.Error{Op: r.Method, URL: r.URL.String(), Err: errNotGet}
	}
	return g.rt.RoundTrip(r)
}

var errNotGet = &net.AddrError{Err: "SimTap only sends GET"}

// Interfaces lists this PC's network interfaces.
//
// Discovery uses them to find the broadcast address of each local network.
//
// Returns:
//   - []net.Interface: the interfaces.
//   - error: an error from the system, otherwise nil.
func Interfaces() ([]net.Interface, error) { return net.Interfaces() }
