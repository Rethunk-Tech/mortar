package settings

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Rethunk-Tech/go-modmanagers/galefile"
	"github.com/Rethunk-Tech/go-modmanagers/r2modman"
	"github.com/Rethunk-Tech/go-safefs"
)

// Pref scopes: app (global), source (ScopeSource), loader (ScopeLoader), game (under Settings.Games[gameID]) and profile overrides.
const (
	ScopeApp  = "app"
	ScopeGame = "game"

	TypeBool   = "bool"
	TypeInt    = "int"
	TypeEnum   = "enum"
	TypeString = "string"
)

// GameSettings is the per-game preference block (games with per-game options).
type GameSettings struct {
	BackupBeforePlay            string `json:"backupBeforePlay"`
	SaveBackupsKept             int    `json:"saveBackupsKept"`
	SaveBackupHours             int    `json:"saveBackupHours"`
	SaveBackupKeep              int    `json:"saveBackupKeep"`
	UpdateModsBeforePlayDefault bool   `json:"updateModsBeforePlayDefault"`
	RunsKept                    int    `json:"runsKept"`
	ConsoleLogCap               int    `json:"consoleLogCap"`
	NxmDefaultProfile           string `json:"nxmDefaultProfile"`
	CosmeticConflicts           string `json:"cosmeticConflicts"`
	EnableRequirements          string `json:"enableRequirements"`
	DisableDependencies         string `json:"disableDependencies"`
	MissingRequirements         string `json:"missingRequirements"`
	DefaultLaunchMethod         string `json:"defaultLaunchMethod"`
	// StartFirst is the VR runtime Play starts before the game: off, SteamVR, or ALVR (whose dashboard starts SteamVR).
	StartFirst string `json:"startFirst,omitempty"`
	// Instances is how many processes a direct Play starts (1–8). Steam and store URL launches ignore it.
	Instances int `json:"instances"`
	// DelaySeconds is the pause between those processes.
	DelaySeconds  int  `json:"delaySeconds"`
	SkipPlayCheck bool `json:"skipPlayCheck"`
	// KeepPlacedFiles leaves the profile's mods in the game's folder after the game exits, so a start outside Mortar
	// loads them too; off, Mortar removes them each time.
	KeepPlacedFiles bool `json:"keepPlacedFiles"`
	// SandboxLaunch starts the game directly on Linux inside bubblewrap, with the user's home hidden from it.
	SandboxLaunch bool `json:"sandboxLaunch"`
	// SandboxExtraFolders is a path list (the OS separator between folders) of folders a sandboxed game may also write.
	SandboxExtraFolders string `json:"sandboxExtraFolders,omitempty"`
	// PauseDownloadsWhilePlaying holds the download queue while a game Mortar launched runs.
	PauseDownloadsWhilePlaying bool `json:"pauseDownloadsWhilePlaying"`
	SkipIntro                  bool `json:"skipIntro"`
	// GraphicsAPI is the id of the graphics API choice the game's catalog entry offers; empty until the player has
	// answered, which is when Play asks.
	GraphicsAPI string `json:"graphicsApi,omitempty"`
	// ProtonVersion is the folder name of the Proton build a Windows copy outside Steam runs through; empty takes the
	// newest Steam has.
	ProtonVersion string `json:"protonVersion,omitempty"`
	// ConsoleLevel is the levels the Console shows when it opens, joined by commas; one level alone (what 0.3.13 and
	// earlier wrote) means it and every level above.
	ConsoleLevel      string `json:"consoleLevel"`
	ConsoleTimestamps *bool  `json:"consoleTimestamps"`
	ConsoleFollow     *bool  `json:"consoleFollow"`
	BackupLocation    string `json:"backupLocation"`
	ConflictScanDepth string `json:"conflictScanDepth"`
	OfferNewDownloads *bool  `json:"offerNewDownloads"`
	// TellWhenLoaderOut is whether Mortar toasts when a newer version of the game's mod loader exists.
	TellWhenLoaderOut *bool `json:"tellWhenLoaderOut"`
	// LastDownloadsSeen is the newest archive mtime (ms) in the download folder already offered or skipped.
	LastDownloadsSeen     int64                  `json:"lastDownloadsSeen,omitempty"`
	LastSweepGameVersion  string                 `json:"lastSweepGameVersion,omitempty"`
	LaunchPresetTemplates []LaunchPresetTemplate `json:"launchPresetTemplates,omitempty"`
	// ExtraModsFolder is a path list (the OS separator between folders) of unpacked-mod folders whose mods install
	// themselves, and again whenever their files change.
	ExtraModsFolder string `json:"extraModsFolder,omitempty"`
	// ExtraModsProfiles is the profile id each extra mods folder installs into, by folder; a folder it does not name
	// installs into the open profile.
	ExtraModsProfiles map[string]string `json:"extraModsProfiles,omitempty"`
	// DevProjects are the mods the player develops for the game in the Develop tab.
	DevProjects       []DevProject `json:"devProjects,omitempty"`
	ShowDotHiddenMods bool         `json:"showDotHiddenMods,omitempty"`
	OldFilesOnUpdate  string       `json:"oldFilesOnUpdate,omitempty"`
	// UnknownLayout is what installing an archive the game's installer has no layout for does: ask (stop, and offer to
	// place it as packed), install (place it as packed, with a note in Problems) or refuse.
	UnknownLayout      string `json:"unknownLayout,omitempty"`
	GameSettingsMode   string `json:"gameSettingsMode,omitempty"`
	CacheClearing      string `json:"cacheClearing,omitempty"`
	DependencyVersions string `json:"dependencyVersions,omitempty"`
	// SyncMode is whether the game's profiles sync into the Mortar-wide sync folder, into SyncOwnFolder, or not at all.
	SyncMode      string `json:"syncMode,omitempty"`
	SyncOwnFolder string `json:"syncOwnFolder,omitempty"`
	// SourceOrder is the comma-separated source ids the player prefers, first first; sources it omits follow in
	// catalog order.
	SourceOrder string `json:"sourceOrder,omitempty"`
	// SourcesOff is the comma-separated source ids the player turned off; Browse neither shows nor searches them.
	SourcesOff string `json:"sourcesOff,omitempty"`
	// BrowseFilters is Browse's "Show" choice for this game: space-separated row=mode pairs (installed, obsolete,
	// broken; off, gray or hide).
	BrowseFilters string `json:"browseFilters,omitempty"`
	// BrowsePicks is the include and exclude categories and the sort the player chose in Browse for this game, as
	// JSON; empty until the player first edits them, which is when the default excludes stop applying.
	BrowsePicks string `json:"browsePicks,omitempty"`
	// HiddenMods are the mods the player hid from Browse; they stay installable from links and imports.
	HiddenMods []HiddenMod `json:"hiddenMods,omitempty"`
	// HiddenLogSources are the sources of game log lines the player hid from the Console.
	HiddenLogSources []HiddenLogSource `json:"hiddenLogSources,omitempty"`
	// ShownLogSources are sources the game's default suppressions hide that the player showed again.
	ShownLogSources []HiddenLogSource `json:"shownLogSources,omitempty"`
	// FavouriteMods are the mods the player starred, as "source:id" keys in lower case; see FavouriteKey.
	FavouriteMods []string `json:"favouriteMods,omitempty"`
	// HiddenAuthors are the authors whose mods Browse leaves out, compared without case.
	HiddenAuthors []string `json:"hiddenAuthors,omitempty"`
	// ListColumns are this game's Mods list columns; empty follows the global default.
	ListColumns []string `json:"listColumns,omitempty"`
}

