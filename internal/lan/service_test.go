package lan

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Rethunk-Tech/mortar/internal/mod"

	gh "github.com/Rethunk-Tech/go-github"
	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/share"
	"github.com/Rethunk-Tech/mortar/internal/store"
	"github.com/Rethunk-Tech/mortar/internal/testenv/testmain"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
)

func TestMain(m *testing.M) {
	retryDelay = time.Millisecond
	testmain.RunInTempData(m, "lan")
}

func testPayload(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	_, err := share.Write(&buf, "stardew", profile.Profile{Name: "Farm friends"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawStdEncoding.EncodeToString(buf.Bytes())
}

func TestValidateRequest(t *testing.T) {
	t.Parallel()
	payload := testPayload(t)
	shared, err := validateRequest(shareRequest{Sender: "Alex", Game: "stardew", Payload: payload, Version: protocolVersion})
	if err != nil {
		t.Fatal(err)
	}
	if shared.Name != "Farm friends" {
		t.Fatalf("profile name = %q", shared.Name)
	}

	for _, request := range []shareRequest{
		{Sender: "Alex", Game: "stardew", Payload: "not-base64"},
		{Sender: "Alex", Game: "other", Payload: payload, Version: protocolVersion},
		{Sender: "Alex", Game: "lethal-company", Payload: payload, Version: protocolVersion},
		{Sender: "Alex", Game: "stardew", Payload: payload, Version: "1"},
	} {
		if _, err := validateRequest(request); err == nil {
			t.Fatalf("validateRequest(%+v) accepted invalid input", request)
		}
	}
}

func TestValidateRequestCapsPayload(t *testing.T) {
	t.Parallel()
	_, err := validateRequest(shareRequest{
		Sender:  "Alex",
		Game:    "stardew",
		Payload: strings.Repeat("A", base64.RawStdEncoding.EncodedLen(maxPayloadBytes+1)),
		Version: protocolVersion,
	})
	if !errors.Is(err, errPayloadTooLarge) {
		t.Fatalf("error = %v, want %v", err, errPayloadTooLarge)
	}
}

// pairedService is a LAN service with its own data folder, served over loopback.
func pairedService(t *testing.T, items *store.Store, emit func(string, any)) (*Service, string) {
	t.Helper()
	service := NewService(Deps{Store: items, Dir: t.TempDir(), Emit: emit})
	server := httptest.NewServer(service.handler())
	t.Cleanup(server.Close)
	service.mu.Lock()
	service.enabled = true
	service.listener = server.Listener
	service.mu.Unlock()
	return service, strings.TrimPrefix(server.URL, "http://")
}

// arrivalSink is an Emit that queues each Arrival event on the returned channel and ignores other events.
func arrivalSink() (chan Arrival, func(string, any)) {
	arrivals := make(chan Arrival, 1)
	return arrivals, func(_ string, data any) {
		if arrival, ok := data.(Arrival); ok {
			arrivals <- arrival
		}
	}
}

// pair has joiner enter the code that host shows.
func pair(t *testing.T, host, joiner *Service, hostAddr string) {
	t.Helper()
	code, err := host.PairCode(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := joiner.Pair(t.Context(), hostAddr, strings.ToLower(code)); err != nil {
		t.Fatal(err)
	}
}

func TestPairingLocksOutAfterWrongCodes(t *testing.T) {
	t.Parallel()
	host, hostAddr := pairedService(t, nil, nil)
	joiner, _ := pairedService(t, nil, nil)

	code, err := host.PairCode(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	wrong := "AAAA-AAAA"
	if code == wrong {
		wrong = "BBBB-BBBB"
	}
	for range maxFailures {
		if err := joiner.Pair(t.Context(), hostAddr, wrong); err == nil {
			t.Error("a wrong code paired")
		}
	}
	if err := joiner.Pair(t.Context(), hostAddr, code); err == nil {
		t.Fatal("a locked-out computer paired")
	}
}

func TestPairing(t *testing.T) {
	t.Parallel()
	host, hostAddr := pairedService(t, nil, nil)
	joiner, _ := pairedService(t, nil, nil)

	code, err := host.PairCode(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := joiner.Pair(t.Context(), hostAddr, code); err != nil {
		t.Fatal(err)
	}
	hostID, _ := host.book.self()
	joinerID, _ := joiner.book.self()
	if key := joiner.book.key(hostID); len(key) != 32 || string(key) != string(host.book.key(joinerID)) {
		t.Fatal("both computers must hold the same key")
	}
	if err := joiner.Pair(t.Context(), hostAddr, code); err == nil {
		t.Fatal("a code paired twice")
	}
	info, err := os.Stat(filepath.Join(joiner.book.dir, "peers.json"))
	// Windows reports every file as 0666; only POSIX modes can show the file is private.
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("peers.json = %v, %v", info, err)
	}
	if err := joiner.Unpair(hostID); err != nil || joiner.book.key(hostID) != nil {
		t.Fatalf("unpair: %v", err)
	}
}

func TestTransferTokenScope(t *testing.T) {
	t.Parallel()
	service := NewService(Deps{})
	service.rememberGrant("token", "stardew", []string{"nexus-1-2"}, nil)

	request := httptest.NewRequestWithContext(t.Context(), "GET", "http://mortar.test/store/stardew/nexus-9-9", nil)
	request.Header.Set("Authorization", "Bearer token")
	response := httptest.NewRecorder()
	service.handleStore(response, request)
	if response.Code != 403 {
		t.Fatalf("unlisted key status = %d, want 403", response.Code)
	}

	request = httptest.NewRequestWithContext(t.Context(), "GET", "http://mortar.test/store/stardew/../nexus-1-2", nil)
	request.Header.Set("Authorization", "Bearer token")
	response = httptest.NewRecorder()
	service.handleStore(response, request)
	if response.Code != 400 {
		t.Fatalf("traversal status = %d, want 400", response.Code)
	}
}

func TestShareRateLimit(t *testing.T) {
	t.Parallel()
	payload := testPayload(t)
	var arrivals []Arrival
	service := NewService(Deps{Emit: func(_ string, data any) {
		arrival, ok := data.(Arrival)
		if !ok {
			t.Errorf("event data = %T, want Arrival", data)
			return
		}
		arrivals = append(arrivals, arrival)
	}})
	body, err := json.Marshal(shareRequest{Sender: "Alex", Game: "stardew", Payload: payload, Version: protocolVersion})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		request := httptest.NewRequestWithContext(t.Context(), "POST", "http://mortar.test/share", bytes.NewReader(body))
		request.RemoteAddr = "192.0.2.10:4000"
		response := httptest.NewRecorder()
		service.handleShare(response, request)
		want := 200
		if i == 1 {
			want = 429
		}
		if response.Code != want {
			t.Fatalf("request %d status = %d, want %d", i+1, response.Code, want)
		}
	}
	if len(arrivals) != 1 {
		t.Fatalf("arrivals = %d, want 1", len(arrivals))
	}
}

func TestLoopbackTransfer(t *testing.T) {
	t.Parallel()
	senderStore := store.OpenAt(t.TempDir())
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "mod.dll"), []byte("from sender"), 0o600); err != nil {
		t.Fatal(err)
	}
	key := store.NexusKey(7, 2)
	if err := senderStore.AddDir(t.Context(), "stardew", key, source); err != nil {
		t.Fatal(err)
	}
	// An optional file laid over the main file travels as its own store item.
	optional := t.TempDir()
	if err := os.WriteFile(filepath.Join(optional, "alt.png"), []byte("optional"), 0o600); err != nil {
		t.Fatal(err)
	}
	optKey := store.NexusKey(7, 3)
	if err := senderStore.AddDir(t.Context(), "stardew", optKey, optional); err != nil {
		t.Fatal(err)
	}

	// Files from a source other than Nexus travel too.
	ghKey := gh.Key("o", "r", "v1", "m.zip")
	if err := senderStore.AddDir(t.Context(), "stardew", ghKey, source); err != nil {
		t.Fatal(err)
	}
	// So does an item the sender installed from disk, which exists nowhere else.
	localKey, err := senderStore.AddHashedDir(t.Context(), "stardew", source)
	if err != nil {
		t.Fatal(err)
	}

	receiverStore := store.OpenAt(t.TempDir())
	arrivals := make(chan Arrival, 2)
	emit := func(_ string, data any) {
		if arrival, ok := data.(Arrival); ok {
			arrivals <- arrival
		}
	}
	receiver, receiverAddr := pairedService(t, receiverStore, emit)
	sender, _ := pairedService(t, senderStore, nil)

	var payload bytes.Buffer
	if _, err := share.Write(&payload, "stardew", profile.Profile{
		Name: "Farm friends",
		Entries: []profile.Entry{
			{Key: key, Source: profile.Source{Kind: profile.KindNexus, ModID: 7, FileID: 2}},
			{Key: optKey, Source: profile.Source{Kind: profile.KindNexus, ModID: 7, FileID: 3}, OverlayOf: key, OverlayFrom: "a", OverlayTo: "b", OverlayOff: true},
			{Key: ghKey, Source: profile.Source{Kind: profile.KindGitHub, Repo: "o/r", Tag: "v1", Asset: "m.zip"}},
			{Key: localKey, Source: profile.Source{Kind: profile.KindLocal, Name: "Mine.zip"}},
		},
	}, t.TempDir(), share.Include{DisabledMods: true, LocalFiles: true}); err != nil {
		t.Fatal(err)
	}
	if pv, err := share.ReadBytes(payload.Bytes()); err != nil || pv.Entries[1].Overlay == nil || *pv.Entries[1].Overlay != (share.Overlay{From: "a", To: "b", Off: true}) {
		t.Fatalf("payload overlay = %+v, %v", pv.Entries, err)
	}
	// The payload is built knowing whether the receiver is paired, so archives from disk go only to a paired one.
	var builtPaired []bool
	send := func() Arrival {
		t.Helper()
		build := func(paired bool) ([]byte, error) {
			builtPaired = append(builtPaired, paired)
			return payload.Bytes(), nil
		}
		if err := sender.sendPayload(t.Context(), receiverAddr, "stardew", "", build); err != nil {
			t.Fatal(err)
		}
		select {
		case arrival := <-arrivals:
			return arrival
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for share")
			return Arrival{}
		}
	}
	if send().Paired {
		t.Fatal("an unpaired share received a transfer grant")
	}
	pair(t, receiver, sender, receiverAddr)
	receiver.rateMu.Lock()
	receiver.lastReceive = map[string]time.Time{}
	receiver.rateMu.Unlock()
	arrival := send()
	if !arrival.Paired {
		t.Fatal("a paired share did not receive a transfer grant")
	}
	if !slices.Equal(builtPaired, []bool{false, true}) {
		t.Fatalf("payload built for paired = %v, want unpaired then paired", builtPaired)
	}
	if err := receiver.Transfer(t.Context(), arrival.ID); err != nil {
		t.Fatal(err)
	}
	installed, err := receiverStore.Path("stardew", key)
	if err != nil {
		t.Fatal(err)
	}
	got, err := safefs.ReadFile(filepath.Join(installed, "mod.dll"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "from sender" {
		t.Fatalf("installed contents = %q", got)
	}
	if !receiverStore.Unverified("stardew", key) || !receiverStore.Unverified("stardew", localKey) {
		t.Error("a file taken from a computer is vouched for by it alone, a local archive's included")
	}
	if src, pkg, _, ok := receiverStore.Meta("stardew", localKey); !ok || src != profile.KindLocal || pkg != "Mine.zip" {
		t.Fatalf("local entry meta = %q %q %v", src, pkg, ok)
	}
	if src, pkg, version, ok := receiverStore.Meta("stardew", ghKey); !ok || src != profile.KindGitHub || pkg != "o/r" || version != "v1" {
		t.Fatalf("github entry meta = %q %q %q %v", src, pkg, version, ok)
	}
	dir, err := receiverStore.Path("stardew", optKey)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := safefs.ReadFile(filepath.Join(dir, "alt.png")); err != nil || string(got) != "optional" {
		t.Fatalf("optional file did not transfer: %q %v", got, err)
	}
}

func TestLethalCompanyProfileOverLAN(t *testing.T) {
	t.Parallel()
	senderStore, modsDir := store.OpenAt(t.TempDir()), t.TempDir()
	packages := []struct{ name, version string }{{"Alice-MoreCompany", "1.2.3"}, {"Bob-LateCompany", "2.0.0"}}
	var entries []profile.Entry
	for _, p := range packages {
		key := store.PackageKey(p.name, p.version)
		files := t.TempDir()
		if err := os.WriteFile(filepath.Join(files, p.name+".dll"), []byte(p.name), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := senderStore.AddDir(t.Context(), "lethal-company", key, files); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(modsDir, key), 0o700); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, profile.Entry{
			Key:    key,
			Source: profile.Source{Kind: profile.KindThunderstore, Name: p.name, Version: p.version},
			Mods:   []profile.Component{{ID: mod.NewID(mod.FormatThunderstore, p.name), Folder: "."}},
		})
	}
	config := filepath.Join(modsDir, entries[0].Key, "config.json")
	if err := os.WriteFile(config, []byte(`{"more":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var payload bytes.Buffer
	if _, err := share.Write(&payload, "lethal-company", profile.Profile{Name: "Lobby", Entries: entries}, modsDir); err != nil {
		t.Fatal(err)
	}

	receiverStore := store.OpenAt(t.TempDir())
	arrivals, emitArrival := arrivalSink()
	receiver, receiverAddr := pairedService(t, receiverStore, emitArrival)
	sender, _ := pairedService(t, senderStore, nil)
	pair(t, receiver, sender, receiverAddr)
	if err := sender.sendPayload(t.Context(), receiverAddr, "lethal-company", "", fixed(payload.Bytes())); err != nil {
		t.Fatal(err)
	}
	arrival := <-arrivals
	if !arrival.Paired {
		t.Fatal("a paired share did not receive a transfer grant")
	}
	if err := receiver.Transfer(t.Context(), arrival.ID); err != nil {
		t.Fatal(err)
	}
	for _, p := range packages {
		dir, err := receiverStore.Path("lethal-company", store.PackageKey(p.name, p.version))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := safefs.ReadFile(filepath.Join(dir, p.name+".dll")); err != nil || string(got) != p.name {
			t.Fatalf("%s files = %q, %v", p.name, got, err)
		}
		if src, pkg, version, _ := receiverStore.Meta("lethal-company", store.PackageKey(p.name, p.version)); src != profile.KindThunderstore || pkg != p.name || version != p.version {
			t.Fatalf("%s meta = %q %q %q", p.name, src, pkg, version)
		}
	}
	raw, err := base64.RawStdEncoding.DecodeString(arrival.Payload)
	if err != nil {
		t.Fatal(err)
	}
	if pv, err := share.ReadBytes(raw); err != nil || len(pv.Configs) != 1 || string(pv.Configs[0].Data) != `{"more":true}` {
		t.Fatalf("config did not travel: %+v, %v", pv.Configs, err)
	}
}

func TestLoopbackSendReceive(t *testing.T) {
	t.Parallel()
	payload, err := base64.RawStdEncoding.DecodeString(testPayload(t))
	if err != nil {
		t.Fatal(err)
	}
	arrivals := make(chan Arrival, 1)
	service := NewService(Deps{Emit: func(_ string, data any) {
		arrival, ok := data.(Arrival)
		if !ok {
			t.Errorf("event data = %T, want Arrival", data)
			return
		}
		arrivals <- arrival
	}})
	server := httptest.NewServer(service.handler())
	defer server.Close()

	if err := service.sendPayload(t.Context(), strings.TrimPrefix(server.URL, "http://"), "stardew", "", fixed(payload)); err != nil {
		t.Fatal(err)
	}
	select {
	case arrival := <-arrivals:
		if arrival.Sender != service.name || arrival.ProfileName != "Farm friends" {
			t.Fatalf("arrival = %+v", arrival)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for arrival")
	}
}

func TestASecondShareWithinTheRateLimitIsBusy(t *testing.T) {
	t.Parallel()
	payload, err := base64.RawStdEncoding.DecodeString(testPayload(t))
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(Deps{})
	server := httptest.NewServer(service.handler())
	defer server.Close()
	peer := strings.TrimPrefix(server.URL, "http://")
	if err := service.sendPayload(t.Context(), peer, "stardew", "", fixed(payload)); err != nil {
		t.Fatal(err)
	}
	err = service.sendPayload(t.Context(), peer, "stardew", "", fixed(payload))
	if !errors.Is(err, ErrPeerBusy) || usererr.KindOf(err) != usererr.Busy {
		t.Fatalf("second send: %v", err)
	}
}

func TestLoopbackLargeMortarRoundTrip(t *testing.T) {
	t.Parallel()
	modsDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(modsDir, "mod-000"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modsDir, "mod-000", "config.json"), []byte(`{"enabled":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	source := profile.Source{Kind: profile.KindNexus, ModID: 1, FileID: 1}
	entries := make([]profile.Entry, 600)
	for i := range entries {
		entries[i] = profile.Entry{
			Key:    fmt.Sprintf("mod-%03d", i),
			Source: source,
			Mods:   []profile.Component{{ID: mod.SMAPI(fmt.Sprintf("mod.%03d", i)), Folder: "."}},
		}
	}
	original := profile.Profile{
		Name:    "Large farm",
		Notes:   "Keep this note.",
		Entries: entries,
	}
	var archive bytes.Buffer
	if _, err := share.Write(&archive, "stardew", original, modsDir); err != nil {
		t.Fatal(err)
	}
	arrivals := make(chan Arrival, 1)
	service := NewService(Deps{Emit: func(_ string, data any) {
		arrival, ok := data.(Arrival)
		if !ok {
			t.Errorf("event data type = %T, want Arrival", data)
			return
		}
		arrivals <- arrival
	}})
	server := httptest.NewServer(service.handler())
	defer server.Close()
	if err := service.sendPayload(t.Context(), strings.TrimPrefix(server.URL, "http://"), "stardew", "", fixed(archive.Bytes())); err != nil {
		t.Fatal(err)
	}
	arrival := <-arrivals
	raw, err := base64.RawStdEncoding.DecodeString(arrival.Payload)
	if err != nil {
		t.Fatal(err)
	}
	received, err := share.ReadBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	if received.Name != original.Name || received.Notes != original.Notes {
		t.Fatalf("profile metadata = %#v, want %#v", received, original)
	}
	if len(received.Entries) != len(original.Entries) || len(received.Configs) != 1 {
		t.Fatalf("received %d entries and %d configs, want %d entries and 1 config", len(received.Entries), len(received.Configs), len(original.Entries))
	}
}

func TestPeerNameUnescapesDNSInstanceName(t *testing.T) {
	t.Parallel()
	if got := peerName(`Pat\ Farmer._mortar._tcp.local.`); got != "Pat Farmer" {
		t.Fatalf("peerName() = %q, want %q", got, "Pat Farmer")
	}
}

func TestPeerNameRejectsOtherServiceTypes(t *testing.T) {
	t.Parallel()
	if got := peerName("OpenThread._meshcop._udp.local."); got != "" {
		t.Fatalf("peerName() = %q, want empty", got)
	}
}

func TestAddPeerDropsOurInstance(t *testing.T) {
	t.Parallel()
	service := NewService(Deps{})
	service.enabled = true
	service.addPeer(foundPeer{name: "Pat Farmer", instance: service.instanceID, addr: netip.MustParseAddrPort("192.168.1.2:1234")})
	peers, err := service.Peers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(peers) != 0 {
		t.Fatalf("Peers() = %#v, want no peers", peers)
	}
}

func TestPendingKeepsSharesUntilDismissed(t *testing.T) {
	t.Parallel()
	s := &Service{inbox: []Arrival{{ID: 1}, {ID: 2}}, incoming: map[int]incomingTransfer{2: {}}, active: map[int]context.CancelFunc{}}
	first := s.Pending()
	if len(first) != 2 || len(s.Pending()) != 2 {
		t.Fatal("listing the pending shares must not drain them")
	}
	s.Dismiss(1)
	if got := s.Pending(); len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("after dismissing 1: %+v", got)
	}
	if len(s.Inbox()) != 1 || len(s.Pending()) != 0 {
		t.Fatal("the window's Inbox read still drains")
	}
}

func TestEntryMACBindsHashGameAndKey(t *testing.T) {
	t.Parallel()
	key := []byte("pair key")
	mac := entryMAC(key, "stardew", "nexus-1-2", "local-aa")
	for _, other := range []string{
		entryMAC(key, "stardew", "nexus-1-2", "local-bb"),
		entryMAC(key, "stardew", "nexus-1-3", "local-aa"),
		entryMAC(key, "lethal-company", "nexus-1-2", "local-aa"),
		entryMAC([]byte("other"), "stardew", "nexus-1-2", "local-aa"),
	} {
		if other == mac {
			t.Fatal("the MAC does not bind its inputs")
		}
	}
}

// fixed is a payload builder that sends the same bytes whether or not the peer is paired.
func fixed(payload []byte) func(bool) ([]byte, error) {
	return func(bool) ([]byte, error) { return payload, nil }
}

func TestPairedPeerIsExemptFromTheShareRateLimit(t *testing.T) {
	t.Parallel()
	payload, err := base64.RawStdEncoding.DecodeString(testPayload(t))
	if err != nil {
		t.Fatal(err)
	}
	receiver, receiverAddr := pairedService(t, store.OpenAt(t.TempDir()), nil)
	pairedSender, _ := pairedService(t, store.OpenAt(t.TempDir()), nil)
	strangerSender, _ := pairedService(t, store.OpenAt(t.TempDir()), nil)
	pair(t, receiver, pairedSender, receiverAddr)

	for i := range 2 {
		if err := pairedSender.sendPayload(t.Context(), receiverAddr, "stardew", "", fixed(payload)); err != nil {
			t.Fatalf("paired send %d: %v", i+1, err)
		}
	}
	if err := strangerSender.sendPayload(t.Context(), receiverAddr, "stardew", "", fixed(payload)); err != nil {
		t.Fatalf("first unpaired send: %v", err)
	}
	if err := strangerSender.sendPayload(t.Context(), receiverAddr, "stardew", "", fixed(payload)); !errors.Is(err, ErrPeerBusy) {
		t.Fatalf("second unpaired send: %v, want ErrPeerBusy", err)
	}
}

func TestExpiredShareIsAnnouncedAndDropped(t *testing.T) {
	t.Parallel()
	var events []Expired
	s := &Service{
		deps: Deps{Emit: func(name string, data any) {
			if expired, ok := data.(Expired); ok && name == ExpiredEvent {
				events = append(events, expired)
			}
		}},
		inbox:    []Arrival{{ID: 1, Sender: "Alex"}, {ID: 2, Sender: "Sam"}},
		incoming: map[int]incomingTransfer{1: {Sender: "Alex"}, 2: {Sender: "Sam"}},
		active:   map[int]context.CancelFunc{2: func() {}},
	}
	s.expireShare(1)
	s.expireShare(2)
	s.expireShare(1)
	if len(events) != 1 || events[0] != (Expired{ID: 1, Sender: "Alex"}) {
		t.Fatalf("events = %+v, want one for Alex's share", events)
	}
	if got := s.Pending(); len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("pending = %+v, want only the share still transferring", got)
	}
}

func TestPeersReportPairing(t *testing.T) {
	t.Parallel()
	service := NewService(Deps{})
	service.enabled = true
	if err := service.book.add(PairedPeer{ID: "paired-id", Name: "Pat"}, []byte("key")); err != nil {
		t.Fatal(err)
	}
	for i, instance := range []string{"paired-id", "stranger-id"} {
		addr := netip.AddrFrom4([4]byte{192, 168, 1, byte(2 + i)})
		service.addPeer(foundPeer{name: fmt.Sprintf("Peer%d", i), instance: instance, addr: netip.AddrPortFrom(addr, 1234)})
	}
	got := map[string]bool{}
	peers, err := service.Peers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, peer := range peers {
		got[peer.Name] = peer.Paired
	}
	if want := map[string]bool{"Peer0": true, "Peer1": false}; !maps.Equal(got, want) {
		t.Fatalf("paired = %v, want %v", got, want)
	}
}

func TestListenerRefusesNonJSONPostsAndCapsHandshakes(t *testing.T) {
	t.Parallel()
	service := NewService(Deps{Dir: t.TempDir()})
	handler := service.handler()
	for _, path := range []string{"/share", "/outgoing", pairBeginPath, pairFinishPath, matchAskPath, matchRevealPath, matchPath} {
		for _, contentType := range []string{"text/plain", "", "application/jsonx"} {
			request := httptest.NewRequestWithContext(t.Context(), "POST", "http://mortar.test"+path, strings.NewReader("{}"))
			request.Header.Set("Content-Type", contentType)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != 415 {
				t.Errorf("%s as %q = %d, want 415", path, contentType, response.Code)
			}
		}
	}
	request := httptest.NewRequestWithContext(t.Context(), "POST", "http://mortar.test/share", strings.NewReader("{}"))
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code == 415 {
		t.Error("a JSON charset parameter was refused")
	}

	service.mu.Lock()
	for i := range maxNonces {
		service.nonces[fmt.Sprint(i)] = nonceRecord{expires: time.Now().Add(time.Hour)}
	}
	service.mu.Unlock()
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), "GET", "http://mortar.test/hello", nil))
	if response.Code != 429 {
		t.Errorf("/hello over the nonce cap = %d, want 429", response.Code)
	}
}

