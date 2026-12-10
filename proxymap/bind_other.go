// Copyright (c) Tailscale Inc & contributors
// SPDX-License-Identifier: BSD-3-Clause

//go:build !unix

package proxymap

import (
	"context"
	"syscall"
)

// BindLoopbackControlContext is a net.Dialer ControlContext hook that binds
// outbound loopback TCP sockets to an ephemeral local port before connecting.
//
// On Windows, Go's net package already binds unconnected TCP sockets before
// calling ConnectEx, so this hook is a no-op on non-Unix platforms.
func BindLoopbackControlContext(_ context.Context, network, address string, c syscall.RawConn) error {
	return nil
}