// PrefSpec is one registry row, served to the CLI and frontend.
type PrefSpec struct {
	Key     string `json:"key"`
	Scope   string `json:"scope"`
	Type    string `json:"type"`
	Default string `json:"default"`
	// GameDefaults holds the games whose default differs from Default, by game id.
	GameDefaults       map[string]string `json:"gameDefaults,omitempty"`
	Min                int               `json:"min,omitempty"`
	Max                int               `json:"max,omitempty"`
	Values             []string          `json:"values,omitempty"`
	ProfileOverridable bool              `json:"profileOverridable,omitempty"`
	// Source is the mod source id a ScopeSource key belongs to, Loader the loader id a ScopeLoader key belongs to.
	Source string `json:"source,omitempty"`
	Loader string `json:"loader,omitempty"`
}

// DefaultFor is the default of a game-scoped key for game, Default for any other.
func (p PrefSpec) DefaultFor(game string) string {
	if v, ok := p.GameDefaults[game]; ok {
		return v
	}
	return p.Default
}

type pref struct {
	spec PrefSpec
	get  func(Settings, string) string
	set  func(*Settings, string, string) error
}

var registry = withDefaults([]pref{
	enumPref("onPlay", ScopeApp, onPlayValues, func(s Settings, _ string) string { return s.OnPlay }, func(s *Settings, _, v string) { s.OnPlay = v }),
	intPref("parallelDownloads", ScopeApp, MinParallelDownloads, MaxParallelDownloads, func(s Settings, _ string) int { return s.ParallelDownloads }, func(s *Settings, _ string, n int) { s.ParallelDownloads = n }),
	intPref("downloadSpeedLimit", ScopeApp, MinDownloadSpeedLimit, MaxDownloadSpeedLimit, func(s Settings, _ string) int { return s.DownloadSpeedLimit }, func(s *Settings, _ string, n int) { s.DownloadSpeedLimit = n }),
	intPref("updateCheckIntervalMinutes", ScopeApp, MinUpdateCheckIntervalMinutes, MaxUpdateCheckIntervalMinutes, func(s Settings, _ string) int { return s.UpdateCheckIntervalMinutes }, func(s *Settings, _ string, n int) { s.UpdateCheckIntervalMinutes = n }),
	ptrPref("checkModUpdatesOnStart", ScopeApp, func(s Settings, _ string) *bool { return s.CheckModUpdatesOnStart }, func(s *Settings, _ string, on bool) { s.CheckModUpdatesOnStart = &on }),
	ptrPref("notifyModUpdates", ScopeApp, func(s Settings, _ string) *bool { return s.NotifyModUpdates }, func(s *Settings, _ string, on bool) { s.NotifyModUpdates = &on }),
	enumPref("updateDigest", ScopeApp, updateDigestValues, func(s Settings, _ string) string { return s.UpdateDigest }, func(s *Settings, _, v string) { s.UpdateDigest = v }),
	boolPref("keepDownloadArchives", ScopeApp, func(s Settings, _ string) bool { return s.KeepDownloadArchives }, func(s *Settings, _ string, on bool) { s.KeepDownloadArchives = on }),
	intPref("storeRetentionDays", ScopeApp, MinStoreRetentionDays, MaxStoreRetentionDays, func(s Settings, _ string) int { return s.StoreRetentionDays }, func(s *Settings, _ string, n int) { s.StoreRetentionDays = n }),
	enumPref("defaultModsView", ScopeApp, modsViewValues, func(s Settings, _ string) string { return s.DefaultModsView }, func(s *Settings, _, v string) { s.DefaultModsView = v }),
	enumPref("implicitModsView", ScopeApp, implicitModsValues, func(s Settings, _ string) string { return s.ImplicitModsView }, func(s *Settings, _, v string) { s.ImplicitModsView = v }),
	enumPref("modPartsView", ScopeApp, modPartsValues, func(s Settings, _ string) string { return s.ModPartsView }, func(s *Settings, _, v string) { s.ModPartsView = v }),
	strPref("listGroupBy", ScopeApp, func(s Settings, _ string) string { return s.ListGroupBy }, func(s *Settings, _, v string) { s.ListGroupBy = v }),
	strPref("listSortColumn", ScopeApp, func(s Settings, _ string) string { return s.ListSortColumn }, func(s *Settings, _, v string) { s.ListSortColumn = v }),
	strPref("listSortDir", ScopeApp, func(s Settings, _ string) string { return s.ListSortDir }, func(s *Settings, _, v string) { s.ListSortDir = v }),
	ptrPref("confirmRemovals", ScopeApp, func(s Settings, _ string) *bool { return s.ConfirmRemovals }, func(s *Settings, _ string, on bool) { s.ConfirmRemovals = &on }),
	ptrPref("backgroundBadgeChecks", ScopeApp, func(s Settings, _ string) *bool { return s.BackgroundBadgeChecks }, func(s *Settings, _ string, on bool) { s.BackgroundBadgeChecks = &on }),
	enumPref("startScreen", ScopeApp, startScreenValues, func(s Settings, _ string) string { return s.StartScreen }, func(s *Settings, _, v string) { s.StartScreen = v }),
	enumPref("antivirus", ScopeApp, antivirusValues, func(s Settings, _ string) string { return s.Antivirus }, func(s *Settings, _, v string) { s.Antivirus = v }),
	strPref("antivirusSocket", ScopeApp, func(s Settings, _ string) string { return s.AntivirusSocket }, func(s *Settings, _, v string) { s.AntivirusSocket = v }),
	strPref("font", ScopeApp, func(s Settings, _ string) string { return s.Font }, func(s *Settings, _, v string) { s.Font = v }),
	strPref("antivirusCommand", ScopeApp, func(s Settings, _ string) string { return s.AntivirusCommand }, func(s *Settings, _, v string) { s.AntivirusCommand = v }),
	enumPref("dates", ScopeApp, datesValues, func(s Settings, _ string) string { return s.Dates }, func(s *Settings, _, v string) { s.Dates = v }),
	enumPref("graphics", ScopeApp, graphicsValues, func(s Settings, _ string) string { return s.Graphics }, func(s *Settings, _, v string) { s.Graphics = v }),
	intPref("trashRetentionDays", ScopeApp, MinTrashRetentionDays, MaxTrashRetentionDays, func(s Settings, _ string) int { return s.TrashRetentionDays }, func(s *Settings, _ string, n int) { s.TrashRetentionDays = n }),
	intPref("historyEventsKept", ScopeApp, MinHistoryEventsKept, MaxHistoryEventsKept, func(s Settings, _ string) int { return s.HistoryEventsKept }, func(s *Settings, _ string, n int) { s.HistoryEventsKept = n }),
	ptrPref("notifyDownloadFinished", ScopeApp, func(s Settings, _ string) *bool { return s.NotifyDownloadFinished }, func(s *Settings, _ string, on bool) { s.NotifyDownloadFinished = &on }),
	ptrPref("notifyDownloadFailed", ScopeApp, func(s Settings, _ string) *bool { return s.NotifyDownloadFailed }, func(s *Settings, _ string, on bool) { s.NotifyDownloadFailed = &on }),
	ptrPref("notifyRunCrashed", ScopeApp, func(s Settings, _ string) *bool { return s.NotifyRunCrashed }, func(s *Settings, _ string, on bool) { s.NotifyRunCrashed = &on }),
	ptrPref("notifySuccess", ScopeApp, func(s Settings, _ string) *bool { return s.NotifySuccess }, func(s *Settings, _ string, on bool) { s.NotifySuccess = &on }),
	ptrPref("desktopDownloadFinished", ScopeApp, func(s Settings, _ string) *bool { return s.DesktopDownloadFinished }, func(s *Settings, _ string, on bool) { s.DesktopDownloadFinished = &on }),
	ptrPref("desktopDownloadFailed", ScopeApp, func(s Settings, _ string) *bool { return s.DesktopDownloadFailed }, func(s *Settings, _ string, on bool) { s.DesktopDownloadFailed = &on }),
	ptrPref("desktopRunCrashed", ScopeApp, func(s Settings, _ string) *bool { return s.DesktopRunCrashed }, func(s *Settings, _ string, on bool) { s.DesktopRunCrashed = &on }),
	ptrPref("desktopModUpdates", ScopeApp, func(s Settings, _ string) *bool { return s.DesktopModUpdates }, func(s *Settings, _ string, on bool) { s.DesktopModUpdates = &on }),
	intPref("uiScale", ScopeApp, MinUIScale, MaxUIScale, func(s Settings, _ string) int { return s.UIScale }, func(s *Settings, _ string, n int) { s.UIScale = n }),
	enumPref("density", ScopeApp, densityValues, func(s Settings, _ string) string { return s.Density }, func(s *Settings, _, v string) { s.Density = v }),
	enumPref("theme", ScopeApp, themeValues, func(s Settings, _ string) string { return s.Theme }, func(s *Settings, _, v string) { s.Theme = v }),
	enumPref("gridCardSize", ScopeApp, gridCardValues, func(s Settings, _ string) string { return s.GridCardSize }, func(s *Settings, _, v string) { s.GridCardSize = v }),
	ptrPref("showAuthorOnCards", ScopeApp, func(s Settings, _ string) *bool { return s.ShowAuthorOnCards }, func(s *Settings, _ string, on bool) { s.ShowAuthorOnCards = &on }),
	ptrPref("markLocalMods", ScopeApp, func(s Settings, _ string) *bool { return s.MarkLocalMods }, func(s *Settings, _ string, on bool) { s.MarkLocalMods = &on }),
	boolPref("centerConfigControls", ScopeApp, func(s Settings, _ string) bool { return s.CenterConfigControls }, func(s *Settings, _ string, on bool) { s.CenterConfigControls = on }),
	browseCardStatsPref(),
	boolPref("touchRipples", ScopeApp, func(s Settings, _ string) bool { return s.TouchRipples }, func(s *Settings, _ string, on bool) { s.TouchRipples = on }),
	enumPref("reduceMotion", ScopeApp, reduceMotionValues, func(s Settings, _ string) string { return s.ReduceMotion }, func(s *Settings, _, v string) { s.ReduceMotion = v }),
	enumPref("profileHero", ScopeApp, heroValues, func(s Settings, _ string) string { return s.ProfileHero }, func(s *Settings, _, v string) { s.ProfileHero = v }),
	ptrPref("reuseFomodChoices", ScopeApp, func(s Settings, _ string) *bool { return s.ReuseFomodChoices }, func(s *Settings, _ string, on bool) { s.ReuseFomodChoices = &on }),
	ptrPref("driftChecks", ScopeApp, func(s Settings, _ string) *bool { return s.DriftChecks }, func(s *Settings, _ string, on bool) { s.DriftChecks = &on }),
	ptrPref("autoInstallMortarUpdates", ScopeApp, func(s Settings, _ string) *bool { return s.AutoInstallMortarUpdates }, func(s *Settings, _ string, on bool) { s.AutoInstallMortarUpdates = &on }),
	sourcePref("nexus", boolPref("autoTrackNexus", ScopeSource, func(s Settings, _ string) bool { return s.AutoTrackNexus }, func(s *Settings, _ string, on bool) { s.AutoTrackNexus = on })),
	intPref("lanPort", ScopeApp, 0, 65535, func(s Settings, _ string) int { return s.LanPort }, func(s *Settings, _ string, n int) { s.LanPort = n }),
	boolPref("lanSharing", ScopeApp, func(s Settings, _ string) bool { return s.LanSharing }, func(s *Settings, _ string, on bool) { s.LanSharing = on }),
	boolPref("lanAllowAnyAddress", ScopeApp, func(s Settings, _ string) bool { return s.LanAllowAnyAddress }, func(s *Settings, _ string, on bool) { s.LanAllowAnyAddress = on }),
	strPref("lanName", ScopeApp, func(s Settings, _ string) string { return s.LanName }, func(s *Settings, _, v string) { s.LanName = v }),
	boolPref("lanAutoAcceptPaired", ScopeApp, func(s Settings, _ string) bool { return s.LanAutoAcceptPaired }, func(s *Settings, _ string, on bool) { s.LanAutoAcceptPaired = on }),
	strPref("downloadFolder", ScopeApp, func(s Settings, _ string) string { return s.DownloadFolder }, func(s *Settings, _, v string) { s.DownloadFolder = v }),
	strPref("syncFolder", ScopeApp, func(s Settings, _ string) string { return s.SyncFolder }, func(s *Settings, _, v string) { s.SyncFolder = v }),
	vortexFolderPref(),
	mo2FolderPref(),
	packFolderPref(),
	strPref("watchFolders", ScopeApp, func(s Settings, _ string) string { return s.WatchFolders }, func(s *Settings, _, v string) { s.WatchFolders = v }),
	enumPref("profileOrder", ScopeApp, profileOrderValues, func(s Settings, _ string) string { return s.ProfileOrder }, func(s *Settings, _, v string) { s.ProfileOrder = v }),
	enumPref("thunderstoreHost", ScopeApp, thunderstoreHostValues, func(s Settings, _ string) string { return s.ThunderstoreHost }, func(s *Settings, _, v string) { s.ThunderstoreHost = v }),
	enumPref("autoRetryDownloads", ScopeApp, autoRetryValues, func(s Settings, _ string) string { return s.AutoRetryDownloads }, func(s *Settings, _, v string) { s.AutoRetryDownloads = v }),
	enumPref("sidebarBadges", ScopeApp, sidebarBadgesValues, func(s Settings, _ string) string { return s.SidebarBadges }, func(s *Settings, _, v string) { s.SidebarBadges = v }),
	ptrPref("shareIncludeDisabledMods", ScopeApp, func(s Settings, _ string) *bool { return s.ShareIncludeDisabledMods }, func(s *Settings, _ string, on bool) { s.ShareIncludeDisabledMods = &on }),
	ptrPref("shareIncludeFomodChoices", ScopeApp, func(s Settings, _ string) *bool { return s.ShareIncludeFomodChoices }, func(s *Settings, _ string, on bool) { s.ShareIncludeFomodChoices = &on }),
	ptrPref("shareIncludeNotes", ScopeApp, func(s Settings, _ string) *bool { return s.ShareIncludeNotes }, func(s *Settings, _ string, on bool) { s.ShareIncludeNotes = &on }),
	ptrPref("shareIncludeConfigFiles", ScopeApp, func(s Settings, _ string) *bool { return s.ShareIncludeConfigFiles }, func(s *Settings, _ string, on bool) { s.ShareIncludeConfigFiles = &on }),
	ptrPref("shareIncludeProblemChoices", ScopeApp, func(s Settings, _ string) *bool { return s.ShareIncludeProblemChoices }, func(s *Settings, _ string, on bool) { s.ShareIncludeProblemChoices = &on }),
	ptrPref("shareIncludeLibraries", ScopeApp, func(s Settings, _ string) *bool { return s.ShareIncludeLibraries }, func(s *Settings, _ string, on bool) { s.ShareIncludeLibraries = &on }),
	sourcePref("nexus", boolPref("verifyNexusMD5", ScopeSource, func(s Settings, _ string) bool { return s.VerifyNexusMD5 }, func(s *Settings, _ string, on bool) { s.VerifyNexusMD5 = on })),
	boolPref("keepInTray", ScopeApp, func(s Settings, _ string) bool { return s.KeepInTray }, func(s *Settings, _ string, on bool) { s.KeepInTray = on }),
	boolPref("includeBetaReleases", ScopeApp, func(s Settings, _ string) bool { return s.IncludeBetaReleases }, func(s *Settings, _ string, on bool) { s.IncludeBetaReleases = on }),
	boolPref("includePrereleaseModVersions", ScopeApp, func(s Settings, _ string) bool { return s.IncludePrereleaseModVersions }, func(s *Settings, _ string, on bool) { s.IncludePrereleaseModVersions = on }),
	boolPref("checkOnlyEnabledMods", ScopeApp, func(s Settings, _ string) bool { return s.CheckOnlyEnabledMods }, func(s *Settings, _ string, on bool) { s.CheckOnlyEnabledMods = on }),
	ptrPref("enableModsWhenInstalled", ScopeApp, func(s Settings, _ string) *bool { return s.EnableModsWhenInstalled }, func(s *Settings, _ string, on bool) { s.EnableModsWhenInstalled = &on }),
	gamePtr("tellWhenLoaderOut", func(g *GameSettings) **bool { return &g.TellWhenLoaderOut }),
	ptrPref("askEndorseMods", ScopeApp, func(s Settings, _ string) *bool { return s.AskEndorseMods }, func(s *Settings, _ string, on bool) { s.AskEndorseMods = &on }),
	listColumnsPref(),
	boolPref("launchAtLogin", ScopeApp, func(s Settings, _ string) bool { return s.LaunchAtLogin }, func(s *Settings, _ string, on bool) {
		s.LaunchAtLogin = on
	}),
	boolPref("showAdultContent", ScopeApp, func(s Settings, _ string) bool { return s.ShowAdultContent }, func(s *Settings, _ string, on bool) { s.ShowAdultContent = on }),
	boolPref("startMinimised", ScopeApp, func(s Settings, _ string) bool { return s.StartMinimised }, func(s *Settings, _ string, on bool) { s.StartMinimised = on }),
	boolPref("rememberWindow", ScopeApp, func(s Settings, _ string) bool { return s.RememberWindow }, func(s *Settings, _ string, on bool) { s.RememberWindow = on }),
	boolPref("systemTitleBar", ScopeApp, func(s Settings, _ string) bool { return s.SystemTitleBar }, func(s *Settings, _ string, on bool) { s.SystemTitleBar = on }),
	enumPref("extensionConnection", ScopeApp, extensionConnectionValues, func(s Settings, _ string) string { return s.ExtensionConnection }, func(s *Settings, _, v string) { s.ExtensionConnection = v }),

	overridable(gameEnum("backupBeforePlay", backupBeforePlayValues, func(g *GameSettings) *string { return &g.BackupBeforePlay })),
	overridable(gameInt("saveBackupsKept", MinSaveBackupsKept, MaxSaveBackupsKept, func(g *GameSettings) *int { return &g.SaveBackupsKept })),
	overridable(gameBool("updateModsBeforePlayDefault", func(g *GameSettings) *bool { return &g.UpdateModsBeforePlayDefault })),
	overridable(gameInt("saveBackupHours", MinSaveBackupHours, MaxSaveBackupHours, func(g *GameSettings) *int { return &g.SaveBackupHours })),
	overridable(gameInt("saveBackupKeep", MinSaveBackupsKept, MaxSaveBackupsKept, func(g *GameSettings) *int { return &g.SaveBackupKeep })),
	overridable(gameInt("runsKept", MinRunsKept, MaxRunsKept, func(g *GameSettings) *int { return &g.RunsKept })),
	overridable(gameInt("consoleLogCap", MinConsoleLogCap, MaxConsoleLogCap, func(g *GameSettings) *int { return &g.ConsoleLogCap })),
	gameStr("nxmDefaultProfile", func(g *GameSettings) *string { return &g.NxmDefaultProfile }),
	overridable(gameEnum("cosmeticConflicts", cosmeticValues, func(g *GameSettings) *string { return &g.CosmeticConflicts })),
	overridable(gameEnum("enableRequirements", enableReqValues, func(g *GameSettings) *string { return &g.EnableRequirements })),
	overridable(gameEnum("disableDependencies", enableReqValues, func(g *GameSettings) *string { return &g.DisableDependencies })),
	overridable(gameEnum("missingRequirements", missingReqValues, func(g *GameSettings) *string { return &g.MissingRequirements })),
	loaderPref("smapi", enumPref("smapiBuilds", ScopeLoader, smapiBuildsValues, func(s Settings, _ string) string { return s.SmapiBuilds }, func(s *Settings, _, v string) { s.SmapiBuilds = v })),
	loaderPref("smapi", pinPref("smapiPin", "smapi")),
	loaderPref("bepinex5", pinPref("bepinex5Pin", "bepinex5")),
	loaderPref("bepisloader", pinPref("bepisloaderPin", "bepisloader")),
	loaderPref("melonloader", pinPref("melonloaderPin", "melonloader")),
	loaderPref("returnofmodding", pinPref("returnofmoddingPin", "returnofmodding")),
	loaderPref("gdweave", pinPref("gdweavePin", "gdweave")),
	loaderPref("lovely", pinPref("lovelyPin", "lovely")),
	loaderPref("northstar", pinPref("northstarPin", "northstar")),
	loaderPref("godotml", pinPref("godotmlPin", "godotml")),
	loaderPref("rivet", pinPref("rivetPin", "rivet")),
	loaderPref("umm", pinPref("ummPin", "umm")),
	loaderPref("shimloader", pinPref("shimloaderPin", "shimloader")),
	overridable(gameEnum("startFirst", startFirstValues, func(g *GameSettings) *string { return &g.StartFirst })),
	strPref("codeEditor", ScopeApp, func(s Settings, _ string) string { return s.CodeEditor }, func(s *Settings, _, v string) { s.CodeEditor = v }),
	strPref("alvrProgram", ScopeApp, func(s Settings, _ string) string { return s.ALVRProgram }, func(s *Settings, _, v string) { s.ALVRProgram = v }),
	overridable(gameEnum("defaultLaunchMethod", launchMethodValues, func(g *GameSettings) *string { return &g.DefaultLaunchMethod })),
	overridable(gameInt("instances", MinInstances, MaxInstances, func(g *GameSettings) *int { return &g.Instances })),
	overridable(gameInt("delaySeconds", MinDelaySeconds, MaxDelaySeconds, func(g *GameSettings) *int { return &g.DelaySeconds })),
	overridable(loaderPref("smapi", ptrPref("showSmapiConsole", ScopeLoader, func(s Settings, _ string) *bool { return s.ShowSmapiConsole }, func(s *Settings, _ string, on bool) { s.ShowSmapiConsole = &on }))),
	overridable(gameBool("skipPlayCheck", func(g *GameSettings) *bool { return &g.SkipPlayCheck })),
	overridable(gameBool("keepPlacedFiles", func(g *GameSettings) *bool { return &g.KeepPlacedFiles })),
	overridable(gameBool("sandboxLaunch", func(g *GameSettings) *bool { return &g.SandboxLaunch })),
	overridable(gameStr("sandboxExtraFolders", func(g *GameSettings) *string { return &g.SandboxExtraFolders })),
	overridable(gameBool("pauseDownloadsWhilePlaying", func(g *GameSettings) *bool { return &g.PauseDownloadsWhilePlaying })),
	overridable(gameBool("skipIntro", func(g *GameSettings) *bool { return &g.SkipIntro })),
	overridable(gameStr("graphicsApi", func(g *GameSettings) *string { return &g.GraphicsAPI })),
	overridable(gameStr("protonVersion", func(g *GameSettings) *string { return &g.ProtonVersion })),
	overridable(consoleLevelPref()),
	overridable(gamePtr("consoleTimestamps", func(g *GameSettings) **bool { return &g.ConsoleTimestamps })),
	overridable(gamePtr("consoleFollow", func(g *GameSettings) **bool { return &g.ConsoleFollow })),
	gameStr("backupLocation", func(g *GameSettings) *string { return &g.BackupLocation }),
	overridable(gameEnum("conflictScanDepth", conflictScanValues, func(g *GameSettings) *string { return &g.ConflictScanDepth })),
	gamePtr("offerNewDownloads", func(g *GameSettings) **bool { return &g.OfferNewDownloads }),
	gameStr("extraModsFolder", func(g *GameSettings) *string { return &g.ExtraModsFolder }),
	gameBool("showDotHiddenMods", func(g *GameSettings) *bool { return &g.ShowDotHiddenMods }),
	gameStr("browseFilters", func(g *GameSettings) *string { return &g.BrowseFilters }),
	gameStr("browsePicks", func(g *GameSettings) *string { return &g.BrowsePicks }),
	gameStr("sourcesOff", func(g *GameSettings) *string { return &g.SourcesOff }),
	gameStr("sourceOrder", func(g *GameSettings) *string { return &g.SourceOrder }),
	overridable(gameEnum("gameSettingsMode", gameSettingsModeValues, func(g *GameSettings) *string { return &g.GameSettingsMode })),
	overridable(gameEnum("cacheClearing", cacheClearingValues, func(g *GameSettings) *string { return &g.CacheClearing })),
	overridable(gameEnum("dependencyVersions", dependencyVersionValues, func(g *GameSettings) *string { return &g.DependencyVersions })),
	gameEnum("syncMode", syncModeValues, func(g *GameSettings) *string { return &g.SyncMode }),
	gameStr("syncOwnFolder", func(g *GameSettings) *string { return &g.SyncOwnFolder }),
	gameEnum("oldFilesOnUpdate", oldFilesValues, func(g *GameSettings) *string { return &g.OldFilesOnUpdate }),
	gameEnum("unknownLayout", unknownLayoutValues, func(g *GameSettings) *string { return &g.UnknownLayout }),
})

