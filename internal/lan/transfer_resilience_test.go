package lan

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Rethunk-Tech/mortar/internal/store"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
)

// entryDir makes a folder holding one file of size bytes and returns it with its transfer hash.
func entryDir(t *testing.T, size int) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "m.dll"), bytes.Repeat([]byte("x"), size), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestAReaderThatPausesMidEntryStillGetsTheWholeEntry(t *testing.T) {
	t.Parallel()
	senderStore := store.OpenAt(t.TempDir())
	const size = 2 << 20
	dir := entryDir(t, size)
	key := store.NexusKey(7, 1)
	if err := senderStore.AddDir(t.Context(), "stardew", key, dir); err != nil {
		t.Fatal(err)
	}
	sender := NewService(Deps{Store: senderStore})
	transfer := bytes.Repeat([]byte{7}, 32)
	sender.rememberGrant("tok", "stardew", []string{key}, transfer)
	server := httptest.NewUnstartedServer(sender.handler())
	server.Config = newHTTPServer(sender.handler())
	// Headers are read before the pause, so this bound only has to outlast a loaded runner sending them.
	server.Config.ReadHeaderTimeout = time.Second
	server.Config.IdleTimeout = 20 * time.Millisecond
	server.Start()
	defer server.Close()

	response, err := sealedDo(t.Context(), http.MethodGet, server.URL+"/store/stardew/"+key, transfer, tokenHandle("tok"), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	head := make([]byte, 1<<20)
	if _, err := io.ReadFull(response.Body, head); err != nil {
		t.Fatal(err)
	}
	// Longer than the request deadline, which must not cap the whole stream.
	time.Sleep(25 * time.Millisecond)
	rest, err := io.Copy(io.Discard, response.Body)
	if err != nil {
		t.Fatalf("read after the pause: %v", err)
	}
	if got := int64(len(head)) + rest; got < size {
		t.Fatalf("received %d bytes, want at least %d", got, size)
	}
}

func TestAGrantSlidesWithActivityAndExpiresWhenIdle(t *testing.T) {
	t.Parallel()
	s := NewService(Deps{})
	s.rememberGrant("tok", "stardew", []string{"k"}, nil)
	s.mu.Lock()
	grant := s.grants["tok"]
	grant.Expires = time.Now().Add(time.Second)
	s.grants["tok"] = grant
	s.mu.Unlock()
	if !s.grantAllows("tok", "stardew", "k") {
		t.Fatal("a live grant was refused")
	}
	s.mu.Lock()
	extended := s.grants["tok"].Expires
	s.mu.Unlock()
	if time.Until(extended) < transferTTL-time.Second {
		t.Fatalf("activity left %s on the grant, want about %s", time.Until(extended), transferTTL)
	}
	s.mu.Lock()
	grant.Expires = time.Now().Add(-time.Second)
	s.grants["tok"] = grant
	s.mu.Unlock()
	if s.grantAllows("tok", "stardew", "k") {
		t.Fatal("an idle grant still allowed a pull")
	}
}

func TestAFinishedPullEndsItsGrant(t *testing.T) {
	t.Parallel()
	r := sentRig(t)
	token := r.receiver.incoming[r.arrival.ID].Token
	if !r.sender.grantAllows(token, "stardew", store.NexusKey(7, 2)) {
		t.Fatal("the grant was not live before the pull")
	}
	if err := r.receiver.Transfer(t.Context(), r.arrival.ID); err != nil {
		t.Fatal(err)
	}
	if r.sender.grantAllows(token, "stardew", store.NexusKey(7, 2)) {
		t.Fatal("the grant outlived the pull")
	}
	// Running the pull again has nothing left to fetch.
	if err := r.receiver.Transfer(t.Context(), r.arrival.ID); err != nil {
		t.Fatalf("second pull: %v", err)
	}
}

// flakyStore serves keys' entries over /store/, dropping the connection mid-stream for the first drops[key] requests
// and answering 403 for the key named by refuse.
type flakyStore struct {
	entries map[string]string
	drops   map[string]int
	refuse  atomic.Value
	hits    map[string]*atomic.Int32
}

func (f *flakyStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	hit, ok := f.hits[key]
	if !ok {
		http.NotFound(w, r)
		return
	}
	n := int(hit.Add(1))
	if refused, _ := f.refuse.Load().(string); refused == key {
		http.Error(w, "no", http.StatusForbidden)
		return
	}
	if n <= f.drops[key] {
		w.Header().Set("Content-Length", "100000")
		_, _ = w.Write([]byte("partial"))
		return
	}
	if f.entries[key] == "" {
		http.NotFound(w, r)
		return
	}
	_ = writeTar(r.Context(), w, f.entries[key])
}

func fetchRig(t *testing.T, keys []string, drops map[string]int) (*Service, incomingTransfer, *flakyStore) {
	t.Helper()
	flaky := &flakyStore{entries: map[string]string{}, drops: drops, hits: map[string]*atomic.Int32{}}
	items := make([]transferItem, len(keys))
	for i, key := range keys {
		dir := entryDir(t, 100+i)
		flaky.entries[key] = dir
		flaky.hits[key] = new(atomic.Int32)
		items[i] = transferItem{Key: key, Package: "Mod" + key}
	}
	server, key := sealedStoreServer(t, flaky)
	receiver := NewService(Deps{Store: store.OpenAt(t.TempDir())})
	incoming := incomingTransfer{
		Peer: strings.TrimPrefix(server.URL, "http://"), Sender: "Desk", Game: "stardew", Token: "t", Key: key,
		Items: items, Expires: time.Now().Add(time.Hour),
	}
	receiver.incoming[1] = incoming
	return receiver, incoming, flaky
}

func TestAnEntryThatDropsTwiceIsRetried(t *testing.T) {
	t.Parallel()
	key := store.NexusKey(7, 1)
	receiver, incoming, flaky := fetchRig(t, []string{key}, map[string]int{key: 2})
	if _, err := receiver.fetchEntry(t.Context(), incoming, incoming.Items[0], 1, 0, 1, 0, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := flaky.hits[key].Load(); got != 3 {
		t.Fatalf("requests = %d, want 3", got)
	}
	if has, _ := receiver.storeHas("stardew", key); !has {
		t.Fatal("entry was not installed")
	}
}

func TestAnEntryThatKeepsDroppingFailsAfterThreeTries(t *testing.T) {
	t.Parallel()
	key := store.NexusKey(7, 1)
	receiver, incoming, flaky := fetchRig(t, []string{key}, map[string]int{key: 99})
	_, err := receiver.fetchEntry(t.Context(), incoming, incoming.Items[0], 1, 0, 1, 0, time.Now())
	if usererr.KindOf(err) != usererr.Network || flaky.hits[key].Load() != fetchAttempts {
		t.Fatalf("err = %v, requests = %d", err, flaky.hits[key].Load())
	}
}

func TestARefusedGrantIsNotRetriedAndARerunSkipsInstalledEntries(t *testing.T) {
	t.Parallel()
	a, b := store.NexusKey(7, 1), store.NexusKey(7, 2)
	receiver, _, flaky := fetchRig(t, []string{a, b}, nil)
	flaky.refuse.Store(b)
	err := receiver.Transfer(t.Context(), 1)
	var refused refusedError
	if !errors.As(err, &refused) || refused.status != http.StatusForbidden {
		t.Fatalf("first pull = %v, want a refusal", err)
	}
	if got := flaky.hits[b].Load(); got != 1 {
		t.Fatalf("refused entry was asked for %d times, want 1", got)
	}
	flaky.refuse.Store("")
	if err := receiver.Transfer(t.Context(), 1); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	if got := flaky.hits[a].Load(); got != 1 {
		t.Fatalf("installed entry was fetched %d times, want 1", got)
	}
}

func TestReceiveFailuresNameTheModAndTheCause(t *testing.T) {
	t.Parallel()
	item := transferItem{Package: "Cool Mod"}
	for _, tc := range []struct {
		err  error
		kind usererr.Kind
	}{
		{syscall.ENOSPC, usererr.DiskFull},
		{os.ErrPermission, usererr.Permission},
		{errors.New("boom"), usererr.Damaged},
	} {
		err := installError("install", item, "Desk", tc.err)
		if usererr.KindOf(err) != tc.kind || !strings.Contains(err.Error(), "could not install Cool Mod from Desk") {
			t.Errorf("%v: err = %v, kind %s", tc.err, err, usererr.KindOf(err))
		}
	}
}

func TestASilentSenderIsGivenUpOnAndRetried(t *testing.T) {
	t.Parallel()
	server, key := sealedStoreServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("partial"))
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	receiver := NewService(Deps{Store: store.OpenAt(t.TempDir())})
	receiver.receiveIdle = 50 * time.Millisecond
	var tries atomic.Int32
	receiver.fetchTried = func() { tries.Add(1) }
	incoming := incomingTransfer{Peer: strings.TrimPrefix(server.URL, "http://"), Sender: "Desk", Game: "stardew", Token: "t", Key: key}
	item := transferItem{Key: store.NexusKey(7, 1), Package: "Mod"}
	_, err := receiver.fetchEntry(t.Context(), incoming, item, 1, 0, 1, 0, time.Now())
	if usererr.KindOf(err) != usererr.Network || tries.Load() != fetchAttempts {
		t.Fatalf("err = %v, tries = %d, want a network error after %d tries", err, tries.Load(), fetchAttempts)
	}
}

func TestPeerClientDoesNotFollowRedirects(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("redirect followed with Authorization %q", r.Header.Get("Authorization"))
	}))
	defer elsewhere.Close()
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL, http.StatusFound)
	}))
	defer peer.Close()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, peer.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer x")
	resp, err := peerClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestABackupsStoreItemIsServedOnlyUnderAGrant(t *testing.T) {
	t.Parallel()
	senderStore := store.OpenAt(t.TempDir())
	dir := entryDir(t, 16)
	backed, sourced := store.NexusKey(7, 1), store.NexusKey(7, 2)
	if err := senderStore.AddBackupDir(t.Context(), "stardew", backed, dir); err != nil {
		t.Fatal(err)
	}
	if err := senderStore.AddDir(t.Context(), "stardew", sourced, dir); err != nil {
		t.Fatal(err)
	}
	sender := NewService(Deps{Store: senderStore})
	sender.rememberGrant("tok", "stardew", []string{backed, sourced}, nil)
	for key, want := range map[string]int{backed: http.StatusOK, sourced: http.StatusOK, store.NexusKey(7, 3): http.StatusForbidden} {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://mortar.test/store/stardew/"+key, nil)
		request.Header.Set("Authorization", "Bearer tok")
		response := httptest.NewRecorder()
		sender.handleStore(response, request)
		if response.Code != want {
			t.Errorf("%s served with %d, want %d", key, response.Code, want)
		}
	}
}

