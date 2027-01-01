package settings

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Rethunk-Tech/go-desktopenv/fonts"
	"github.com/Rethunk-Tech/go-desktopenv/sysaccent"
	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/avscan"
	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/i18n"
	"github.com/Rethunk-Tech/mortar/internal/picker"
	"github.com/Rethunk-Tech/mortar/internal/winhost"
)

// ChangedEvent is emitted with the new Settings after every successful setter.
const ChangedEvent = "settings:changed"

// Service exposes the store to the frontend.
type Service struct {
	store *Store
	// App is set after application.New so setters can emit events.
	App winhost.Host
	// ValidateGameFolder vets a folder before it is stored; set before the app runs.
	ValidateGameFolder func(game, dir string) error
	// ValidateLauncherRoot vets a launcher folder before it is stored; set before the app runs.
	ValidateLauncherRoot func(launcher, dir string) error
	// ValidateImage vets a wallpaper path before it is stored; set before the app runs.
	ValidateImage func(path string) error
}

func NewService(store *Store) *Service { return &Service{store: store} }

func (s *Service) Get() Settings { return s.store.Get() }

func (s *Service) SetLanguage(language string) error {
	return s.set(func(v *Settings) { v.Language = language })
}

func (s *Service) SetAccent(accent string) error {
	return s.set(func(v *Settings) { v.Accent = accent })
}

// InstalledFonts lists the font families installed on this computer.
func (s *Service) InstalledFonts() ([]string, error) {
	return fonts.List()
}

// SystemAccent is the desktop's accent colour as "#rrggbb", empty when it has none.
func (s *Service) SystemAccent() string {
	c, _ := sysaccent.Read()
	return c
}

func (s *Service) SetKeepInTray(on bool) error {
	return s.set(func(v *Settings) { v.KeepInTray = on })
}

func (s *Service) SetLanSharing(on bool) error {
	return s.set(func(v *Settings) { v.LanSharing = on })
}

func (s *Service) SetLanPort(port int) error {
	return s.set(func(v *Settings) { v.LanPort = port })
}

func (s *Service) SetIncludeBetaReleases(on bool) error {
	return s.set(func(v *Settings) { v.IncludeBetaReleases = on })
}

func (s *Service) SetIncludePrereleaseModVersions(on bool) error {
	return s.set(func(v *Settings) { v.IncludePrereleaseModVersions = on })
}

func (s *Service) SetCheckOnlyEnabledMods(on bool) error {
	return s.set(func(v *Settings) { v.CheckOnlyEnabledMods = on })
}

func (s *Service) SetEnableModsWhenInstalled(on bool) error {
	return s.set(func(v *Settings) { v.EnableModsWhenInstalled = &on })
}

func (s *Service) SetBackground(background string) error {
	return s.set(func(v *Settings) { v.Background = background })
}

func (s *Service) SetNexusPreferredDownloadServer(shortName string) error {
	return s.set(func(v *Settings) { v.NexusPreferredDownloadServer = shortName })
}

// RememberNexusDownloadServers records the mirrors Nexus offered so the settings page can list them.
func (s *Service) RememberNexusDownloadServers(shortNames []string) error {
	return s.set(func(v *Settings) { RememberNexusDownloadServers(v, shortNames) })
}

func (s *Service) SetNxmRedirectOtherGames(on bool) error {
	return s.set(func(v *Settings) { v.NxmRedirectOtherGames = &on })
}

// CorruptSettingsPath returns the one-time path of settings preserved at startup.
func (s *Service) CorruptSettingsPath() string { return s.store.CorruptPath() }

// ShowCorruptSettings opens the folder holding the damaged settings file kept at startup.
func (s *Service) ShowCorruptSettings() error {
	path := s.store.CorruptPath()
	if path == "" {
		return nil
	}
	return datadir.Open(filepath.Dir(path))
}

// SetListColumns stores which Mods list-view columns are shown for the game.
func (s *Service) SetListColumns(game string, ids []string) error {
	return s.set(func(v *Settings) {
		gp := v.GamePrefs(game)
		gp.ListColumns = ids
		putGame(v, game, gp)
	})
}

// SetListSort stores the Mods list-view sort column and direction.
func (s *Service) SetListSort(column, dir string) error {
	return s.set(func(v *Settings) { v.ListSortColumn, v.ListSortDir = column, dir })
}

// SetListGroupBy stores how the Mods tab groups the list and grid.
func (s *Service) SetListGroupBy(by string) error {
	return s.set(func(v *Settings) { v.ListGroupBy = by })
}

