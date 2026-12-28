package sharesvc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/Rethunk-Tech/go-httpkit"
	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/hostedlink"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
)

const defaultShareAPIBase = "https://mortar.rethunk.tech"

// apiBaseURL is the hosted share API origin. Tests replace it with an httptest server.
var apiBaseURL = defaultShareAPIBase

const maxShareAPIBody = 64<<10 + 2048

type shareAPIResponse struct {
	Code    string `json:"code"`
	Version int    `json:"version"`
	Game    string `json:"game"`
	Payload string `json:"payload"`
}

func fetchSharePayload(ctx context.Context, route shortRoute) (string, error) {
	path := "/api/shares/" + route.code
	if route.version > 0 {
		path += "/" + strconv.Itoa(route.version)
	}
	ctx, cancel := context.WithTimeout(ctx, hostedlink.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBaseURL+path, nil)
	if err != nil {
		return "", usererr.New(usererr.Network, "offline")
	}
	raw, err := httpkit.DoCapped(http.DefaultClient, req, maxShareAPIBody, nil)
	switch {
	case errors.Is(err, httpkit.ErrNotFound):
		return "", usererr.New(usererr.NotFound, "unknown or expired share code")
	case errors.Is(err, safefs.ErrTooLarge):
		return "", usererr.Wrap(usererr.Damaged, err)
	case err != nil:
		return "", usererr.Wrap(usererr.KindOf(err), err)
	}
	var body shareAPIResponse
	if err := json.Unmarshal(raw, &body); err != nil || body.Payload == "" {
		return "", usererr.Wrap(usererr.Damaged, errors.New("share payload could not be read"))
	}
	return body.Payload, nil
}