// trackedBody records whether the handler read it.
type trackedBody struct{ read bool }

func (b *trackedBody) Read([]byte) (int, error) { b.read = true; return 0, io.EOF }

func TestRateLimitedPeerIsRefusedBeforeItsBodyIsRead(t *testing.T) {
	t.Parallel()
	service := NewService(Deps{})
	if !service.allowReceive("192.0.2.20") {
		t.Fatal("first receive refused")
	}
	body := &trackedBody{}
	request := httptest.NewRequestWithContext(t.Context(), "POST", "http://mortar.test/share", body)
	request.RemoteAddr = "192.0.2.20:4000"
	response := httptest.NewRecorder()
	service.handleShare(response, request)
	if response.Code != 429 || body.read {
		t.Fatalf("status = %d, body read = %t; want 429 without a read", response.Code, body.read)
	}
}

func TestUnpairedInboxIsCappedAndExpires(t *testing.T) {
	t.Parallel()
	var expired []Expired
	s := NewService(Deps{Emit: func(name string, data any) {
		if e, ok := data.(Expired); ok && name == ExpiredEvent {
			expired = append(expired, e)
		}
	}})
	s.mu.Lock()
	for i := 1; i <= maxUnpairedInbox+3; i++ {
		s.inbox = append(s.inbox, Arrival{ID: i, Sender: "x"})
		s.dropOldestUnpaired()
	}
	s.mu.Unlock()
	if got := s.Pending(); len(got) != maxUnpairedInbox || got[0].ID != 4 {
		t.Fatalf("inbox = %d entries, first %d; want the newest %d", len(got), got[0].ID, maxUnpairedInbox)
	}
	s.expireShare(4)
	if len(expired) != 1 || expired[0].ID != 4 || len(s.Pending()) != maxUnpairedInbox-1 {
		t.Fatalf("expired = %+v, pending %d", expired, len(s.Pending()))
	}
}