// SetTipsSeen stores which empty-state tips the user has dismissed.
func (s *Service) SetTipsSeen(ids []string) error {
	return s.set(func(v *Settings) { v.TipsSeen = ids })
}

// SetLoaderToastAt stores when Mortar last showed the update toast of game's loader.
func (s *Service) SetLoaderToastAt(game, loaderID, at string) error {
	return s.set(func(v *Settings) { setLoaderPrefs(v, game, loaderID, func(p *LoaderPrefs) { p.ToastAt = at }) })
}

// SetBackgroundImage stores path as the wallpaper, or restores the default one when path is empty.
func (s *Service) SetBackgroundImage(path string) error {
	if path != "" && s.ValidateImage != nil {
		if err := s.ValidateImage(path); err != nil {
			return err
		}
	}
	return s.set(func(v *Settings) { v.BackgroundImage = path })
}

// ChooseBackgroundImage asks for an image and stores it as the wallpaper; cancelling changes nothing.
func (s *Service) ChooseBackgroundImage() error {
	path, err := s.App.OpenFile(winhost.Dialog{Title: i18n.T("Choose background image"), Filters: []winhost.Filter{
		{Name: i18n.T("Images (PNG, JPEG, GIF, WebP)"), Pattern: "*.png;*.jpg;*.jpeg;*.gif;*.webp"},
		{Name: i18n.T("All files"), Pattern: "*"},
	}})
	if err != nil || path == "" {
		return err
	}
	return s.SetBackgroundImage(path)
}

func (s *Service) SetLastGame(game string) error {
	return s.set(func(v *Settings) { v.LastGame = game })
}

func (s *Service) SetLastProfile(game, id string) error {
	return s.set(func(v *Settings) {
		v.LastProfile = maps.Clone(v.LastProfile)
		if v.LastProfile == nil {
			v.LastProfile = map[string]string{}
		}
		v.LastProfile[game] = id
	})
}

// SetExtraModsProfile sets the profile the game's extra mods folder dir installs into; empty is the open profile.
func (s *Service) SetExtraModsProfile(game, dir, profile string) error {
	return s.set(func(v *Settings) {
		gp := v.GamePrefs(game)
		gp.ExtraModsProfiles = maps.Clone(gp.ExtraModsProfiles)
		if gp.ExtraModsProfiles == nil {
			gp.ExtraModsProfiles = map[string]string{}
		}
		if profile == "" {
			delete(gp.ExtraModsProfiles, dir)
		} else {
			gp.ExtraModsProfiles[dir] = profile
		}
		putGame(v, game, gp)
	})
}

// DevProject is a mod the player develops: its folder, name, the development profile it installs into and the
// build output folder that installs there as an extra mods folder.
type DevProject struct {
	Dir     string `json:"dir"`
	Name    string `json:"name"`
	Profile string `json:"profile"`
	Output  string `json:"output"`
	// Watch rebuilds the project whenever its source changes.
	Watch bool `json:"watch,omitempty"`
	// Config is "debug" or "release" to hold the project to that build; empty follows whichever was built last.
	Config string `json:"config,omitempty"`
	// Untrusted is a project added from a folder or a clone: its first build waits for the user's yes, because a build
	// runs the repository's own code. A record without it, as every earlier release wrote, is trusted.
	Untrusted bool `json:"untrusted,omitempty"`
	// TemplateIcon is read for a project whose .mortar/template.json predates it; new projects keep it there.
	TemplateIcon string `json:"templateIcon,omitempty"`
	// IgnoredDeps are Thunderstore packages (Team-Name) of the project's profile that the project is not offered to
	// declare as dependencies: mods it merely tolerates.
	IgnoredDeps []string `json:"ignoredDeps,omitempty"`
}

// AddDevProject records p for the game and makes its build output an extra mods folder that installs into its profile.
func (s *Service) AddDevProject(game string, p DevProject) error {
	return s.set(func(v *Settings) {
		gp := v.GamePrefs(game)
		gp.DevProjects = append(slices.DeleteFunc(slices.Clone(gp.DevProjects), func(d DevProject) bool { return d.Dir == p.Dir }), p)
		if extra := gp.ExtraModsFolderList(); !slices.Contains(extra, p.Output) {
			gp.ExtraModsFolder = strings.Join(append(extra, p.Output), string(filepath.ListSeparator))
		}
		gp.ExtraModsProfiles = maps.Clone(gp.ExtraModsProfiles)
		if gp.ExtraModsProfiles == nil {
			gp.ExtraModsProfiles = map[string]string{}
		}
		gp.ExtraModsProfiles[p.Output] = p.Profile
		putGame(v, game, gp)
	})
}

