package nexus

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/Rethunk-Tech/go-nexusmods"

	"github.com/Rethunk-Tech/go-archive"

	"github.com/Rethunk-Tech/go-semverish"
)

const (
	categoryMain     = "MAIN"
	categoryOptional = "OPTIONAL"
)

var fileVersionSuffix = regexp.MustCompile(`(?i)(?:[\s._-]+v?\d+(?:[._-]\d+)+|[\s._-]+v?\d+)$`)

// FileStem is an archive name without its extension, version suffix and case, so two versions of one download match.
func FileStem(name string) string {
	name = strings.TrimSpace(name)
	name = strings.TrimSpace(archive.StripExtension(name))
	for {
		stem := strings.TrimSpace(fileVersionSuffix.ReplaceAllString(name, ""))
		if stem == name {
			break
		}
		name = stem
	}
	return strings.ToLower(strings.Join(strings.Fields(name), " "))
}

// downloadName is a file's display name without its own version, which many authors write into it ("Example 1.2"), so
// every version of the download reads the same. A version without a dot stays: it may be the download's own number.
func downloadName(f nexusmods.File) string {
	name := strings.ToLower(f.Name)
	if v := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(f.Version)), "v"); strings.Contains(v, ".") {
		if before, after, ok := strings.Cut(name, v); ok {
			name = strings.TrimSuffix(before, "v") + after
		}
	}
	return strings.Join(strings.FieldsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || r == '-' || r == '_' }), " ")
}

// sameFileGroup reports whether two files are versions of the same download: the author's file_updates chain links
// them, they share Nexus's display name, or their archive names match once versions are stripped. Archive names
// alone are not enough: Nexus now appends an upload time and a random token to them.
func sameFileGroup(a, b nexusmods.File) bool {
	if a.ReplacedBy == b.FileID || b.ReplacedBy == a.FileID {
		return true
	}
	if a.Name != "" && b.Name != "" {
		return downloadName(a) == downloadName(b)
	}
	aStem, bStem := FileStem(a.FileName), FileStem(b.FileName)
	return aStem == "" || bStem == "" || aStem == bStem
}

func betterFile(candidate, current nexusmods.File) bool {
	candidateOld := strings.EqualFold(candidate.Category, "OLD_VERSION")
	currentOld := strings.EqualFold(current.Category, "OLD_VERSION")
	if candidateOld != currentOld {
		return currentOld
	}
	return nexusmods.NewerFile(candidate.Version, int64(candidate.FileID), current.Version, int64(current.FileID))
}

// Stale reports a file Nexus keeps listed only as history.
func Stale(f nexusmods.File) bool {
	switch strings.ToUpper(f.Category) {
	case "OLD_VERSION", "ARCHIVED", "DELETED", "REMOVED":
		return true
	}
	return false
}

func sameVersion(f nexusmods.File, want string) bool {
	for _, v := range []string{f.Version, f.ModVersion} {
		if v == want {
			return true
		}
		if c, ok := semverish.Compare(v, want); ok && c == 0 {
			return true
		}
	}
	return false
}

func newer(f, than nexusmods.File) bool {
	return nexusmods.NewerFile(f.Version, int64(f.FileID), than.Version, int64(than.FileID))
}

// only is the one file match accepts, if exactly one does.
func only(files []nexusmods.File, match func(nexusmods.File) bool) (nexusmods.File, bool) {
	var hit nexusmods.File
	n := 0
	for _, f := range files {
		if match(f) {
			hit, n = f, n+1
		}
	}
	return hit, n == 1
}

// soleDownload reports whether every file no longer current is a version of installed's download, so the page's one
// current file is that download under a new name. A page with no earlier version of installed proves nothing: installed
// may be an extra that was retired beside a main file that never changed.
func soleDownload(files []nexusmods.File, installed nexusmods.File) bool {
	current, versions := 0, 0
	for _, f := range files {
		if !Stale(f) {
			current++
		} else if !sameFileGroup(f, installed) {
			return false
		} else {
			versions++
		}
	}
	return current == 1 && versions > 1
}