func TestShareRequestsInFlightAreLimited(t *testing.T) {
	t.Parallel()
	s := NewService(Deps{})
	for range maxShareRequests {
		if !s.acquireShare() {
			t.Fatal("slot refused early")
		}
	}
	if s.acquireShare() {
		t.Fatal("slot granted past the limit")
	}
	s.releaseShare()
	if !s.acquireShare() {
		t.Fatal("released slot not reusable")
	}
}

// An unsealed share is charged whatever sender it names, so naming a paired id neither skips the limit nor answers
// differently from naming a stranger.
func TestUnsealedShareNamingAPairedSenderIsCharged(t *testing.T) {
	service := NewService(Deps{})
	if err := service.book.add(PairedPeer{ID: "laptop", Name: "Laptop"}, make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	codes := make([]int, 0, 2)
	for range 2 {
		request := httptest.NewRequestWithContext(t.Context(), "POST", "http://mortar.test/share", strings.NewReader("{"))
		request.RemoteAddr = "192.0.2.21:4000"
		request.Header.Set(senderHeader, "laptop")
		response := httptest.NewRecorder()
		service.handleShare(response, request)
		codes = append(codes, response.Code)
	}
	if codes[0] != http.StatusBadRequest || codes[1] != http.StatusTooManyRequests {
		t.Fatalf("answers = %v, want [400 429]", codes)
	}
}

// A peer inside its rate limit is refused before its body is read, even when it names a paired device.
func TestRateLimitedPeerNamingAPairedSenderIsRefusedBeforeItsBody(t *testing.T) {
	service := NewService(Deps{})
	if err := service.book.add(PairedPeer{ID: "laptop", Name: "Laptop"}, make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	if !service.allowReceive("192.0.2.20") {
		t.Fatal("first receive refused")
	}
	body := &trackedBody{}
	request := httptest.NewRequestWithContext(t.Context(), "POST", "http://mortar.test/share", body)
	request.RemoteAddr = "192.0.2.20:4000"
	request.Header.Set(senderHeader, "laptop")
	response := httptest.NewRecorder()
	service.handleShare(response, request)
	if body.read || response.Code != 429 {
		t.Fatalf("status = %d, body read = %v", response.Code, body.read)
	}
}

func TestHelloProvesPairingKey(t *testing.T) {
	t.Parallel()
	receiver, receiverAddr := pairedService(t, nil, nil)
	sender, _ := pairedService(t, nil, nil)
	pair(t, receiver, sender, receiverAddr)

	hello, err := sender.hello(t.Context(), receiverAddr)
	if err != nil {
		t.Fatal(err)
	}
	if key, err := sender.provenKey(hello); err != nil || key == nil {
		t.Fatalf("real paired peer: key %v, err %v", key, err)
	}
	// Claiming the paired id without the key: no proof, or a proof recorded for another challenge.
	spoof := hello
	spoof.Proof = ""
	if key, err := sender.provenKey(spoof); key != nil || !errors.Is(err, errUnproven) {
		t.Fatalf("a peer sending no proof: key %v, err %v", key, err)
	}
	replay := hello
	replay.challenge = "another-challenge"
	if key, err := sender.provenKey(replay); key != nil || !errors.Is(err, errUnproven) {
		t.Fatalf("a replayed proof for a new challenge: key %v, err %v", key, err)
	}
}

// A computer still on 0.7.0's LAN protocol answers /hello with that version: a send to it is refused with the update
// message, not as a pairing whose proof failed.
func TestAPeerOnTheOlderProtocolIsToldToUpdateMortar(t *testing.T) {
	t.Parallel()
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, helloResponse{ID: "old", Name: "Old", Version: "6", Nonce: "n", Proof: "p"})
	}))
	t.Cleanup(old.Close)
	s, _ := pairedService(t, nil, nil)
	if _, err := s.hello(t.Context(), strings.TrimPrefix(old.URL, "http://")); err == nil || !strings.Contains(err.Error(), "update Mortar on both computers") {
		t.Fatalf("hello from an older peer: %v", err)
	}
}

