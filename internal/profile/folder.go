package profile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/game"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
)

// A profile kept outside the data folder (another drive) stays at its usual place as a link to its folder, so every
// path built from the profile's id reaches it. Mods are materialised into it as anywhere: clone and hardlink fall
// back to a copy across filesystems (datadir.MaterializeTree).

// isNameSidecar is a .<id>.name file kept beside a linked profile so its name is still known when the folder is gone.
func isNameSidecar(name string) bool {
	const suffix = ".name"
	if !strings.HasPrefix(name, ".") || !strings.HasSuffix(name, suffix) {
		return false
	}
	return idPattern.MatchString(strings.TrimSuffix(strings.TrimPrefix(name, "."), suffix))
}

func sidecarBeside(home, id string) string {
	return filepath.Join(filepath.Dir(home), "."+id+".name")
}

func writeNameSidecar(home, id, name string) error {
	return safefs.WriteFileAtomic(sidecarBeside(home, id), []byte(name), 0o600)
}

func readNameSidecar(home, id string) string {
	b, err := safefs.ReadFile(sidecarBeside(home, id))
	if err != nil {
		return ""
	}
	return string(b)
}

func removeNameSidecar(home, id string) {
	_ = safefs.Remove(sidecarBeside(home, id))
}

func keepNameSidecar(home, id, name string) {
	if readNameSidecar(home, id) == name {
		return
	}
	_ = writeNameSidecar(home, id, name)
}

// isProfileDir is whether the listed entry is a profile folder, either a real one or a link to one.
func isProfileDir(path string, d fs.DirEntry) bool {
	if isNameSidecar(d.Name()) {
		return false
	}
	if d.IsDir() {
		return true
	}
	info, err := d.Info()
	return err == nil && safefs.LinkedDir(path, info)
}

// isBrokenLink is whether the listed entry is a link whose folder is gone, a profile kept on a drive that is not
// connected or in a folder that was moved away.
func isBrokenLink(path string, d fs.DirEntry) bool {
	if isNameSidecar(d.Name()) || d.IsDir() || d.Type().IsRegular() {
		return false
	}
	_, err := os.Stat(path)
	return err != nil
}

// missingRow is the list item of a profile whose folder is not there.
func (s *Store) missingRow(game, id string) Profile {
	home, err := s.profileDir(game, id)
	name := ""
	if err == nil {
		name = readNameSidecar(home, id)
	}
	row := Profile{ID: id, Name: name, Missing: true}
	if c, err := s.CheckFolder(game, id); err == nil {
		row.Folder, row.MissingReason = c.Folder, c.Problem
	}
	return row
}

// refuseMissing is the error every action on a profile whose folder is not there returns, naming the way out.
func (s *Store) refuseMissing(game, id, dir string) error {
	if folderOf(dir) == "" || safefs.IsDir(dir) {
		return nil
	}
	reason := "the folder is not there"
	if c, err := s.CheckFolder(game, id); err == nil && c.Problem != "" {
		reason = c.Problem
	}
	return usererr.New(usererr.Invalid, fmt.Sprintf("this profile cannot be used: %s. Connect the drive, or use Locate folder or Forget on the profile", reason))
}

// removeProfileDir removes a profile folder, and the folder behind its link when it has one.
func removeProfileDir(dir string) error {
	behind := folderOf(dir)
	err := safefs.RemoveAll(dir)
	if behind == "" {
		return err
	}
	return errors.Join(err, safefs.RemoveAll(behind))
}

// folderOf is where the profile at its usual place really lives, empty when it lives there.
func folderOf(dir string) string {
	target, err := os.Readlink(dir)
	if err != nil {
		return ""
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(dir), target)
	}
	return target
}

// FolderCheck is whether a profile's folder can be used.
type FolderCheck struct {
	// Folder is the folder in use, empty for a profile under the data folder.
	Folder  string `json:"folder"`
	OK      bool   `json:"ok"`
	Problem string `json:"problem,omitempty"`
}

// CheckFolder reports whether the folder the profile lives in is there, holds its profile.json and can be written.
func (s *Store) CheckFolder(game, id string) (FolderCheck, error) {
	home, err := s.profileDir(game, id)
	if err != nil {
		return FolderCheck{}, err
	}
	out := FolderCheck{Folder: folderOf(home)}
	fail := func(format string, args ...any) (FolderCheck, error) {
		out.Problem = fmt.Sprintf(format, args...)
		return out, nil
	}
	if !safefs.IsDir(home) {
		return fail("the folder %s is not there; if it is on a drive that is not connected, connect it", cmpFolder(out.Folder, home))
	}
	if _, err := os.Stat(filepath.Join(home, fileName)); err != nil {
		return fail("the folder %s holds no profile", cmpFolder(out.Folder, home))
	}
	if err := datadir.CheckWritable(home); err != nil {
		return fail("Mortar cannot write to %s", cmpFolder(out.Folder, home))
	}
	out.OK = true
	return out, nil
}