// gameLaunchDefaults are the games whose default launch method is not Steam's.
var gameLaunchDefaults = map[string]string{"stardew": LaunchDirect}

// withDefaults fills each row's default from Defaults(), so the registry cannot drift from it.
func withDefaults(rows []pref) []pref {
	d := Defaults()
	for i := range rows {
		p := &rows[i]
		p.spec.Default = p.get(d, "")
		if p.spec.Scope != ScopeGame {
			continue
		}
		for game := range gameLaunchDefaults {
			if v := p.get(d, game); v != p.spec.Default {
				if p.spec.GameDefaults == nil {
					p.spec.GameDefaults = map[string]string{}
				}
				p.spec.GameDefaults[game] = v
			}
		}
	}
	return rows
}

// defaultGameSettingsFor is defaultGameSettings with the game's own launch default.
func defaultGameSettingsFor(game string) GameSettings {
	g := defaultGameSettings()
	if m, ok := gameLaunchDefaults[game]; ok {
		g.DefaultLaunchMethod = m
	}
	return g
}

func defaultGameSettings() GameSettings {
	return GameSettings{
		BackupBeforePlay:            BackupBeforePlayChanged,
		SaveBackupsKept:             DefaultSaveBackupsKept,
		SaveBackupKeep:              DefaultSaveBackupKeep,
		UpdateModsBeforePlayDefault: false,
		RunsKept:                    DefaultRunsKept,
		ConsoleLogCap:               DefaultConsoleLogCap,
		NxmDefaultProfile:           "",
		CosmeticConflicts:           CosmeticCollapsed,
		EnableRequirements:          EnableReqAsk,
		DisableDependencies:         EnableReqAsk,
		MissingRequirements:         MissingReqAsk,
		DefaultLaunchMethod:         LaunchSteam,
		StartFirst:                  StartFirstOff,
		Instances:                   DefaultInstances,
		DelaySeconds:                DefaultDelaySeconds,
		KeepPlacedFiles:             true,
		ConsoleLevel:                ConsoleLevelWarn,
		ConsoleTimestamps:           off(),
		ConsoleFollow:               on(),
		BackupLocation:              "",
		ConflictScanDepth:           ConflictScanFull,
		OfferNewDownloads:           on(),
		TellWhenLoaderOut:           on(),
		OldFilesOnUpdate:            OldFilesAsk,
		UnknownLayout:               UnknownLayoutAsk,
		GameSettingsMode:            GameSettingsEdit,
		CacheClearing:               CacheClearingAuto,
		DependencyVersions:          DependencyNewest,
		SyncMode:                    SyncFollow,
	}
}

