package lan

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"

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
}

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

func (s *Service) handlePreparing(w http.ResponseWriter, r *http.Request) {
	var request preparingRequest
	if err := json.NewDecoder(safefs.CapReader(r.Body, 1<<20)).Decode(&request); err != nil {
		http.Error(w, "invalid notice", http.StatusBadRequest)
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
	name := cleanName(request.Sender)
	slog.Info("lan: a share is being prepared", "sender", name, "files", len(request.Keys), "missing", len(reply.Missing))
	s.emitPreparing(Preparing{Peer: name, Incoming: true, Total: len(reply.Missing)})
	writeJSON(w, reply)
}