// SetDevProjectWatch turns rebuilding on source changes on or off for the project in dir.
func (s *Service) SetDevProjectWatch(game, dir string, on bool) error {
	return s.editDevProject(game, dir, func(p *DevProject) { p.Watch = on })
}

// SetDevProjectConfig holds the project in dir to a "debug" or "release" build, or with "" follows the newest.
func (s *Service) SetDevProjectConfig(game, dir, config string) error {
	return s.editDevProject(game, dir, func(p *DevProject) { p.Config = config })
}

// SetDevProjectOrder puts the listed projects in the given order, in the slots those projects already occupy, so
// projects of other profiles keep their places. A dir that is no project is ignored; one listed twice is an error.
func (s *Service) SetDevProjectOrder(game string, dirs []string) error {
	seen := make(map[string]bool, len(dirs))
	for _, d := range dirs {
		if seen[d] {
			return fmt.Errorf("project %s is listed twice", d)
		}
		seen[d] = true
	}
	return s.set(func(v *Settings) {
		gp := v.GamePrefs(game)
		byDir := make(map[string]DevProject, len(gp.DevProjects))
		for _, p := range gp.DevProjects {
			byDir[p.Dir] = p
		}
		ordered := make([]DevProject, 0, len(dirs))
		for _, d := range dirs {
			if p, ok := byDir[d]; ok {
				ordered = append(ordered, p)
			}
		}
		gp.DevProjects = slices.Clone(gp.DevProjects)
		next := 0
		for i, p := range gp.DevProjects {
			if seen[p.Dir] && next < len(ordered) {
				gp.DevProjects[i] = ordered[next]
				next++
			}
		}
		putGame(v, game, gp)
	})
}

// IgnoreDevProjectDependency stops offering pkg as a dependency of the project in dir.
func (s *Service) IgnoreDevProjectDependency(game, dir, pkg string) error {
	return s.editDevProject(game, dir, func(p *DevProject) {
		if !slices.Contains(p.IgnoredDeps, pkg) {
			p.IgnoredDeps = append(slices.Clone(p.IgnoredDeps), pkg)
		}
	})
}

// TrustDevProject records that the user agreed to build the project in dir.
func (s *Service) TrustDevProject(game, dir string) error {
	return s.editDevProject(game, dir, func(p *DevProject) { p.Untrusted = false })
}

// ClearDevProjectTemplateIcon drops the icon hash kept here for the project in dir, once its template.json holds it.
func (s *Service) ClearDevProjectTemplateIcon(game, dir string) error {
	return s.editDevProject(game, dir, func(p *DevProject) { p.TemplateIcon = "" })
}

// editDevProject applies edit to the record of the project in dir.
func (s *Service) editDevProject(game, dir string, edit func(p *DevProject)) error {
	return s.set(func(v *Settings) {
		gp := v.GamePrefs(game)
		editDevProjectIn(&gp, dir, edit)
		putGame(v, game, gp)
	})
}

// editDevProjectIn applies edit to the record of the project in dir, on a copy of the list.
func editDevProjectIn(gp *GameSettings, dir string, edit func(p *DevProject)) {
	gp.DevProjects = slices.Clone(gp.DevProjects)
	for i := range gp.DevProjects {
		if gp.DevProjects[i].Dir == dir {
			edit(&gp.DevProjects[i])
		}
	}
}

// ReplaceDevProject swaps the record old for next, moving its extra mods folder to next's build output.
func (s *Service) ReplaceDevProject(game string, old, next DevProject) error {
	return s.set(func(v *Settings) {
		gp := v.GamePrefs(game)
		editDevProjectIn(&gp, old.Dir, func(p *DevProject) { *p = next })
		extra := slices.DeleteFunc(gp.ExtraModsFolderList(), func(d string) bool { return d == old.Output })
		if !slices.Contains(extra, next.Output) {
			extra = append(extra, next.Output)
		}
		gp.ExtraModsFolder = strings.Join(extra, string(filepath.ListSeparator))
		gp.ExtraModsProfiles = maps.Clone(gp.ExtraModsProfiles)
		if gp.ExtraModsProfiles == nil {
			gp.ExtraModsProfiles = map[string]string{}
		}
		delete(gp.ExtraModsProfiles, old.Output)
		gp.ExtraModsProfiles[next.Output] = next.Profile
		putGame(v, game, gp)
	})
}