func TestExtractTarStopsAtTheSharesRemainingBudget(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "a.bin"), make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	var tarred bytes.Buffer
	if err := writeTar(t.Context(), &tarred, src); err != nil {
		t.Fatal(err)
	}
	var got int64
	if err := extractTar(t.Context(), bytes.NewReader(tarred.Bytes()), t.TempDir(), &got, 1024, func(int64) {}); err == nil {
		t.Fatal("an item past the share's remaining budget was unpacked")
	}
	if err := extractTar(t.Context(), bytes.NewReader(tarred.Bytes()), t.TempDir(), &got, maxShareBytes, func(int64) {}); err != nil {
		t.Fatalf("an item inside the budget was refused: %v", err)
	}
}

// The sender answers 404 for b, having no verified copy, and the pull must not fail on it.
func TestAnUnvouchedEntryIsLeftToItsSource(t *testing.T) {
	t.Parallel()
	a, b := store.NexusKey(7, 1), store.NexusKey(7, 2)
	receiver, _, flaky := fetchRig(t, []string{a, b}, nil)
	delete(flaky.entries, b)
	var last TransferProgress
	receiver.deps.Emit = func(_ string, data any) {
		if p, ok := data.(TransferProgress); ok {
			last = p
		}
	}
	if err := receiver.Transfer(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	if has, _ := receiver.storeHas("stardew", a); !has || flaky.hits[b].Load() != 1 {
		t.Fatalf("a installed = %v, requests for b = %d", has, flaky.hits[b].Load())
	}
	if !last.Done || last.Skipped != 1 {
		t.Fatalf("last progress = %+v, want one file skipped", last)
	}
	// The window asking again must not go back to a sender that has withdrawn its grant.
	if err := receiver.Transfer(t.Context(), 1); err != nil || flaky.hits[b].Load() != 1 {
		t.Fatalf("second Transfer: err = %v, requests for b = %d", err, flaky.hits[b].Load())
	}
}

func TestAFailedCopyCanBeRetriedAfterTheFirstWindow(t *testing.T) {
	t.Parallel()
	key := store.NexusKey(7, 1)
	receiver, incoming, flaky := fetchRig(t, []string{key}, nil)
	flaky.refuse.Store(key)
	// The window closes while the copy is still running.
	receiver.fetchTried = func() {
		receiver.mu.Lock()
		incoming.Expires = time.Now().Add(-time.Second)
		receiver.incoming[1] = incoming
		receiver.mu.Unlock()
	}
	if err := receiver.Transfer(t.Context(), 1); err == nil {
		t.Fatal("a refused file copied")
	}
	receiver.fetchTried = nil
	flaky.refuse.Store("")
	if err := receiver.Transfer(t.Context(), 1); err != nil {
		t.Fatalf("retry = %v", err)
	}
}

func TestASlowShareUploadOutlastsTheIdleDeadline(t *testing.T) {
	t.Parallel()
	s := NewService(Deps{})
	s.shareIdle = 300 * time.Millisecond
	server := httptest.NewServer(s.handler())
	defer server.Close()
	body, write := io.Pipe()
	go func() {
		for range 10 {
			time.Sleep(50 * time.Millisecond)
			_, _ = write.Write([]byte("x"))
		}
		_ = write.Close()
	}()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/share", body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	// 400 means the whole body was read and found not to be a share.
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d", response.StatusCode)
	}
}

