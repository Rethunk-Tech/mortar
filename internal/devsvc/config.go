package devsvc

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Rethunk-Tech/mortar/internal/settings"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
)

// OutputEvent is the folder watch key for a project's build output that does not install at present.
const OutputEvent = "devsvc:output"

const (
	configDebug   = "debug"
	configRelease = "release"
)

// outputDir is where the template's layout writes a build of config.
func outputDir(p settings.DevProject, config string) string {
	return filepath.Join(p.Dir, "artifacts", "bin", p.Name, config)
}

// followsOutput reports whether the installed folder depends on the build config: a trusted code project in the
// template's layout. An adopted project always builds into the one folder that installs.
func followsOutput(gameID string, p settings.DevProject) bool {
	_, adopted := recordedCsproj(p.Dir)
	return !p.Untrusted && !adopted && assetKindOf(gameID, p.Dir) == ""
}

// newestDLL is when the newest DLL in dir was written, zero when it has none.
func newestDLL(dir string) time.Time {
	dlls, _ := filepath.Glob(filepath.Join(dir, "*.dll"))
	var newest time.Time
	for _, d := range dlls {
		if fi, err := os.Stat(d); err == nil && fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
	}
	return newest
}

// wantedConfig is the project's chosen config, else the one built last, else debug.
func wantedConfig(p settings.DevProject) string {
	if p.Config != "" {
		return p.Config
	}
	if newestDLL(outputDir(p, configRelease)).After(newestDLL(outputDir(p, configDebug))) {
		return configRelease
	}
	return configDebug
}

// FollowOutput points the project in dir at the output of its wanted config and returns the folder that installs. A
// move takes the old folder's install out of the development profile and reports the new one to Moved.
func (s *Service) FollowOutput(gameID, dir string) (string, error) {
	p, err := s.project(gameID, dir)
	if err != nil || !followsOutput(gameID, p) {
		return p.Output, err
	}
	next := p
	next.Output = outputDir(p, wantedConfig(p))
	if next.Output == p.Output {
		return p.Output, nil
	}
	if err := os.MkdirAll(next.Output, 0o750); err != nil {
		return "", err
	}
	if err := s.Settings.ReplaceDevProject(gameID, p, next); err != nil {
		return "", err
	}
	if err := s.dropBuild(gameID, p); err != nil {
		return "", err
	}
	if s.Moved != nil {
		s.Moved(gameID, next.Output)
	}
	return next.Output, nil
}

// SetBuildConfig holds the project in dir to "debug" or "release", or with "" follows the newest build, and returns
// the folder that now installs.
func (s *Service) SetBuildConfig(gameID, dir, config string) (string, error) {
	if !slices.Contains([]string{"", configDebug, configRelease}, config) {
		return "", usererr.Wrap(usererr.Invalid, errors.New("a build is debug or release"))
	}
	if err := s.Settings.SetDevProjectConfig(gameID, dir, config); err != nil {
		return "", err
	}
	return s.FollowOutput(gameID, dir)
}

// OutputFolder is a build output to watch for the project in Project.
type OutputFolder struct{ Game, Project, Dir string }

// IdleOutputs are, for each project that follows the newest build, the output folder that does not install now; the
// one that does is already watched as an extra mods folder.
func IdleOutputs(cur settings.Settings, games []string) []OutputFolder {
	var out []OutputFolder
	for _, g := range games {
		for _, p := range cur.GamePrefs(g).DevProjects {
			if p.Config != "" || !followsOutput(g, p) {
				continue
			}
			for _, c := range []string{configDebug, configRelease} {
				if dir := outputDir(p, c); dir != p.Output {
					out = append(out, OutputFolder{Game: g, Project: p.Dir, Dir: dir})
				}
			}
		}
	}
	return out
}