func TestHelloRefusesOversizedFieldsAndStoresNothing(t *testing.T) {
	t.Parallel()
	service, addr := pairedService(t, nil, nil)
	for name, query := range map[string]url.Values{
		"id":        {"id": {strings.Repeat("a", maxHelloField+1)}},
		"challenge": {"challenge": {strings.Repeat("a", maxHelloField+1)}},
	} {
		resp, err := getURL(t, "http://"+addr+"/hello?"+query.Encode())
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("oversized %s: status %d, want 400", name, resp.StatusCode)
		}
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	if len(service.nonces) != 0 {
		t.Fatalf("%d handshake records stored, want 0", len(service.nonces))
	}
}

func TestUnpairedShareLargerThanTheUnpairedCapIsRefused(t *testing.T) {
	t.Parallel()
	service := NewService(Deps{})
	body := strings.NewReader(strings.Repeat("a", maxUnpairedRequestBytes+1))
	request := httptest.NewRequestWithContext(t.Context(), "POST", "http://mortar.test/share", body)
	request.RemoteAddr = "192.0.2.30:4000"
	response := httptest.NewRecorder()
	service.handleShare(response, request)
	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", response.Code)
	}
}

func helloFrom(t *testing.T, s *Service, addr string) int {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://mortar.test/hello", nil)
	req.RemoteAddr = addr
	rec := httptest.NewRecorder()
	s.handleHello(rec, req)
	return rec.Code
}

