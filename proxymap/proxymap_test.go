// Copyright (c) Tailscale Inc & contributors
// SPDX-License-Identifier: BSD-3-Clause

package proxymap

import (
	"net"
	"net/netip"
	"sync"
	"testing"

	"tailscale.com/types/nettype"
)

func TestBindLoopbackControlContextUniquePorts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		network string
		listen  string
	}{
		{"ipv4", "tcp4", "127.0.0.1:0"},
		{"ipv6", "tcp6", "[::1]:0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const numListeners = 10
			const connsPerListener = 50

			lns := make([]net.Listener, 0, numListeners)
			var wg sync.WaitGroup
			t.Cleanup(func() {
				for _, ln := range lns {
					ln.Close()
				}
				wg.Wait()
			})

			for range numListeners {
				ln, err := net.Listen(tc.network, tc.listen)
				if err != nil {
					if len(lns) == 0 {
						t.Skipf("listen %s %s: %v", tc.network, tc.listen, err)
					}
					t.Fatal(err)
				}
				lns = append(lns, ln)
				wg.Go(func() {
					var accepted []net.Conn
					defer func() {
						for _, c := range accepted {
							c.Close()
						}
					}()
					for {
						c, err := ln.Accept()
						if err != nil {
							return
						}
						accepted = append(accepted, c)
					}
				})
			}

			var pm Mapper
			d := net.Dialer{
				ControlContext: BindLoopbackControlContext,
			}

			type activeConn struct {
				conn  net.Conn
				local netip.AddrPort
			}
			conns := make([]activeConn, 0, numListeners*connsPerListener)
			defer func() {
				for _, ac := range conns {
					pm.UnregisterIPPortIdentity("tcp", ac.local)
					ac.conn.Close()
				}
			}()

			tsIP := netip.MustParseAddr("100.64.0.1")
			for _, ln := range lns {
				addr := ln.Addr().String()
				for range connsPerListener {
					c, err := d.DialContext(t.Context(), tc.network, addr)
					if err != nil {
						t.Fatalf("dial %s: %v", addr, err)
					}
					ta := c.LocalAddr().(*net.TCPAddr)
					local := netip.AddrPortFrom(ta.AddrPort().Addr().Unmap(), ta.AddrPort().Port())
					if err := pm.RegisterIPPortIdentity("tcp", local, tsIP); err != nil {
						c.Close()
						t.Fatalf("RegisterIPPortIdentity(%v) failed: %v", local, err)
					}
					conns = append(conns, activeConn{conn: c, local: local})
				}
			}

			for _, ac := range conns {
				got, ok := pm.WhoIsIPPort("tcp", ac.local)
				if !ok || got != tsIP {
					t.Fatalf("WhoIsIPPort(%v) = (%v, %v), want (%v, true)", ac.local, got, ok, tsIP)
				}
			}
		})
	}
}

type hookCloseConn struct {
	net.Conn
	localAddr    net.Addr
	onClose      func()
	closeWritten bool
}

func (c *hookCloseConn) LocalAddr() net.Addr { return c.localAddr }

func (c *hookCloseConn) Close() error {
	if c.onClose != nil {
		c.onClose()
	}
	return c.Conn.Close()
}

func (c *hookCloseConn) CloseWrite() error {
	c.closeWritten = true
	return nil
}

func TestRegisterConnUnregistersBeforeClose(t *testing.T) {
	var pm Mapper
	local := netip.MustParseAddrPort("127.0.0.1:42424")
	tsIP := netip.MustParseAddr("100.64.0.1")

	c1, c2 := net.Pipe()
	defer c2.Close()

	closeCalls := 0
	var mappedDuringClose bool
	hc := &hookCloseConn{
		Conn:      c1,
		localAddr: net.TCPAddrFromAddrPort(local),
		onClose: func() {
			closeCalls++
			pm.mu.Lock()
			_, mappedDuringClose = pm.m[mappingKey{"tcp", local}]
			pm.mu.Unlock()
		},
	}

	wrapped, err := pm.RegisterConn("tcp", hc, tsIP)
	if err != nil {
		t.Fatalf("RegisterConn: %v", err)
	}
	if got, ok := pm.WhoIsIPPort("tcp", local); !ok || got != tsIP {
		t.Fatalf("WhoIsIPPort(%v) = (%v, %v), want (%v, true)", local, got, ok, tsIP)
	}

	wc, ok := wrapped.(nettype.TCPWriteCloser)
	if !ok {
		t.Fatalf("wrapped conn %T does not implement nettype.TCPWriteCloser", wrapped)
	}
	if err := wc.CloseWrite(); err != nil {
		t.Fatalf("CloseWrite: %v", err)
	}
	if !hc.closeWritten {
		t.Fatal("CloseWrite was not forwarded to underlying conn")
	}

	if err := wrapped.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if mappedDuringClose {
		t.Fatal("mapping was still present when underlying Conn.Close ran")
	}
	if closeCalls != 1 {
		t.Fatalf("underlying Close called %d times, want 1", closeCalls)
	}

	// Re-registering the same port and calling Close a second time on the old
	// wrapper must not disturb the new registration.
	tsIP2 := netip.MustParseAddr("100.64.0.2")
	if err := pm.RegisterIPPortIdentity("tcp", local, tsIP2); err != nil {
		t.Fatalf("second RegisterIPPortIdentity: %v", err)
	}
	_ = wrapped.Close()
	if got, ok := pm.WhoIsIPPort("tcp", local); !ok || got != tsIP2 {
		t.Fatalf("after duplicate Close, WhoIsIPPort(%v) = (%v, %v), want (%v, true)", local, got, ok, tsIP2)
	}
}
