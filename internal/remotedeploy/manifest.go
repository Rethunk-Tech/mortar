package remotedeploy

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ManifestName is the file at the remote path that lists what Mortar uploaded there.
const ManifestName = ".mortar-deploy.json"

const maxManifest = 16 << 20

// Entry is one uploaded file as the manifest records it.
type Entry struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Manifest maps a slash-separated path relative to the remote folder to the file Mortar put there.
type Manifest struct {
	Version int              `json:"version"`
	Files   map[string]Entry `json:"files"`
}

// ValidPath refuses a path that could leave the remote folder or name something other than a plain relative file:
// absolute, backslashes, NUL, and empty, "." or ".." segments. The manifest is read back from the host, and Mortar
// deletes the paths it lists.
func ValidPath(p string) error {
	if p == "" || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\\x00") {
		return fmt.Errorf("unsafe path %q", p)
	}
	for seg := range strings.SplitSeq(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("unsafe path %q", p)
		}
	}
	return nil
}

// parseManifest reads the host's manifest and rejects the whole file when any path in it is unsafe.
func parseManifest(b []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return Manifest{}, fmt.Errorf("the manifest on the host is unreadable: %w", err)
	}
	if m.Version != 1 {
		return Manifest{}, errors.New("the manifest on the host is from another Mortar version")
	}
	for p := range m.Files {
		if err := ValidPath(p); err != nil {
			return Manifest{}, fmt.Errorf("the manifest on the host is refused: %w", err)
		}
	}
	if m.Files == nil {
		m.Files = map[string]Entry{}
	}
	return m, nil
}