func TestHelloSlotsAreSharedAcrossAnIPv6Prefix(t *testing.T) {
	t.Parallel()
	s := NewService(Deps{Dir: t.TempDir()})
	for i := range maxNoncesPerPeer {
		addr := net.JoinHostPort(fmt.Sprintf("2001:db8::%x", i+1), "1")
		if code := helloFrom(t, s, addr); code != http.StatusOK {
			t.Fatalf("hello %d from %s: %d", i+1, addr, code)
		}
	}
	same := net.JoinHostPort("2001:db8::ff", "1")
	if code := helloFrom(t, s, same); code != http.StatusTooManyRequests {
		t.Fatalf("hello from another address in the same /64: %d, want 429", code)
	}
	other := net.JoinHostPort("2001:db8:1::1", "1")
	if code := helloFrom(t, s, other); code != http.StatusOK {
		t.Fatalf("hello from another /64: %d, want 200", code)
	}
}

func TestAWrongAddressDoesNotSpendTheHandshakeNonce(t *testing.T) {
	t.Parallel()
	s := NewService(Deps{Dir: t.TempDir()})
	nonce := "n1"
	s.nonces[nonce] = nonceRecord{peer: "192.0.2.1", expires: time.Now().Add(time.Hour), callerID: "peer"}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "http://mortar.test/share", nil)
	req.RemoteAddr = "192.0.2.9:1"
	req.Header.Set(nonceHeader, nonce)
	req.Header.Set(senderHeader, "peer")
	if _, _, _, err := s.resolveShare(req); err == nil {
		t.Fatal("a share from another address was accepted")
	}
	if _, kept := s.nonces[nonce]; !kept {
		t.Fatal("the handshake nonce was spent")
	}
	req.RemoteAddr = "192.0.2.1:1"
	if _, _, _, err := s.resolveShare(req); err == nil {
		t.Fatal("an unpaired share was accepted")
	}
	if _, kept := s.nonces[nonce]; kept {
		t.Fatal("the handshake nonce was still held after the named address used it")
	}
}