// ForgetDevProject drops the project in dir from the Develop tab and its build output from the extra mods folders;
// its files stay.
func (s *Service) ForgetDevProject(game, dir string) error {
	return s.set(func(v *Settings) {
		gp := v.GamePrefs(game)
		var output string
		gp.DevProjects = slices.DeleteFunc(slices.Clone(gp.DevProjects), func(d DevProject) bool {
			if d.Dir == dir {
				output = d.Output
			}
			return d.Dir == dir
		})
		extra := slices.DeleteFunc(gp.ExtraModsFolderList(), func(d string) bool { return d == output })
		gp.ExtraModsFolder = strings.Join(extra, string(filepath.ListSeparator))
		gp.ExtraModsProfiles = maps.Clone(gp.ExtraModsProfiles)
		delete(gp.ExtraModsProfiles, output)
		putGame(v, game, gp)
	})
}

// SetGameFolder stores dir as the game's install folder, or clears the override when dir is empty. The folder is kept
// cleaned: a trailing separator would reach installers' command lines as part of the path.
func (s *Service) SetGameFolder(game, dir string) error {
	if dir != "" {
		dir = filepath.Clean(dir)
	}
	if s.ValidateGameFolder != nil {
		if err := s.ValidateGameFolder(game, dir); err != nil {
			return err
		}
	}
	return s.set(func(v *Settings) {
		v.GameFolders = maps.Clone(v.GameFolders)
		if v.GameFolders == nil {
			v.GameFolders = map[string]string{}
		}
		if dir == "" {
			delete(v.GameFolders, game)
		} else {
			v.GameFolders[game] = dir
		}
	})
}

// AddLauncherRoot adds a folder of a launcher for Mortar to search, after checking it is that launcher's.
func (s *Service) AddLauncherRoot(launcher, dir string) error {
	if s.ValidateLauncherRoot != nil {
		if err := s.ValidateLauncherRoot(launcher, dir); err != nil {
			return err
		}
	}
	return s.set(func(v *Settings) {
		v.LauncherRoots = maps.Clone(v.LauncherRoots)
		if v.LauncherRoots == nil {
			v.LauncherRoots = map[string][]string{}
		}
		if !slices.Contains(v.LauncherRoots[launcher], dir) {
			v.LauncherRoots[launcher] = append(slices.Clone(v.LauncherRoots[launcher]), dir)
		}
	})
}

// RemoveLauncherRoot stops searching a folder the user added for a launcher.
func (s *Service) RemoveLauncherRoot(launcher, dir string) error {
	return s.set(func(v *Settings) {
		v.LauncherRoots = maps.Clone(v.LauncherRoots)
		rest := slices.DeleteFunc(slices.Clone(v.LauncherRoots[launcher]), func(d string) bool { return d == dir })
		if len(rest) == 0 {
			delete(v.LauncherRoots, launcher)
		} else {
			v.LauncherRoots[launcher] = rest
		}
	})
}

// ConfirmLaunchers records that first run's launcher screen is done.
func (s *Service) ConfirmLaunchers() error {
	return s.set(func(v *Settings) { v.LaunchersConfirmed = true })
}

// SetGameStore stores the chosen store for game, or clears it when store is empty.
func (s *Service) SetGameStore(game, store string) error {
	switch store {
	case "", "steam", "flatpak-steam", "gog", "gog-heroic", "gog-minigalaxy", "ea", "lutris", "bottles":
	default:
		return fmt.Errorf("unknown store %q", store)
	}
	return s.set(func(v *Settings) {
		v.GameStores = maps.Clone(v.GameStores)
		if v.GameStores == nil {
			v.GameStores = map[string]string{}
		}
		if store == "" {
			delete(v.GameStores, game)
			return
		}
		v.GameStores[game] = store
	})
}

// ChooseGameFolder asks for a folder and stores it as the game's install folder; cancelling changes nothing.
func (s *Service) ChooseGameFolder(game string) error {
	dir, err := s.App.OpenFile(winhost.Dialog{Title: i18n.T("Choose game folder"), Folder: true})
	if err != nil || dir == "" {
		return err
	}
	return s.SetGameFolder(game, dir)
}