func TestATricklingShareUploadIsCutOff(t *testing.T) {
	t.Parallel()
	s := NewService(Deps{})
	s.shareIdle, s.shareMax = 300*time.Millisecond, 500*time.Millisecond
	server := httptest.NewServer(s.handler())
	defer server.Close()
	body, write := io.Pipe()
	defer func() { _ = body.Close() }()
	go func() {
		// Never silent for the idle deadline, and never finished; closing body ends it.
		for {
			time.Sleep(50 * time.Millisecond)
			if _, err := write.Write([]byte("x")); err != nil {
				return
			}
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/share", body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err == nil {
		defer func() { _ = response.Body.Close() }()
		if response.StatusCode == http.StatusBadRequest {
			t.Fatal("the trickled body was read to its end")
		}
	}
	if ctx.Err() != nil {
		t.Fatal("the upload was not cut off")
	}
}

func TestTheEndingIsSentAgainWhenItDoesNotArrive(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	server, key := sealedStoreServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) == 1 {
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	incoming := incomingTransfer{Peer: strings.TrimPrefix(server.URL, "http://"), Token: "t", Key: key}
	NewService(Deps{}).reportOutgoing(t.Context(), incoming, outgoingReport{State: OutgoingDone})
	if got := hits.Load(); got != 2 {
		t.Fatalf("reports = %d, want 2", got)
	}
}

// Paths whose walk order differs from their byte order must still hash as the receiver hashes the folder.
func TestTheStreamEndsWithTheFoldersHash(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	if err := os.Mkdir(filepath.Join(src, "a"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a/b", "a.txt"} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var tarred bytes.Buffer
	if err := writeTar(t.Context(), &tarred, src); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	var got int64
	if err := extractTar(t.Context(), &tarred, out, &got, maxShareBytes, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	sent, err := os.ReadFile(filepath.Join(out, store.CompleteMarker))
	if err != nil {
		t.Fatal(err)
	}
	want, err := store.HashDir(src)
	if err != nil || string(sent) != want {
		t.Fatalf("sent %s, want %s (%v)", sent, want, err)
	}
}
