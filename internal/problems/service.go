package problems

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	cp "github.com/Rethunk-Tech/go-contentpatcher"
	"github.com/Rethunk-Tech/go-dotnet"
	"github.com/Rethunk-Tech/go-safefs/diskcache"
	"github.com/Rethunk-Tech/go-smapiweb"
	"github.com/Rethunk-Tech/mortar/internal/components"
	"github.com/Rethunk-Tech/mortar/internal/framework"
	"github.com/Rethunk-Tech/mortar/internal/game"
	"github.com/Rethunk-Tech/mortar/internal/github"
	"github.com/Rethunk-Tech/mortar/internal/loader"
	"github.com/Rethunk-Tech/mortar/internal/loader/folder"
	"github.com/Rethunk-Tech/mortar/internal/loader/smapi/smapimanifest"
	"github.com/Rethunk-Tech/mortar/internal/meta"
	"github.com/Rethunk-Tech/mortar/internal/mod"
	"github.com/Rethunk-Tech/mortar/internal/nexussvc"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/settings"
	"github.com/Rethunk-Tech/mortar/internal/source"
	"github.com/Rethunk-Tech/mortar/internal/source/thunderstore"
	"github.com/Rethunk-Tech/mortar/internal/store"
)

// Service exposes the problem checks to the frontend.
type Service struct {
	home     string
	settings *settings.Store
	profiles *profile.Store
	meta     Meta
	// nexusCache is where Nexus page details are cached (the data folder's, not the home folder's).
	nexusCache *diskcache.Cache
	Runs       RunReader
	// Damage lists the game's store items whose files failed verification; nil means none.
	Damage func(game string) map[string]store.Damage
	// NexusFiles, when set, confirms flagged updates against Nexus's live file lists in one call.
	NexusFiles NexusFilesOf
	// NexusPages gives the page data of many Nexus mods in a few batched requests; nil when signed out or unwired.
	NexusPages NexusPagesOf
	// GitHub reads the releases of GitHub-installed mods' repositories; nil leaves them to SMAPI's update keys.
	GitHub *github.Client
	// DevPackages lists the Thunderstore packages the player develops for the game; updates to them are held back.
	DevPackages func(gameID string) []string
	// Throttle waits for a source's turn to be asked (the download queue's per-source limit) and returns the func that
	// ends it; nil asks without waiting.
	Throttle func(ctx context.Context, source string) (release func(), err error)
	// SaveFarms gives the farm of each save the profile plays; nil leaves farm-limited conflicts as they are.
	SaveFarms func(ctx context.Context, gameID, profileID string) []SaveFarm
	// AfterFirstCheck runs once, when the first problem check has finished: startup has settled by then.
	AfterFirstCheck func()
	firstCheck      sync.Once
	// Installing reports whether the download queue still has work for the profile; nil means never.
	Installing func(gameID, profileID string) bool
	// Emit sends ChangedEvent when rows a check answered without come in.
	Emit func(name string, data any)

	mu    sync.Mutex
	drift map[string]driftScan
	// repoAsked counts the GitHub repository lookups made since repoSince.
	repoSince time.Time
	repoAsked int
	// driftBusy marks the profiles with a background drift scan running; driftScanner replaces the store's scan in tests.
	driftBusy    map[string]bool
	driftScanner func(game, id string) ([]profile.Drift, error)
	cache        map[string]cached
	updates      map[string]cachedUpdates
	checks       map[string]*problemCall
	smapi        map[string]func() smapiAnswer
	assets       map[string]cachedIndex
	// orphans are the keys of the unneeded implicit mods the last check outside an install reported, per profile.
	orphans map[string]map[string]bool
	long    map[string]*longPathWalk
	// lastSaved is the digest of the check stored for Last under each cache name, so an unchanged one is not rewritten.
	lastSaved map[string][sha256.Size]byte
}

type problemCall struct {
	done     chan struct{}
	result   Result
	once     sync.Once
	joined   chan struct{}
	joinOnce sync.Once
}