// GamePrefs returns stored game prefs merged with defaults.
func (s Settings) GamePrefs(gameID string) GameSettings {
	out := defaultGameSettingsFor(gameID)
	if gameID == "" || s.Games == nil {
		return out
	}
	got, ok := s.Games[gameID]
	if !ok || got == nil {
		return out
	}
	mergeGame(&out, *got)
	return out
}

// gameField reads and writes the GameSettings field pick points at.
func gameField[T any](pick func(*GameSettings) *T) (get func(Settings, string) T, set func(*Settings, string, T)) {
	get = func(s Settings, g string) T {
		gp := s.GamePrefs(g)
		return *pick(&gp)
	}
	set = func(s *Settings, g string, v T) {
		gp := s.GamePrefs(g)
		*pick(&gp) = v
		putGame(s, g, gp)
	}
	return get, set
}

func gameEnum(key string, values []string, pick func(*GameSettings) *string) pref {
	get, set := gameField(pick)
	return enumPref(key, ScopeGame, values, get, set)
}

func gameStr(key string, pick func(*GameSettings) *string) pref {
	get, set := gameField(pick)
	return strPref(key, ScopeGame, get, set)
}

func gameInt(key string, lo, hi int, pick func(*GameSettings) *int) pref {
	get, set := gameField(pick)
	return intPref(key, ScopeGame, lo, hi, get, set)
}

