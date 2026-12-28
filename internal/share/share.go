// Package share encodes a profile as a shareable link and reads links back. Everything parsed here comes from
// outside: caps are enforced while reading, and nothing is trusted until it passes the checks.
package share

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Rethunk-Tech/go-itchio"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/settings"
	"github.com/Rethunk-Tech/mortar/internal/store"

	"github.com/andybalholm/brotli"

	"github.com/Rethunk-Tech/mortar/internal/components"
	"github.com/Rethunk-Tech/mortar/internal/mod"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/source/patreon"
)

const (
	// FormatVersion is the payload's leading number; no other version is read.
	FormatVersion = 3

	MaxEncoded    = 8 << 10
	MaxDecoded    = 64 << 10
	MaxEntries    = 1000
	MaxNameLength = 60
	// DiscordLimit is the length of a message Discord accepts; a link gives up mod metadata to stay within it.
	DiscordLimit = 2000

	maxID = 1<<31 - 1
)

var (
	// ErrNotLink means the text is neither a Mortar link nor a bare payload.
	ErrNotLink = errors.New("not a Mortar share link")
	// ErrTooLarge means the encoded payload is over MaxEncoded or the decompressed one over MaxDecoded.
	ErrTooLarge = errors.New("share payload is too large")
	// ErrNewerVersion means the payload was made by a newer Mortar.
	ErrNewerVersion = errors.New("this share was made by a newer Mortar: update Mortar to open it")
	// ErrMalformed means the payload decoded but its contents are not a valid profile share.
	ErrMalformed = errors.New("share payload is malformed")
)

// Ref names one file to install: a Nexus mod file, a GitHub release asset as "<owner>/<repo>@<tag>/<asset>", or a
// Thunderstore package.
// On the wire each ref is an object whose "s" names its source.
type Ref struct {
	ModID  int    `json:"modId,omitempty"`
	FileID int    `json:"fileId,omitempty"`
	GitHub string `json:"github,omitempty"`
	// Patreon is the id of a Patreon post the sender's file came from. A link carries the id alone: the receiver opens
	// the post and saves the file there if they are a patron.
	Patreon string `json:"patreon,omitempty"`
	// Itch is the "user/game" name of the itch.io page the sender's file came from. A link carries the name alone, as
	// with Patreon: the receiver opens the page and saves the file there.
	Itch string `json:"itch,omitempty"`
	// CurseForge is the project id of a CurseForge file, which FileID names; the receiver downloads it with their key.
	CurseForge int `json:"curseforge,omitempty"`
	// Modio is the mod id of a mod.io file, which FileID names; the receiver downloads it with their own token.
	Modio int `json:"modio,omitempty"`
	// VSModDB is the "<modid>-<assetid>" of a Vintage Story Mod DB release, which FileID (the release id) and Version
	// name.
	VSModDB string `json:"vsmoddb,omitempty"`
	// Paradox is the mod id of a Paradox Mods mod, which FileID (the version number) and Version (its label) name.
	Paradox string `json:"paradox,omitempty"`
	// Extras are the Nexus file ids of the further files of ModID's page held on the same entry.
	Extras []int `json:"extras,omitempty"`
	// Package is a Thunderstore "Namespace-Name" at Version (the newest when Version is empty).
	Package  string                         `json:"package,omitempty"`
	Version  string                         `json:"version,omitempty"`
	Disabled []mod.ID                       `json:"disabled,omitempty"`
	Fomod    map[string]map[string][]string `json:"fomod,omitempty"`
	Note     string                         `json:"note,omitempty"`
	Tags     []string                       `json:"tags,omitempty"`
	// Implicit is the sender's install reason for the entry. A share with no implicit entry may come from before Mortar
	// kept reasons, so the receiver infers them from the list (RecordsReasons).
	Implicit  bool   `json:"implicit,omitempty"`
	Pinned    bool   `json:"pinned,omitempty"`
	PinReason string `json:"pinReason,omitempty"`
	// Groups are the sender's profile groups holding the entry; a link carries them here, a .mortar file in its own list.
	Groups []string `json:"groups,omitempty"`
	// Files holds the note and tags of each file of a split archive, by the file's path in the archive's layout;
	// Note and Tags are those of the entry that holds the archive whole.
	Files   map[string]FileNote `json:"files,omitempty"`
	Overlay *Overlay            `json:"overlay,omitempty"`
	// Local is the store key of an archive the sender installed from disk, LocalName that archive's file name. Only a
	// paired computer, which copies the store item, can install it.
	Local     string `json:"local,omitempty"`
	LocalName string `json:"localName,omitempty"`
	// SizeKB and MinGame are for the share page alone: the mod's size on disk, rounded to two significant digits,
	// and the oldest game version its mods declare they run on.
	SizeKB  int64  `json:"sizeKb,omitempty"`
	MinGame string `json:"minGame,omitempty"`
	// Title, Label and Picture are the mod's name, version and picture URL as the sender saw them, for the receiver's
	// preview only. They never decide what is installed.
	Title   string `json:"title,omitempty"`
	Label   string `json:"label,omitempty"`
	Picture string `json:"picture,omitempty"`
	key     string
}

// FileNote is the note and tags of one file of a split archive.
type FileNote struct {
	Note string   `json:"note,omitempty"`
	Tags []string `json:"tags,omitempty"`
}

// Overlay places an optional file inside the main file of the same mod: the folder of its archive that is laid
// over, where in the main file's folder it goes (both slash paths, "" for the top), and whether it starts off.
type Overlay struct {
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
	Off  bool   `json:"off,omitempty"`
}

// Shared is what a link carries.
type Shared struct {
	// Game is the Mortar game id the share is for.
	Game string
	// SourceKeys maps a source id to that source's name for the game, e.g. {"nexus": "stardewvalley"}.
	SourceKeys map[string]string
	Name       string
	Entries    []Ref
	// GameVersion is the version of the game the profile was shared from, empty when unknown.
	GameVersion string
}

