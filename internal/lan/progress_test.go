package lan

import (
	"archive/tar"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Rethunk-Tech/mortar/internal/store"
)

func TestFetchEntryThrottlesFileProgress(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	receiverStore, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	source := t.TempDir()
	const files = 40
	for i := range files {
		if err := os.WriteFile(filepath.Join(source, fmt.Sprintf("f%02d.txt", i)), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var forged atomic.Bool
	forged.Store(true)
	server, key := sealedStoreServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if forged.Load() {
			tw := tar.NewWriter(w)
			_ = tw.WriteHeader(&tar.Header{Name: store.CompleteMarker, Mode: 0o600, Size: 6})
			_, _ = tw.Write([]byte("forged"))
			_ = tw.Close()
			return
		}
		_ = writeTar(r.Context(), w, source)
	}))
	var emitted int
	svc := NewService(Deps{Store: receiverStore, Emit: func(string, any) { emitted++ }})
	incoming := incomingTransfer{Peer: strings.TrimPrefix(server.URL, "http://"), Game: "stardew", Token: "t", Key: key}
	if _, err := svc.fetchEntry(t.Context(), incoming, transferItem{Key: store.NexusKey(1, 1)}, 1, 1, 1, 0, time.Now()); err == nil {
		t.Fatal("an entry that does not match the streamed hash was installed")
	}
	forged.Store(false)
	clock := time.Unix(1_700_000_000, 0)
	svc.now = func() time.Time { return clock }
	fetch := func() {
		t.Helper()
		if _, err := svc.fetchEntry(t.Context(), incoming, transferItem{Key: store.NexusKey(1, 1)}, 1, 1, 1, 0, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	// A clock that does not move is the throttle's worst case: however many reads the unpack takes, and however
	// long a loaded runner stretches that out, one entry inside one window sends one event.
	emitted = 0
	fetch()
	if emitted != 1 {
		t.Fatalf("%d files inside %v emitted %d progress events, want 1", files, progressEvery, emitted)
	}
	// Moving the clock past the window is what opens the next one, not the wall's passing.
	reads, emitted := 0, 0
	svc.now = func() time.Time {
		if reads++; reads == 2 {
			clock = clock.Add(progressEvery)
		}
		return clock
	}
	fetch()
	if emitted != 2 {
		t.Fatalf("%d files inside %v emitted %d progress events across two windows, want 2", files, progressEvery, emitted)
	}
}
