package lan

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"sync/atomic"
	"time"

	"github.com/Rethunk-Tech/go-safefs"
)

const (
	// PreparingEvent says a share is being readied, before anything has arrived: on the sender with a count, on
	// the receiver with the sender's name.
	PreparingEvent = "lan:preparing"
	preparingPath  = "/preparing"
)

// Preparing is a share a paired computer is still hashing.
type Preparing struct {
	Peer     string `json:"peer"`
	Incoming bool   `json:"incoming"`
	Current  int    `json:"current"`
	Total    int    `json:"total"`
}

type preparingRequest struct {
	Sender string   `json:"sender"`
	Game   string   `json:"game"`
	Keys   []string `json:"keys"`
	// Current and Total, sent without Keys, report how far the hashing is.
	Current int `json:"current,omitempty"`
	Total   int `json:"total,omitempty"`
}

// reportEvery is how often the receiver hears how far the sender's hashing is.
const reportEvery = 2 * time.Second

// preparingReply names the listed entries the receiver lacks, the only ones worth hashing.
type preparingReply struct {
	Missing []string `json:"missing"`
}

func (s *Service) emitPreparing(p Preparing) {
	if s.deps.Emit != nil {
		s.deps.Emit(PreparingEvent, p)
	}
}

// announcePreparing tells the receiver a share is coming and returns the items it lacks. An older receiver has no
// such route, so any failure means all of them.
func (s *Service) announcePreparing(ctx context.Context, peerID, selfID, nonce string, session []byte, game string, items []transferItem) []transferItem {
	endpoint, err := shareEndpoint(peerID, preparingPath)
	if err != nil {
		return items
	}
	request := preparingRequest{Sender: s.deviceName(), Game: game}
	for _, item := range items {
		request.Keys = append(request.Keys, item.Key)
	}
	body, err := json.Marshal(request)
	if err != nil {
		return items
	}
	ctx, cancel := context.WithTimeout(ctx, httpTimeout)
	defer cancel()
	resp, err := sealedDo(ctx, http.MethodPost, endpoint, session, "", bytes.NewReader(body), "application/json", senderHeader, selfID, nonceHeader, nonce)
	if err != nil {
		slog.Debug("lan: could not announce a share", "err", err)
		return items
	}
	defer func() { _ = resp.Body.Close() }()
	var reply preparingReply
	if resp.StatusCode != http.StatusOK || json.NewDecoder(safefs.CapReader(resp.Body, 1<<20)).Decode(&reply) != nil {
		return items
	}
	missing := make(map[string]bool, len(reply.Missing))
	for _, key := range reply.Missing {
		missing[key] = true
	}
	return slices.DeleteFunc(slices.Clone(items), func(item transferItem) bool { return !missing[item.Key] })
}

// reportPreparing tells the receiver the count now and every reportEvery until ctx ends. Each report needs its own
// handshake, the last one's nonce being spent.
func (s *Service) reportPreparing(ctx context.Context, peerID string, total int, done *atomic.Int64) {
	tick := time.NewTicker(reportEvery)
	defer tick.Stop()
	for {
		hello, _, session, err := s.handshake(ctx, peerID)
		if err == nil && session != nil {
			err = s.postPreparing(ctx, peerID, hello.Nonce, session, preparingRequest{Sender: s.deviceName(), Current: int(done.Load()), Total: total})
		}
		if err != nil {
			slog.Debug("lan: could not report a share's progress", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Service) postPreparing(ctx context.Context, peerID, nonce string, session []byte, request preparingRequest) error {
	endpoint, err := shareEndpoint(peerID, preparingPath)
	if err != nil {
		return err
	}
	selfID, err := s.book.self()
	if err != nil {
		return err
	}
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, httpTimeout)
	defer cancel()
	resp, err := sealedDo(ctx, http.MethodPost, endpoint, session, "", bytes.NewReader(body), "application/json", senderHeader, selfID, nonceHeader, nonce)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

func (s *Service) handlePreparing(w http.ResponseWriter, r *http.Request) {
	var request preparingRequest
	if err := json.NewDecoder(safefs.CapReader(r.Body, 1<<20)).Decode(&request); err != nil {
		http.Error(w, "invalid notice", http.StatusBadRequest)
		return
	}
	name := cleanName(request.Sender)
	if len(request.Keys) == 0 && request.Total > 0 {
		s.emitPreparing(Preparing{Peer: name, Incoming: true, Current: min(max(0, request.Current), request.Total), Total: request.Total})
		w.WriteHeader(http.StatusNoContent)
		return
	}
	reply := preparingReply{Missing: []string{}}
	for _, key := range request.Keys {
		// As in Transfer, an entry whose presence cannot be read is not pulled.
		if s.deps.Store == nil {
			reply.Missing = append(reply.Missing, key)
		} else if has, err := s.storeHas(request.Game, key); err == nil && !has {
			reply.Missing = append(reply.Missing, key)
		}
	}
	slog.Info("lan: a share is being prepared", "sender", name, "files", len(request.Keys), "missing", len(reply.Missing))
	s.emitPreparing(Preparing{Peer: name, Incoming: true, Total: len(reply.Missing)})
	writeJSON(w, reply)
}