func TestAWrongAddressDoesNotSpendThePairingSession(t *testing.T) {
	t.Parallel()
	s := NewService(Deps{Dir: t.TempDir()})
	s.pairing.code = "AAAAAAAA"
	s.pairing.expires = time.Now().Add(time.Hour)
	s.pairing.sessions = map[string]pairSession{
		"sess": {remote: "192.0.2.1", expires: time.Now().Add(time.Hour)},
	}
	body, _ := json.Marshal(pairFinishRequest{Session: "sess", Confirm: base64.RawStdEncoding.EncodeToString([]byte("x"))})
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "http://mortar.test"+pairFinishPath, bytes.NewReader(body))
	req.RemoteAddr = "192.0.2.9:1"
	rec := httptest.NewRecorder()
	s.handlePairFinish(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("finish from another address: %d, want 403", rec.Code)
	}
	if _, kept := s.pairing.sessions["sess"]; !kept {
		t.Fatal("the pairing session was spent")
	}
}

// Hashing a big library outlasts the handshake nonce, so the share must not depend on the one from before it,
// and both computers must hear about the wait.
func TestAShareSlowerThanItsNonceStillArrivesAndIsAnnounced(t *testing.T) {
	t.Parallel()
	rig := newPairRig(t)
	var (
		mu     sync.Mutex
		events []Preparing
	)
	rig.receiver.deps.Emit = func(_ string, data any) {
		if p, ok := data.(Preparing); ok {
			mu.Lock()
			defer mu.Unlock()
			events = append(events, p)
		}
	}
	rig.sender.deps.Emit = func(_ string, data any) {
		if p, ok := data.(Preparing); ok {
			mu.Lock()
			events = append(events, p)
			mu.Unlock()
			rig.receiver.mu.Lock()
			clear(rig.receiver.nonces)
			rig.receiver.mu.Unlock()
		}
	}
	if _, err := rig.send(t, rig.receiverAddr); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	sent := slices.DeleteFunc(slices.Clone(events), func(p Preparing) bool { return p.Incoming })
	if len(events) < 2 || !events[0].Incoming || len(sent) != 1 || sent[0].Current != sent[0].Total {
		t.Fatalf("events = %+v", events)
	}
}

func TestOnlyWhatTheReceiverLacksIsAskedFor(t *testing.T) {
	t.Parallel()
	held := store.OpenAt(t.TempDir())
	dir, _ := entryDir(t, 16)
	have, lack := store.NexusKey(7, 1), store.NexusKey(7, 2)
	if err := held.AddDir(t.Context(), "stardew", have, dir); err != nil {
		t.Fatal(err)
	}
	receiver, receiverAddr := pairedService(t, held, nil)
	sender, _ := pairedService(t, nil, nil)
	pair(t, receiver, sender, receiverAddr)
	hello, _, session, err := sender.handshake(t.Context(), receiverAddr)
	if err != nil {
		t.Fatal(err)
	}
	selfID, err := sender.book.self()
	if err != nil {
		t.Fatal(err)
	}
	got := sender.announcePreparing(t.Context(), receiverAddr, selfID, hello.Nonce, session, "stardew", []transferItem{{Key: have}, {Key: lack}})
	if len(got) != 1 || got[0].Key != lack {
		t.Fatalf("to hash = %v, want only %s", got, lack)
	}
}
