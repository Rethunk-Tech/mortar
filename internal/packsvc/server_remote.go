package packsvc

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"

	"github.com/Rethunk-Tech/mortar/internal/components"
	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/remotedeploy"
	"github.com/Rethunk-Tech/mortar/internal/secret"
	"github.com/Rethunk-Tech/mortar/internal/serverargs"
)

// The remote host's settings sit in the profile's server.json beside the launch settings, under these keys. The
// password is in the keyring, never in that file.
const (
	remHost  = "remote.host"
	remPort  = "remote.port"
	remProto = "remote.protocol"
	remUser  = "remote.user"
	remPath  = "remote.path"
	remPin   = "remote.pin"
)

func remotePasswordKey(game, profile string) string { return "remote-deploy/" + game + "/" + profile }

// RemoteForm is the remote host's settings as the form shows them; the password never leaves the keyring.
type RemoteForm struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Protocol    string `json:"protocol"`
	Username    string `json:"username"`
	Path        string `json:"path"`
	PasswordSet bool   `json:"passwordSet"`
	Pinned      bool   `json:"pinned"`
}

// RemoteInput is a saved form; an empty Password keeps the stored one.
type RemoteInput struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
	Username string `json:"username"`
	Path     string `json:"path"`
	Password string `json:"password"`
}

// RemoteTrust asks the user to accept a host's key or certificate. Changed means a different one was accepted before.
type RemoteTrust struct {
	Fingerprint string `json:"fingerprint"`
	Changed     bool   `json:"changed"`
}

// RemoteProgressEvent carries RemoteProgress while DeployRemote runs.
const RemoteProgressEvent = "remotedeploy:progress"

// RemoteProgress is the files finished of the total and the one just finished.
type RemoteProgress struct {
	Done  int    `json:"done"`
	Total int    `json:"total"`
	Path  string `json:"path"`
}

// RemoteOutcome is the answer to a test, preview or deploy: Trust is set when the host is not trusted yet and nothing
// else was done; otherwise Plan says what would change or did.
type RemoteOutcome struct {
	Trust *RemoteTrust      `json:"trust"`
	Plan  remotedeploy.Plan `json:"plan"`
}

func (s *Service) remoteDir(gameID, profileID string) (string, error) {
	info, ok := components.Game(gameID)
	if !ok || info.Server == nil {
		return "", fmt.Errorf("%s is not a dedicated server", gameID)
	}
	return s.Profiles.ProfileDir(gameID, profileID)
}

// RemoteSettings reads the remote host form for the profile.
func (s *Service) RemoteSettings(gameID, profileID string) (RemoteForm, error) {
	dir, err := s.remoteDir(gameID, profileID)
	if err != nil {
		return RemoteForm{}, err
	}
	v := serverargs.Load(dir)
	port, _ := strconv.Atoi(v[remPort])
	_, perr := secret.Get(remotePasswordKey(gameID, profileID))
	return RemoteForm{
		Host: v[remHost], Port: port, Protocol: v[remProto], Username: v[remUser], Path: v[remPath],
		PasswordSet: perr == nil, Pinned: v[remPin] != "",
	}, nil
}

func saveRemote(dir string, mutate func(map[string]string)) error {
	v := serverargs.Load(dir)
	mutate(v)
	return datadir.WriteJSON(filepath.Join(dir, serverargs.File), v)
}

// SetRemoteSettings saves the remote host form. Changing the host, port or protocol drops the pinned key, since it
// belonged to the old host.
func (s *Service) SetRemoteSettings(gameID, profileID string, in RemoteInput) error {
	dir, err := s.remoteDir(gameID, profileID)
	if err != nil {
		return err
	}
	if in.Protocol != remotedeploy.SFTP && in.Protocol != remotedeploy.FTPS {
		return errors.New("the protocol must be sftp or ftps")
	}
	if in.Port < 1 || in.Port > 65535 {
		return errors.New("the port must be between 1 and 65535")
	}
	if in.Password != "" {
		if err := secret.Set(remotePasswordKey(gameID, profileID), in.Password); err != nil {
			return err
		}
	}
	return saveRemote(dir, func(v map[string]string) {
		if v[remHost] != in.Host || v[remPort] != strconv.Itoa(in.Port) || v[remProto] != in.Protocol {
			delete(v, remPin)
		}
		v[remHost], v[remPort], v[remProto], v[remUser], v[remPath] = in.Host, strconv.Itoa(in.Port), in.Protocol, in.Username, in.Path
	})
}

func (s *Service) remoteConfig(gameID, profileID string) (remotedeploy.Config, string, error) {
	dir, err := s.remoteDir(gameID, profileID)
	if err != nil {
		return remotedeploy.Config{}, "", err
	}
	v := serverargs.Load(dir)
	port, _ := strconv.Atoi(v[remPort])
	if v[remHost] == "" || port == 0 || v[remPath] == "" {
		return remotedeploy.Config{}, "", errors.New("fill in the remote host, port and folder first")
	}
	pw, err := secret.Get(remotePasswordKey(gameID, profileID))
	if err != nil && !errors.Is(err, secret.ErrNotFound) {
		return remotedeploy.Config{}, "", err
	}
	return remotedeploy.Config{
		Host: v[remHost], Port: port, Protocol: v[remProto], Username: v[remUser],
		Password: pw, Path: v[remPath], Pin: v[remPin],
	}, dir, nil
}

// remoteRun maps a host that is not trusted to an outcome the dialog can ask about.
func remoteRun(err error, plan remotedeploy.Plan) (RemoteOutcome, error) {
	if un, ok := errors.AsType[*remotedeploy.UntrustedError](err); ok {
		return RemoteOutcome{Trust: &RemoteTrust{Fingerprint: un.Fingerprint, Changed: un.Changed}}, nil
	}
	return RemoteOutcome{Plan: plan}, err
}

// TestRemote connects with the saved settings.
func (s *Service) TestRemote(_ context.Context, gameID, profileID string) (RemoteOutcome, error) {
	cfg, _, err := s.remoteConfig(gameID, profileID)
	if err != nil {
		return RemoteOutcome{}, err
	}
	return remoteRun(remotedeploy.Test(cfg), remotedeploy.Plan{})
}

// TrustRemote pins the fingerprint the user accepted; the next connect checks the host still shows it.
func (s *Service) TrustRemote(gameID, profileID, fingerprint string) error {
	dir, err := s.remoteDir(gameID, profileID)
	if err != nil {
		return err
	}
	return saveRemote(dir, func(v map[string]string) { v[remPin] = fingerprint })
}

// PreviewRemote lists what a deploy would upload and remove, changing nothing on the host.
func (s *Service) PreviewRemote(_ context.Context, gameID, profileID string) (RemoteOutcome, error) {
	cfg, dir, err := s.remoteConfig(gameID, profileID)
	if err != nil {
		return RemoteOutcome{}, err
	}
	plan, err := remotedeploy.Preview(cfg, dir)
	return remoteRun(err, plan)
}

// DeployRemote uploads the profile to the host and removes what an earlier deploy put there that is gone locally.
func (s *Service) DeployRemote(_ context.Context, gameID, profileID string) (RemoteOutcome, error) {
	cfg, dir, err := s.remoteConfig(gameID, profileID)
	if err != nil {
		return RemoteOutcome{}, err
	}
	plan, err := remotedeploy.Deploy(cfg, dir, func(done, total int, path string) {
		if s.App != nil {
			s.App.Emit(RemoteProgressEvent, RemoteProgress{Done: done, Total: total, Path: path})
		}
	})
	return remoteRun(err, plan)
}
