package lan

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/mdns"
	"github.com/miekg/dns"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

const (
	mdnsPort = 5353
	// adapterRefresh is how soon a cable, Wi-Fi network or VPN that came or went is noticed.
	adapterRefresh = 10 * time.Second
	// maxFound bounds what one discovery round takes from an adapter.
	maxFound = 64
)

// adapter is a connected network adapter with at least one address the listener accepts peers on.
type adapter struct {
	iface net.Interface
	ips   []net.IP
}

// key changes when the adapter reconnects with other addresses, which needs a fresh multicast membership.
func (a adapter) key() string { return fmt.Sprint(a.iface.Index, a.iface.Name, a.ips) }

func lanAdapters() []adapter {
	ifaces, err := net.Interfaces()
	if err != nil {
		slog.Debug("list network adapters", "err", err)
		return nil
	}
	var out []adapter
	for _, iface := range ifaces {
		const need = net.FlagUp | net.FlagRunning | net.FlagMulticast
		if iface.Flags&need != need || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		a := adapter{iface: iface}
		for _, addr := range addrs {
			if network, ok := addr.(*net.IPNet); ok {
				if ip, ok := netip.AddrFromSlice(network.IP); ok && isLANAddr(ip) {
					a.ips = append(a.ips, network.IP)
				}
			}
		}
		if len(a.ips) > 0 {
			out = append(out, a)
		}
	}
	return out
}

// advertise answers mDNS queries on every adapter until ctx ends, following adapters as they come and go.
func (s *Service) advertise(ctx context.Context, port int) {
	running := map[string]*mdns.Server{}
	defer func() {
		for _, server := range running {
			_ = server.Shutdown()
		}
	}()
	for {
		current := map[string]bool{}
		for _, a := range lanAdapters() {
			key := a.key()
			current[key] = true
			if running[key] != nil {
				continue
			}
			server, err := s.advertiseOn(ctx, a, port)
			if err != nil {
				slog.Debug("advertise LAN sharing", "adapter", a.iface.Name, "err", err)
				continue
			}
			running[key] = server
		}
		for key, server := range running {
			if !current[key] {
				_ = server.Shutdown()
				delete(running, key)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(adapterRefresh):
		}
	}
}

func (s *Service) advertiseOn(ctx context.Context, a adapter, port int) (*mdns.Server, error) {
	// Only releases before per-adapter discovery read these addresses; later ones use the one the answer came from.
	ips := advertisedIPs(ctx)
	if len(ips) == 0 {
		ips = a.ips
	}
	zone, err := mdns.NewMDNSService(s.deviceName(), serviceType, "local.", "", port, ips,
		[]string{"version=" + s.deps.Version, "instance=" + s.instanceID})
	if err != nil {
		return nil, err
	}
	return mdns.NewServer(&mdns.Config{Zone: zone, Iface: &a.iface})
}

// foundPeer is one Mortar that answered, at the address its answer came from: the one address known to be reachable
// from here, whatever other adapters and VPNs that computer has.
type foundPeer struct {
	name, instance string
	addr           netip.AddrPort
}

// query runs one mDNS discovery round on every adapter, adding the peers that answer.
func (s *Service) query(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	var wg sync.WaitGroup
	for _, a := range lanAdapters() {
		for _, v6 := range []bool{false, true} {
			if !slices.ContainsFunc(a.ips, func(ip net.IP) bool { return (ip.To4() == nil) == v6 }) {
				continue
			}
			wg.Go(func() {
				if err := s.queryOn(ctx, a.iface, v6); err != nil {
					slog.Debug("mdns query", "adapter", a.iface.Name, "err", err)
				}
			})
		}
	}
	wg.Wait()
}

func (s *Service) queryOn(ctx context.Context, iface net.Interface, v6 bool) error {
	network, group := "udp4", &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: mdnsPort}
	if v6 {
		network, group = "udp6", &net.UDPAddr{IP: net.ParseIP("ff02::fb"), Port: mdnsPort, Zone: iface.Name}
	}
	conn, err := (&net.ListenConfig{}).ListenPacket(ctx, network, ":0")
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if v6 {
		err = ipv6.NewPacketConn(conn).SetMulticastInterface(&iface)
	} else {
		err = ipv4.NewPacketConn(conn).SetMulticastInterface(&iface)
	}
	if err != nil {
		return err
	}
	question := new(dns.Msg)
	question.SetQuestion(serviceType+".local.", dns.TypePTR)
	question.RecursionDesired = false
	// The top class bit asks for the answer to be sent straight back (RFC 6762 section 5.4).
	question.Question[0].Qclass |= 1 << 15
	raw, err := question.Pack()
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetReadDeadline(time.Now()) })
	defer stop()
	if _, err := conn.WriteTo(raw, group); err != nil {
		return err
	}
	buf := make([]byte, 65536)
	for count := 0; count < maxFound; {
		n, from, err := conn.ReadFrom(buf)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return err
		}
		source, ok := from.(*net.UDPAddr)
		if !ok {
			continue
		}
		for _, peer := range parseAnswer(buf[:n], source.AddrPort().Addr().Unmap()) {
			s.addPeer(peer)
			count++
		}
	}
	return nil
}

// parseAnswer reads the Mortars one mDNS answer names, each at the address the answer came from.
func parseAnswer(packet []byte, source netip.Addr) []foundPeer {
	var msg dns.Msg
	if err := msg.Unpack(packet); err != nil || !msg.Response {
		return nil
	}
	ports, instances := map[string]uint16{}, map[string]string{}
	for _, record := range slices.Concat(msg.Answer, msg.Extra) {
		switch rr := record.(type) {
		case *dns.SRV:
			ports[rr.Hdr.Name] = rr.Port
		case *dns.TXT:
			for _, field := range rr.Txt {
				if id, ok := strings.CutPrefix(field, "instance="); ok {
					instances[rr.Hdr.Name] = id
				}
			}
		}
	}
	var out []foundPeer
	for full, port := range ports {
		if name := cleanName(peerName(full)); name != "" && port != 0 && len(out) < maxFound {
			out = append(out, foundPeer{name: name, instance: instances[full], addr: netip.AddrPortFrom(source, port)})
		}
	}
	return out
}

func (s *Service) addPeer(found foundPeer) {
	if found.instance == s.instanceID || (!isLANAddr(found.addr.Addr()) && !s.allowAnyAddress()) {
		return
	}
	id := found.addr.String()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.enabled {
		return
	}
	s.peers[id] = peerRecord{peer: Peer{ID: id, Name: found.name}, instance: found.instance, lastSeen: time.Now()}
}

// livePeers drops the peers that stopped answering and returns the rest, IPv4 addresses first.
func (s *Service) livePeers() []peerRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]peerRecord, 0, len(s.peers))
	for id, record := range s.peers {
		if time.Since(record.lastSeen) > peerTTL {
			delete(s.peers, id)
			continue
		}
		out = append(out, record)
	}
	// An IPv6 id starts with "[", which sorts after every digit.
	slices.SortFunc(out, func(a, b peerRecord) int { return strings.Compare(a.peer.ID, b.peer.ID) })
	return out
}
