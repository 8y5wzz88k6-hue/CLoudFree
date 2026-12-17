//go:build !windows

package engine

import "net"

func NeatPath() string               { return "" }
func neatPeer(net.Conn, string) bool { return false }
