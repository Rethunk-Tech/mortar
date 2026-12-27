package lan

import (
	"context"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"
)

// Matching pairs two computers without a code: one asks, both screens show the same six-digit number, and each person
// says it matches.
//
// Construction: X25519 with a commitment. The asker commits to its card (id, name, public key, nonce) before it sees
// the other card, then reveals it; the number is a hash of both cards. Whoever sits between the two must fix its own
// cards before it learns the ones they answer, so its numbers agree with a chance of one in a million per prompt, and
// a person has to accept each prompt. Neither side stores a key until its own person accepted and the other side
// proved, under a key only the two hold, that its person did too.
const (
	matchProtocol   = "mortar-lan-match-v1"
	matchAskPath    = "/pair/v2/ask"
	matchRevealPath = "/pair/v2/reveal"
	matchPath       = "/pair/v2/match"

	matchTTL       = 2 * time.Minute
	matchRevealTTL = 10 * time.Second
	matchPoll      = time.Second
	// maxMatchOpenings bounds asks that never revealed their card.
	maxMatchOpenings = 8
	// maxMatchAsks is how many prompts one computer may raise here in each lockout window; declining one spends them all.
	maxMatchAsks = 5

	// MatchEvent asks the window to show another computer's request to pair.
	MatchEvent = "lan:match"
	// MatchEndedEvent carries the id of a request that is over.
	MatchEndedEvent = "lan:match-ended"
)

var (
	errMatchOver     = errors.New("the request to pair is over; ask again")
	errMatchDeclined = errors.New("the other computer declined or did not answer")
)

// Match is a request to pair as both screens show it.
type Match struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Number string `json:"number"`
}

type matchCard struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Key   []byte `json:"key"`
	Nonce []byte `json:"nonce"`
}

func (c matchCard) valid() bool {
	return c.ID != "" && len(c.ID) <= 128 && len(c.Name) <= 255 && len(c.Nonce) == 32
}

func (c matchCard) fields() [][]byte {
	return [][]byte{[]byte(c.ID), []byte(c.Name), c.Key, c.Nonce}
}

func (c matchCard) commitment() []byte { return matchHash("commit", c.fields()...) }

// matchHash hashes the fields with their lengths, so no two field lists share an encoding.
func matchHash(use string, fields ...[]byte) []byte {
	h := sha256.New()
	for _, field := range append([][]byte{[]byte(matchProtocol), []byte(use)}, fields...) {
		_ = binary.Write(h, binary.BigEndian, uint64(len(field)))
		h.Write(field)
	}
	return h.Sum(nil)
}

type matchAskRequest struct {
	Commit []byte `json:"commit"`
}

type matchAskResponse struct {
	Session string    `json:"session"`
	Card    matchCard `json:"card"`
}

type matchRevealRequest struct {
	Session string    `json:"session"`
	Card    matchCard `json:"card"`
}

type matchRequest struct {
	Session string `json:"session"`
	Proof   []byte `json:"proof"`
	Cancel  bool   `json:"cancel"`
}

// matchResponse is empty while the other person has not answered yet.
type matchResponse struct {
	Proof []byte `json:"proof"`
}

// matchOpening is an ask whose card is still hidden.
type matchOpening struct {
	commit  []byte
	card    matchCard
	private *ecdh.PrivateKey
	remote  string
	expires time.Time
}

// matchRun is one request both cards are known for. address is set on the asking side only.
type matchRun struct {
	Match
	peer            PairedPeer
	key, proofKey   []byte
	address, remote string
	// approved is this computer's person, confirmed the other one's; paired is set once the key is stored.
	approved, confirmed, paired bool
	done                        chan struct{}
	err                         error
}

func (r *matchRun) proof(use string) []byte {
	mac := hmac.New(sha256.New, r.proofKey)
	mac.Write([]byte(use))
	return mac.Sum(nil)
}

type matchState struct {
	mu       sync.Mutex
	openings map[string]matchOpening
	runs     map[string]*matchRun
	asks     map[string][]time.Time
}