func gameBool(key string, pick func(*GameSettings) *bool) pref {
	get, set := gameField(pick)
	return boolPref(key, ScopeGame, get, set)
}

func gamePtr(key string, pick func(*GameSettings) **bool) pref {
	get, set := gameField(pick)
	return ptrPref(key, ScopeGame, get, func(s *Settings, g string, on bool) { set(s, g, &on) })
}

func putGame(s *Settings, gameID string, g GameSettings) {
	if s.Games == nil {
		s.Games = map[string]*GameSettings{}
	}
	cp := g
	s.Games[gameID] = &cp
}

func mergeGame(dst *GameSettings, src GameSettings) {
	if src.SourceOrder != "" {
		dst.SourceOrder = src.SourceOrder
	}
	if src.SourcesOff != "" {
		dst.SourcesOff = src.SourcesOff
	}
	if src.ProtonVersion != "" {
		dst.ProtonVersion = src.ProtonVersion
	}
	if src.BrowseFilters != "" {
		dst.BrowseFilters = src.BrowseFilters
	}
	if src.BrowsePicks != "" {
		dst.BrowsePicks = src.BrowsePicks
	}
	if src.BackupBeforePlay != "" {
		dst.BackupBeforePlay = src.BackupBeforePlay
	}
	if src.SaveBackupsKept != 0 {
		dst.SaveBackupsKept = src.SaveBackupsKept
	}
	dst.SaveBackupHours = src.SaveBackupHours
	if src.SaveBackupKeep != 0 {
		dst.SaveBackupKeep = src.SaveBackupKeep
	}
	mergeGameTail(dst, src)
}