func cmpFolder(folder, home string) string {
	if folder != "" {
		return folder
	}
	return home
}

// MoveToFolder moves the profile to <parent>/<game>-<id>, which may be on another drive, and leaves a link in its
// place. The copy is complete and in place before the original goes, so a failure leaves the profile where it was.
// Refused while the game runs the profile.
func (s *Store) MoveToFolder(game, id, parent string) (Profile, error) {
	if !filepath.IsAbs(parent) {
		return Profile{}, usererr.New(usererr.Invalid, "choose a folder by its full path")
	}
	unlock, err := s.lockLayout(game, id, true)
	if err != nil {
		return Profile{}, err
	}
	defer unlock()
	home, err := s.profileDir(game, id)
	if err != nil {
		return Profile{}, err
	}
	target, err := s.folderTarget(game, id, parent)
	if err != nil {
		return Profile{}, err
	}
	if err := s.relocate(id, home, target); err != nil {
		return Profile{}, err
	}
	p, err := s.read(game, id)
	if err != nil {
		return p, err
	}
	_ = writeNameSidecar(home, id, p.Name)
	return p, nil
}

// folderTarget is where a profile kept in parent lives, refused when parent is not a usable folder or the target would
// sit inside the data folder, another profile's folder or a game's install folder, however a link leads there.
func (s *Store) folderTarget(game, id, parent string) (string, error) {
	if !filepath.IsAbs(parent) {
		return "", usererr.New(usererr.Invalid, "choose a folder by its full path")
	}
	if !safefs.IsDir(parent) {
		return "", usererr.New(usererr.Invalid, "that folder does not exist")
	}
	target := filepath.Join(parent, game+"-"+id)
	resolvedParent, err := safefs.EvalSymlinks(parent)
	if err != nil {
		return "", err
	}
	for _, guard := range s.guardedFolders() {
		for _, root := range []string{guard.path, resolved(guard.path)} {
			if safefs.UnderRoot(root, target) || safefs.UnderRoot(root, filepath.Join(resolvedParent, filepath.Base(target))) {
				return "", usererr.New(usererr.Invalid, "choose a folder outside "+guard.what)
			}
		}
	}
	if _, err := os.Lstat(target); err == nil {
		return "", usererr.New(usererr.Invalid, "that folder already holds a profile folder of this name")
	}
	return target, nil
}

type guardedFolder struct{ path, what string }

