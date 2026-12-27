package lan

import (
	"net"
	"net/netip"
	"slices"
	"testing"

	"github.com/hashicorp/mdns"
	"github.com/miekg/dns"
)

func TestAPeerIsReachedWhereItsAnswerCameFrom(t *testing.T) {
	t.Parallel()
	// The answer names a VPN address, which a computer nearby cannot use.
	zone, err := mdns.NewMDNSService("Pat Farmer", serviceType, "local.", "pat.", 4763,
		[]net.IP{net.ParseIP("100.101.70.116")}, []string{"version=1", "instance=pat-id"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := (&dns.Msg{
		Response: true,
		Answer:   zone.Records(dns.Question{Name: serviceType + ".local.", Qtype: dns.TypePTR}),
	}).Pack()
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(Deps{})
	service.enabled = true
	for _, source := range []string{"fe80::1%eth0", "192.168.1.5", "10.0.0.5", "100.101.70.116"} {
		found := parseAnswer(raw, netip.MustParseAddr(source))
		if len(found) != 1 || found[0].name != "Pat Farmer" || found[0].instance != "pat-id" {
			t.Fatalf("parseAnswer = %+v", found)
		}
		service.addPeer(found[0])
	}
	var ids []string
	for _, record := range service.livePeers() {
		ids = append(ids, record.peer.ID)
	}
	// Every network it answered on is kept, so pairing can try each; the VPN address the listener refuses is not.
	if want := []string{"10.0.0.5:4763", "192.168.1.5:4763", "[fe80::1%eth0]:4763"}; !slices.Equal(ids, want) {
		t.Fatalf("addresses = %v, want %v", ids, want)
	}
	peers, err := service.Peers(t.Context())
	if err != nil || len(peers) != 1 || peers[0].ID != "10.0.0.5:4763" {
		t.Fatalf("Peers = %+v, %v; want the computer once", peers, err)
	}
	if parseAnswer(raw[:20], netip.MustParseAddr("10.0.0.5")) != nil {
		t.Fatal("a cut packet named a peer")
	}
}