// LeftOut is an enabled entry that cannot travel in a link.
type LeftOut struct {
	Key    string
	Reason string
}

// Include is what a share or export carries besides enabled mods. Zero values
// mean omit; use DefaultInclude for today's behaviour.
type Include struct {
	DisabledMods bool `json:"disabledMods"`
	FomodChoices bool `json:"fomodChoices"`
	Notes        bool `json:"notes"`
	ConfigFiles  bool `json:"configFiles"`
	// ProblemChoices carries the dismissed problems and conflict winners; only a .mortar file has room for them.
	ProblemChoices bool `json:"problemChoices"`
	// Libraries carries implicit mods too; without it the share names the mods the player chose and the receiver's
	// resolver brings what they need.
	Libraries bool `json:"libraries"`
	// Dismissed are the profile's dismissed-problem tokens, which live in the player's settings; the caller reads
	// them when ProblemChoices is set.
	Dismissed []string `json:"-"`
	// LocalFiles carries archives installed from disk, for a paired computer that copies their store items; the
	// window never asks for it.
	LocalFiles bool `json:"-"`
	// Shipped gives the test for a store item's files still being as installed; those are left out of the settings
	// files, as the receiver gets them with the mod.
	Shipped func(key string) func(rel string, data []byte) bool `json:"-"`
}

// IncludeOf is what the player's share settings say a share or export carries: switched-off mods only when asked
// for, the rest unless switched off.
func IncludeOf(set settings.Settings) Include {
	return Include{
		DisabledMods:   set.ShareIncludeDisabledMods != nil && *set.ShareIncludeDisabledMods,
		FomodChoices:   settings.ToggleOn(set.ShareIncludeFomodChoices),
		Notes:          settings.ToggleOn(set.ShareIncludeNotes),
		ConfigFiles:    settings.ToggleOn(set.ShareIncludeConfigFiles),
		ProblemChoices: settings.ToggleOn(set.ShareIncludeProblemChoices),
		Libraries:      settings.ToggleOn(set.ShareIncludeLibraries),
	}
}

// DefaultInclude is IncludeOf with no setting chosen.
func DefaultInclude() Include { return IncludeOf(settings.Settings{}) }

// OwnInclude is what goes between the player's own computers (sync, a paired LAN send): everything, switched-off mods
// too, since a payload without them would remove them on the other side.
func OwnInclude() Include {
	return Include{DisabledMods: true, FomodChoices: true, Notes: true, ConfigFiles: true, ProblemChoices: true, Libraries: true}
}

// Result is an encoded profile: the payload, both link forms, and the entries left out.
type Result struct {
	Shared  Shared
	Payload string
	Web     string
	App     string
	LeftOut []LeftOut
}

// GitHubRef is the GitHub ref naming a release asset: "<owner>/<repo>@<tag>/<asset>".
func (Ref) GitHubRef(repo, tag, asset string) string { return repo + "@" + tag + "/" + asset }

// GitHubParts splits a GitHub ref into its "owner/repo", tag and asset name.
func (r Ref) GitHubParts() (repo, tag, asset string) {
	repo, rest, _ := strings.Cut(r.GitHub, "@")
	tag, asset, _ = strings.Cut(rest, "/")
	return repo, tag, asset
}

var githubRef = regexp.MustCompile(`^[A-Za-z0-9-]{1,39}/[A-Za-z0-9._-]{1,100}@[A-Za-z0-9._+-]{1,100}/[A-Za-z0-9._+~()-]{1,200}$`)

func validName(name string) bool {
	n := utf8.RuneCountInString(name)
	return n > 0 && n <= MaxNameLength && strings.TrimSpace(name) == name &&
		!strings.ContainsFunc(name, unicode.IsControl)
}

var (
	localRef   = regexp.MustCompile(`^local-[0-9a-f]{64}$`)
	packageRef = regexp.MustCompile(`^[A-Za-z0-9_]+-[A-Za-z0-9_]+$`)
	versionRef = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	modDBRef   = regexp.MustCompile(`^\d{1,9}-\d{1,9}$`)
	modDBVer   = regexp.MustCompile(`^[0-9A-Za-z.+-]{1,40}$`)
	paradoxRef = regexp.MustCompile(`^\d{1,9}$`)
	paradoxVer = regexp.MustCompile(`^[0-9A-Za-z._+-]{1,40}$`)
)

