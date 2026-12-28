package lan

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/share"
	"github.com/Rethunk-Tech/mortar/internal/store"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
)

type outgoingRig struct {
	sender, receiver *Service
	arrival          Arrival
	events           func() []OutgoingTransfer
}

// sentRig pairs two computers and sends a profile of two Nexus files from the sender; the receiver already holds
// the first one.
func sentRig(t *testing.T) outgoingRig {
	t.Helper()
	senderStore, receiverStore := store.OpenAt(t.TempDir()), store.OpenAt(t.TempDir())
	var entries []profile.Entry
	for i, size := range []int{10, 30} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "m.dll"), bytes.Repeat([]byte("x"), size), 0o600); err != nil {
			t.Fatal(err)
		}
		key := store.NexusKey(7, i+1)
		if err := senderStore.AddDir(t.Context(), "stardew", key, dir); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if err := receiverStore.AddDir(t.Context(), "stardew", key, dir); err != nil {
				t.Fatal(err)
			}
		}
		entries = append(entries, profile.Entry{Key: key, Source: profile.Source{Kind: profile.KindNexus, ModID: 7, FileID: i + 1}})
	}
	var payload bytes.Buffer
	if _, err := share.Write(&payload, "stardew", profile.Profile{Name: "Farm friends", Entries: entries}, t.TempDir(), share.Include{}); err != nil {
		t.Fatal(err)
	}
	arrivals, emitArrival := arrivalSink()
	var mu sync.Mutex
	var seen []OutgoingTransfer
	receiver, receiverAddr := pairedService(t, receiverStore, emitArrival)
	sender, _ := pairedService(t, senderStore, func(name string, data any) {
		if o, ok := data.(OutgoingTransfer); ok && name == OutgoingEvent {
			mu.Lock()
			seen = append(seen, o)
			mu.Unlock()
		}
	})
	pair(t, receiver, sender, receiverAddr)
	if err := sender.sendPayload(t.Context(), receiverAddr, "stardew", "p-1", fixed(payload.Bytes())); err != nil {
		t.Fatal(err)
	}
	return outgoingRig{sender: sender, receiver: receiver, arrival: <-arrivals, events: func() []OutgoingTransfer {
		mu.Lock()
		defer mu.Unlock()
		return append([]OutgoingTransfer(nil), seen...)
	}}
}

func TestSenderSeesThePullFinish(t *testing.T) {
	t.Parallel()
	r := sentRig(t)
	if got := r.sender.OutgoingTransfers(); len(got) != 1 || got[0].State != OutgoingSending || got[0].Total != 2 || got[0].Profile != "Farm friends" {
		t.Fatalf("right after sending = %+v", got)
	}
	// A share nobody has accepted yet interrupts nothing; one being pulled does.
	if r.sender.Busy() {
		t.Fatal("busy before the pull started")
	}
	r.receiver.reportOutgoing(t.Context(), r.receiver.incoming[r.arrival.ID], outgoingReport{State: outgoingPlan, Keys: []string{store.NexusKey(7, 2)}})
	if !r.sender.Busy() {
		t.Fatal("not busy while being pulled")
	}
	if err := r.receiver.Transfer(t.Context(), r.arrival.ID); err != nil {
		t.Fatal(err)
	}
	if r.sender.Busy() {
		t.Fatal("busy after the pull")
	}
	got := r.sender.OutgoingTransfers()
	// The receiver held the first file, so only the second was pulled.
	want := OutgoingTransfer{ID: got[0].ID, Peer: got[0].Peer, Profile: "Farm friends", Current: 1, Total: 1, Bytes: 30, TotalBytes: 30, State: OutgoingDone}
	if len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Fatalf("after the pull = %+v, want %+v", got, want)
	}
	events := r.events()
	if last := events[len(events)-1]; !reflect.DeepEqual(last, want) {
		t.Fatalf("last event = %+v", last)
	}

	// The import's comparison arrives after the pull has ended, and still reaches the sender.
	r.receiver.Arrived(t.Context(), r.arrival.ID, []string{"Gone"})
	want.Checked, want.Missing = true, []string{"Gone"}
	if got = r.sender.OutgoingTransfers(); !reflect.DeepEqual(got[0], want) {
		t.Fatalf("after the check = %+v, want %+v", got, want)
	}
}

func TestSenderSeesWhyThePullStopped(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		report outgoingReport
		want   OutgoingTransfer
	}{
		{"cancelled", outgoingReport{State: OutgoingCancelled}, OutgoingTransfer{State: OutgoingCancelled}},
		{"failed", outgoingReport{State: OutgoingFailed, Reason: "disk full"}, OutgoingTransfer{State: OutgoingFailed, Reason: "disk full"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := sentRig(t)
			incoming := r.receiver.incoming[r.arrival.ID]
			r.receiver.reportOutgoing(t.Context(), incoming, tc.report)
			got := r.sender.OutgoingTransfers()[0]
			if got.State != tc.want.State || got.Reason != tc.want.Reason {
				t.Fatalf("transfer = %+v", got)
			}
			// A late ending changes nothing.
			r.receiver.reportOutgoing(t.Context(), incoming, outgoingReport{State: OutgoingDone})
			if again := r.sender.OutgoingTransfers()[0]; again.State != tc.want.State {
				t.Fatalf("a late report changed it to %+v", again)
			}
		})
	}
}