func resolved(p string) string {
	if r, err := safefs.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// guardedFolders are the folders a profile may not be kept inside.
func (s *Store) guardedFolders() []guardedFolder {
	out := []guardedFolder{{s.dataDir, "Mortar's data folder"}}
	if games, _, err := safefs.ReadDirIfExists(s.root); err == nil {
		for _, g := range games {
			list, err := s.List(g.Name())
			if err != nil {
				continue
			}
			for _, p := range list {
				if p.Folder != "" {
					out = append(out, guardedFolder{p.Folder, "another profile's folder"})
				}
			}
		}
	}
	if s.settings != nil {
		cur := s.settings.Get()
		for _, id := range game.Implemented() {
			if dir, err := game.InstallDir(s.home, cur, id); err == nil && dir != "" {
				out = append(out, guardedFolder{dir, "a game's install folder"})
			}
		}
	}
	return out
}

// createLinked makes the folder a new profile is kept in under parent and links the profile's usual place to it.
func (s *Store) createLinked(game, id, parent, home string) error {
	target, err := s.folderTarget(game, id, parent)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(datadir.ModsDirOf(target), 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(home), 0o700); err != nil {
		return errors.Join(err, safefs.RemoveAll(target))
	}
	if err := safefs.LinkDir(home, target); err != nil {
		return errors.Join(usererr.Wrap(usererr.Invalid, err), safefs.RemoveAll(target))
	}
	return nil
}

// LocateFolder points a missing profile's link at folder, which must hold that profile's own profile.json.
func (s *Store) LocateFolder(game, id, folder string) (Profile, error) {
	unlock, err := s.lockLayout(game, id, false)
	if err != nil {
		return Profile{}, err
	}
	defer unlock()
	home, err := s.profileDir(game, id)
	if err != nil {
		return Profile{}, err
	}
	if folderOf(home) == "" || safefs.IsDir(home) {
		return Profile{}, usererr.New(usererr.Invalid, "this profile's folder is not missing")
	}
	if !filepath.IsAbs(folder) || !safefs.IsDir(folder) {
		return Profile{}, usererr.New(usererr.Invalid, "choose the profile's folder by its full path")
	}
	if err := holdsProfile(folder, id); err != nil {
		return Profile{}, usererr.New(usererr.Invalid, "that folder does not hold this profile (no profile.json with its id)")
	}
	if err := safefs.Remove(home); err != nil {
		return Profile{}, err
	}
	if err := safefs.LinkDir(home, folder); err != nil {
		return Profile{}, usererr.Wrap(usererr.Invalid, err)
	}
	forgetProfile(filepath.Join(home, fileName))
	s.listChanged(game)
	return s.read(game, id)
}

// ForgetFolder drops a missing profile: only the link under the data folder goes, never the folder it led to.
func (s *Store) ForgetFolder(game, id string) error {
	unlock, err := s.lockLayout(game, id, false)
	if err != nil {
		return err
	}
	defer unlock()
	home, err := s.profileDir(game, id)
	if err != nil {
		return err
	}
	if folderOf(home) == "" || safefs.IsDir(home) {
		return usererr.New(usererr.Invalid, "this profile's folder is not missing")
	}
	if err := safefs.Remove(home); err != nil {
		return err
	}
	removeNameSidecar(home, id)
	s.listChanged(game)
	return nil
}

// holdsProfile is whether dir's profile.json names id.
func holdsProfile(dir, id string) error {
	b, err := safefs.ReadFile(filepath.Join(dir, fileName))
	if err != nil {
		return err
	}
	var head struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(b, &head) != nil || head.ID != id {
		return errors.New("not this profile")
	}
	return nil
}

// MoveHome brings a profile kept in another folder back under the data folder.
func (s *Store) MoveHome(game, id string) (Profile, error) {
	unlock, err := s.lockLayout(game, id, true)
	if err != nil {
		return Profile{}, err
	}
	defer unlock()
	home, err := s.profileDir(game, id)
	if err != nil {
		return Profile{}, err
	}
	if err := s.bringHome(id, home); err != nil {
		return Profile{}, err
	}
	removeNameSidecar(home, id)
	return s.read(game, id)
}

// madeForProfile refuses a folder that is not this profile's own. A profile's link is followed and its target removed
// afterwards, so a link the player pointed at some other folder must never reach that removal: the target must hold
// this profile's own profile.json, the test LocateFolder applies, whatever the folder is named.
func madeForProfile(dir, id string) error {
	if holdsProfile(dir, id) != nil {
		return usererr.New(usererr.Invalid, fmt.Sprintf("%s is not a folder Mortar made for this profile, so it was left alone", dir))
	}
	return nil
}

// relocate copies the profile's folder to target, then makes home a link to it.
func (s *Store) relocate(id, home, target string) error {
	cur, err := safefs.EvalSymlinks(home)
	if err != nil {
		return err
	}
	linked := folderOf(home) != ""
	if linked {
		if err := madeForProfile(cur, id); err != nil {
			return err
		}
	}
	tmp, err := copyBeside(cur, target)
	if err != nil {
		return err
	}
	if err := safefs.Rename(tmp, target); err != nil {
		return errors.Join(err, safefs.RemoveAll(tmp))
	}
	forgetProfile(filepath.Join(home, fileName))
	if linked {
		// Moving between two custom folders: the old link goes, the old folder after the new link stands.
		if err := safefs.Remove(home); err != nil {
			return errors.Join(err, safefs.RemoveAll(target))
		}
	} else if err := safefs.Rename(home, home+".moving"); err != nil {
		return errors.Join(err, safefs.RemoveAll(target))
	}
	if err := safefs.LinkDir(home, target); err != nil {
		if !linked {
			_ = safefs.Rename(home+".moving", home)
		}
		return errors.Join(usererr.Wrap(usererr.Invalid, err), safefs.RemoveAll(target))
	}
	forgetProfile(filepath.Join(home, fileName))
	if linked {
		return safefs.RemoveAll(cur)
	}
	return safefs.RemoveAll(home + ".moving")
}

// bringHome copies a linked profile back to its usual place and removes the other folder.
func (s *Store) bringHome(id, home string) error {
	cur := folderOf(home)
	if cur == "" {
		return nil
	}
	if err := madeForProfile(cur, id); err != nil {
		return err
	}
	tmp, err := copyBeside(cur, home)
	if err != nil {
		return err
	}
	forgetProfile(filepath.Join(home, fileName))
	if err := safefs.Remove(home); err != nil {
		return errors.Join(err, safefs.RemoveAll(tmp))
	}
	if err := safefs.Rename(tmp, home); err != nil {
		return errors.Join(err, safefs.LinkDir(home, cur))
	}
	return safefs.RemoveAll(cur)
}

// copyBeside copies the folder cur, links resolved, into a fresh temp folder beside to, for the caller to rename over
// to.
func copyBeside(cur, to string) (string, error) {
	tmp := datadir.CopyTempName(to)
	if err := safefs.RemoveAll(tmp); err != nil {
		return "", err
	}
	if err := datadir.CopyTreeResolvingLinks(cur, tmp); err != nil {
		return "", errors.Join(err, safefs.RemoveAll(tmp))
	}
	return tmp, nil
}
