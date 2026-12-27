package lan

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"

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
	Sender string `json:"sender"`
	Total  int    `json:"total"`
}

func (s *Service) emitPreparing(p Preparing) {
	if s.deps.Emit != nil {
		s.deps.Emit(PreparingEvent, p)
	}
}

// announcePreparing is a courtesy: an older receiver has no such route, and the share goes ahead either way.
func (s *Service) announcePreparing(ctx context.Context, peerID, selfID, nonce string, session []byte, total int) {
	endpoint, err := shareEndpoint(peerID, preparingPath)
	if err != nil {
		return
	}
	body, err := json.Marshal(preparingRequest{Sender: s.deviceName(), Total: total})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, httpTimeout)
	defer cancel()
	resp, err := sealedDo(ctx, http.MethodPost, endpoint, session, "", bytes.NewReader(body), "application/json", senderHeader, selfID, nonceHeader, nonce)
	if err != nil {
		slog.Debug("lan: could not announce a share", "err", err)
		return
	}
	_ = resp.Body.Close()
}

func (s *Service) handlePreparing(w http.ResponseWriter, r *http.Request) {
	var request preparingRequest
	if err := json.NewDecoder(safefs.CapReader(r.Body, 4<<10)).Decode(&request); err != nil {
		http.Error(w, "invalid notice", http.StatusBadRequest)
		return
	}
	name := cleanName(request.Sender)
	slog.Info("lan: a share is being prepared", "sender", name, "files", request.Total)
	s.emitPreparing(Preparing{Peer: name, Incoming: true, Total: max(0, request.Total)})
	w.WriteHeader(http.StatusNoContent)
}