// Supersedes picks the file an update of installed downloads. A mod page can carry several downloads (a main file
// and optional packs), so the newest file of the mod is not the answer. In order: the author's file_updates chain
// from installed; a newer file of the same download (display name or archive stem), the one at version first; the
// single current file of installed's kind at version; and, only for a MAIN entry on a page with exactly one current
// MAIN file, that file. kind is the category the entry was installed as, empty to use installed's own: an archived
// file no longer says what it was, and then counts as MAIN only when the page never held another download. ok is false when nothing supersedes installed.
func Supersedes(files []nexusmods.File, installed nexusmods.File, version, kind string) (nexusmods.File, bool) {
	if kind == "" {
		kind = installed.Category
		if Stale(installed) && soleDownload(files, installed) {
			kind = categoryMain
		}
	}
	if next := NewestUpdate(files, installed); next.FileID != installed.FileID {
		return next, true
	}
	var group nexusmods.File
	for _, f := range files {
		// A MAIN entry never becomes an optional pack, whatever the names say.
		if f.FileID == installed.FileID || Stale(f) || !newer(f, installed) || !sameFileGroup(f, installed) ||
			(strings.EqualFold(f.Category, categoryOptional) && strings.EqualFold(kind, categoryMain)) {
			continue
		}
		atF, atGroup := version != "" && sameVersion(f, version), version != "" && sameVersion(group, version)
		if group.FileID == 0 || (atF && !atGroup) || (atF == atGroup && f.FileID > group.FileID) {
			group = f
		}
	}
	if group.FileID != 0 {
		return group, true
	}
	if version != "" {
		if f, ok := only(files, func(f nexusmods.File) bool {
			return !Stale(f) && strings.EqualFold(f.Category, kind) && sameVersion(f, version)
		}); ok && f.FileID != installed.FileID {
			return f, true
		}
	}
	if strings.EqualFold(kind, categoryMain) {
		if f, ok := only(files, func(f nexusmods.File) bool { return strings.EqualFold(f.Category, categoryMain) }); ok &&
			f.FileID != installed.FileID && newer(f, installed) {
			return f, true
		}
	}
	return nexusmods.File{}, false
}

// ChooseFile picks the file of a mod to download. With current, the file the profile has now, listed, it is the file
// that supersedes current (Supersedes), or current itself when it is at version. Otherwise it is the MAIN file at version, else the primary file; an
// OPTIONAL file is never chosen for a profile that has none. version may be empty, which leaves only the primary
// file.
func ChooseFile(files []nexusmods.File, version string, current int) (nexusmods.File, bool) {
	if installed := FileByID(files, current); installed.FileID != 0 {
		if f, ok := Supersedes(files, installed, version, ""); ok {
			return f, true
		}
		// The profile already has the file at version: downloading it again is a reinstall, not a guess.
		return installed, version != "" && sameVersion(installed, version)
	}
	if version != "" {
		var best nexusmods.File
		for _, f := range files {
			if strings.EqualFold(f.Category, categoryMain) && sameVersion(f, version) && f.FileID > best.FileID {
				best = f
			}
		}
		if best.FileID != 0 {
			return best, true
		}
	}
	for _, f := range files {
		if f.IsPrimary && !strings.EqualFold(f.Category, categoryOptional) {
			return f, true
		}
	}
	return nexusmods.File{}, false
}

// FileByID is the listed file with id, or the zero File.
func FileByID(files []nexusmods.File, id int) nexusmods.File {
	for _, f := range files {
		if f.FileID == id {
			return f
		}
	}
	return nexusmods.File{}
}

// NewestUpdate follows the author's file_updates chain from file to the newest file still listed.
func NewestUpdate(files []nexusmods.File, file nexusmods.File) nexusmods.File {
	seen := map[int]bool{}
	for file.ReplacedBy != 0 && !seen[file.FileID] {
		seen[file.FileID] = true
		next := FileByID(files, file.ReplacedBy)
		if next.FileID == 0 {
			break
		}
		if !sameFileGroup(file, next) {
			break
		}
		file = next
	}
	if FileStem(file.FileName) != "" {
		for _, candidate := range files {
			if sameFileGroup(candidate, file) && betterFile(candidate, file) {
				file = candidate
			}
		}
	}
	return file
}
