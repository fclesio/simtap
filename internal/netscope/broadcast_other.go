// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package netscope

import (
	"net"
	"syscall"
)

// setBroadcast lets a socket send broadcasts (SO_BROADCAST).
//
// Without this option the system refuses to send to a broadcast address.
//
// Parameters:
//   - c (*net.UDPConn): the socket.
//
// Returns:
//   - error: an error from the system, otherwise nil.
func setBroadcast(c *net.UDPConn) error {
	raw, err := c.SyscallConn()
	if err != nil {
		return err
	}
	var serr error
	err = raw.Control(func(fd uintptr) {
		serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_BROADCAST, 1)
	})
	if err != nil {
		return err
	}
	return serr
}