// mergeGameTail merges the settings that follow the backup fields; src's switches always win.
func mergeGameTail(dst *GameSettings, src GameSettings) {
	dst.UpdateModsBeforePlayDefault = src.UpdateModsBeforePlayDefault
	dst.SkipPlayCheck = src.SkipPlayCheck
	dst.KeepPlacedFiles = src.KeepPlacedFiles
	dst.SandboxLaunch = src.SandboxLaunch
	dst.SandboxExtraFolders = src.SandboxExtraFolders
	dst.PauseDownloadsWhilePlaying = src.PauseDownloadsWhilePlaying
	dst.SkipIntro = src.SkipIntro
	dst.GraphicsAPI = src.GraphicsAPI
	if src.RunsKept != 0 {
		dst.RunsKept = src.RunsKept
	}
	if src.ConsoleLogCap != 0 {
		dst.ConsoleLogCap = src.ConsoleLogCap
	}
	dst.NxmDefaultProfile = src.NxmDefaultProfile
	if src.CosmeticConflicts != "" {
		dst.CosmeticConflicts = src.CosmeticConflicts
	}
	if src.EnableRequirements != "" {
		dst.EnableRequirements = src.EnableRequirements
	}
	if src.DisableDependencies != "" {
		dst.DisableDependencies = src.DisableDependencies
	}
	if src.MissingRequirements != "" {
		dst.MissingRequirements = src.MissingRequirements
	}
	if src.StartFirst != "" {
		dst.StartFirst = src.StartFirst
	}
	if src.DefaultLaunchMethod != "" {
		dst.DefaultLaunchMethod = src.DefaultLaunchMethod
	}
	if src.Instances != 0 {
		dst.Instances = src.Instances
	}
	if src.DelaySeconds != 0 {
		dst.DelaySeconds = src.DelaySeconds
	}
	if src.ConsoleLevel != "" {
		dst.ConsoleLevel = src.ConsoleLevel
	}
	if src.ConsoleTimestamps != nil {
		dst.ConsoleTimestamps = src.ConsoleTimestamps
	}
	if src.ConsoleFollow != nil {
		dst.ConsoleFollow = src.ConsoleFollow
	}
	dst.BackupLocation = src.BackupLocation
	if src.ConflictScanDepth != "" {
		dst.ConflictScanDepth = src.ConflictScanDepth
	}
	if src.OfferNewDownloads != nil {
		dst.OfferNewDownloads = src.OfferNewDownloads
	}
	if src.TellWhenLoaderOut != nil {
		dst.TellWhenLoaderOut = src.TellWhenLoaderOut
	}
	if src.LastDownloadsSeen != 0 {
		dst.LastDownloadsSeen = src.LastDownloadsSeen
	}
	if src.LastSweepGameVersion != "" {
		dst.LastSweepGameVersion = src.LastSweepGameVersion
	}
	dst.LaunchPresetTemplates = append([]LaunchPresetTemplate(nil), src.LaunchPresetTemplates...)
	dst.ExtraModsFolder = src.ExtraModsFolder
	dst.ExtraModsProfiles = maps.Clone(src.ExtraModsProfiles)
	dst.DevProjects = slices.Clone(src.DevProjects)
	dst.ShowDotHiddenMods = src.ShowDotHiddenMods
	dst.ListColumns = slices.Clone(src.ListColumns)
	dst.HiddenMods = slices.Clone(src.HiddenMods)
	dst.HiddenLogSources = slices.Clone(src.HiddenLogSources)
	dst.ShownLogSources = slices.Clone(src.ShownLogSources)
	dst.HiddenAuthors = slices.Clone(src.HiddenAuthors)
	dst.FavouriteMods = slices.Clone(src.FavouriteMods)
	if src.OldFilesOnUpdate != "" {
		dst.OldFilesOnUpdate = src.OldFilesOnUpdate
	}
	if src.UnknownLayout != "" {
		dst.UnknownLayout = src.UnknownLayout
	}
	if src.GameSettingsMode != "" {
		dst.GameSettingsMode = src.GameSettingsMode
	}
	if src.CacheClearing != "" {
		dst.CacheClearing = src.CacheClearing
	}
	if src.DependencyVersions != "" {
		dst.DependencyVersions = src.DependencyVersions
	}
	if src.SyncMode != "" {
		dst.SyncMode = src.SyncMode
	}
	dst.SyncOwnFolder = src.SyncOwnFolder
}

func normalizeGame(id string, g *GameSettings) {
	d := defaultGameSettingsFor(id)
	maps.DeleteFunc(g.ExtraModsProfiles, func(dir, _ string) bool { return !slices.Contains(g.ExtraModsFolderList(), dir) })
	if len(g.ListColumns) > 0 {
		g.ListColumns = sanitizeListColumns(g.ListColumns)
	}
	if !slices.Contains(backupBeforePlayValues, g.BackupBeforePlay) {
		g.BackupBeforePlay = d.BackupBeforePlay
	}
	if g.SaveBackupsKept < MinSaveBackupsKept || g.SaveBackupsKept > MaxSaveBackupsKept {
		g.SaveBackupsKept = d.SaveBackupsKept
	}
	if g.SaveBackupHours < MinSaveBackupHours || g.SaveBackupHours > MaxSaveBackupHours {
		g.SaveBackupHours = d.SaveBackupHours
	}
	if g.SaveBackupKeep < MinSaveBackupsKept || g.SaveBackupKeep > MaxSaveBackupsKept {
		g.SaveBackupKeep = d.SaveBackupKeep
	}
	if g.RunsKept < MinRunsKept || g.RunsKept > MaxRunsKept {
		g.RunsKept = d.RunsKept
	}
	if g.ConsoleLogCap < MinConsoleLogCap || g.ConsoleLogCap > MaxConsoleLogCap {
		g.ConsoleLogCap = d.ConsoleLogCap
	}
	if !slices.Contains(cosmeticValues, g.CosmeticConflicts) {
		g.CosmeticConflicts = d.CosmeticConflicts
	}
	normalizeGameTail(g, d)
}