func (s *Service) newMatchCard() (matchCard, *ecdh.PrivateKey, error) {
	id, err := s.book.self()
	if err != nil {
		return matchCard{}, nil, err
	}
	private, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return matchCard{}, nil, err
	}
	nonce := make([]byte, 32)
	_, _ = rand.Read(nonce)
	return matchCard{ID: id, Name: cleanName(s.deviceName()), Key: private.PublicKey().Bytes(), Nonce: nonce}, private, nil
}

func newMatchRun(session string, private *ecdh.PrivateKey, asker, asked, other matchCard) (*matchRun, error) {
	public, err := ecdh.X25519().NewPublicKey(other.Key)
	if err != nil {
		return nil, err
	}
	shared, err := private.ECDH(public)
	if err != nil {
		return nil, err
	}
	cards := slices.Concat(asker.fields(), asked.fields())
	transcript := matchHash("keys", cards...)
	key, err := hkdf.Key(sha256.New, shared, transcript, "mortar-lan-peer-key", 32)
	if err != nil {
		return nil, err
	}
	proofKey, err := hkdf.Key(sha256.New, shared, transcript, "mortar-lan-match-proof", 32)
	if err != nil {
		return nil, err
	}
	number := binary.BigEndian.Uint64(matchHash("number", cards...)) % 1_000_000
	name := cleanName(other.Name)
	return &matchRun{
		ID: session, Name: name, Number: fmt.Sprintf("%03d %03d", number/1000, number%1000),
		peer:     PairedPeer{ID: other.ID, Name: name},
		key:      key,
		proofKey: proofKey,
		done:     make(chan struct{}),
	}, nil
}

// addMatchLocked keeps run until it ends or matchTTL passes.
func (s *Service) addMatchLocked(run *matchRun) {
	if s.match.runs == nil {
		s.match.runs = map[string]*matchRun{}
	}
	s.match.runs[run.ID] = run
	time.AfterFunc(matchTTL, func() {
		s.match.mu.Lock()
		defer s.match.mu.Unlock()
		s.endMatchLocked(run, errMatchDeclined)
	})
}

// endMatchLocked drops run and wakes whoever waits on it.
func (s *Service) endMatchLocked(run *matchRun, err error) {
	if s.match.runs[run.ID] != run {
		return
	}
	delete(s.match.runs, run.ID)
	if run.paired {
		return
	}
	run.err = err
	close(run.done)
	if s.deps.Emit != nil {
		s.deps.Emit(MatchEndedEvent, run.ID)
	}
}

// AskPair asks the computer at address (host:port) to pair and returns the number both screens show.
func (s *Service) AskPair(ctx context.Context, address string) (Match, error) {
	if err := s.ensureStarted(ctx); err != nil {
		return Match{}, err
	}
	card, private, err := s.newMatchCard()
	if err != nil {
		return Match{}, err
	}
	var answer matchAskResponse
	if err := s.postJSON(ctx, address, matchAskPath, matchAskRequest{Commit: card.commitment()}, &answer); err != nil {
		return Match{}, err
	}
	if !answer.Card.valid() || answer.Session == "" {
		return Match{}, errors.New("the other computer sent an invalid pairing reply")
	}
	if err := s.book.checkNew(answer.Card.ID); err != nil {
		return Match{}, err
	}
	run, err := newMatchRun(answer.Session, private, card, answer.Card, answer.Card)
	if err != nil {
		return Match{}, errors.New("the other computer sent an invalid pairing reply")
	}
	run.address = address
	if err := s.postJSON(ctx, address, matchRevealPath, matchRevealRequest{Session: answer.Session, Card: card}, nil); err != nil {
		return Match{}, err
	}
	s.match.mu.Lock()
	defer s.match.mu.Unlock()
	if s.match.runs[run.ID] != nil {
		return Match{}, errors.New("the other computer sent an invalid pairing reply")
	}
	s.addMatchLocked(run)
	return run.Match, nil
}