func (s *Service) shareCheck(ctx context.Context, key string, check func() Result) (Result, error) {
	s.mu.Lock()
	if call, ok := s.checks[key]; ok {
		call.joinOnce.Do(func() { close(call.joined) })
		s.mu.Unlock()
		select {
		case <-call.done:
			return call.result, nil
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
	}
	call := &problemCall{done: make(chan struct{}), joined: make(chan struct{})}
	s.checks[key] = call
	s.mu.Unlock()

	var r Result
	// A check that panics still ends the call, so the key is not stranded for joiners and the next check.
	defer func() {
		s.mu.Lock()
		call.once.Do(func() {
			call.result = r
			delete(s.checks, key)
			close(call.done)
		})
		s.mu.Unlock()
	}()
	r = check()
	return r, nil
}

type cachedUpdates struct {
	fingerprint string
	at          time.Time
	result      UpdatesResult
	// smapiOnly is SMAPI's answer alone, as a Problems check keeps it; Updates still asks the game's sources.
	smapiOnly bool
}

// cached is a result with the fingerprint of the mods and environment it was computed for.
type cached struct {
	fingerprint string
	result      Result
	// until is when a result with unknown parts expires, so a lookup that failed is retried soon
	// without re-running the whole check on every refresh; zero for complete results.
	until time.Time
	// sameJob is the result's same-job rows; the fingerprint covers their inputs (the mods and the last run).
	sameJob []framework.Redundant
}

const unknownResultTTL = 2 * time.Minute

func (c cached) fresh(fp string, now time.Time) bool {
	return c.fingerprint == fp && (c.until.IsZero() || now.Before(c.until))
}

func NewService(home string, s *settings.Store, profiles *profile.Store, m *meta.Client) *Service {
	var nexusCache *diskcache.Cache
	if m != nil {
		nexusCache = m.Cache()
	}
	return &Service{home: home, settings: s, profiles: profiles, meta: m, nexusCache: nexusCache, drift: map[string]driftScan{}, cache: map[string]cached{}, updates: map[string]cachedUpdates{}, checks: map[string]*problemCall{}, assets: map[string]cachedIndex{}, orphans: map[string]map[string]bool{}, long: map[string]*longPathWalk{}}
}

func platform() string {
	switch runtime.GOOS {
	case "windows":
		return "Windows"
	}
	return "Linux"
}

// Environment reads the versions from the game's logs; without an install they stay empty.
//
//wails:ignore
func (s *Service) Environment(id string) Environment {
	env := Environment{Platform: platform(), VersionScheme: game.VersionScheme(id)}
	env.Nexus, _ = game.NexusTitle(id)
	env.Thunderstore = thunderstoreKey(id)
	if s.DevPackages != nil {
		env.DevPackages = s.DevPackages(id)
	}
	if game.Find(id) == nil {
		return env
	}
	set := s.settings.Get()
	dir, err := game.InstallDir(s.home, set, id)
	if err != nil || dir == "" {
		return env
	}
	st, _ := game.LoaderStatus(id, "", dir, set.Loaders)
	env.GameVersion, env.APIVersion = st.GameVersion, st.Version
	// A loader that does not know the game's version leaves the one the game's last run logged.
	env.GameVersion = cmp.Or(env.GameVersion, set.LastPlayed[id].GameVersion)
	return env
}

// playerLog is the text of the Unity player log a loader's analyzers read, empty when the loader reads none or the log
// is not there. The game keeps one player log for every profile, so it is read only for the profile that ran last.
func (s *Service) playerLog(gameID, profileID string, l loader.Loader) string {
	w, ok := l.(loader.WithPlayerLog)
	if !ok || s.settings == nil {
		return ""
	}
	if !s.ranLastHere(gameID, profileID) {
		return ""
	}
	return game.GameLogText(s.home, s.settings.Get(), gameID, w.PlayerLogRole())
}

// gameLog is the text of the game's own log and crash report, empty when it keeps neither or has not written them. A
// game that keeps its log and its crash report apart (Vintage Story) has its mod failures in both.
func (s *Service) gameLog(gameID, profileID string) string {
	if s.settings == nil || !s.ranLastHere(gameID, profileID) {
		return ""
	}
	return game.GameLogText(s.home, s.settings.Get(), gameID, game.PathLog, game.PathCrashLog)
}

// ranLastHere is false when another profile of the game ran after this one, whose game-wide log is then not this
// profile's.
func (s *Service) ranLastHere(gameID, profileID string) bool {
	if s.Runs == nil {
		return true
	}
	all, err := s.profiles.List(gameID)
	if err != nil {
		return false
	}
	others := make([]string, 0, len(all))
	for _, p := range all {
		if p.ID != profileID {
			others = append(others, p.ID)
		}
	}
	return ranLast(s.Runs, gameID, profileID, others)
}

// nexusDomain is the Nexus domain of a game, empty when Nexus does not host it.
func nexusDomain(gameID string) string {
	t, _ := game.NexusTitle(gameID)
	return t.Domain
}

func fingerprint(env Environment, mods []framework.Mod, runID string) string {
	var b strings.Builder
	b.WriteString(env.GameVersion + "|" + env.APIVersion + "|run:" + runID + "|dev:" + strings.Join(env.DevPackages, ","))
	for _, m := range mods {
		b.WriteString("\n" + m.Key + "|" + string(m.ModID()) + "|" + m.Version + "|" + m.Name + "|ch:" + m.UpdateChannel)
		b.WriteString("|desc:" + m.Description)
		if m.Enabled {
			b.WriteString("|on")
		}
		if m.Implicit {
			b.WriteString("|implicit")
		}
		if m.Folder != "" {
			if info, err := os.Stat(filepath.Join(m.Folder, "content.json")); err == nil {
				b.WriteString("|" + strconv.FormatInt(info.ModTime().UnixNano(), 10))
			}
			if info, err := os.Stat(filepath.Join(m.Folder, "config.json")); err == nil {
				b.WriteString("|config:" + strconv.FormatInt(info.ModTime().UnixNano(), 10))
			}
		}
		for _, d := range m.Dependencies {
			b.WriteString("|" + string(d.ModID()) + ">=" + d.MinimumVersion)
		}
		for _, id := range m.LoadAfter {
			b.WriteString("|after:" + string(id))
		}
	}
	return b.String()
}

func (s *Service) installed(gameID, id string) ([]framework.Mod, error) {
	mods, _, _, err := s.installedWithUnreadable(gameID, id)
	return mods, err
}

// installedWithUnreadable is installed plus a Damaged row for each mod whose manifest is gone or no longer parses,
// both from one read of the manifests, and the profile's packages, so a check reads them once.
func (s *Service) installedWithUnreadable(gameID, id string) ([]framework.Mod, []Damaged, []profile.PackageRef, error) {
	installed, bad, err := s.profiles.InstalledWithUnreadable(gameID, id)
	if err != nil {
		return nil, nil, nil, err
	}
	mods := make([]framework.Mod, len(installed))
	for i, m := range installed {
		mods[i] = framework.Mod{
			Key: m.Key, SourceKind: m.Source.Kind, SourceVersion: m.Source.Version, SourceModID: m.Source.ModID, SourceCategory: m.Source.Category, SourceName: m.Source.Name, SourceRepo: m.Source.Repo, SourceDigest: m.Source.Digest, SourceFolder: m.Source.Folder, Enabled: m.Enabled, Folder: m.Folder,
			Pinned: m.Pinned, Implicit: m.Implicit, SkipVersion: m.SkipVersion, SkipSources: m.SkipSources, IgnoreUpdates: m.IgnoreUpdates,
			UpdateChannel: m.UpdateChannel,
			LoadAfter:     m.LoadAfter, Manifest: m.Manifest,
		}
	}
	all, err := s.profiles.Packages(gameID, id)
	if err == nil {
		withPluginDependencies(mods, all)
	}
	return mods, unreadableRows(bad), all, nil
}

// Problems checks the profile's mods and leaves out each conflict's evidence, which is most of the result and
// only an expanded row shows; ConflictEvidence fetches it.
func (s *Service) Problems(ctx context.Context, gameID, id string) (Result, error) {
	r, err := s.problems(ctx, gameID, id, true)
	return s.withoutEvidence(r, err)
}

// ProblemsNoWait is Problems for the window's own loads, answered before the paths-too-long walk of changed mods ends:
// until it does, the result holds the rows the walk before found, and ChangedEvent names the profile when the new ones
// are in. The walk is about a sixth of a cold check of an 800-mod profile, for a row only Windows builds show.
func (s *Service) ProblemsNoWait(ctx context.Context, gameID, id string) (Result, error) {
	r, err := s.problems(ctx, gameID, id, false)
	r, err = s.withoutEvidence(r, err)
	if err == nil {
		s.saveLast(gameID, id, r)
	}
	return r, err
}

func (s *Service) withoutEvidence(r Result, err error) (Result, error) {
	if s.AfterFirstCheck != nil {
		s.firstCheck.Do(s.AfterFirstCheck)
	}
	if err != nil {
		return r, err
	}
	r.AssetConflicts = slices.Clone(r.AssetConflicts)
	for i := range r.AssetConflicts {
		r.AssetConflicts[i].Evidence = nil
	}
	r.Dismissed = slices.Clone(r.Dismissed)
	for i, d := range r.Dismissed {
		if d.AssetConflict != nil {
			c := *d.AssetConflict
			c.Evidence = nil
			r.Dismissed[i].AssetConflict = &c
		}
	}
	return r, nil
}

// ConflictEvidence returns the per-pack evidence of one asset conflict, shown or dismissed.
func (s *Service) ConflictEvidence(ctx context.Context, gameID, id, kind, target string) ([]framework.ConflictEvidence, error) {
	r, err := s.ProblemsWithEvidence(ctx, gameID, id)
	if err != nil {
		return nil, err
	}
	for _, c := range r.AssetConflicts {
		if c.Kind == kind && c.Target == target {
			return c.Evidence, nil
		}
	}
	for _, d := range r.Dismissed {
		if c := d.AssetConflict; c != nil && c.Kind == kind && c.Target == target {
			return c.Evidence, nil
		}
	}
	return []framework.ConflictEvidence{}, nil
}

// ProblemsWithEvidence is Problems with every conflict's evidence. The answer is kept until the mods or versions
// change, unless a lookup failed, in which case the next call tries again.
//
//wails:ignore
func (s *Service) ProblemsWithEvidence(ctx context.Context, gameID, id string) (Result, error) {
	return s.problems(ctx, gameID, id, true)
}

// problems is ProblemsWithEvidence, waiting for the paths-too-long walk only when wait is set.
func (s *Service) problems(ctx context.Context, gameID, id string, wait bool) (Result, error) {
	if s.Installing == nil || !s.Installing(gameID, id) {
		if _, err := s.profiles.RepairFolderEntries(gameID, id); err != nil {
			slog.Warn("problems: repair folder entries", "game", gameID, "profile", id, "err", err)
		}
	}
	mods, unreadable, all, err := s.installedWithUnreadable(gameID, id)
	if err != nil {
		return Result{}, err
	}
	env := s.Environment(gameID)
	runID := ""
	if s.Runs != nil {
		lastID, err := s.Runs.LastRunID(gameID, id)
		if err == nil {
			runID = lastID
		}
	}
	// A newer known-broken list changes what is flagged without any mod changing.
	fp := fingerprint(env, mods, runID) + "|broken:" + strconv.FormatUint(components.KnownBrokenFor(ctx, gameID).Serial, 10)
	depth := settings.ConflictScanFull
	if s.settings != nil {
		depth = settings.ResolveAt(s.settings.Get(), "conflictScanDepth", settings.Scope{Game: gameID, Profile: id}, s.profileOverrides(gameID, id))
	}
	fp += "|scan:" + depth
	installing := s.Installing != nil && s.Installing(gameID, id)
	if installing {
		fp += "|installing"
	}
	settingRows := s.gameSettingFailures(gameID, id)
	for _, f := range settingRows {
		fp = strings.Join([]string{fp, "setting", f.Plugin}, "|")
	}
	pkgs := slices.DeleteFunc(slices.Clone(all), func(p profile.PackageRef) bool { return !p.Enabled })
	pkgKeys := make([]string, len(pkgs))
	for i, p := range pkgs {
		pkgKeys[i] = p.Key
	}
	fp += "|pkgs:" + strings.Join(pkgKeys, ",")
	key := gameID + "/" + id
	s.mu.Lock()
	c, ok := s.cache[key]
	s.mu.Unlock()
	walk := func() *longPathWalk {
		return s.longPathWalkOf(gameID, id, fp, func() []LongPath { return s.longPaths(gameID, id, mods) })
	}
	if ok && c.fresh(fp, time.Now()) {
		return s.withDrift(gameID, id, fp, wait, unreadable, s.withLongPaths(ctx, walk(), wait, s.withDismissed(gameID, id, s.withCompat(ctx, s.withSaveFarms(ctx, gameID, id, c.result), gameID, mods, c.sameJob))))
	}

	checkKey := key + "\x00" + fp
	s.mu.Lock()
	if c, ok := s.cache[key]; ok && c.fresh(fp, time.Now()) {
		s.mu.Unlock()
		return s.withDrift(gameID, id, fp, wait, unreadable, s.withLongPaths(ctx, walk(), wait, s.withDismissed(gameID, id, s.withCompat(ctx, s.withSaveFarms(ctx, gameID, id, c.result), gameID, mods, c.sameJob))))
	}
	s.mu.Unlock()

	r, err := s.shareCheck(ctx, checkKey, func() Result {
		return s.runCheck(ctx, checkJob{
			gameID: gameID, id: id, key: key, runID: runID, mods: mods, env: env, depth: depth, pkgs: pkgs, allPkgs: all,
			settingRows: settingRows, installing: installing, walk: walk,
		})
	})
	if err != nil {
		return Result{}, err
	}
	entry := cached{fingerprint: fp, result: r, sameJob: s.sameJobRows(gameID, id, mods)}
	s.mu.Lock()
	if r.Unknown {
		entry.until = time.Now().Add(unknownResultTTL)
	}
	s.cache[key] = entry
	s.mu.Unlock()
	return s.withDrift(gameID, id, fp, wait, unreadable, s.withLongPaths(ctx, walk(), wait, s.withDismissed(gameID, id, s.withCompat(ctx, s.withSaveFarms(ctx, gameID, id, r), gameID, mods, entry.sameJob))))
}

// checkJob is what one full problems check reads, gathered before the check runs.
type checkJob struct {
	gameID, id, key, runID string
	mods                   []framework.Mod
	env                    Environment
	depth                  string
	pkgs                   []profile.PackageRef
	// allPkgs is pkgs with the switched-off ones too.
	allPkgs     []profile.PackageRef
	settingRows []LoadFailure
	installing  bool
	walk        func() *longPathWalk
}

func (s *Service) runCheck(ctx context.Context, j checkJob) Result {
	gameID, id, mods, env := j.gameID, j.id, j.mods, j.env
	env.SkipImageOverlap = j.depth == settings.ConflictScanSkipImages
	env.DropIns = components.KnownBrokenFor(ctx, gameID).DropIns()
	// Updates are asked first, so the broken-mod check reads the same answers instead of asking again.
	var updates Result
	m := Meta(s.metaFor(gameID))
	if s.meta != nil {
		if got := s.addUpdateTiming(ctx, &updates, j); len(got) > 0 {
			m = &answeredMeta{Meta: m, got: maps.Clone(got)}
		}
	}
	r := Check(ctx, m, env, mods, s.NexusPages.Requirements(gameID))
	owners := sync.OnceValue(func() map[string]framework.Mod { return pluginOwners(mods) })
	enabledMods := slices.DeleteFunc(slices.Clone(mods), func(x framework.Mod) bool { return !x.Enabled })
	r.Broken = append(r.Broken, authorMarkedMods(s.nexusCache, env.Nexus.Domain, enabledMods)...)
	flagged, flagsFailed := s.sourceFlagged(ctx, gameID, env.Nexus.Domain, enabledMods)
	renameUnsure := s.renameDatasetNamed(ctx, gameID, id, env.Nexus.Domain)
	r.Broken = append(r.Broken, flagged...)
	r.Unknown = r.Unknown || flagsFailed || renameUnsure
	s.addLoaderFailures(&r, j, owners)
	r.LoadFailures = append(r.LoadFailures, j.settingRows...)
	s.addPackageChecks(ctx, &r, j, enabledMods)
	addPluginDeps(&r, j.allPkgs, mods)
	s.addRunErrors(&r, j, owners)
	r.Timings = append(r.Timings, updates.Timings...)
	logCheckTimings(id, r.Timings)
	r.Cleanup = s.settleOrphans(j.key, r.Cleanup, j.installing)
	// The walk starts once the rest of the check is done, so it never slows an answer that does not wait for it.
	s.recordHealthAfter(j.walk(), gameID, id, env, mods, r)
	return r
}

func (s *Service) addLoaderFailures(r *Result, j checkJob, owners func() map[string]framework.Mod) {
	gameID, id := j.gameID, j.id
	l, ok := game.LoaderOf(gameID, s.profiles.LoaderID(gameID, id))
	if ok {
		if dir, err := s.profiles.ProfileDir(gameID, id); err == nil {
			r.LoadFailures = loaderFailures(l, loader.ProfileView{Game: gameID, Dir: dir}, s.playerLog(gameID, id, l), owners, packagePatchers(j.pkgs, j.mods))
		}
		if f, bad := gameVersionFailure(gameID, l, j.env); bad {
			r.LoadFailures = append(r.LoadFailures, f)
		}
		r.LoadFailures = append(r.LoadFailures, s.extensionFailures(gameID, id, l)...)
	}
	if game.HasPath(gameID, game.PathLog) {
		if _, own := l.(loader.WithLogs); !own {
			r.LoadFailures = append(r.LoadFailures, gameLogFailures(s.gameLog(gameID, id), j.mods)...)
		}
	}
}

func (s *Service) addPackageChecks(ctx context.Context, r *Result, j checkJob, enabledMods []framework.Mod) {
	if src, ok := thunderstore.Registered(); ok {
		var failed bool
		r.Deprecated, failed = deprecatedPackages(ctx, src, thunderstoreKey(j.gameID), "", j.pkgs)
		r.Unknown = r.Unknown || failed
	}
	deprecated := map[string]bool{}
	for _, d := range r.Deprecated {
		deprecated[d.Key] = true
	}
	var devNames []string
	if s.DevPackages != nil {
		devNames = s.DevPackages(j.gameID)
	}
	developed := map[string]bool{}
	for _, p := range j.pkgs {
		developed[p.Key] = slices.ContainsFunc(devNames, func(n string) bool { return strings.EqualFold(n, p.Name) }) ||
			slices.ContainsFunc(j.mods, func(m framework.Mod) bool { return m.Key == p.Key && m.SourceFolder != "" })
	}
	r.PluginClashes = pluginClashes(j.pkgs, deprecated, developed)
	r.Broken = append(r.Broken, knownBrokenMods(ctx, j.gameID, j.env.GameVersion, j.pkgs, enabledMods)...)
}

func addPluginDeps(r *Result, all []profile.PackageRef, mods []framework.Mod) {
	missing, incompatible := pluginDeps(all, mods)
	declared := map[string]dotnet.Declared{}
	for _, p := range all {
		if p.Enabled {
			declared[p.Key] = declaredIn(p.Dir)
		}
	}
	r.Broken = append(r.Broken, pluginCycles(all, declared)...)
	r.Missing = append(r.Missing, dropCovered(missing, r.Missing)...)
	for _, f := range incompatible {
		if !slices.ContainsFunc(r.LoadFailures, func(x LoadFailure) bool { return x.Key == f.Key && x.Kind == f.Kind }) {
			r.LoadFailures = append(r.LoadFailures, f)
		}
	}
}

func (s *Service) addRunErrors(r *Result, j checkJob, owners func() map[string]framework.Mod) {
	if s.Runs == nil || j.runID == "" {
		if r.RunErrors == nil {
			r.RunErrors = []RunError{}
		}
		return
	}
	_, summary, err := s.Runs.LastRunSummary(j.gameID, j.id)
	if err != nil {
		return
	}
	r.RunErrors = RunErrorsFromSummary(j.runID, summary, j.mods, owners)
	r.LoadFailures = append(r.LoadFailures, startFailure(j.runID, summary)...)
	// A mod listed under errors after load needs no second row for the same errors, unless the run crashed.
	r.RunErrors = slices.DeleteFunc(r.RunErrors, func(e RunError) bool {
		return !e.Severe && slices.ContainsFunc(r.LoadFailures, func(f LoadFailure) bool { return f.Ran && f.Key == e.Key })
	})
}

// sharedUpdates asks SMAPI's API about the profile once for every caller waiting on it: a Problems check and the
// Updates call that loads beside it want the same answer.
func (s *Service) sharedUpdates(ctx context.Context, gameID, id, fp string, env Environment, mods []framework.Mod, enabledOnly bool) smapiAnswer {
	key := gameID + "/" + id + "\x00" + strconv.FormatBool(enabledOnly) + fp
	s.mu.Lock()
	call, ok := s.smapi[key]
	if !ok {
		call = sync.OnceValue(func() smapiAnswer {
			defer func() {
				s.mu.Lock()
				delete(s.smapi, key)
				s.mu.Unlock()
			}()
			m := &answeredMeta{Meta: s.metaFor(gameID), got: map[string]smapiweb.UpdateResult{}}
			// One caller giving up must not leave the others with an unknown answer.
			r := checkUpdates(context.WithoutCancel(ctx), m, env, mods, enabledOnly, false, s.NexusFiles)
			return smapiAnswer{result: r, got: m.got}
		})
		if s.smapi == nil {
			s.smapi = map[string]func() smapiAnswer{}
		}
		s.smapi[key] = call
	}
	s.mu.Unlock()
	a := call()
	a.result.Updates = slices.Clone(a.result.Updates)
	return a
}

type smapiAnswer struct {
	result UpdatesResult
	got    map[string]smapiweb.UpdateResult
}

// answeredMeta remembers each mod's update answer and asks only about the mods it has none for. It is used by one
// goroutine at a time.
type answeredMeta struct {
	Meta
	got map[string]smapiweb.UpdateResult
}

func (a *answeredMeta) CheckUpdates(ctx context.Context, req meta.UpdateRequest) []smapiweb.UpdateResult {
	key := func(m smapiweb.InstalledMod) string {
		return m.ID + "|" + strings.Join(m.UpdateKeys, ",") + "|" + m.Version
	}
	ask := req
	ask.Mods = nil
	for _, m := range req.Mods {
		if _, ok := a.got[key(m)]; !ok {
			ask.Mods = append(ask.Mods, m)
		}
	}
	if len(ask.Mods) > 0 {
		got := a.Meta.CheckUpdates(ctx, ask)
		if len(got) != len(ask.Mods) {
			return nil // a game with no update service answers nothing
		}
		for i, r := range got {
			a.got[key(ask.Mods[i])] = r
		}
	}
	out := make([]smapiweb.UpdateResult, len(req.Mods))
	for i, m := range req.Mods {
		out[i] = a.got[key(m)]
	}
	return out
}

// addUpdateTiming asks for the profile's updates, keeps the answer for Updates, and returns what SMAPI said per mod.
func (s *Service) addUpdateTiming(ctx context.Context, r *Result, j checkJob) map[string]smapiweb.UpdateResult {
	enabledOnly := false
	if s.settings != nil {
		enabledOnly = s.settings.Get().CheckOnlyEnabledMods
	}
	updateStart := time.Now()
	ufp := s.updatesFingerprint(j.gameID, j.id, j.env, j.mods)
	a := s.sharedUpdates(ctx, j.gameID, j.id, ufp, j.env, j.mods, enabledOnly)
	ur := a.result
	asked := 0
	for _, x := range j.mods {
		if (profile.Source{Kind: x.SourceKind}).Bundled() || (enabledOnly && !x.Enabled) {
			continue
		}
		asked++
	}
	r.Timings = append(r.Timings, CheckTiming{Name: "updates", Ms: time.Since(updateStart).Milliseconds(), Count: asked})
	if s.updates == nil || ur.Unknown {
		return a.got
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.updates[j.key]; !ok || c.smapiOnly || c.fingerprint != ufp {
		s.updates[j.key] = cachedUpdates{fingerprint: ufp, at: time.Now(), result: ur, smapiOnly: true}
	}
	return a.got
}

// settleOrphans keeps the count steady while the queue installs: a dependency lands before the mod that needs it, so
// every implicit mod it brings in reads as unneeded until that mod does. During an install only the unneeded mods an
// earlier check already reported stay listed; once the queue is idle the full list returns.
func (s *Service) settleOrphans(profileKey string, rows []framework.Cleanup, installing bool) []framework.Cleanup {
	s.mu.Lock()
	defer s.mu.Unlock()
	known, seen := s.orphans[profileKey]
	if installing && seen {
		return slices.DeleteFunc(slices.Clone(rows), func(c framework.Cleanup) bool { return c.Reason == orphanReason && !known[c.Key] })
	}
	if !installing {
		now := map[string]bool{}
		for _, c := range rows {
			if c.Reason == orphanReason {
				now[c.Key] = true
			}
		}
		s.orphans[profileKey] = now
	}
	return rows
}

func (s *Service) withSaveFarms(ctx context.Context, gameID, id string, r Result) Result {
	if s.SaveFarms != nil {
		r.AssetConflicts = scopeToSaveFarms(r.AssetConflicts, s.SaveFarms(ctx, gameID, id))
	}
	return r
}

// ForgetCached drops every result and scan Mortar holds in memory, after the cache folder is cleared,
// so the next check reads and fetches everything afresh.
//
//wails:ignore
func (s *Service) ForgetCached() {
	s.mu.Lock()
	s.cache = map[string]cached{}
	s.drift = map[string]driftScan{}
	s.updates = map[string]cachedUpdates{}
	s.assets = map[string]cachedIndex{}
	s.long = map[string]*longPathWalk{}
	s.mu.Unlock()
	framework.Forget()
	nexussvc.ForgetDecoded()
}

// driftRescan is how long one drift scan answers repeated checks of an unchanged profile, such as the focus events
// of switching windows; a change to the mods or to the recorded baseline rescans at once.
const driftRescan = 5 * time.Second

type driftScan struct {
	key   string
	at    time.Time
	drift []profile.Drift
}

// withDrift adds the drift rows. When a scan answered before and the caller does not wait, that answer stands while
// a new scan runs behind it, and ChangedEvent names the profile if its rows differ; a first scan is always waited for.
func (s *Service) withDrift(gameID, id, fp string, wait bool, unreadable []Damaged, r Result) (Result, error) {
	r.Damaged = append(s.damagedMods(gameID, id), unreadable...)
	if s.settings != nil && !s.settings.Get().DriftChecksOn() {
		r.Drift = []profile.Drift{}
		return r, nil
	}
	memo := gameID + "/" + id
	key := fp + "|" + s.profiles.DriftBaseline(gameID, id)
	s.mu.Lock()
	last, ok := s.drift[memo]
	s.mu.Unlock()
	if ok && last.key == key && time.Since(last.at) < driftRescan {
		r.Drift = last.drift
		return r, nil
	}
	if ok && !wait {
		r.Drift = last.drift
		s.rescanDriftBehind(gameID, id, memo, key, last.drift)
		return r, nil
	}
	drift, err := s.scanDrift(gameID, id, memo, key)
	if err != nil {
		return Result{}, err
	}
	r.Drift = drift
	return r, nil
}

func (s *Service) scanDrift(gameID, id, memo, key string) ([]profile.Drift, error) {
	scan := s.profiles.ScanModsDrift
	if s.driftScanner != nil {
		scan = s.driftScanner
	}
	drift, err := scan(gameID, id)
	if err != nil {
		return nil, err
	}
	if drift == nil {
		drift = []profile.Drift{}
	}
	s.mu.Lock()
	s.drift[memo] = driftScan{key: key, at: time.Now(), drift: drift}
	s.mu.Unlock()
	return drift, nil
}

// rescanDriftBehind scans in the background, one scan per profile at a time.
func (s *Service) rescanDriftBehind(gameID, id, memo, key string, was []profile.Drift) {
	s.mu.Lock()
	if s.driftBusy[memo] {
		s.mu.Unlock()
		return
	}
	if s.driftBusy == nil {
		s.driftBusy = map[string]bool{}
	}
	s.driftBusy[memo] = true
	s.mu.Unlock()
	go func() {
		drift, err := s.scanDrift(gameID, id, memo, key)
		s.mu.Lock()
		delete(s.driftBusy, memo)
		s.mu.Unlock()
		if err == nil && !slices.Equal(drift, was) && s.Emit != nil {
			s.Emit(ChangedEvent, Changed{Game: gameID, Profile: id})
		}
	}()
}

func (s *Service) withDismissed(gameID, id string, r Result) Result {
	tokens := s.settings.Get().Dismissed[dismissBucket(gameID, id)]
	var dismissed []DismissedProblem
	r.AssetConflicts, dismissed = hideDismissed(r.AssetConflicts, tokens)
	r.Dismissed = append(r.Dismissed, dismissed...)
	r.Broken, dismissed = hideDismissedBroken(r.Broken, tokens)
	r.Dismissed = append(r.Dismissed, dismissed...)
	r.Deprecated, dismissed = hideDismissedDeprecated(r.Deprecated, tokens)
	r.Dismissed = append(r.Dismissed, dismissed...)
	r.Compat, dismissed = hideDismissedCompat(r.Compat, tokens)
	r.Dismissed = append(r.Dismissed, dismissed...)
	r.Missing, dismissed = hideDismissedListed(r.Missing, tokens)
	r.Dismissed = append(r.Dismissed, dismissed...)
	r.Settings, dismissed = hideDismissedSettings(r.Settings, tokens)
	r.Dismissed = append(r.Dismissed, dismissed...)
	r.Redundant, dismissed = hideDismissedRedundant(r.Redundant, tokens)
	r.Dismissed = append(r.Dismissed, dismissed...)
	if s.Runs != nil {
		runID, _ := s.Runs.LastRunID(gameID, id)
		r.LoadFailures, dismissed = hideDismissedLoadFailures(r.LoadFailures, runID, tokens)
		r.Dismissed = append(r.Dismissed, dismissed...)
		r.RunErrors, dismissed = hideDismissedRunErrors(r.RunErrors, runID, tokens)
		r.Dismissed = append(r.Dismissed, dismissed...)
	}
	if s.profiles != nil {
		r.Replaced, _ = s.profiles.ReplacedFiles(gameID, id)
	}
	return r
}

// RestoreReplaced puts one replaced file back over the package's own and keeps it as a changed copy.
func (s *Service) RestoreReplaced(_ context.Context, gameID, id, path string) error {
	if err := s.profiles.RestoreReplaced(gameID, id, path); err != nil {
		return err
	}
	s.ForgetCached()
	return nil
}

// DeleteReplaced removes every file sync replaced in the profile.
func (s *Service) DeleteReplaced(_ context.Context, gameID, id string) error {
	if err := s.profiles.DeleteReplaced(gameID, id); err != nil {
		return err
	}
	s.ForgetCached()
	return nil
}

// DismissLoadFailure hides one load failure row of the profile's newest run until the next run is recorded.
func (s *Service) DismissLoadFailure(_ context.Context, gameID, id, kind, plugin, message string) error {
	return s.dismissForRun(gameID, id, loadFailureKind, func(runID string) string {
		return loadFailureToken(runID, LoadFailure{Kind: kind, Plugin: plugin, Message: message})
	})
}

// DismissRunError hides the newest run's errors row for the mod with this key until the next run is recorded.
func (s *Service) DismissRunError(_ context.Context, gameID, id, key string) error {
	if key == "" {
		return errors.New("missing mod key")
	}
	return s.dismissForRun(gameID, id, runErrorKind, func(runID string) string { return runErrorToken(runID, key) })
}

// dismissForRun stores the newest run's token of kind, dropping that kind's tokens from earlier runs, which are over.
func (s *Service) dismissForRun(gameID, id, kind string, token func(runID string) string) error {
	if s.Runs == nil {
		return errors.New("no run to dismiss a row of")
	}
	runID, err := s.Runs.LastRunID(gameID, id)
	if err != nil || runID == "" {
		return errors.New("no run to dismiss a row of")
	}
	bucket := dismissBucket(gameID, id)
	prefix := kind + "\t"
	tok := token(runID)
	_, err = s.settings.Update(func(v *settings.Settings) {
		next := maps.Clone(v.Dismissed)
		if next == nil {
			next = map[string][]string{}
		}
		kept := slices.DeleteFunc(slices.Clone(next[bucket]), func(t string) bool {
			return strings.HasPrefix(t, prefix) && !strings.HasPrefix(t, prefix+runID+"\t")
		})
		if !slices.Contains(kept, tok) {
			kept = append(kept, tok)
		}
		next[bucket] = kept
		v.Dismissed = next
	})
	return err
}

// DismissRunProblem hides a problem the run logs report for a mod, in this run and every later one, until it is
// restored: a mod author loading a newer copy of their own mod on purpose is told once.
func (s *Service) DismissRunProblem(_ context.Context, gameID, id, kind, mod string) error {
	if kind == "" || mod == "" {
		return errors.New("missing run problem")
	}
	return s.appendDismissed(dismissBucket(gameID, id), runProblemToken(kind, mod))
}

// DismissRedundant hides one Redundant row for this profile: the mod key, with the keys of the mods that make it
// redundant, of the given kind. The row returns when a different set of mods makes it redundant.
func (s *Service) DismissRedundant(_ context.Context, gameID, id, kind, key string, by []string) error {
	if kind == "" || key == "" {
		return errors.New("missing redundant mod")
	}
	return s.appendDismissed(dismissBucket(gameID, id), redundantToken(kind, key, by))
}

// DismissAbandonedMod hides the advice rows about a mod's standing (author-marked broken, deprecated, on the
// compatibility list) for this profile until the mod is gone.
func (s *Service) DismissAbandonedMod(_ context.Context, gameID, id string, uniqueID mod.ID) error {
	if uniqueID == "" {
		return errors.New("missing mod id")
	}
	return s.appendDismissed(dismissBucket(gameID, id), modAdviceToken(uniqueID))
}

// DismissListedRequirement hides a Nexus-listed requirement for this profile until it is gone.
func (s *Service) DismissListedRequirement(_ context.Context, gameID, id string, uniqueID mod.ID) error {
	if uniqueID == "" {
		return errors.New("missing requirement id")
	}
	token := dismissToken("listed", uniqueID.Fold())
	return s.appendDismissed(dismissBucket(gameID, id), token)
}

// DismissSetting hides one compatibility setting for this profile until its patch group is gone.
func (s *Service) DismissSetting(_ context.Context, gameID, id string, uniqueID mod.ID, field string) error {
	if uniqueID == "" || strings.TrimSpace(field) == "" {
		return errors.New("missing setting")
	}
	return s.appendDismissed(dismissBucket(gameID, id), settingToken(uniqueID, field))
}

// RememberSettingChoice keeps a setting hint hidden while its chosen value remains current.
func (s *Service) RememberSettingChoice(_ context.Context, gameID, id string, uniqueID mod.ID, field, value string) error {
	field = strings.TrimSpace(field)
	if uniqueID == "" || field == "" {
		return errors.New("missing setting")
	}
	token := settingChoiceToken(uniqueID, field, value)
	return s.appendDismissed(dismissBucket(gameID, id), token)
}

// ConflictImageCrop returns a PNG data URL of uniqueID's FromFile cropped to x,y,w,h, clamped to the image.
func (s *Service) ConflictImageCrop(_ context.Context, gameID, id string, uniqueID mod.ID, fromFile string, x, y, w, h int) (string, error) {
	mods, err := s.installed(gameID, id)
	if err != nil {
		return "", err
	}
	fromFile = cp.ContentReference("", fromFile)
	if uniqueID == "" || fromFile == "" {
		return "", errors.New("missing pack or image")
	}
	for _, m := range mods {
		if !mod.Equal(m.ModID(), uniqueID) {
			continue
		}
		return cp.CropPackImage(m.Folder, fromFile, x, y, w, h)
	}
	return "", errors.New("unknown pack")
}

// DismissAssetConflict hides a Content Patcher overlap for this profile until it is gone.
func (s *Service) DismissAssetConflict(_ context.Context, gameID, id, kind, target string) error {
	kind, target = strings.TrimSpace(kind), strings.TrimSpace(target)
	if kind == "" || target == "" {
		return errors.New("missing conflict kind or target")
	}
	token := dismissToken(kind, target)
	return s.appendDismissed(dismissBucket(gameID, id), token)
}

func (s *Service) appendDismissed(bucket, token string) error {
	return s.settings.AppendDismissed(bucket, token)
}

func (s *Service) RestoreDismissed(_ context.Context, gameID, id, token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return errors.New("missing dismissal token")
	}
	bucket := dismissBucket(gameID, id)
	_, err := s.settings.Update(func(v *settings.Settings) {
		current := v.Dismissed[bucket]
		if !slices.Contains(current, token) {
			return
		}
		next := maps.Clone(v.Dismissed)
		next[bucket] = slices.Delete(slices.Clone(current), slices.Index(current, token), slices.Index(current, token)+1)
		v.Dismissed = next
	})
	return err
}

// Updates lists the newer versions SMAPI's API suggests for the profile's mods. The answer is kept for an hour
// or until the mods or versions change, unless SMAPI's API could not be reached, in which case the next call
// tries again.
func (s *Service) Updates(ctx context.Context, gameID, id string) (UpdatesResult, error) {
	return s.updatesFor(ctx, gameID, id, false)
}

// CheckUpdatesNow asks SMAPI's API again for every mod in the profile, ignoring cached answers: the explicit
// "Check for updates" (F5).
func (s *Service) CheckUpdatesNow(ctx context.Context, gameID, id string) (UpdatesResult, error) {
	return s.updatesFor(ctx, gameID, id, true)
}

func (s *Service) updatesFor(ctx context.Context, gameID, id string, fresh bool) (UpdatesResult, error) {
	mods, err := s.installed(gameID, id)
	if err != nil {
		return UpdatesResult{}, err
	}
	env := s.Environment(gameID)
	cutoff := s.profiles.ModsUpTo(gameID, id)
	fp := s.updatesFingerprint(gameID, id, env, mods)
	key := gameID + "/" + id
	s.mu.Lock()
	c, ok := s.updates[key]
	s.mu.Unlock()
	cachedSMAPI := ok && !fresh && c.fingerprint == fp && time.Since(c.at) < updatesTTL
	if cachedSMAPI && !c.smapiOnly {
		return withRequests(withKnownBroken(components.KnownBrokenFor(ctx, gameID), env.GameVersion, withCautions(s.hideDeveloped(gameID, mods, hideUpdates(c.result, mods, s.settings.Get())), mods)), gameID, id), nil
	}
	set := s.settings.Get()
	var r UpdatesResult
	if cachedSMAPI {
		r = c.result
		r.Updates = slices.Clone(r.Updates)
		// A Problems check kept this answer without applying it.
		s.fixStaleManifests(gameID, id, r.Held)
	} else {
		if fresh {
			r = checkUpdates(ctx, s.metaFor(gameID), env, mods, set.CheckOnlyEnabledMods, true, s.NexusFiles)
		} else {
			r = s.sharedUpdates(ctx, gameID, id, fp, env, mods, set.CheckOnlyEnabledMods).result
		}
		s.fixStaleManifests(gameID, id, r.Held)
	}
	r.Updates = s.curseforgeSwitches(ctx, gameID, mods, r.Updates)
	found, failed := s.sourceUpdates(source.WithCutoff(ctx, cutoff), gameID, mods, r.Updates)
	r.Updates = oncePerItem(append(r.Updates, found...))
	r.Unknown = r.Unknown || failed
	if !r.Unknown {
		s.mu.Lock()
		s.updates[key] = cachedUpdates{fingerprint: fp, at: time.Now(), result: r}
		s.mu.Unlock()
	}
	return withRequests(withKnownBroken(components.KnownBrokenFor(ctx, gameID), env.GameVersion, withCautions(s.hideDeveloped(gameID, mods, hideUpdates(r, mods, set)), mods)), gameID, id), nil
}

// updatesFingerprint keys a saved update answer; the profile's cutoff changes which versions the sources offer.
func (s *Service) updatesFingerprint(gameID, id string, env Environment, mods []framework.Mod) string {
	var cutoff time.Time
	if s.profiles != nil {
		cutoff = s.profiles.ModsUpTo(gameID, id)
	}
	return fingerprint(env, mods, "cutoff:"+cutoff.String())
}

// fixStaleManifests sets each manifest whose download is already the suggested version to that version, so SMAPI
// stops offering an update that is installed. Authors often forget to bump a manifest; the download's version is
// the truth.
func (s *Service) fixStaleManifests(gameID, id string, held []Held) {
	if s.profiles == nil {
		return
	}
	fixed := 0
	for _, h := range held {
		if h.Reason != HeldCurrent {
			continue
		}
		if err := s.profiles.FixStaleManifest(gameID, id, h.Key, h.ID, h.Version); err != nil {
			slog.Warn("updates: could not fix the manifest", "game", id, "id2", h.ID, "err", err)
			continue
		}
		fixed++
	}
	if fixed > 0 {
		slog.Info("updates: set stale manifest versions to their download's version", "game", id, "fixed", fixed)
	}
}

func (s *Service) hideDeveloped(gameID string, mods []framework.Mod, r UpdatesResult) UpdatesResult {
	var packages []string
	if s.DevPackages != nil {
		packages = s.DevPackages(gameID)
	}
	return holdDeveloped(r, packages, mods)
}

func hideUpdates(r UpdatesResult, mods []framework.Mod, set settings.Settings) UpdatesResult {
	return HideHeld(r, mods, set.IncludePrereleaseModVersions, set.SmapiBuilds)
}

// recordHealthAfter records the check's health point once walk has its rows, which the count includes.
func (s *Service) recordHealthAfter(walk *longPathWalk, gameID, id string, env Environment, mods []framework.Mod, r Result) {
	s.afterLongPaths(walk, func() {
		r.LongPaths = walk.rows
		s.recordHealth(gameID, id, env, mods, r)
	})
}

func (s *Service) recordHealth(gameID, id string, env Environment, mods []framework.Mod, r Result) {
	if s.profiles == nil {
		return
	}
	dir, err := s.profiles.ProfileDir(gameID, id)
	if err != nil {
		return
	}
	r = s.withDismissed(gameID, id, r)
	point := profile.HealthPoint{
		At:       time.Now().UTC(),
		Problems: r.Count(),
		Warnings: r.WarningCount(),
		Updates:  s.visibleUpdateCount(gameID, id, env, mods),
	}
	_ = profile.AppendHealth(dir, point)
}

func (s *Service) visibleUpdateCount(gameID, id string, env Environment, mods []framework.Mod) int {
	if s.settings == nil {
		return 0
	}
	fp := s.updatesFingerprint(gameID, id, env, mods)
	key := gameID + "/" + id
	s.mu.Lock()
	c, ok := s.updates[key]
	s.mu.Unlock()
	if !ok || c.fingerprint != fp {
		return 0
	}
	return len(hideUpdates(c.result, mods, s.settings.Get()).Updates)
}

// UpdateWarning is the Play dialog after a game update: the last launched Stardew version versus the installed one.
type UpdateWarning struct {
	Changed   bool     `json:"changed"`
	Recorded  string   `json:"recorded"`
	Installed string   `json:"installed"`
	Broken    []Broken `json:"broken"`
}

// UpdateWarning reports whether the installed game differs from the last successful launch, and which of this
// profile's mods the compatibility data marks broken for it. A loader that cannot read the game's version is compared
// by the Steam build of the install.
func (s *Service) UpdateWarning(ctx context.Context, gameID, id string) (UpdateWarning, error) {
	env := s.Environment(gameID)
	set := s.settings.Get()
	played := set.LastPlayed[gameID]
	read, build := s.installedGame(set, gameID)
	recorded, installed := played.GameVersion, read
	if read == "" {
		recorded, installed = game.BuildLabel(played.Build), game.BuildLabel(build)
	}
	if !loader.VersionChanged(recorded, installed) {
		return versionChangeWarning(recorded, installed, nil), nil
	}
	mods, err := s.installed(gameID, id)
	if err != nil {
		return UpdateWarning{}, err
	}
	return versionChangeWarning(recorded, installed, Check(ctx, s.metaFor(gameID), env, mods, nil).Broken), nil
}

// installedGame is the game version the loader reads from the install, "" when it reads none, and the Steam build of
// the install.
func (s *Service) installedGame(set settings.Settings, gameID string) (version, build string) {
	if game.Find(gameID) == nil {
		return "", ""
	}
	dir, err := game.InstallDir(s.home, set, gameID)
	if err != nil || dir == "" {
		return "", ""
	}
	st, _ := game.LoaderStatus(gameID, "", dir, set.Loaders)
	return st.GameVersion, game.InstallBuild(gameID, dir)
}

func versionChangeWarning(recorded, installed string, broken []Broken) UpdateWarning {
	out := UpdateWarning{Recorded: recorded, Installed: installed, Broken: []Broken{}}
	if !loader.VersionChanged(recorded, installed) {
		return out
	}
	out.Changed = true
	if broken == nil {
		return out
	}
	out.Broken = slices.DeleteFunc(slices.Clone(broken), func(b Broken) bool { return b.Status == "cycle" })
	return out
}

// Relations says what the mod key/uniqueID needs, which mods need it and where its page is.
func (s *Service) Relations(gameID, id, key string, uniqueID mod.ID) (Relations, error) {
	mods, err := s.installed(gameID, id)
	if err != nil {
		return Relations{}, err
	}
	r, ok := Relate(game.VersionScheme(gameID), mods, gameID, key, uniqueID)
	if !ok {
		return Relations{}, errors.New("no such mod in this profile")
	}
	return r, nil
}

// Pages says where each mod's page is, keyed "key/id"; mods without a known page are left out.
func (s *Service) Pages(gameID, id string) (map[string]string, error) {
	mods, err := s.installed(gameID, id)
	if err != nil {
		return nil, err
	}
	return Pages(mods, gameID), nil
}

// unreadableRows is a Damaged row for each mod whose manifest is gone or no longer parses: without one the mod is in
// no other list, and Repair fetches it again.
func unreadableRows(bad []profile.UnreadableManifest) []Damaged {
	out := make([]Damaged, 0, len(bad))
	for _, b := range bad {
		d := Damaged{Key: b.Key, Name: filepath.Base(b.Folder), Files: []string{smapimanifest.FileName}}
		if b.Missing {
			d.Missing = 1
		} else {
			d.Changed = 1
		}
		out = append(out, d)
	}
	return out
}

// maxDamagedFiles bounds the file names a Damaged row carries.
const maxDamagedFiles = 5

// damagedMods is the profile's mods whose store item failed verification, one row per item.
func (s *Service) damagedMods(gameID, id string) []Damaged {
	if s.Damage == nil {
		return nil
	}
	damaged := s.Damage(gameID)
	if len(damaged) == 0 {
		return nil
	}
	mods, err := s.installed(gameID, id)
	if err != nil {
		return nil
	}
	return damagedRows(mods, damaged)
}

func damagedRows(mods []framework.Mod, damaged map[string]store.Damage) []Damaged {
	var out []Damaged
	for _, m := range mods {
		d, ok := damaged[itemOf(m.Key)]
		if !ok || slices.ContainsFunc(out, func(x Damaged) bool { return itemOf(x.Key) == itemOf(m.Key) }) {
			continue
		}
		files := slices.Concat(d.Missing, d.Changed, d.Extra)
		out = append(out, Damaged{
			Key: m.Key, Name: m.Name, Missing: len(d.Missing), Changed: len(d.Changed), Extra: len(d.Extra),
			Files: files[:min(len(files), maxDamagedFiles)],
		})
	}
	return out
}

// extensionFailures are the findings of a folder-loader game's extensions: problems read off the profile's files with
// no run.
func (s *Service) extensionFailures(gameID, id string, l loader.Loader) []LoadFailure {
	if l.ID() != folder.ID || !folder.WantsOrder(gameID) {
		return nil
	}
	dir, err := s.profiles.ProfileDir(gameID, id)
	if err != nil {
		return nil
	}
	inst, err := game.ResolveInstall(s.home, s.settings.Get(), gameID, s.profiles.InstallOf(gameID, id))
	if err != nil {
		return nil
	}
	view := loader.ProfileView{Game: gameID, Dir: dir, InstallDir: inst.Dir}
	if owners, err := s.profiles.PackageFileOwners(gameID, id); err == nil {
		view.Files = slices.Collect(maps.Keys(owners))
	}
	if p, err := s.profiles.Get(gameID, id); err == nil {
		for _, e := range p.Entries {
			view.EntryKeys = append(view.EntryKeys, e.Key, e.Item)
		}
	}
	found := folder.Findings(view)
	out := make([]LoadFailure, len(found))
	for i, f := range found {
		out[i] = LoadFailure{Plugin: f.Plugin, Kind: f.Kind, Message: f.Message, Code: f.Code, Params: f.Params, Dependency: f.Dependency}
	}
	return out
}
