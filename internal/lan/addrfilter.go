package lan

import (
	"context"
	"net"
	"net/netip"
)

// isLANAddr reports whether addr is on the local network: private, link-local or loopback. Carrier-grade NAT
// (100.64.0.0/10) is deliberately not local, as it is shared with strangers on an ISP's network.
func isLANAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	return addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast()
}

// lanListener closes connections from outside the local network at accept time, before any request is read.
type lanListener struct {
	net.Listener
	allowAny func() bool
}

func (l *lanListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if l.allowAny() || remoteIsLAN(conn.RemoteAddr()) {
			return conn, nil
		}
		_ = conn.Close()
	}
}

func remoteIsLAN(addr net.Addr) bool {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok {
		return false
	}
	ip, ok := netip.AddrFromSlice(tcp.IP)
	return ok && isLANAddr(ip)
}

// advertisedIPs is the address other computers are told to connect to. The host name can also resolve to a VPN or
// virtual adapter, whose connections lanListener refuses or nobody nearby can reach.
func advertisedIPs(ctx context.Context) []net.IP {
	var outgoing net.IP
	// Connecting a UDP socket sends nothing; it only picks the adapter multicast leaves by.
	if conn, err := (&net.Dialer{}).DialContext(ctx, "udp4", "224.0.0.251:5353"); err == nil {
		if local, ok := conn.LocalAddr().(*net.UDPAddr); ok {
			outgoing = local.IP
		}
		_ = conn.Close()
	}
	addrs, _ := net.InterfaceAddrs()
	return pickAdvertised(outgoing, addrs)
}

// pickAdvertised prefers the outgoing adapter's address, then every other LAN IPv4 one; nil leaves mDNS to resolve the
// host name.
func pickAdvertised(outgoing net.IP, addrs []net.Addr) []net.IP {
	usable := func(ip net.IP) bool {
		addr, ok := netip.AddrFromSlice(ip.To4())
		return ok && isLANAddr(addr) && !addr.IsLoopback()
	}
	if usable(outgoing) {
		return []net.IP{outgoing}
	}
	var ips []net.IP
	for _, a := range addrs {
		if network, ok := a.(*net.IPNet); ok && usable(network.IP) {
			ips = append(ips, network.IP)
		}
	}
	return ips
}
