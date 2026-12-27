package lan

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// matchSink is an Emit that queues the requests to pair a computer is asked to show.
func matchSink() (chan Match, func(string, any)) {
	asked := make(chan Match, maxMatchAsks)
	return asked, func(_ string, data any) {
		if match, ok := data.(Match); ok {
			asked <- match
		}
	}
}

func TestMatchingNumbersPairsBothWithoutACode(t *testing.T) {
	t.Parallel()
	asked, emit := matchSink()
	host, hostAddr := pairedService(t, nil, emit)
	asker, _ := pairedService(t, nil, nil)
	mine, err := asker.AskPair(t.Context(), hostAddr)
	if err != nil {
		t.Fatal(err)
	}
	theirs := <-asked
	if mine.Number != theirs.Number || len(mine.Number) != 7 {
		t.Fatalf("numbers %q and %q must match", mine.Number, theirs.Number)
	}
	approved := make(chan error, 1)
	go func() { approved <- asker.ApprovePair(t.Context(), mine.ID) }()
	if len(pairedIDs(t, host)) != 0 {
		t.Fatal("paired before the asked person approved")
	}
	if err := host.ApprovePair(t.Context(), theirs.ID); err != nil {
		t.Fatal(err)
	}
	if err := <-approved; err != nil {
		t.Fatal(err)
	}
	hostID, _ := host.book.self()
	askerID, _ := asker.book.self()
	if key := asker.book.key(hostID); len(key) != 32 || !bytes.Equal(key, host.book.key(askerID)) {
		t.Fatal("both computers must hold the same key")
	}
}

func TestADeclinedMatchPairsNeitherAndStopsFurtherPrompts(t *testing.T) {
	t.Parallel()
	asked, emit := matchSink()
	host, hostAddr := pairedService(t, nil, emit)
	asker, _ := pairedService(t, nil, nil)
	mine, err := asker.AskPair(t.Context(), hostAddr)
	if err != nil {
		t.Fatal(err)
	}
	if err := host.DeclinePair(t.Context(), (<-asked).ID); err != nil {
		t.Fatal(err)
	}
	if err := asker.ApprovePair(t.Context(), mine.ID); err == nil {
		t.Fatal("a declined request paired")
	}
	if len(pairedIDs(t, host)) != 0 || len(pairedIDs(t, asker)) != 0 {
		t.Fatal("a declined request left a pairing behind")
	}
	if _, err := asker.AskPair(t.Context(), hostAddr); err == nil || len(asked) != 0 {
		t.Fatal("a declined computer raised another prompt")
	}
}

func TestAWithdrawnMatchEndsThePrompt(t *testing.T) {
	t.Parallel()
	asked, emit := matchSink()
	host, hostAddr := pairedService(t, nil, emit)
	asker, _ := pairedService(t, nil, nil)
	mine, err := asker.AskPair(t.Context(), hostAddr)
	if err != nil {
		t.Fatal(err)
	}
	theirs := <-asked
	if err := asker.DeclinePair(t.Context(), mine.ID); err != nil {
		t.Fatal(err)
	}
	if err := host.ApprovePair(t.Context(), theirs.ID); err == nil || len(pairedIDs(t, host)) != 0 {
		t.Fatal("a withdrawn request still paired")
	}
}

// A computer in the middle that shows each side its own card cannot make the numbers agree, and one that changes its
// card after seeing the other's is refused.
func TestACardChangedAfterTheCommitmentIsRefused(t *testing.T) {
	t.Parallel()
	asked, emit := matchSink()
	host, _ := pairedService(t, nil, emit)
	asker, _ := pairedService(t, nil, nil)
	inner := host.handler()
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == matchRevealPath {
			var req matchRevealRequest
			if !readJSON(w, r, &req) {
				return
			}
			req.Card.Name = "Someone else"
			forged := httptest.NewRecorder()
			writeJSON(forged, req)
			next, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, r.URL.Path, forged.Body)
			next.RemoteAddr = r.RemoteAddr
			next.Header.Set("Content-Type", "application/json")
			r = next
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(relay.Close)
	if _, err := asker.AskPair(t.Context(), strings.TrimPrefix(relay.URL, "http://")); err == nil || len(asked) != 0 {
		t.Fatalf("a changed card raised a prompt (err %v)", err)
	}
}