func TestSenderFollowsARetriedPull(t *testing.T) {
	t.Parallel()
	for _, ending := range []string{OutgoingCancelled, OutgoingFailed} {
		t.Run(ending, func(t *testing.T) {
			t.Parallel()
			r := sentRig(t)
			r.receiver.reportOutgoing(t.Context(), r.receiver.incoming[r.arrival.ID], outgoingReport{State: ending, Reason: "x"})
			r.receiver.reportOutgoing(t.Context(), r.receiver.incoming[r.arrival.ID], outgoingReport{State: outgoingPlan, Keys: []string{store.NexusKey(7, 2)}})
			if got := r.sender.OutgoingTransfers()[0]; got.State != OutgoingSending || got.Reason != "" || !r.sender.Busy() {
				t.Fatalf("during the retry = %+v", got)
			}
			if err := r.receiver.Transfer(t.Context(), r.arrival.ID); err != nil {
				t.Fatal(err)
			}
			if got := r.sender.OutgoingTransfers()[0]; got.State != OutgoingDone {
				t.Fatalf("after the retry = %+v", got)
			}
		})
	}
}

func TestSenderLearnsOfFilesItCouldNotServe(t *testing.T) {
	t.Parallel()
	r := sentRig(t)
	if err := r.sender.deps.Store.Remove([]store.Ref{{Game: "stardew", Key: store.NexusKey(7, 2)}}); err != nil {
		t.Fatal(err)
	}
	if err := r.receiver.Transfer(t.Context(), r.arrival.ID); err != nil {
		t.Fatal(err)
	}
	if got := r.sender.OutgoingTransfers()[0]; got.State != OutgoingDone || got.Skipped != 1 {
		t.Fatalf("transfer = %+v", got)
	}
}

func TestSenderGivesUpOnAPullThatWentQuiet(t *testing.T) {
	t.Parallel()
	r := sentRig(t)
	for token := range r.sender.outgoing {
		r.sender.outgoing[token].stall.Reset(time.Millisecond)
	}
	deadline := time.Now().Add(2 * time.Second)
	for r.sender.OutgoingTransfers()[0].State == OutgoingSending {
		if time.Now().After(deadline) {
			t.Fatal("the transfer never gave up")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := r.sender.OutgoingTransfers()[0]; got.State != OutgoingFailed || got.Reason == "" {
		t.Fatalf("transfer = %+v", got)
	}
}

func TestSenderWaitsAsLongAsTheShareCanBeAccepted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewService(Deps{})
		s.startOutgoing("tok", "stardew", "Desk", "Farm", 1, nil)
		time.Sleep(transferTTL - time.Second)
		if got := s.OutgoingTransfers()[0]; got.State != OutgoingSending {
			t.Fatalf("before the share expired = %+v", got)
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if got := s.OutgoingTransfers()[0]; got.State != OutgoingFailed {
			t.Fatalf("after the share expired = %+v", got)
		}
	})
}

func TestSenderGoingAwayMidTransferSaysSo(t *testing.T) {
	t.Parallel()
	server, key := sealedStoreServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// Promising more than is sent makes the server drop the connection, as a sender that shut down would.
		w.Header().Set("Content-Length", "100000")
		_, _ = w.Write([]byte("partial"))
	}))
	receiver := NewService(Deps{Store: store.OpenAt(t.TempDir())})
	incoming := incomingTransfer{
		Peer: strings.TrimPrefix(server.URL, "http://"), Sender: "Desk", Game: "stardew", Token: "t", Key: key,
		Items: []transferItem{{Key: store.NexusKey(7, 1)}},
	}
	_, err := receiver.fetchEntry(t.Context(), incoming, incoming.Items[0], 1, 0, 1, 0, time.Now())
	if usererr.KindOf(err) != usererr.Network || !strings.Contains(err.Error(), "Desk went away") {
		t.Fatalf("mid-transfer disconnect = %v (kind %s)", err, usererr.KindOf(err))
	}
}

func TestADamagedFileIsNotCalledADisconnect(t *testing.T) {
	t.Parallel()
	err := receiveError("Desk", errors.New("tar: invalid header"))
	if usererr.KindOf(err) != usererr.Damaged || !strings.Contains(err.Error(), "Desk") {
		t.Fatalf("error = %v (kind %s)", err, usererr.KindOf(err))
	}
	if kind := usererr.KindOf(receiveError("Desk", syscall.ENOSPC)); kind != usererr.DiskFull {
		t.Fatalf("disk full classified as %s", kind)
	}
}

func TestAPairedArrivalNamesTheSendersProfile(t *testing.T) {
	t.Parallel()
	r := sentRig(t)
	self, err := r.sender.book.self()
	if err != nil {
		t.Fatal(err)
	}
	if r.arrival.SenderID != self || r.arrival.ProfileID != "p-1" {
		t.Fatalf("arrival = %+v, want sender %s profile p-1", r.arrival, self)
	}
}
