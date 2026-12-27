package syncsvc

import (
	"context"
	"log/slog"

	"github.com/Rethunk-Tech/mortar/internal/game"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/share"
	"github.com/Rethunk-Tech/mortar/internal/sharesvc"
)

// profileStore is the part of the profile store the sync uses.
type profileStore interface {
	List(game string) ([]profile.Profile, error)
	Create(game, name string) (profile.Profile, error)
	Delete(game, id string) error
}

// Shares is the part of the share service the sync uses: the .mortar export and the import that makes a profile match.
type Shares interface {
	ExportBytes(game, profileID string, include share.Include) ([]byte, []string, error)
	PreviewPayload(ctx context.Context, game, profileID string, data []byte) (sharesvc.Preview, error)
	Replace(ctx context.Context, game, session, profileID string, exclude []string, asIs, withCode bool) (sharesvc.Result, error)
}

// AppSource is the Source over the app's profiles and share service.
type AppSource struct {
	profiles profileStore
	shares   Shares
}

// NewSource is the Source over the app's profiles and share service.
func NewSource(profiles *profile.Store, shares *sharesvc.Service) *AppSource {
	return &AppSource{profiles: profiles, shares: shares}
}

func (*AppSource) Games() []string { return game.Implemented() }

func (a *AppSource) Profiles(gameID string) ([]Ref, error) {
	all, err := a.profiles.List(gameID)
	if err != nil {
		return nil, err
	}
	out := make([]Ref, 0, len(all))
	for _, p := range all {
		if p.Error == "" {
			out = append(out, Ref{Game: gameID, ID: p.ID, Name: p.Name, Updated: p.Updated})
		}
	}
	return out, nil
}

// Export carries the profile as it is: the other machine is the same player's, and a payload without its switched-off
// mods would remove them there and, written back, here.
func (a *AppSource) Export(gameID, id string) ([]byte, error) {
	b, skipped, err := a.shares.ExportBytes(gameID, id, share.OwnInclude())
	if len(skipped) > 0 {
		slog.Warn("sync: settings files left out (too large or an unusual name)", "game", gameID, "profile", id, "files", skipped)
	}
	return b, err
}

func (a *AppSource) Create(gameID, name string) (string, error) {
	p, err := a.profiles.Create(gameID, name)
	return p.ID, err
}

func (a *AppSource) Delete(gameID, id string) error { return a.profiles.Delete(gameID, id) }

func (a *AppSource) Preview(ctx context.Context, gameID, id string, payload []byte) (Diff, error) {
	pv, err := a.shares.PreviewPayload(ctx, gameID, id, payload)
	if err != nil {
		return Diff{}, err
	}
	d := Diff{Add: []string{}, Remove: append([]string{}, pv.Replace.Remove...), Unavailable: []string{}}
	for _, m := range pv.Mods {
		switch m.State {
		case sharesvc.StateInstalled:
		case sharesvc.StateUnavailable:
			d.Unavailable = append(d.Unavailable, m.Name)
		default:
			d.Add = append(d.Add, m.Name)
		}
	}
	return d, nil
}

func (a *AppSource) Apply(ctx context.Context, gameID, id string, payload []byte) error {
	pv, err := a.shares.PreviewPayload(ctx, gameID, id, payload)
	if err != nil {
		return err
	}
	_, err = a.shares.Replace(ctx, gameID, pv.Session, id, nil, false, false)
	return err
}
