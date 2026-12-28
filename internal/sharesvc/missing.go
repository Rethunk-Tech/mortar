package sharesvc

import (
	"cmp"
	"encoding/base64"
	"fmt"
	"slices"
	"strconv"

	"github.com/Rethunk-Tech/mortar/internal/share"
)

// Reconciled is what a sent profile has that the profile imported from it does not.
type Reconciled struct {
	// Missing were sent and are not in the profile; LeftOut never left the sender.
	Missing []string `json:"missing"`
	LeftOut []string `json:"leftOut"`
}

// Missing compares the profile with the base64 .mortar payload it was imported from.
func (s *Service) Missing(game, profileID, encoded string) (Reconciled, error) {
	data, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil {
		return Reconciled{}, unreadable(fmt.Errorf("%w: invalid payload", share.ErrBadFile))
	}
	sent, err := share.ReadBytes(data)
	if err != nil {
		return Reconciled{}, unreadable(err)
	}
	p, err := s.find(game, profileID)
	if err != nil {
		return Reconciled{}, err
	}
	out := Reconciled{Missing: []string{}, LeftOut: append([]string{}, sent.LeftOut...)}
	for _, r := range sent.Entries {
		if !slices.ContainsFunc(p.Entries, r.MatchesEntry) {
			out.Missing = append(out.Missing, cmp.Or(r.Title, r.LocalName, r.Package, r.GitHub, "Nexus mod "+strconv.Itoa(r.ModID)))
		}
	}
	return out, nil
}