// ApprovePair records that this computer's person saw the same number, and returns once both sides are paired.
func (s *Service) ApprovePair(ctx context.Context, id string) error {
	s.match.mu.Lock()
	run := s.match.runs[id]
	if run == nil {
		s.match.mu.Unlock()
		return errMatchOver
	}
	run.approved = true
	if run.address == "" {
		s.finishMatchLocked(run)
	}
	s.match.mu.Unlock()
	if run.address != "" {
		return s.confirmMatch(ctx, run)
	}
	select {
	case <-run.done:
		return run.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// finishMatchLocked stores the key on the asked side once both people approved.
func (s *Service) finishMatchLocked(run *matchRun) {
	if !run.approved || !run.confirmed || run.paired {
		return
	}
	if err := s.book.add(run.peer, run.key); err != nil {
		s.endMatchLocked(run, err)
		return
	}
	// The run stays until it expires, so an asker that lost the answer can fetch it again.
	run.paired = true
	close(run.done)
	if s.deps.Emit != nil {
		s.deps.Emit(PairedEvent, run.peer)
	}
}

// confirmMatch tells the asked computer this side approved, until its person has too.
func (s *Service) confirmMatch(ctx context.Context, run *matchRun) error {
	for {
		var answer matchResponse
		err := s.postJSON(ctx, run.address, matchPath, matchRequest{Session: run.ID, Proof: run.proof("asker")}, &answer)
		// A lost answer may be the one that said yes, so only the other computer's own refusal ends the wait.
		if _, lost := errors.AsType[*url.Error](err); err != nil && !lost {
			s.match.mu.Lock()
			s.endMatchLocked(run, errMatchDeclined)
			s.match.mu.Unlock()
			return errMatchDeclined
		}
		if err == nil && hmac.Equal(answer.Proof, run.proof("asked")) {
			return s.storeAsker(run)
		}
		select {
		case <-run.done:
			return run.err
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(matchPoll):
		}
	}
}

func (s *Service) storeAsker(run *matchRun) error {
	s.match.mu.Lock()
	defer s.match.mu.Unlock()
	if s.match.runs[run.ID] != run {
		return run.err
	}
	if err := s.book.add(run.peer, run.key); err != nil {
		s.endMatchLocked(run, err)
		return err
	}
	run.paired = true
	close(run.done)
	delete(s.match.runs, run.ID)
	if s.deps.Emit != nil {
		s.deps.Emit(PairedEvent, run.peer)
	}
	return nil
}

// DeclinePair refuses or withdraws a request to pair.
func (s *Service) DeclinePair(ctx context.Context, id string) error {
	s.match.mu.Lock()
	run := s.match.runs[id]
	if run == nil {
		s.match.mu.Unlock()
		return nil
	}
	s.endMatchLocked(run, errMatchOver)
	if run.address == "" {
		now := time.Now()
		s.match.asks[run.remote] = slices.Repeat([]time.Time{now}, maxMatchAsks)
	}
	s.match.mu.Unlock()
	if run.address == "" {
		return nil
	}
	return s.postJSON(ctx, run.address, matchPath, matchRequest{Session: id, Proof: run.proof("cancel"), Cancel: true}, nil)
}

// matchAllowedLocked counts an ask from remote and reports whether it may go on.
func (s *Service) matchAllowedLocked(remote string, now time.Time) bool {
	for from, asks := range s.match.asks {
		asks = slices.DeleteFunc(asks, func(at time.Time) bool { return now.Sub(at) > lockout })
		if len(asks) == 0 {
			delete(s.match.asks, from)
		} else {
			s.match.asks[from] = asks
		}
	}
	if len(s.match.asks[remote]) >= maxMatchAsks {
		return false
	}
	if s.match.asks == nil {
		s.match.asks = map[string][]time.Time{}
	}
	s.match.asks[remote] = append(s.match.asks[remote], now)
	return true
}

func (s *Service) handleMatchAsk(w http.ResponseWriter, r *http.Request) {
	var req matchAskRequest
	if !readJSON(w, r, &req) {
		return
	}
	if len(req.Commit) != sha256.Size {
		http.Error(w, "invalid pairing request", http.StatusBadRequest)
		return
	}
	card, private, err := s.newMatchCard()
	if err != nil {
		http.Error(w, "could not start pairing", http.StatusInternalServerError)
		return
	}
	now, remote := time.Now(), quotaPeer(remotePeer(r))
	s.match.mu.Lock()
	defer s.match.mu.Unlock()
	for id, opening := range s.match.openings {
		if now.After(opening.expires) {
			delete(s.match.openings, id)
		}
	}
	if len(s.match.openings) >= maxMatchOpenings {
		http.Error(w, "pairing is busy", http.StatusTooManyRequests)
		return
	}
	if !s.matchAllowedLocked(remote, now) {
		http.Error(w, "too many requests to pair from this computer; try again later, or use a code", http.StatusTooManyRequests)
		return
	}
	if s.match.openings == nil {
		s.match.openings = map[string]matchOpening{}
	}
	session := randomToken()
	s.match.openings[session] = matchOpening{commit: req.Commit, card: card, private: private, remote: remote, expires: now.Add(matchRevealTTL)}
	writeJSON(w, matchAskResponse{Session: session, Card: card})
}

func (s *Service) handleMatchReveal(w http.ResponseWriter, r *http.Request) {
	var req matchRevealRequest
	if !readJSON(w, r, &req) {
		return
	}
	s.match.mu.Lock()
	defer s.match.mu.Unlock()
	opening, ok := s.match.openings[req.Session]
	if !ok || opening.remote != quotaPeer(remotePeer(r)) || time.Now().After(opening.expires) {
		http.Error(w, "pairing session expired", http.StatusForbidden)
		return
	}
	delete(s.match.openings, req.Session)
	if !req.Card.valid() || !hmac.Equal(req.Card.commitment(), opening.commit) {
		http.Error(w, "invalid pairing request", http.StatusBadRequest)
		return
	}
	for _, run := range s.match.runs {
		if !run.paired {
			http.Error(w, "that computer is already answering a request to pair", http.StatusTooManyRequests)
			return
		}
	}
	if err := s.book.checkNew(req.Card.ID); err != nil {
		pairSaveError(w, err)
		return
	}
	run, err := newMatchRun(req.Session, opening.private, req.Card, opening.card, req.Card)
	if err != nil {
		http.Error(w, "invalid pairing request", http.StatusBadRequest)
		return
	}
	run.remote = opening.remote
	s.addMatchLocked(run)
	if s.deps.Emit != nil {
		s.deps.Emit(MatchEvent, run.Match)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleMatch(w http.ResponseWriter, r *http.Request) {
	var req matchRequest
	if !readJSON(w, r, &req) {
		return
	}
	s.match.mu.Lock()
	defer s.match.mu.Unlock()
	run := s.match.runs[req.Session]
	if run == nil || run.address != "" || run.remote != quotaPeer(remotePeer(r)) {
		http.Error(w, "the request to pair was declined or is over", http.StatusForbidden)
		return
	}
	use := "asker"
	if req.Cancel {
		use = "cancel"
	}
	if !hmac.Equal(req.Proof, run.proof(use)) {
		http.Error(w, "invalid pairing request", http.StatusForbidden)
		return
	}
	if req.Cancel {
		// The asker never stored a key, so one stored here would be a pairing only this side has.
		if run.paired {
			if err := s.book.remove(run.peer.ID); err != nil {
				http.Error(w, "could not undo the pairing", http.StatusInternalServerError)
				return
			}
		}
		s.endMatchLocked(run, errMatchDeclined)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	run.confirmed = true
	s.finishMatchLocked(run)
	var answer matchResponse
	if run.paired {
		answer.Proof = run.proof("asked")
	}
	writeJSON(w, answer)
}
