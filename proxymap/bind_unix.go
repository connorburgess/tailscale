// Copyright (c) Tailscale Inc & contributors
// SPDX-License-Identifier: BSD-3-Clause

//go:build unix

package proxymap

import (
	"context"
	"fmt"
	"net/netip"
	"syscall"

	"golang.org/x/sys/unix"
)

// BindLoopbackControlContext is a net.Dialer ControlContext hook that binds
// outbound loopback TCP sockets to an ephemeral local port before connecting.
//
// Binding without SO_REUSEADDR reserves the local (IP, port) exclusively in the
// kernel, preventing the OS from reusing the same ephemeral source port across
// concurrent connections to different loopback destination ports. That
// uniqueness is required by [Mapper], which keys TCP registrations by local
// IP:port alone.
//
// Non-TCP and non-loopback targets are left untouched.
func BindLoopbackControlContext(_ context.Context, network, address string, c syscall.RawConn) error {
	if network != "tcp4" && network != "tcp6" {
		return nil
	}
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return nil
	}
	ip := ap.Addr()
	if !ip.Unmap().IsLoopback() {
		return nil
	}

	var sa unix.Sockaddr
	switch network {
	case "tcp4":
		if !ip.Is4() && !ip.Is4In6() {
			return nil
		}
		sa = &unix.SockaddrInet4{Addr: ip.Unmap().As4()}
	case "tcp6":
		sa = &unix.SockaddrInet6{Addr: ip.As16()}
	}

	var bindErr error
	if err := c.Control(func(fd uintptr) {
		bindErr = unix.Bind(int(fd), sa)
	}); err != nil {
		return err
	}
	if bindErr != nil {
		return fmt.Errorf("proxymap: bind loopback %s: %w", ip, bindErr)
	}
	return nil
}