// normalizeGameTail resets the requirement, launch, console and sync fields of g that are out of range to d's.
func normalizeGameTail(g *GameSettings, d GameSettings) {
	if !slices.Contains(enableReqValues, g.EnableRequirements) {
		g.EnableRequirements = d.EnableRequirements
	}
	if !slices.Contains(enableReqValues, g.DisableDependencies) {
		g.DisableDependencies = d.DisableDependencies
	}
	if !slices.Contains(missingReqValues, g.MissingRequirements) {
		g.MissingRequirements = d.MissingRequirements
	}
	if !slices.Contains(startFirstValues, g.StartFirst) {
		g.StartFirst = d.StartFirst
	}
	if !slices.Contains(launchMethodValues, g.DefaultLaunchMethod) {
		g.DefaultLaunchMethod = d.DefaultLaunchMethod
	}
	if g.Instances < MinInstances || g.Instances > MaxInstances {
		g.Instances = d.Instances
	}
	if g.DelaySeconds < MinDelaySeconds || g.DelaySeconds > MaxDelaySeconds {
		g.DelaySeconds = d.DelaySeconds
	}
	if !validConsoleLevel(g.ConsoleLevel) {
		g.ConsoleLevel = d.ConsoleLevel
	}
	if g.ConsoleTimestamps == nil {
		g.ConsoleTimestamps = d.ConsoleTimestamps
	}
	if g.ConsoleFollow == nil {
		g.ConsoleFollow = d.ConsoleFollow
	}
	if !slices.Contains(conflictScanValues, g.ConflictScanDepth) {
		g.ConflictScanDepth = d.ConflictScanDepth
	}
	if g.OfferNewDownloads == nil {
		g.OfferNewDownloads = d.OfferNewDownloads
	}
	if g.TellWhenLoaderOut == nil {
		g.TellWhenLoaderOut = d.TellWhenLoaderOut
	}
	if !slices.Contains(oldFilesValues, g.OldFilesOnUpdate) {
		g.OldFilesOnUpdate = d.OldFilesOnUpdate
	}
	if !slices.Contains(unknownLayoutValues, g.UnknownLayout) {
		g.UnknownLayout = d.UnknownLayout
	}
	if !slices.Contains(cacheClearingValues, g.CacheClearing) {
		g.CacheClearing = d.CacheClearing
	}
	if !slices.Contains(dependencyVersionValues, g.DependencyVersions) {
		g.DependencyVersions = d.DependencyVersions
	}
	if !slices.Contains(syncModeValues, g.SyncMode) {
		g.SyncMode = d.SyncMode
	}
	if !slices.Contains(gameSettingsModeValues, g.GameSettingsMode) {
		g.GameSettingsMode = d.GameSettingsMode
	}
}

func validateGame(g GameSettings) error {
	if !slices.Contains(backupBeforePlayValues, g.BackupBeforePlay) {
		return fmt.Errorf("backup before play must be changed, always or never, got %q", g.BackupBeforePlay)
	}
	if g.SaveBackupsKept < MinSaveBackupsKept || g.SaveBackupsKept > MaxSaveBackupsKept {
		return fmt.Errorf("launch backups kept must be %d to %d, got %d", MinSaveBackupsKept, MaxSaveBackupsKept, g.SaveBackupsKept)
	}
	if g.SaveBackupHours < MinSaveBackupHours || g.SaveBackupHours > MaxSaveBackupHours {
		return fmt.Errorf("save backup hours must be %d to %d, got %d", MinSaveBackupHours, MaxSaveBackupHours, g.SaveBackupHours)
	}
	if g.SaveBackupKeep < MinSaveBackupsKept || g.SaveBackupKeep > MaxSaveBackupsKept {
		return fmt.Errorf("scheduled save backups kept must be %d to %d, got %d", MinSaveBackupsKept, MaxSaveBackupsKept, g.SaveBackupKeep)
	}
	if g.RunsKept < MinRunsKept || g.RunsKept > MaxRunsKept {
		return fmt.Errorf("runs kept must be %d to %d, got %d", MinRunsKept, MaxRunsKept, g.RunsKept)
	}
	if g.ConsoleLogCap < MinConsoleLogCap || g.ConsoleLogCap > MaxConsoleLogCap {
		return fmt.Errorf("console log cap must be %d to %d, got %d", MinConsoleLogCap, MaxConsoleLogCap, g.ConsoleLogCap)
	}
	if !slices.Contains(cosmeticValues, g.CosmeticConflicts) {
		return fmt.Errorf("cosmetic conflicts must be collapsed, expanded or hidden, got %q", g.CosmeticConflicts)
	}
	if !slices.Contains(enableReqValues, g.EnableRequirements) {
		return fmt.Errorf("enable requirements must be always, ask or never, got %q", g.EnableRequirements)
	}
	if !slices.Contains(enableReqValues, g.DisableDependencies) {
		return fmt.Errorf("disable dependencies must be always, ask or never, got %q", g.DisableDependencies)
	}
	if !slices.Contains(missingReqValues, g.MissingRequirements) {
		return fmt.Errorf("missing requirements must be ask, autodownload or never, got %q", g.MissingRequirements)
	}
	if !slices.Contains(launchMethodValues, g.DefaultLaunchMethod) {
		return fmt.Errorf("default launch method must be steam or direct, got %q", g.DefaultLaunchMethod)
	}
	if g.Instances < MinInstances || g.Instances > MaxInstances {
		return fmt.Errorf("instances must be %d to %d, got %d", MinInstances, MaxInstances, g.Instances)
	}
	if g.DelaySeconds < MinDelaySeconds || g.DelaySeconds > MaxDelaySeconds {
		return fmt.Errorf("delay seconds must be %d to %d, got %d", MinDelaySeconds, MaxDelaySeconds, g.DelaySeconds)
	}
	if !validConsoleLevel(g.ConsoleLevel) {
		return fmt.Errorf("console level must be a level, or levels joined by commas, got %q", g.ConsoleLevel)
	}
	if !slices.Contains(conflictScanValues, g.ConflictScanDepth) {
		return fmt.Errorf("conflict scan depth must be full or skipImages, got %q", g.ConflictScanDepth)
	}
	if !slices.Contains(oldFilesValues, g.OldFilesOnUpdate) {
		return fmt.Errorf("old files on update must be ask, delete or keep, got %q", g.OldFilesOnUpdate)
	}
	if !slices.Contains(unknownLayoutValues, g.UnknownLayout) {
		return fmt.Errorf("unknown layout must be ask, install or refuse, got %q", g.UnknownLayout)
	}
	if !slices.Contains(cacheClearingValues, g.CacheClearing) {
		return fmt.Errorf("cache clearing must be auto or off, got %q", g.CacheClearing)
	}
	if !slices.Contains(syncModeValues, g.SyncMode) {
		return fmt.Errorf("sync mode must be follow, own or off, got %q", g.SyncMode)
	}
	if !slices.Contains(dependencyVersionValues, g.DependencyVersions) {
		return fmt.Errorf("dependency versions must be newest or exact, got %q", g.DependencyVersions)
	}
	if !slices.Contains(gameSettingsModeValues, g.GameSettingsMode) {
		return fmt.Errorf("game settings mode must be edit or warn, got %q", g.GameSettingsMode)
	}
	return nil
}