// OpenDataFolder shows the data folder in the system file manager.
func (s *Service) OpenDataFolder() error {
	dir, err := datadir.Dir()
	if err != nil {
		return err
	}
	return datadir.Open(dir)
}

// OpenAppLog opens Mortar's own log, where errors that did not come from a game are written. When the log file is
// missing it shows the data folder instead.
func (s *Service) OpenAppLog() error {
	dir, err := datadir.Dir()
	if err != nil {
		return err
	}
	log := filepath.Join(dir, "mortar.log")
	if _, err := os.Stat(log); err != nil {
		return datadir.Open(dir)
	}
	return datadir.Open(log)
}

// ExportSettings writes a redacted settings JSON through the native save dialog. It returns "" when cancelled.
func (s *Service) ExportSettings() (string, error) {
	body, err := MarshalExport(s.store.Get())
	if err != nil {
		return "", err
	}
	return picker.SaveFile(s.App, i18n.T("Export settings"), "mortar-settings.json", "JSON", "*.json", body)
}

// PickImportFile asks for a settings file to import. It returns "" when cancelled.
func (s *Service) PickImportFile() (string, error) {
	return s.App.OpenFile(winhost.Dialog{Title: i18n.T("Import settings"), Filters: []winhost.Filter{{Name: "JSON", Pattern: "*.json"}, {Name: i18n.T("All files"), Pattern: "*"}}})
}

// PreviewImport validates the export at path and lists, per section, what importing it would change.
func (s *Service) PreviewImport(path string) (ImportPreview, error) {
	b, err := safefs.ReadFile(path)
	if err != nil {
		return ImportPreview{}, err
	}
	return PreviewImport(s.store.Get(), b)
}

// ApplyImport applies the export at path, only the fields in the chosen sections.
func (s *Service) ApplyImport(path string, sections []string) error {
	b, err := safefs.ReadFile(path)
	if err != nil {
		return err
	}
	var applyErr error
	err = s.set(func(v *Settings) { applyErr = ApplyImport(v, b, sections) })
	if applyErr != nil {
		return applyErr
	}
	return err
}

// SetAskEndorseMods sets whether Mortar suggests endorsing mods after clean runs.
func (s *Service) SetAskEndorseMods(on bool) error {
	return s.set(func(v *Settings) { v.AskEndorseMods = &on })
}

// PrefSpecs returns the registry descriptor for the frontend and CLI.
func (s *Service) PrefSpecs() []PrefSpec { return PrefSpecs() }

// SetByKey writes one CLI-visible setting.
func (s *Service) SetByKey(key, value, game string) error {
	var applyErr error
	err := s.setReapplying(key == "launchAtLogin", func(cur *Settings) {
		applyErr = ApplyKeyGame(cur, key, value, game)
	})
	if applyErr != nil {
		return applyErr
	}
	return err
}

// SetShortcuts stores keyboard chords by action id. Missing ids keep their defaults.
func (s *Service) SetShortcuts(chords map[string]string) error {
	return s.set(func(v *Settings) {
		v.Shortcuts = maps.Clone(chords)
		if v.Shortcuts == nil {
			v.Shortcuts = map[string]string{}
		}
	})
}

func (s *Service) set(fn func(*Settings)) error { return s.setReapplying(false, fn) }

// setReapplying persists fn's change, then brings the sign-in autostart entry in line with launchAtLogin when that
// changed or force is set, so an accepted write has its effect and a lost entry is rewritten by setting true again.
func (s *Service) setReapplying(force bool, fn func(*Settings)) error {
	var before bool
	next, err := s.store.Update(func(v *Settings) {
		before = v.LaunchAtLogin
		fn(v)
	})
	if err != nil {
		return err
	}
	var autostartErr error
	if force || next.LaunchAtLogin != before {
		if err := applyAutostart(next.LaunchAtLogin); err != nil {
			autostartErr = fmt.Errorf("saved, but the sign-in autostart entry was not updated: %w", err)
		}
	}
	if s.App != nil {
		s.App.Emit(ChangedEvent, next)
	}
	return autostartErr
}

// AntivirusProduct names the scanner the antivirus settings resolve to now: the product Windows Security Center
// lists, the clamd version found, the custom command's program, or "No antivirus found".
func (s *Service) AntivirusProduct() avscan.ProductLine {
	v := s.store.Get()
	return avscan.ProductOf(context.Background(), avscan.Config{Mode: v.Antivirus, Socket: v.AntivirusSocket, Command: v.AntivirusCommand})
}