func (r Ref) valid() bool {
	if r.Paradox != "" {
		return r.ModID == 0 && r.GitHub == "" && r.Package == "" && r.Patreon == "" && r.Itch == "" && r.CurseForge == 0 && r.VSModDB == "" && r.Modio == 0 && r.Local == "" &&
			paradoxRef.MatchString(r.Paradox) && r.FileID > 0 && r.FileID <= maxID && paradoxVer.MatchString(r.Version)
	}
	if r.Modio != 0 {
		return r.ModID == 0 && r.GitHub == "" && r.Package == "" && r.Version == "" && r.Patreon == "" && r.Itch == "" && r.CurseForge == 0 &&
			r.VSModDB == "" && r.Local == "" && r.Modio > 0 && r.Modio <= maxID && r.FileID > 0 && r.FileID <= maxID
	}
	if r.VSModDB != "" {
		return r.ModID == 0 && r.GitHub == "" && r.Package == "" && r.Patreon == "" && r.Itch == "" && r.CurseForge == 0 && r.Local == "" &&
			modDBRef.MatchString(r.VSModDB) && r.FileID > 0 && r.FileID <= maxID && modDBVer.MatchString(r.Version)
	}
	if r.Local != "" {
		return r.ModID == 0 && r.FileID == 0 && r.GitHub == "" && r.Package == "" && r.Patreon == "" && r.Itch == "" && r.CurseForge == 0 && localRef.MatchString(r.Local) &&
			validName(r.LocalName) && !strings.ContainsAny(r.LocalName, `/\`)
	}
	if r.Patreon != "" {
		return r.ModID == 0 && r.FileID == 0 && r.GitHub == "" && r.Package == "" && r.Version == "" && r.Itch == "" && r.CurseForge == 0 && patreon.ValidID(r.Patreon)
	}
	if r.Itch != "" {
		return r.ModID == 0 && r.FileID == 0 && r.GitHub == "" && r.Package == "" && r.Version == "" && r.CurseForge == 0 && itchio.ValidPage(r.Itch)
	}
	if r.CurseForge != 0 {
		return r.ModID == 0 && r.GitHub == "" && r.Package == "" && r.Version == "" && r.CurseForge > 0 && r.CurseForge <= maxID && r.FileID > 0 && r.FileID <= maxID
	}
	if r.Package != "" {
		return r.ModID == 0 && r.FileID == 0 && r.GitHub == "" && packageRef.MatchString(r.Package) &&
			(r.Version == "" || versionRef.MatchString(r.Version))
	}
	if r.GitHub != "" {
		if r.ModID != 0 || r.FileID != 0 || !githubRef.MatchString(r.GitHub) {
			return false
		}
		// All-dot names pass the pattern but would walk the API URL's path or the download's file name.
		repo, tag, asset := r.GitHubParts()
		owner, name, _ := strings.Cut(repo, "/")
		return !slices.ContainsFunc([]string{owner, name, tag, asset}, func(p string) bool { return strings.Trim(p, ".") == "" })
	}
	return r.ModID > 0 && r.ModID <= maxID && r.FileID > 0 && r.FileID <= maxID
}

// wireRef is a ref as it travels: the source id, that source's coordinates, then the extras.
type wireRef struct {
	Source   string                         `json:"s"`
	Mod      int                            `json:"mod,omitempty"`
	File     int                            `json:"file,omitempty"`
	Repo     string                         `json:"repo,omitempty"`
	Tag      string                         `json:"tag,omitempty"`
	Asset    string                         `json:"asset,omitempty"`
	NS       string                         `json:"ns,omitempty"`
	Name     string                         `json:"name,omitempty"`
	Version  string                         `json:"version,omitempty"`
	Disabled []mod.ID                       `json:"disabled,omitempty"`
	Fomod    map[string]map[string][]string `json:"fomod,omitempty"`
	Note     string                         `json:"note,omitempty"`
	Tags     []string                       `json:"tags,omitempty"`
	Files    map[string]FileNote            `json:"files,omitempty"`
	Overlay  *Overlay                       `json:"overlay,omitempty"`
	Imp      bool                           `json:"imp,omitempty"`
	Pin      bool                           `json:"pin,omitempty"`
	PinR     string                         `json:"pinr,omitempty"`
	Grp      []string                       `json:"grp,omitempty"`
	Key      string                         `json:"key,omitempty"`
	KB       int64                          `json:"kb,omitempty"`
	Min      string                         `json:"min,omitempty"`
	Extras   []int                          `json:"extras,omitempty"`
	Title    string                         `json:"title,omitempty"`
	Label    string                         `json:"label,omitempty"`
	Pic      string                         `json:"pic,omitempty"`
}

// MarshalJSON writes the ref as its wire object.
func (r Ref) MarshalJSON() ([]byte, error) {
	w := wireRef{Disabled: r.Disabled, Fomod: r.Fomod, Note: r.Note, Tags: r.Tags, Files: r.Files, Overlay: r.Overlay, KB: r.SizeKB, Min: r.MinGame, Imp: r.Implicit, Pin: r.Pinned, PinR: r.PinReason, Grp: r.Groups, Extras: r.Extras, Title: r.Title, Label: r.Label, Pic: r.Picture}
	switch {
	case r.Local != "":
		w.Source, w.Key, w.Name = "local", r.Local, r.LocalName
	case r.Package != "":
		w.Source, w.Version = "thunderstore", r.Version
		w.NS, w.Name, _ = strings.Cut(r.Package, "-")
	case r.Patreon != "":
		w.Source, w.Name = "patreon", r.Patreon
	case r.Itch != "":
		w.Source, w.Name = "itch", r.Itch
	case r.CurseForge != 0:
		w.Source, w.Mod, w.File = "curseforge", r.CurseForge, r.FileID
	case r.Modio != 0:
		w.Source, w.Mod, w.File = "modio", r.Modio, r.FileID
	case r.VSModDB != "":
		w.Source, w.Name, w.File, w.Version = "vsmoddb", r.VSModDB, r.FileID, r.Version
	case r.Paradox != "":
		w.Source, w.Name, w.File, w.Version = "paradox", r.Paradox, r.FileID, r.Version
	case r.GitHub != "":
		w.Source = "github"
		w.Repo, w.Tag, w.Asset = r.GitHubParts()
	default:
		w.Source, w.Mod, w.File = "nexus", r.ModID, r.FileID
	}
	return json.Marshal(w)
}

// UnmarshalJSON reads the wire object, so a ref read back from JSON passes the same checks as one in a link.
func (r *Ref) UnmarshalJSON(raw []byte) error {
	v, err := parseRef(raw)
	*r = v
	return err
}

func parseRef(raw json.RawMessage) (Ref, error) {
	var w wireRef
	if err := json.Unmarshal(raw, &w); err != nil {
		return Ref{}, fmt.Errorf("%w: bad entry", ErrMalformed)
	}
	r := Ref{Disabled: w.Disabled, Fomod: w.Fomod, Note: w.Note, Tags: w.Tags, Files: w.Files, Overlay: w.Overlay, SizeKB: w.KB, MinGame: w.Min, Implicit: w.Imp, Pinned: w.Pin, PinReason: w.PinR, Groups: w.Grp, Extras: w.Extras, Title: w.Title, Label: w.Label, Picture: w.Pic}
	switch {
	case w.Source == "local" && w.Key != "" && w.Mod == 0 && w.File == 0 && w.Repo == "" && w.NS == "":
		r.Local, r.LocalName = w.Key, w.Name
	case w.Source == "thunderstore" && w.Mod == 0 && w.Key == "" && w.File == 0 && w.Repo == "" && w.NS != "" && w.Name != "":
		r.Package, r.Version = w.NS+"-"+w.Name, w.Version
	case w.Source == "patreon" && w.Mod == 0 && w.File == 0 && w.Key == "" && w.Repo == "" && w.NS == "" && w.Version == "" && w.Name != "":
		r.Patreon = w.Name
	case w.Source == "itch" && w.Mod == 0 && w.File == 0 && w.Key == "" && w.Repo == "" && w.NS == "" && w.Version == "" && w.Name != "":
		r.Itch = w.Name
	case w.Source == "curseforge" && w.Key == "" && w.Repo == "" && w.Tag == "" && w.Asset == "" && w.NS == "" && w.Name == "" && w.Version == "":
		r.CurseForge, r.FileID = w.Mod, w.File
	case w.Source == "modio" && w.Key == "" && w.Repo == "" && w.Tag == "" && w.Asset == "" && w.NS == "" && w.Name == "" && w.Version == "":
		r.Modio, r.FileID = w.Mod, w.File
	case w.Source == "vsmoddb" && w.Mod == 0 && w.Key == "" && w.Repo == "" && w.Tag == "" && w.Asset == "" && w.NS == "" && w.Name != "":
		r.VSModDB, r.FileID, r.Version = w.Name, w.File, w.Version
	case w.Source == "paradox" && w.Mod == 0 && w.Key == "" && w.Repo == "" && w.Tag == "" && w.Asset == "" && w.NS == "" && w.Name != "":
		r.Paradox, r.FileID, r.Version = w.Name, w.File, w.Version
	case w.Source == "nexus" && w.Repo == "" && w.Tag == "" && w.Asset == "":
		r.ModID, r.FileID = w.Mod, w.File
	case w.Source == "github" && w.Mod == 0 && w.File == 0 && w.Repo != "" && w.Tag != "" && w.Asset != "":
		r.GitHub = r.GitHubRef(w.Repo, w.Tag, w.Asset)
	default:
		return Ref{}, fmt.Errorf("%w: bad entry", ErrMalformed)
	}
	cleanMeta(&r)
	return r, nil
}

const (
	maxTitle   = 100
	maxLabel   = 40
	maxPicture = 300
)

// cleanMeta drops a title, version or picture that is over its cap, holds control or format characters, or (the
// picture) is not an https address on the image host of the ref's own source. The share itself stays readable.
func cleanMeta(r *Ref) {
	text := func(s string, limit int) string {
		if !utf8.ValidString(s) || utf8.RuneCountInString(s) > limit ||
			strings.ContainsFunc(s, func(c rune) bool { return unicode.IsControl(c) || unicode.Is(unicode.Cf, c) }) {
			return ""
		}
		return strings.TrimSpace(s)
	}
	r.Title, r.Label = text(r.Title, maxTitle), text(r.Label, maxLabel)
	u, err := url.Parse(r.Picture)
	if err != nil || len(r.Picture) > maxPicture || u.Scheme != "https" || u.User != nil || !slices.Contains(r.pictureHosts(), u.Host) {
		r.Picture = ""
	}
}

// pictureHosts are the image CDNs of the ref's source, a subset of what internal/modpic fetches from.
func (r Ref) pictureHosts() []string {
	switch {
	case r.Local != "" || r.Patreon != "":
		return nil
	case r.Package != "":
		return []string{"gcdn.thunderstore.io", "ccdn.thunderstore.io"}
	case r.Itch != "":
		return []string{"img.itch.zone"}
	case r.CurseForge != 0:
		return []string{"media.forgecdn.net"}
	case r.Modio != 0:
		return []string{"thumb.modcdn.io"}
	case r.VSModDB != "":
		return []string{"moddbcdn.vintagestory.at"}
	case r.Paradox != "":
		return []string{"modscontent.paradox-interactive.com"}
	case r.GitHub != "":
		return []string{"avatars.githubusercontent.com"}
	}
	return []string{"staticdelivery.nexusmods.com", "images.nexusmods.com"}
}

// stripMeta is s with every entry's picture, and with all of them its title and version too, left out.
func stripMeta(s Shared, all bool) Shared {
	s.Entries = slices.Clone(s.Entries)
	for i := range s.Entries {
		s.Entries[i].Picture = ""
		if all {
			s.Entries[i].Title, s.Entries[i].Label = "", ""
		}
	}
	return s
}

var (
	gameIDPattern = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
	sourceKey     = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	gameVersion   = regexp.MustCompile(`^(\d{1,9}(\.\d{1,9}){0,3})?$`)
)

const maxSourceKeys = 16

func validOrigin(s Shared) bool {
	if !gameIDPattern.MatchString(s.Game) || len(s.SourceKeys) > maxSourceKeys {
		return false
	}
	for id, key := range s.SourceKeys {
		if !gameIDPattern.MatchString(id) || !sourceKey.MatchString(key) {
			return false
		}
	}
	return true
}

func checkShared(s Shared) error {
	if !validName(s.Name) {
		return fmt.Errorf("%w: bad profile name", ErrMalformed)
	}
	if !validOrigin(s) || !gameVersion.MatchString(s.GameVersion) {
		return fmt.Errorf("%w: bad game or source keys", ErrMalformed)
	}
	if len(s.Entries) > MaxEntries {
		return fmt.Errorf("%w: more than %d entries", ErrMalformed, MaxEntries)
	}
	// What a game has is the receiver's catalog's word; the link must also name the source, but its sourceKeys never grant one.
	have := SourceKeys(s.Game)
	for _, r := range s.Entries {
		if !r.valid() || !validDetails(r) || (r.GitHub == "" && r.Package == "" && r.Patreon == "" && r.Itch == "" && r.CurseForge == 0 && r.VSModDB == "" && r.Paradox == "" && r.Modio == 0 && (have["nexus"] == "" || s.SourceKeys["nexus"] == "")) ||
			(r.Paradox != "" && (have["paradox"] == "" || s.SourceKeys["paradox"] == "")) ||
			(r.VSModDB != "" && (have["vsmoddb"] == "" || s.SourceKeys["vsmoddb"] == "")) ||
			(r.Modio != 0 && (have["modio"] == "" || s.SourceKeys["modio"] == "")) ||
			(r.Package != "" && (have["thunderstore"] == "" || s.SourceKeys["thunderstore"] == "")) || (r.CurseForge != 0 && (have["curseforge"] == "" || s.SourceKeys["curseforge"] == "")) {
			return fmt.Errorf("%w: bad entry", ErrMalformed)
		}
	}
	return nil
}

// maxRefGroups bounds the groups one shared entry names.
const maxRefGroups = 16

// RecordsReasons reports whether the refs carry install reasons, which a share with an implicit entry does.
func RecordsReasons(refs []Ref) bool {
	return slices.ContainsFunc(refs, func(r Ref) bool { return r.Implicit })
}

func validDetails(r Ref) bool {
	if len(r.Disabled) > MaxEntries || len(r.Fomod) > MaxEntries {
		return false
	}
	if !validEntryNote(r.Note) || !validEntryTags(r.Tags) || r.SizeKB < 0 || r.SizeKB > maxID || !gameVersion.MatchString(r.MinGame) {
		return false
	}
	if len(r.Files) > MaxEntries || utf8.RuneCountInString(r.PinReason) > profile.MaxPinReason || strings.ContainsFunc(r.PinReason, unicode.IsControl) || len(r.Groups) > maxRefGroups {
		return false
	}
	if slices.ContainsFunc(r.Groups, func(g string) bool { return !validName(g) }) {
		return false
	}
	for file, n := range r.Files {
		if file == "" || !validOverlayPath(file) || !validEntryNote(n.Note) || !validEntryTags(n.Tags) {
			return false
		}
	}
	if r.Overlay != nil && (r.GitHub != "" || r.Package != "" || r.Patreon != "" || r.Itch != "" || r.CurseForge != 0 || r.VSModDB != "" || r.Paradox != "" || r.Modio != 0 || !validOverlayPath(r.Overlay.From) || !validOverlayPath(r.Overlay.To)) {
		return false
	}
	return validDisabled(r.Disabled) && validFomod(r.Fomod)
}

// plainText reports a non-empty string of at most limit bytes without control characters.
func plainText(s string, limit int) bool {
	return s != "" && len(s) <= limit && !strings.ContainsFunc(s, unicode.IsControl)
}

func validDisabled(disabled []mod.ID) bool {
	for _, d := range disabled {
		id := string(d)
		if !plainText(id, 100) || strings.TrimSpace(id) != id {
			return false
		}
	}
	return true
}

func validFomod(fomod map[string]map[string][]string) bool {
	for step, groups := range fomod {
		if !plainText(step, 100) || len(groups) > MaxEntries {
			return false
		}
		for group, choices := range groups {
			if !plainText(group, 100) || len(choices) > MaxEntries {
				return false
			}
			for _, choice := range choices {
				if len(choice) > 200 || strings.ContainsFunc(choice, unicode.IsControl) {
					return false
				}
			}
		}
	}
	return true
}

// validOverlayPath accepts "" or a relative slash path of plain segments that stays inside its folder.
func validOverlayPath(p string) bool {
	if p == "" {
		return true
	}
	return len(p) <= maxRelPath && path.Clean(p) == p && !path.IsAbs(p) && p != "." && p != ".." &&
		!strings.HasPrefix(p, "../") && !strings.ContainsFunc(p, unicode.IsControl) &&
		!strings.Contains(p, `\`) && !strings.Contains(p, ":")
}

func validEntryNote(note string) bool {
	if utf8.RuneCountInString(note) > profile.MaxEntryNote {
		return false
	}
	return !strings.ContainsFunc(note, badNoteRune)
}

// badNoteRune allows the line breaks and tabs a profile note may hold and refuses every other control character.
func badNoteRune(r rune) bool {
	return unicode.IsControl(r) && r != '\n' && r != '\t'
}

func validEntryTags(tags []string) bool {
	if len(tags) > profile.MaxEntryTags {
		return false
	}
	seen := map[string]bool{}
	for _, raw := range tags {
		tag, ok := profile.CleanTag(raw)
		if !ok {
			return false
		}
		key := strings.ToLower(tag)
		if seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}

// EntryNote is the note and tags the ref carries for a profile entry: those of its file when the entry is one file
// of a split archive, the ref's own otherwise. The note is truncated and invalid tags are dropped.
func (r Ref) EntryNote(e profile.Entry) (string, []string) {
	if e.File != "" {
		n := r.Files[e.File]
		return importEntryNoteTags(n.Note, n.Tags)
	}
	return importEntryNoteTags(r.Note, r.Tags)
}

// EntryNotes is the note and tags the refs carry for the profile's entries, by entry key. A ref's own note goes on
// one entry, the first it names that holds an archive whole.
func EntryNotes(entries []profile.Entry, refs []Ref) map[string]FileNote {
	out := map[string]FileNote{}
	for _, ref := range refs {
		if ref.Note == "" && len(ref.Tags) == 0 && len(ref.Files) == 0 {
			continue
		}
		whole := false
		for _, e := range entries {
			if !ref.MatchesEntry(e) || (e.File == "" && whole) {
				continue
			}
			whole = whole || e.File == ""
			if note, tags := ref.EntryNote(e); note != "" || len(tags) > 0 {
				out[e.Key] = FileNote{Note: note, Tags: tags}
			}
		}
	}
	return out
}

func importEntryNoteTags(note string, tags []string) (string, []string) {
	note = strings.TrimSpace(note)
	if n := utf8.RuneCountInString(note); n > profile.MaxEntryNote {
		note = string([]rune(note)[:profile.MaxEntryNote])
	}
	note = strings.Map(func(r rune) rune {
		if badNoteRune(r) {
			return -1
		}
		return r
	}, note)
	out := make([]string, 0, len(tags))
	seen := map[string]bool{}
	for _, raw := range tags {
		tag, ok := profile.CleanTag(raw)
		if !ok {
			continue
		}
		key := strings.ToLower(tag)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, tag)
		if len(out) >= profile.MaxEntryTags {
			break
		}
	}
	if len(out) == 0 {
		out = nil
	}
	return note, out
}

// MatchesEntry reports whether the ref names the same mod file as the profile entry.
func (r Ref) MatchesEntry(e profile.Entry) bool {
	if r.Local != "" {
		return e.StoreKey() == r.Local
	}
	if r.Patreon != "" {
		return e.Source.Kind == profile.KindPatreon && e.Source.Name == r.Patreon
	}
	if r.Itch != "" {
		return e.Source.Kind == profile.KindItch && e.Source.Name == r.Itch
	}
	if r.CurseForge != 0 {
		return e.Source.Kind == profile.KindCurseForge && e.Source.Name == strconv.Itoa(r.CurseForge) && e.Source.FileID == r.FileID
	}
	if r.Modio != 0 {
		return e.Source.Kind == profile.KindModio && e.Source.Name == strconv.Itoa(r.Modio) && e.Source.FileID == r.FileID
	}
	if r.VSModDB != "" {
		return e.Source.Kind == profile.KindVSModDB && e.Source.Name == r.VSModDB && e.Source.FileID == r.FileID
	}
	if r.Paradox != "" {
		return e.Source.Kind == profile.KindParadox && e.Source.Name == r.Paradox && e.Source.FileID == r.FileID
	}
	if r.Package != "" {
		return e.Source.Kind == profile.KindThunderstore && strings.EqualFold(e.Source.Name, r.Package) &&
			(r.Version == "" || e.Source.Version == r.Version)
	}
	if r.GitHub != "" {
		repo, tag, asset := r.GitHubParts()
		return e.Source.Kind == profile.KindGitHub && strings.EqualFold(e.Source.Repo, repo) &&
			e.Source.Tag == tag && e.Source.Asset == asset
	}
	return e.Source.Kind == profile.KindNexus && e.Source.ModID == r.ModID && e.Source.FileID == r.FileID
}

func cloneFomod(in map[string]map[string][]string) map[string]map[string][]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]map[string][]string, len(in))
	for step, groups := range in {
		out[step] = make(map[string][]string, len(groups))
		for group, choices := range groups {
			out[step][group] = slices.Clone(choices)
		}
	}
	return out
}

// versioned splits a payload document into its version and the rest, refusing a newer version before the rest
// is looked at, since its shape may differ.
// versioned reads the array, checks its version and that it has minParts to minParts+1 elements; the last one is
// optional.
func versioned(raw []byte, minParts int) ([]json.RawMessage, error) {
	var doc []json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc) == 0 {
		return nil, fmt.Errorf("%w: not a JSON array", ErrMalformed)
	}
	var v int
	if err := json.Unmarshal(doc[0], &v); err != nil || v < 1 {
		return nil, fmt.Errorf("%w: bad version", ErrMalformed)
	}
	if v > FormatVersion {
		return nil, ErrNewerVersion
	}
	if v != FormatVersion {
		return nil, fmt.Errorf("%w: unsupported version %d", ErrMalformed, v)
	}
	if len(doc) != minParts && len(doc) != minParts+1 {
		return nil, fmt.Errorf("%w: wrong shape", ErrMalformed)
	}
	return doc, nil
}

func parseEntries(raw json.RawMessage) ([]Ref, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("%w: bad entries", ErrMalformed)
	}
	if len(items) > MaxEntries {
		return nil, fmt.Errorf("%w: more than %d entries", ErrMalformed, MaxEntries)
	}
	out := make([]Ref, 0, len(items))
	for _, it := range items {
		r, err := parseRef(it)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func (s Shared) payload() (string, error) {
	if err := checkShared(s); err != nil {
		return "", err
	}
	name, err := json.Marshal(s.Name)
	if err != nil {
		return "", err
	}
	entries, err := json.Marshal(s.Entries)
	if err != nil {
		return "", err
	}
	game, err := json.Marshal(s.Game)
	if err != nil {
		return "", err
	}
	if s.SourceKeys == nil {
		s.SourceKeys = map[string]string{}
	}
	keys, err := json.Marshal(s.SourceKeys)
	if err != nil {
		return "", err
	}
	raw := fmt.Appendf(nil, "[%d,%s,%s,%s,%s", FormatVersion, name, game, keys, entries)
	// The game version is the array's optional last element, left out when unknown.
	if s.GameVersion != "" {
		gv, err := json.Marshal(s.GameVersion)
		if err != nil {
			return "", err
		}
		raw = fmt.Appendf(raw, ",%s", gv)
	}
	raw = append(raw, ']')
	if len(raw) > MaxDecoded {
		return "", ErrTooLarge
	}
	var buf bytes.Buffer
	w := brotli.NewWriterLevel(&buf, brotli.BestCompression)
	if _, err := w.Write(raw); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	out := base64.RawURLEncoding.EncodeToString(buf.Bytes())
	if len(out) > MaxEncoded {
		return "", fmt.Errorf("%w: %d characters, the limit is %d; share as a .mortar file instead", ErrTooLarge, len(out), MaxEncoded)
	}
	return out, nil
}

// roundKB keeps two significant digits, which is all the page shows and compresses far better than exact sizes.
func roundKB(kb int64) int64 {
	scale := int64(1)
	for kb >= 100*scale {
		scale *= 10
	}
	return (kb + scale/2) / scale * scale
}

func withoutDetails(s Shared) Shared {
	out := Shared{Game: s.Game, SourceKeys: s.SourceKeys, Name: s.Name, Entries: make([]Ref, len(s.Entries)), GameVersion: s.GameVersion}
	for i, r := range s.Entries {
		out.Entries[i] = Ref{ModID: r.ModID, FileID: r.FileID, GitHub: r.GitHub, Patreon: r.Patreon, Itch: r.Itch, CurseForge: r.CurseForge, Modio: r.Modio, VSModDB: r.VSModDB, Paradox: r.Paradox, Package: r.Package, Version: r.Version, Local: r.Local, LocalName: r.LocalName, Implicit: r.Implicit, Extras: r.Extras}
	}
	return out
}

// refOf maps an enabled, non-bundled entry to its Ref, or says why it cannot be shared.
func refOf(e profile.Entry, inc Include) (Ref, string) {
	var r Ref
	var missing string
	switch e.Source.Kind {
	case profile.KindNexus:
		r = Ref{ModID: e.Source.ModID, FileID: e.Source.FileID}
		for _, key := range e.ExtraStoreKeys {
			if modID, fileID, ok := store.NexusFile(key); ok && modID == e.Source.ModID {
				r.Extras = append(r.Extras, fileID)
			}
		}
		missing = "no Nexus file recorded"
	case profile.KindGitHub:
		r = Ref{GitHub: r.GitHubRef(e.Source.Repo, e.Source.Tag, e.Source.Asset)}
		missing = "no GitHub release asset recorded"
	case profile.KindPatreon:
		r = Ref{Patreon: e.Source.Name}
		missing = "no Patreon post recorded"
	case profile.KindItch:
		r = Ref{Itch: e.Source.Name}
		missing = "no itch.io page recorded"
	case profile.KindCurseForge:
		project, _ := strconv.Atoi(e.Source.Name)
		r = Ref{CurseForge: project, FileID: e.Source.FileID}
		missing = "no CurseForge file recorded"
	case profile.KindModio:
		mod, _ := strconv.Atoi(e.Source.Name)
		r = Ref{Modio: mod, FileID: e.Source.FileID}
		missing = "no mod.io file recorded"
	case profile.KindVSModDB:
		r = Ref{VSModDB: e.Source.Name, FileID: e.Source.FileID, Version: e.Source.Version}
		missing = "no Mod DB release recorded"
	case profile.KindParadox:
		r = Ref{Paradox: e.Source.Name, FileID: e.Source.FileID, Version: e.Source.Version}
		missing = "no Paradox Mods version recorded"
	case profile.KindThunderstore:
		r = Ref{Package: e.Source.Name, Version: e.Source.Version}
		missing = "no Thunderstore package recorded"
	case profile.KindLocal:
		if !inc.LocalFiles {
			return Ref{}, "local archive"
		}
		r = Ref{Local: e.StoreKey(), LocalName: e.Source.Name}
		missing = "no local archive recorded"
	default:
		return Ref{}, "unknown source"
	}
	r.Disabled = slices.Clone(e.Disabled)
	if e.IsOverlay() {
		if e.Source.Kind != profile.KindNexus {
			return Ref{}, "optional file from a source a link cannot carry"
		}
		r.Overlay = &Overlay{From: e.OverlayFrom, To: e.OverlayTo, Off: e.OverlayOff}
	}
	if inc.FomodChoices {
		r.Fomod = cloneFomod(e.Fomod)
	}
	if !r.valid() {
		// A paired computer copies the files, so an item whose site file is unknown can still go, as an archive does.
		r = Ref{Local: e.StoreKey(), LocalName: localName(e), Disabled: r.Disabled, Fomod: r.Fomod}
		if !inc.LocalFiles || e.IsOverlay() || !r.valid() {
			return Ref{}, missing
		}
	}
	r.Title = e.Source.ModName
	if r.Title == "" && len(e.Mods) > 0 {
		r.Title = e.Mods[0].Name
	}
	// A ref that already names its version needs no second copy of it.
	if r.Version == "" && r.GitHub == "" {
		r.Label = e.Source.Version
		if r.Label == "" && len(e.Mods) > 0 {
			r.Label = e.Mods[0].Version
		}
	}
	r.Picture = e.Source.Picture
	cleanMeta(&r)
	return r, ""
}

// localName is what the receiver calls an item sent as files alone.
func localName(e profile.Entry) string {
	name := cmp.Or(e.Source.Name, e.Source.ModName, e.Label())
	return strings.NewReplacer("/", "-", `\\`, "-").Replace(name)
}

// Enabled reports whether any mod of the entry is switched on; an entry with no recorded mods counts as on.
func Enabled(e profile.Entry) bool { return e.HasPackageEnabled() }

// Collect splits a profile into what a link can carry and the enabled entries it cannot; off holds the keys of
// the switched-off entries. Bundled entries are in none of them. Every entry cut from one store item (the files of a
// split archive, an archive's Tray files beside its whole entry) is one ref, keyed by the item, that carries the
// switched-off files; the archive is in off only when every entry is off.
func Collect(p profile.Profile, include ...Include) (s Shared, left []LeftOut, off []string) {
	inc := DefaultInclude()
	if len(include) > 0 {
		inc = include[0]
	}
	p = p.WithoutDev()
	s = Shared{Name: p.Name, Entries: []Ref{}}
	done := map[string]bool{}
	for _, e := range p.Entries {
		if e.Source.Bundled() {
			continue
		}
		key := e.StoreKey()
		if done[key] {
			continue
		}
		done[key] = true
		group := storeGroup(p.Entries, key)
		if !inc.Libraries && !slices.ContainsFunc(group, func(o profile.Entry) bool { return !o.Implicit }) {
			continue
		}
		if !slices.ContainsFunc(group, Enabled) && !inc.DisabledMods {
			off = append(off, key)
			continue
		}
		r, why := refOf(e, inc)
		if why != "" {
			left = append(left, LeftOut{Key: key, Reason: why})
			continue
		}
		mergeGroup(&r, group, inc)
		r.key = key
		s.Entries = append(s.Entries, r)
	}
	return s, left, off
}

// storeGroup is the non-bundled entries cut from one store item.
func storeGroup(entries []profile.Entry, key string) []profile.Entry {
	var group []profile.Entry
	for _, o := range entries {
		if !o.Source.Bundled() && o.StoreKey() == key {
			group = append(group, o)
		}
	}
	return group
}

// mergeGroup folds the disabled mods, notes and pin of every entry of one store item into its ref.
func mergeGroup(r *Ref, group []profile.Entry, inc Include) {
	r.Disabled = nil
	for _, o := range group {
		r.Disabled = append(r.Disabled, o.Disabled...)
		if !inc.Notes || (o.Note == "" && len(o.Tags) == 0) {
			continue
		}
		if o.File == "" {
			if r.Note == "" && r.Tags == nil {
				r.Note, r.Tags = o.Note, slices.Clone(o.Tags)
			}
			continue
		}
		if r.Files == nil {
			r.Files = map[string]FileNote{}
		}
		r.Files[o.File] = FileNote{Note: o.Note, Tags: slices.Clone(o.Tags)}
	}
	r.Implicit = !slices.ContainsFunc(group, func(o profile.Entry) bool { return !o.Implicit })
	if i := slices.IndexFunc(group, func(o profile.Entry) bool { return o.Pinned }); i >= 0 {
		r.Pinned, r.PinReason = true, group[i].PinReason
	}
}

// SourceKeys is each of the game's catalog sources that names the game, keyed by source id.
func SourceKeys(gameID string) map[string]string {
	g, _ := components.Game(gameID)
	return g.SourceKeys()
}

// linkPrefix matches a web or app link up to its payload; the game id is group 1 or 2.
var linkPrefix = regexp.MustCompile(`^(?:https://mortar\.rethunk\.tech/([a-z0-9-]+)/p#|mortar://([a-z0-9-]+)/p/)`)

// Encode turns a profile of the game into its share links. facts are what the share page shows beside the mods (the
// zero value shows nothing more).
func Encode(gameID string, p profile.Profile, facts profile.ShareFacts, include ...Include) (Result, error) {
	s, left, _ := Collect(p, include...)
	s.Game, s.SourceKeys = gameID, SourceKeys(gameID)
	withRefGroups(p, s.Entries)
	plain := s
	s.GameVersion = facts.GameVersion
	s.Entries = slices.Clone(s.Entries)
	for i, r := range s.Entries {
		s.Entries[i].SizeKB, s.Entries[i].MinGame = roundKB(facts.SizeKB[r.key]), facts.MinGame[r.key]
	}
	web := "https://mortar.rethunk.tech/" + gameID + "/p#"
	// Mod metadata goes first: pictures, then names and versions, for as long as that is what keeps the link inside
	// Discord's limit. A link over it either way keeps what still fits MaxEncoded. After the metadata go the sizes and
	// minimum versions, which only the page shows, then the notes, choices and disabled mods.
	var payload string
	var err error
	chosen := s
	for _, v := range []Shared{s, stripMeta(s, false), stripMeta(s, true)} {
		got, e := v.payload()
		if e == nil && (payload == "" || len(web)+len(got) <= DiscordLimit) {
			payload, chosen = got, v
			if len(web)+len(got) <= DiscordLimit {
				break
			}
		}
		err = e
	}
	if payload != "" {
		err = nil
	}
	for _, fallback := range []Shared{stripMeta(plain, true), withoutDetails(plain)} {
		if !errors.Is(err, ErrTooLarge) {
			break
		}
		if payload, err = fallback.payload(); err == nil {
			chosen = fallback
		}
	}
	if err != nil {
		return Result{}, err
	}
	s = chosen
	return Result{Shared: s, Payload: payload, Web: web + payload, App: "mortar://" + gameID + "/p/" + payload, LeftOut: left}, nil
}

// Parse accepts the web link, the mortar:// link, or a bare payload, and returns what it names. The game id is
// returned unchecked: the caller decides which games it knows.
func Parse(text string) (Shared, error) {
	text = strings.TrimSpace(text)
	payload, linkGame := text, ""
	if strings.Contains(text, ":") {
		m := linkPrefix.FindStringSubmatch(text)
		if m == nil {
			return Shared{}, ErrNotLink
		}
		linkGame = m[1] + m[2]
		payload = strings.TrimSuffix(text[len(m[0]):], "/")
	}
	s, err := decode(payload)
	if err == nil && linkGame != "" && linkGame != s.Game {
		return Shared{}, fmt.Errorf("%w: link and payload name different games", ErrMalformed)
	}
	return s, err
}

func decode(payload string) (Shared, error) {
	if payload == "" {
		return Shared{}, ErrNotLink
	}
	if len(payload) > MaxEncoded {
		return Shared{}, ErrTooLarge
	}
	packed, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return Shared{}, ErrNotLink
	}
	raw, err := safefs.ReadCapped(brotli.NewReader(bytes.NewReader(packed)), MaxDecoded)
	if errors.Is(err, safefs.ErrTooLarge) {
		return Shared{}, ErrTooLarge
	}
	if err != nil {
		return Shared{}, fmt.Errorf("%w: not compressed data", ErrMalformed)
	}
	doc, err := versioned(raw, 5)
	if err != nil {
		return Shared{}, err
	}
	var s Shared
	if err := json.Unmarshal(doc[1], &s.Name); err != nil {
		return Shared{}, fmt.Errorf("%w: bad profile name", ErrMalformed)
	}
	if json.Unmarshal(doc[2], &s.Game) != nil || json.Unmarshal(doc[3], &s.SourceKeys) != nil {
		return Shared{}, fmt.Errorf("%w: bad game or source keys", ErrMalformed)
	}
	if s.Entries, err = parseEntries(doc[4]); err != nil {
		return Shared{}, err
	}
	if len(doc) > 5 && json.Unmarshal(doc[5], &s.GameVersion) != nil {
		return Shared{}, fmt.Errorf("%w: bad game version", ErrMalformed)
	}
	if err := checkShared(s); err != nil {
		return Shared{}, err
	}
	return s, nil
}
