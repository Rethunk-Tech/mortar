// Package remotedeploy copies a dedicated server profile to a remote host over SFTP or FTPS and keeps a manifest on the
// host, so a later deploy removes only files an earlier one uploaded.
package remotedeploy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// internal is Mortar's own state in a profile folder, never sent to a host: the settings file (it holds the server
// password), the profile record and history, the mod store that the laid-out files are copied from, and run records.
var internal = map[string]bool{
	"server.json": true, "profile.json": true, "mods-snapshot.json": true, "health.json": true,
	"health-check.json": true, "history.json": true, "history-keys.json": true, "history-files": true,
	"mods": true, "changed": true, "config-aside": true, "replaced": true, "runs": true,
	"snapshots": true, "startup": true,
}

type localFile struct {
	path string
	size int64
	sum  string
}

func collect(dir string) (map[string]localFile, error) {
	out := map[string]localFile{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil || rel == "." {
			return err
		}
		slash := filepath.ToSlash(rel)
		if internal[slash] {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, err := os.Stat(p) // follows a link to a file; a link to a folder is skipped
		if err != nil || !info.Mode().IsRegular() {
			return nil //nolint:nilerr // a dangling link is skipped
		}
		if err := ValidPath(slash); err != nil {
			return err
		}
		sum, err := hashFile(p)
		if err != nil {
			return err
		}
		out[slash] = localFile{path: p, size: info.Size(), sum: sum}
		return nil
	})
	return out, err
}

func hashFile(p string) (string, error) {
	f, err := os.Open(p) //nolint:gosec // a file of the profile folder being deployed
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// File is one path in a preview with its size.
type File struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// Plan is what a deploy would do.
type Plan struct {
	Uploads   []File   `json:"uploads"`
	Removals  []string `json:"removals"`
	Unchanged int      `json:"unchanged"`
}

type session struct {
	r     remote
	cfg   Config
	local map[string]localFile
	old   Manifest
	plan  Plan
}

func open(cfg Config, dir string) (*session, error) {
	r, err := dial(cfg)
	if err != nil {
		return nil, err
	}
	s := &session{r: r, cfg: cfg}
	if s.local, err = collect(dir); err != nil {
		_ = r.close()
		return nil, err
	}
	b, err := r.read(joinRemote(cfg.Path, ManifestName))
	switch {
	case isNotExist(err):
		s.old = Manifest{Version: 1, Files: map[string]Entry{}}
	case err != nil:
		_ = r.close()
		return nil, err
	default:
		if s.old, err = parseManifest(b); err != nil {
			_ = r.close()
			return nil, err
		}
	}
	for p, f := range s.local {
		if e, ok := s.old.Files[p]; ok && e.Size == f.size && e.SHA256 == f.sum {
			s.plan.Unchanged++
			continue
		}
		s.plan.Uploads = append(s.plan.Uploads, File{Path: p, Size: f.size})
	}
	for p := range s.old.Files {
		if _, ok := s.local[p]; !ok {
			s.plan.Removals = append(s.plan.Removals, p)
		}
	}
	sort.Slice(s.plan.Uploads, func(i, j int) bool { return s.plan.Uploads[i].Path < s.plan.Uploads[j].Path })
	sort.Strings(s.plan.Removals)
	if s.plan.Uploads == nil {
		s.plan.Uploads = []File{}
	}
	if s.plan.Removals == nil {
		s.plan.Removals = []string{}
	}
	return s, nil
}

// Test connects and checks the remote folder is reachable.
func Test(cfg Config) error {
	r, err := dial(cfg)
	if err != nil {
		return err
	}
	defer func() { _ = r.close() }()
	return r.mkdirAll(cfg.Path)
}

// Preview compares the profile folder with the manifest on the host and changes nothing there.
func Preview(cfg Config, dir string) (Plan, error) {
	s, err := open(cfg, dir)
	if err != nil {
		return Plan{}, err
	}
	defer func() { _ = s.r.close() }()
	return s.plan, nil
}

// Deploy uploads each new or changed file under a temporary name and renames it into place, removes the files the
// previous manifest listed that are gone locally, and writes the new manifest last. progress gets the files done and
// the total, and the path just finished.
func Deploy(cfg Config, dir string, progress func(done, total int, path string)) (Plan, error) {
	s, err := open(cfg, dir)
	if err != nil {
		return Plan{}, err
	}
	defer func() { _ = s.r.close() }()
	total := len(s.plan.Uploads) + len(s.plan.Removals)
	done := 0
	step := func(path string) {
		done++
		if progress != nil {
			progress(done, total, path)
		}
	}
	if err := s.r.mkdirAll(cfg.Path); err != nil {
		return Plan{}, err
	}
	made := map[string]bool{}
	for _, u := range s.plan.Uploads {
		dst := joinRemote(cfg.Path, u.Path)
		if i := strings.LastIndex(dst, "/"); !made[dst[:i]] {
			if err := s.r.mkdirAll(dst[:i]); err != nil {
				return Plan{}, err
			}
			made[dst[:i]] = true
		}
		if err := s.upload(s.local[u.Path].path, dst); err != nil {
			return Plan{}, fmt.Errorf("uploading %s: %w", u.Path, err)
		}
		step(u.Path)
	}
	for _, p := range s.plan.Removals {
		if err := s.r.remove(joinRemote(cfg.Path, p)); err != nil && !isNotExist(err) {
			return Plan{}, fmt.Errorf("removing %s: %w", p, err)
		}
		step(p)
	}
	m := Manifest{Version: 1, Files: make(map[string]Entry, len(s.local))}
	for p, f := range s.local {
		m.Files[p] = Entry{Size: f.size, SHA256: f.sum}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return Plan{}, err
	}
	tmp := joinRemote(cfg.Path, ManifestName+".tmp")
	if err := s.r.write(tmp, bytes.NewReader(b)); err != nil {
		return Plan{}, err
	}
	if err := s.r.rename(tmp, joinRemote(cfg.Path, ManifestName)); err != nil {
		return Plan{}, err
	}
	return s.plan, nil
}

func (s *session) upload(src, dst string) error {
	f, err := os.Open(src) //nolint:gosec // a file of the profile folder being deployed
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	tmp := dst + ".mortar-tmp"
	if err := s.r.write(tmp, f); err != nil {
		return err
	}
	return s.r.rename(tmp, dst)
}