// PrefSpecs is the descriptor the frontend renders.
func PrefSpecs() []PrefSpec {
	out := make([]PrefSpec, len(registry))
	for i, p := range registry {
		out[i] = p.spec
	}
	return out
}

func lookupPref(key string) (pref, bool) {
	for _, p := range registry {
		if p.spec.Key == key {
			return p, true
		}
	}
	return pref{}, false
}

func requireGame(p pref, game string) error {
	if p.spec.Scope != ScopeGame {
		return nil
	}
	if strings.TrimSpace(game) == "" {
		return fmt.Errorf("setting %q is per-game; pass --game", p.spec.Key)
	}
	return nil
}

// Lookup returns the string form of one setting. Game-scoped keys need game.
func (s Settings) Lookup(key string) (string, error) {
	return s.LookupGame(key, "")
}

// LookupGame returns one setting, using game for ScopeGame keys.
func (s Settings) LookupGame(key, game string) (string, error) {
	p, ok := lookupPref(key)
	if !ok {
		return "", fmt.Errorf("unknown setting %q", key)
	}
	if err := requireGame(p, game); err != nil {
		return "", err
	}
	if p.spec.Scope != ScopeGame {
		game = ""
	}
	return p.get(s, game), nil
}

// AllPrefsGame returns app keys, plus game keys when game is set.
func (s Settings) AllPrefsGame(game string) [][2]string {
	out := make([][2]string, 0, len(registry))
	for _, p := range registry {
		if p.spec.Scope == ScopeGame && game == "" {
			continue
		}
		g := game
		if p.spec.Scope != ScopeGame {
			g = ""
		}
		out = append(out, [2]string{p.spec.Key, p.get(s, g)})
	}
	return out
}

// ApplyKeyGame writes one CLI setting onto s.
func ApplyKeyGame(s *Settings, key, value, game string) error {
	p, ok := lookupPref(key)
	if !ok {
		return fmt.Errorf("unknown setting %q", key)
	}
	if err := requireGame(p, game); err != nil {
		return err
	}
	if p.spec.Scope != ScopeGame {
		game = ""
	}
	// Each pref's own setter parses and bounds its value.
	return p.set(s, game, value)
}

func enumPref(key, scope string, values []string, get func(Settings, string) string, set func(*Settings, string, string)) pref {
	return pref{
		spec: PrefSpec{Key: key, Scope: scope, Type: TypeEnum, Values: values},
		get:  get,
		set: func(s *Settings, game, raw string) error {
			if !slices.Contains(values, raw) {
				return fmt.Errorf("must be %s, got %q", strings.Join(values, ", "), raw)
			}
			set(s, game, raw)
			return nil
		},
	}
}

func intPref(key, scope string, lo, hi int, get func(Settings, string) int, set func(*Settings, string, int)) pref {
	return pref{
		spec: PrefSpec{Key: key, Scope: scope, Type: TypeInt, Min: lo, Max: hi},
		get:  func(s Settings, g string) string { return strconv.Itoa(get(s, g)) },
		set: func(s *Settings, game, raw string) error {
			n, err := strconv.Atoi(raw)
			if err != nil {
				return fmt.Errorf("not an integer: %s", raw)
			}
			if n < lo || n > hi {
				return fmt.Errorf("%s must be %d to %d, got %d", key, lo, hi, n)
			}
			set(s, game, n)
			return nil
		},
	}
}

func boolSetter(set func(*Settings, string, bool)) func(*Settings, string, string) error {
	return func(s *Settings, game, raw string) error {
		on, err := parseBool(raw)
		if err != nil {
			return err
		}
		set(s, game, on)
		return nil
	}
}

func boolPref(key, scope string, get func(Settings, string) bool, set func(*Settings, string, bool)) pref {
	return pref{
		spec: PrefSpec{Key: key, Scope: scope, Type: TypeBool},
		get:  func(s Settings, g string) string { return strconv.FormatBool(get(s, g)) },
		set:  boolSetter(set),
	}
}

func ptrPref(key, scope string, get func(Settings, string) *bool, set func(*Settings, string, bool)) pref {
	return pref{
		spec: PrefSpec{Key: key, Scope: scope, Type: TypeBool},
		get: func(s Settings, g string) string {
			v := get(s, g)
			if v == nil {
				v = get(Defaults(), g)
			}
			return strconv.FormatBool(*v)
		},
		set: boolSetter(set),
	}
}

func strPref(key, scope string, get func(Settings, string) string, set func(*Settings, string, string)) pref {
	return pref{
		spec: PrefSpec{Key: key, Scope: scope, Type: TypeString},
		get:  get,
		set: func(s *Settings, game, raw string) error {
			set(s, game, raw)
			return nil
		},
	}
}

// packFolderPref accepts only an existing folder that holds Gale's database or r2modman's per-game folders, or "" to
// clear it.
func packFolderPref() pref {
	return pref{
		spec: PrefSpec{Key: "packFolder", Scope: ScopeApp, Type: TypeString},
		get:  func(s Settings, _ string) string { return s.PackFolder },
		set: func(s *Settings, _, raw string) error {
			if raw != "" && !(galefile.HasDatabase(raw) || r2modman.IsDataFolder(raw)) {
				return fmt.Errorf("%s has no r2modman or Gale data", raw)
			}
			s.PackFolder = raw
			return nil
		},
	}
}

// vortexFolderPref accepts only an existing folder holding Vortex's state.v2, or "" to clear it.
func vortexFolderPref() pref {
	return pref{
		spec: PrefSpec{Key: "vortexFolder", Scope: ScopeApp, Type: TypeString},
		get:  func(s Settings, _ string) string { return s.VortexFolder },
		set: func(s *Settings, _, raw string) error {
			if raw != "" {
				if !safefs.IsDir(filepath.Join(raw, "state.v2")) {
					return fmt.Errorf("%s has no Vortex data (state.v2)", raw)
				}
			}
			s.VortexFolder = raw
			return nil
		},
	}
}

// mo2FolderPref accepts only an existing folder holding ModOrganizer.ini or ModOrganizer.exe, or "" to clear it.
func mo2FolderPref() pref {
	return pref{
		spec: PrefSpec{Key: "mo2Folder", Scope: ScopeApp, Type: TypeString},
		get:  func(s Settings, _ string) string { return s.MO2Folder },
		set: func(s *Settings, _, raw string) error {
			if raw != "" && !safefs.IsFile(filepath.Join(raw, "ModOrganizer.ini")) && !safefs.IsFile(filepath.Join(raw, "ModOrganizer.exe")) {
				return fmt.Errorf("%s has no Mod Organizer 2 data (ModOrganizer.ini or ModOrganizer.exe)", raw)
			}
			s.MO2Folder = raw
			return nil
		},
	}
}

// listColumnsPref is the global Mods list columns as a comma-separated list of column ids.
func listColumnsPref() pref {
	return pref{
		spec: PrefSpec{Key: "listColumns", Scope: ScopeApp, Type: TypeString},
		get:  func(s Settings, _ string) string { return strings.Join(s.ListColumns, ",") },
		set: func(s *Settings, _, raw string) error {
			ids := strings.Split(raw, ",")
			for _, id := range ids {
				if !knownListColumn(id) {
					return fmt.Errorf("unknown list column %q", id)
				}
			}
			s.ListColumns = sanitizeListColumns(ids)
			return nil
		},
	}
}
