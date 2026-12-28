package queue

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/Rethunk-Tech/go-safefs"

	"github.com/Rethunk-Tech/go-nexusmods"

	"github.com/Rethunk-Tech/go-httpkit"

	"github.com/Rethunk-Tech/go-httpkit/download"

	"github.com/Rethunk-Tech/mortar/internal/bytefmt"
	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/game"
	"github.com/Rethunk-Tech/mortar/internal/i18n"

	"github.com/Rethunk-Tech/mortar/internal/nexus"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/source"
	"github.com/Rethunk-Tech/mortar/internal/store"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
)

type action int

const (
	resolve action = iota
	click
	fetch
	install
)

// usable is a download key that has not expired.
func (s *Service) usable(it *Item) bool {
	return it.key != "" && it.expires > s.d.Now().Add(keyValidMargin).Unix()
}

// next decides what to do now, under the lock; a nil item means nothing. An item that can download goes first (premium, or holding a key
// from a link); otherwise the head item waits for its click, unless one already does. Items for a profile the game
// runs stay queued, and held reports whether any did.
func (s *Service) next(running map[string]bool) (it *Item, act action, held bool) {
	if s.paused {
		return nil, resolve, false
	}
	pauseFetch := s.pauseFetch()
	premium := s.d.Premium()
	slotFree := s.downloading() < s.slots()
	var head *Item
	waiting := false
	for _, it := range s.items {
		switch {
		case it.State == StateWaitingClick:
			waiting = true
		case it.State != StateQueued && (it.State != StatePaused || !it.AutoResume || !slotFree):
		case it.overlay && s.waitsForSameMod(it):
		case running[it.Game+"\n"+it.Profile]:
			held = true
		case it.Package != "" && it.staged != "":
			// A package paused for a question installs from its staged copy, not a second download.
			return it, install, held
		case unresolved(it):
			if s.canLookUp(it) {
				return it, resolve, held
			}
		case it.Package != "":
			if pauseFetch {
				held = true
				continue
			}
			if s.waits(it) {
				continue
			}
			return it, fetch, held
		case it.Repo != "":
			act := s.forAsset(it)
			ok, hold := s.offer(it, act, pauseFetch)
			held = held || hold
			if ok {
				return it, act, held
			}
		case premium || s.usable(it) || s.stored(it):
			act := s.forFile(it, fetch)
			ok, hold := s.offer(it, act, pauseFetch)
			held = held || hold
			if ok {
				return it, act, held
			}
		case head == nil && (s.forFile(it, click) == install || !s.waits(it)):
			head = it
		}
	}
	if head == nil || waiting {
		return nil, resolve, held
	}
	return head, s.forFile(head, click), held
}

// canLookUp skips an item another worker is looking up, so the rest of the queue does not wait behind it.
func (s *Service) canLookUp(it *Item) bool { return s.cancels[it.ID] == nil && !s.waits(it) }

// offer reports whether it may start act now, and whether it stays queued only because fetching is paused.
func (s *Service) offer(it *Item, act action, pauseFetch bool) (ok, held bool) {
	if act != install && s.waits(it) {
		return false, false
	}
	if act == fetch && pauseFetch {
		return false, true
	}
	return true, false
}

// maxNetworkRetries is how many network failures in a row an item waits out before it fails, holding its source for
// networkBackoff, doubled each time, so a source that stalls under many downloads gets room to recover.
const (
	maxNetworkRetries = 3
	networkBackoff    = 10 * time.Second
)

// maxBusy is how many busy answers in a row an item waits out before it fails; the waits double from defaultBackoff.
const maxBusy = 5

// sourceKey names the source an item's network steps reach, so a source that is limiting holds only its own items.
func sourceKey(it *Item) string {
	switch {
	case it.Package != "":
		return cmp.Or(it.Source, "package")
	case it.Repo != "":
		return "github"
	}
	return "nexus"
}

// waits reports whether it's source is limiting now.
func (s *Service) waits(it *Item) bool { return s.until[sourceKey(it)].After(s.d.Now()) }

// wait holds the source's items until reset, or for backoff when the source named no time.
func (s *Service) wait(key string, reset time.Time, backoff time.Duration) {
	if !reset.After(s.d.Now()) {
		reset = s.d.Now().Add(backoff)
	}
	if limit := s.d.Now().Add(maxWait); reset.After(limit) {
		reset = limit
	}
	if s.until == nil {
		s.until = map[string]time.Time{}
	}
	s.until[key] = reset
}

// retryBase is the wait before the first fetch retry; each later one doubles it.
var retryBase = 200 * time.Millisecond

func retryBackoff(n int) time.Duration {
	d := retryBase
	for range n {
		d *= 2
	}
	return d
}

func (s *Service) verifyMD5() bool { return s.d.VerifyNexusMD5 != nil && s.d.VerifyNexusMD5() }

// asNetwork calls err a network failure, which is retried, only when it says nothing else about itself: a mod the
// site no longer has would otherwise hold its whole source through every retry.
func asNetwork(err error) error {
	if usererr.KindOf(err) != usererr.Unknown {
		return err
	}
	return usererr.Wrap(usererr.Network, err)
}

// md5ListError is a Nexus Files() failure while looking up the md5 of a named file; failureKind maps it so the
// failed row can offer InstallAnyway instead of retrying as a generic network blip.
type md5ListError struct{ err error }

func (e *md5ListError) Error() string { return e.err.Error() }
func (e *md5ListError) Unwrap() error { return e.err }

type nexusFiles interface {
	Files(ctx context.Context, t nexusmods.Title, modID int) ([]nexusmods.File, error)
}

// lookupMD5 reads the md5 of a file the queue did not choose itself (a link or a share named it, so its list was never
// read). It is one quota-held request; a failure to fetch the list fails the download.
func lookupMD5(ctx context.Context, c nexusFiles, t nexusmods.Title, it Item) (string, error) {
	files, err := c.Files(ctx, t, it.ModID)
	if err != nil {
		slog.Warn("nexus md5: file list request failed", "mod", it.ModID, "err", err, "file", it.FileID)
		return "", asNetwork(&md5ListError{err: fmt.Errorf("%s: %w", i18n.T("Nexus file list request failed"), err)})
	}
	file := nexus.FileByID(files, it.FileID)
	if file.FileID == 0 {
		return "", usererr.New(usererr.NotFound, fmt.Sprintf("Nexus has no file %d on mod %d", it.FileID, it.ModID))
	}
	slog.Info("nexus md5: looked up file of mod", "file", it.FileID, "mod", it.ModID)
	return file.MD5, nil
}

func (s *Service) checkNexusMD5(path, want string) error {
	if !s.verifyMD5() {
		return nil
	}
	want = strings.ToLower(strings.TrimSpace(want))
	if want == "" {
		return nil
	}
	got, err := datadir.MD5(path)
	if err != nil {
		return err
	}
	if got != want {
		return usererr.New(usererr.Damaged, fmt.Sprintf("Nexus MD5 mismatch: got %s, wanted %s", got, want))
	}
	return nil
}

func (s *Service) pauseFetch() bool { return s.playHold }
func (s *Service) runningOf(items []*Item) map[string]bool {
	out := map[string]bool{}
	if s.d.Running == nil {
		return out
	}
	seen := map[string]struct{}{}
	for _, it := range items {
		k := it.Game + "\n" + it.Profile
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out[k] = s.d.Running(it.Game, it.Profile)
	}
	return out
}

// forFile is resolve while the item's file is not known yet.
func (s *Service) forFile(it *Item, then action) action {
	if it.staged != "" || it.readyZip {
		return install
	}
	if it.FileID == 0 || it.FileName == "" {
		return resolve
	}
	return then
}

// forAsset is resolve while the release and asset are not chosen, and install once the download is staged.
func (s *Service) forAsset(it *Item) action {
	switch {
	case it.staged != "":
		return install
	case it.Asset == "" || it.Tag == "":
		return resolve
	}
	return fetch
}

// heldRecheck is how often items held for a running profile are looked at again. Launch also republishes the
// queue when a profile unlocks.
const heldRecheck = 5 * time.Second

func (s *Service) run(ctx context.Context) {
	var workers sync.WaitGroup
	for range 3 {
		workers.Go(func() {
			for ctx.Err() == nil {
				if s.step(ctx) {
					continue
				}
				select {
				case <-ctx.Done():
				case <-s.kick:
				case <-time.After(heldRecheck):
				}
			}
		})
	}
	<-ctx.Done()
	workers.Wait()
}

// obsolete lists queued Nexus items the profile already holds at that file or newer, read under the lock. Only an
// update or a Latest request counts: a plain request asks for that exact file, as a share import does.
func (s *Service) obsolete() []Item {
	var out []Item
	for _, it := range s.items {
		if (it.State == StateQueued || it.State == StateWaitingClick) && it.Repo == "" && it.FileID > 0 &&
			it.staged == "" && !it.readyZip && !it.Exact && (it.Latest || it.Kind == KindUpdate) {
			out = append(out, *it)
		}
	}
	return out
}

// skipHeld skips the items obsolete found once the profile is checked outside the lock.
func (s *Service) skipHeld() {
	if s.d.Newest == nil {
		return
	}
	s.mu.Lock()
	cands := s.obsolete()
	s.mu.Unlock()
	for _, it := range cands {
		if have := s.d.Newest(it.Game, it.Profile, it.ModID, it.Current); have >= it.FileID {
			if have == it.FileID && s.retireOldCopy(it) {
				s.endWith(it.ID, StateDone, "", StateQueued, StateWaitingClick)
				continue
			}
			slog.Warn("queue: mod file skipped, the profile already has the file", "mod", it.ModID, "file", it.FileID, "id", it.ID, "profile", it.Profile, "have", have)
			s.endWith(it.ID, StateSkipped, AlreadyNewest, StateQueued, StateWaitingClick)
		}
	}
}

// replaceHeld marks the old entry of an update for removal when the install added nothing, its file already in the
// profile.
func replaceHeld(it *Item, dup *profile.DuplicateError) {
	if dup != nil && it.Kind == KindUpdate && it.CurrentKey != "" && it.CurrentKey != dup.Key {
		it.Replaces = it.CurrentKey
	}
}

// retireOldCopy finishes an update whose file the profile already holds under another entry by removing the entry it
// replaces; left there, that entry is offered the same update for good. False when there is no such entry.
func (s *Service) retireOldCopy(it Item) bool {
	if it.Kind != KindUpdate || it.CurrentKey == "" || s.d.Remove == nil {
		return false
	}
	if id, file, ok := store.NexusFile(it.CurrentKey); ok && id == it.ModID && file == it.FileID {
		return false
	}
	if err := s.d.Remove(it.Game, it.Profile, it.CurrentKey); err != nil {
		slog.Warn("queue: remove the replaced item", "replaced", it.CurrentKey, "name", it.Name, "err", err)
		return false
	}
	return true
}

func (s *Service) step(ctx context.Context) bool {
	s.skipHeld()
	s.mu.Lock()
	var queued []*Item
	for _, it := range s.items {
		if it.State == StateQueued || it.State == StateWaitingClick || it.State == StatePaused {
			queued = append(queued, it)
		}
	}
	s.mu.Unlock()
	running := s.runningOf(queued)
	s.mu.Lock()
	it, act, _ := s.next(running)
	// Resolving leaves an item queued, so next can hand out one another worker is still resolving; a second
	// request would race the first, and a stale rate-limit answer could pause the queue again after its reset.
	if it == nil || ctx.Err() != nil || s.cancels[it.ID] != nil {
		s.mu.Unlock()
		return false
	}
	if it.State == StatePaused {
		it.State = StateQueued
	}
	it.AutoResume = false
	if act == resolve && it.Package != "" {
		it.Resolving = true
	}
	snap := *it
	if act == click {
		it.State = StateWaitingClick
		it.key, it.expires = "", 0
	}
	if act == fetch {
		// Progress stays: a continued partial picks up from where it was.
		it.State, it.Speed = StateDownloading, 0
		if it.started.IsZero() {
			it.started = s.d.Now()
		}
	}
	if act == install {
		// Nothing is left to download, and Cancel does not reach an install under way.
		it.State, it.Progress, it.Speed = StateInstalling, 100, 0
	}
	itemCtx, cancel := context.WithCancel(ctx)
	s.cancels[it.ID] = cancel
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		delete(s.cancels, snap.ID)
		if cur := s.find(snap.ID); cur != nil && cur.Resolving {
			cur.Resolving = false
			s.mu.Unlock()
			s.publish(true)
			return
		}
		s.mu.Unlock()
	}()
	s.publish(true)
	switch act {
	case click:
		if s.useGitHubFallback(itemCtx, snap) {
			return true
		}
		if err := s.OpenPage(snap.ID); err != nil {
			s.settle(snap.ID, err)
		}
	case resolve:
		s.settle(snap.ID, s.resolve(itemCtx, snap))
	case fetch:
		s.settle(snap.ID, s.download(itemCtx, snap))
		s.dropIfEnded(snap)
	case install:
		s.settle(snap.ID, s.installStaged(itemCtx, snap))
	}
	return true
}

// dropIfEnded removes a download that was cancelled or skipped while it ran: end removes the files at once, but the
// download may still write them until it has stopped, so they are removed again once it has.
func (s *Service) dropIfEnded(snap Item) {
	s.mu.Lock()
	it := s.find(snap.ID)
	ended := it != nil && (it.State == StateCancelled || it.State == StateSkipped)
	s.mu.Unlock()
	if ended {
		download.Remove(s.dest(snap.ID, snap.FileName))
	}
}

// settle records how a step ended: nil leaves the item as the step set it.
func (s *Service) settle(id string, err error) {
	s.mu.Lock()
	it := s.find(id)
	// A step stopped by Pause or Cancel can still end in an error of its own (a reset connection) after the player's
	// choice set the state; that choice stands.
	if it == nil || err == nil || it.State == StatePaused || finished(it.State) {
		s.mu.Unlock()
		return
	}
	err = store.RealTimeBlock(it.Game, "", err, s.downloadRoot())
	var limit *httpkit.RateLimitError
	var busy *source.BusyError
	var full *store.DiskFullError
	var noSpace *NoSpaceError
	var detected *store.DetectedError
	var odd *profile.UnknownLayoutError
	switch {
	case errors.Is(err, context.Canceled):
		// Cancel already set the state; a shutdown leaves the item to start over next time.
	case errors.As(err, &limit): // through either site's wrapper
		it.State, it.Progress, it.Speed = StateQueued, 0, 0
		s.wait(sourceKey(it), limit.Reset, defaultBackoff)
	case errors.As(err, &busy):
		it.busy++
		if it.busy > maxBusy {
			it.State, it.Error = StateFailed, busy.Source+" kept refusing; Retry"
			break
		}
		it.State, it.Progress, it.Speed = StateQueued, 0, 0
		s.wait(sourceKey(it), busy.Reset, defaultBackoff<<(it.busy-1))
	case failureKind(err) == FailNetwork && it.busy < maxNetworkRetries:
		it.busy++
		it.State, it.Progress, it.Speed = StateQueued, 0, 0
		s.wait(sourceKey(it), time.Time{}, networkBackoff<<(it.busy-1))
	case errors.Is(err, nexusmods.ErrPremiumRequired):
		it.State, it.Progress, it.Speed, it.key = StateWaitingClick, 0, 0, ""
	case errors.Is(err, nexusmods.ErrUnauthorized):
		it.State, it.Error = StateFailed, "Nexus rejected your sign-in: sign in again in Settings"
	case errors.Is(err, nexus.ErrQuarantined):
		it.State, it.Error = StateFailed, "Nexus has quarantined this file; Mortar will not download it"
	case errors.As(err, &noSpace):
		it.State, it.Error = StateFailed, noSpace.Error()
	case errors.As(err, &full):
		it.State, it.Error = StateFailed, fmt.Sprintf("Not enough disk space: about %s is needed", bytefmt.Format(full.NeedMB<<20))
	case errors.As(err, &detected):
		it.State, it.Error = StateFailed, detectedText(detected)
		it.Detection = &Detection{Name: detected.Name, File: detected.File, Scanner: detected.Scanner, Key: detected.Key, Removed: detected.Removed}
	case errors.As(err, &odd):
		it.State, it.Error = StateFailed, odd.Error()
		it.UnknownLayout = &UnknownLayout{Key: odd.Key, Reason: odd.Reason, Files: odd.Files, Ask: odd.Overridable}
	default:
		it.State, it.Error = StateFailed, err.Error()
	}
	if it.State == StateFailed {
		it.ErrorKind = failureKind(err)
	}
	reopen := it.State == StateWaitingClick
	var rec *Item
	if it.State == StateFailed {
		snap := *it
		rec = &snap
	}
	s.mu.Unlock()
	if rec != nil {
		s.recordHistory(rec, StateFailed)
	}
	s.publish(true)
	if rec != nil {
		notifyDesktopDownload(rec.Name, rec.Game, rec.Profile, false)
	}
	if reopen {
		// An expired key, or a premium-only answer: the page gives a fresh one.
		if err := s.OpenPage(id); err != nil {
			s.settle(id, err)
		}
	}
}

// resolve fills in the file an item names, or chooses it by version.
func (s *Service) resolve(ctx context.Context, it Item) error {
	if it.Repo != "" {
		return s.resolveGitHub(ctx, it)
	}
	if it.Package != "" {
		return s.resolvePackage(ctx, it)
	}
	c, err := s.d.Client()
	if err != nil {
		return err
	}
	t, err := game.NexusTitle(it.Game)
	if err != nil {
		return err
	}
	files, err := s.files(c).Files(ctx, t, it.ModID)
	if err != nil {
		return asNetwork(nexus.Worded(err))
	}
	statuses, err := c.ScanStatuses(ctx, t, it.ModID)
	if err != nil {
		slog.Warn("queue: could not read scan statuses, quarantine not checked", "mod", it.ModID, "err", err)
	}
	var file nexusmods.File
	if it.FileID != 0 && statuses[it.FileID] == "QUARANTINED" {
		return nexus.ErrQuarantined
	}
	safe := files[:0]
	for _, candidate := range files {
		if statuses[candidate.FileID] != "QUARANTINED" {
			safe = append(safe, candidate)
		}
	}
	files = safe
	if it.FileID != 0 {
		file = nexus.FileByID(files, it.FileID)
		if it.Latest {
			file = nexus.NewestUpdate(files, file)
		}
	} else {
		file, _ = nexus.ChooseFile(files, it.Version, it.Current)
	}
	if file.FileID == 0 {
		return usererr.New(usererr.NotFound, "no suitable file for this mod is listed on Nexus")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur := s.find(it.ID); cur != nil {
		cur.FileID, cur.FileName, cur.SizeKB = file.FileID, cmp.Or(file.FileName, fmt.Sprintf("file-%d", file.FileID)), file.SizeKB
		cur.fileMD5 = file.MD5
		cur.Version = cmp.Or(cur.Version, file.Version)
		if it.Latest {
			cur.Version = cmp.Or(file.Version, cur.Version)
		}
		cur.Category = cmp.Or(cur.Category, file.Category)
	}
	return nil
}

func (s *Service) fetchSlot(ctx context.Context, it Item) (func(), error) {
	if it.Repo == "" && it.Package == "" && !s.d.Premium() {
		select {
		case s.freeFetch <- struct{}{}:
			return func() { <-s.freeFetch }, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	limit := 3
	if s.d.Parallel != nil {
		if n := s.d.Parallel(); n >= 1 {
			limit = n
		}
	}
	for {
		s.mu.Lock()
		if s.premiumInUse < limit {
			s.premiumInUse++
			s.mu.Unlock()
			return func() {
				s.mu.Lock()
				s.premiumInUse--
				s.mu.Unlock()
			}, nil
		}
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (s *Service) download(ctx context.Context, it Item) error {
	release, err := s.fetchSlot(ctx, it)
	if err != nil {
		return err
	}
	defer release()
	releaseSource, err := s.sourceSlot(ctx, it)
	if err != nil {
		return err
	}
	defer releaseSource()
	if it.Package != "" {
		return s.downloadPackage(ctx, it)
	}
	if it.Repo != "" {
		return s.downloadGitHub(ctx, it)
	}
	c, err := s.d.Client()
	if err != nil {
		return err
	}
	t, err := game.NexusTitle(it.Game)
	if err != nil {
		return err
	}
	im := s.modInfo(ctx, c, t, it)
	if s.stored(&it) {
		it.overlay = it.overlay || (s.d.StoredOverlay != nil && s.d.StoredOverlay(it.Game, store.NexusKey(it.ModID, it.FileID)))
		if s.parkOverlay(it.ID, it.overlay, false) {
			return nil
		}
		if done, err := s.installStored(ctx, c, it, im); done {
			return err
		}
	}
	key, expires := s.usableKey(it.ID)
	if parked, err := s.guardSize(it, it.SizeKB<<10); parked || err != nil {
		return err
	}
	links, err := s.downloadLinks(ctx, c, t, it, key, expires)
	if err != nil {
		return asNetwork(err)
	}
	if len(links) == 0 {
		return usererr.New(usererr.Network, "the download has no link")
	}
	path, err := s.prepareDownload(it.ID, it.FileName)
	if err != nil {
		return err
	}
	refetch := func() ([]nexusmods.Link, error) {
		next, lerr := s.downloadLinks(ctx, c, t, it, key, expires)
		if lerr != nil {
			return nil, asNetwork(lerr)
		}
		if len(next) == 0 {
			return nil, usererr.New(usererr.Network, "the download has no link")
		}
		return next, nil
	}
	if err := s.fetchRetrying(ctx, it, path, links, refetch); err != nil {
		return err
	}
	return s.completeDownload(ctx, c, t, it, path, im)
}

// completeDownload checks the fetched file at path, then parks it for a merge question or installs it.
func (s *Service) completeDownload(ctx context.Context, c *nexusmods.Client, t nexusmods.Title, it Item, path string, im nexus.Mod) error {
	want, err := s.wantedMD5(ctx, c, t, it)
	if err != nil {
		download.Remove(path)
		return err
	}
	if err := s.checkNexusMD5(path, want); err != nil {
		download.Remove(path)
		return err
	}
	optional := manifestLess(it.Game, path)
	if s.parkOverlay(it.ID, optional, true) {
		return nil
	}
	var files []nexusmods.File
	category := it.Category
	if category == "" {
		files = s.pageFiles(ctx, c, it)
		category = fileCategoryOf(files, it.FileID)
	}
	var ask profile.MergeAsk
	updates, merge := 0, false
	if it.Kind != KindUpdate && !it.Separate && s.d.SamePage != nil && !optional {
		ask, updates, merge = s.samePage(ctx, c, it, path, category, files)
	}
	marked := s.markInstalling(it.ID, func(cur *Item) {
		cur.readyZip, cur.Category = true, category
		if merge {
			cur.State, cur.Merge, cur.MergeAdd = StateNeedsMerge, &ask, false
		} else if updates > 0 {
			cur.Current = updates
		}
	})
	switch {
	case !marked:
		return context.Canceled
	case merge:
		return nil
	}
	if updates > 0 {
		it.Current = updates
	}
	return s.contentPatcherHint(ctx, it, s.installNexusPath(ctx, it, path, im))
}

// usableKey is the download key and expiry the queued item holds, empty when it has none or it has expired.
func (s *Service) usableKey(id string) (string, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur := s.find(id); cur != nil && s.usable(cur) {
		return cur.key, cur.expires
	}
	return "", 0
}

// wantedMD5 is the md5 the download must match: the one the queue read, else a lookup when checking is on.
func (s *Service) wantedMD5(ctx context.Context, c nexusFiles, t nexusmods.Title, it Item) (string, error) {
	s.mu.Lock()
	want := ""
	skip := false
	if cur := s.find(it.ID); cur != nil {
		want = cur.fileMD5
		skip = cur.skipMD5
	}
	s.mu.Unlock()
	if skip {
		return "", nil
	}
	if want == "" && s.verifyMD5() {
		return lookupMD5(ctx, s.files(c), t, it)
	}
	return want, nil
}

// modInfo is the Nexus page data shown on the item. The picture and name are nice to have: a page that cannot be
// fetched only leaves the letter tile. describe usually fetched them while the item waited.
func (s *Service) modInfo(ctx context.Context, c *nexusmods.Client, t nexusmods.Title, it Item) nexus.Mod {
	if it.Picture != "" {
		return nexus.Mod{Name: it.Name, PictureURL: it.Picture, EndorsementCount: it.endorsed}
	}
	m, err := nexus.CachedMod(ctx, c, s.d.ModCache, t, it.ModID)
	if err != nil {
		slog.Warn("queue: could not read the mod's page", "mod", it.ModID, "err", err)
		return nexus.Mod{}
	}
	s.mu.Lock()
	if cur := s.find(it.ID); cur != nil {
		if cur.Name == "" {
			cur.Name = m.Name
		}
		cur.Picture, cur.endorsed = m.PictureURL, m.EndorsementCount
	}
	s.mu.Unlock()
	return m
}

// fetchRetrying downloads links[0] to path, asking refetch for fresh links when the address expired and retrying
// failed fetches with a growing wait.
func (s *Service) fetchRetrying(ctx context.Context, it Item, path string, links []nexusmods.Link, refetch func() ([]nexusmods.Link, error)) error {
	fetchOnce := func() error {
		uri := links[0].URI
		var ferr error
		for attempt := range 2 {
			ferr = s.fetch(ctx, it, uri, path)
			if ferr == nil || !errors.Is(ferr, download.ErrLinkExpired) || attempt == 1 {
				break
			}
			next, lerr := refetch()
			if lerr != nil {
				return lerr
			}
			links = next
			uri = links[0].URI
		}
		return ferr
	}
	retries := 0
	if s.d.RetryFetches != nil {
		retries = s.d.RetryFetches()
	}
	var fetchErr error
	for n := 0; n <= retries; n++ {
		fetchErr = fetchOnce()
		if fetchErr == nil || errors.Is(fetchErr, context.Canceled) || n == retries {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retryBackoff(n)):
		}
	}
	return fetchErr
}

// samePage asks the profile whether the download merges into a mod page it already holds.
func (s *Service) samePage(ctx context.Context, c *nexusmods.Client, it Item, path, category string, files []nexusmods.File) (profile.MergeAsk, int, bool) {
	ids := archiveModIDs(path)
	ask, updates, merge := s.d.SamePage(it.Game, it.Profile, it.incoming(category, files, ids))
	if merge && files == nil {
		// Only a file from a page the profile already holds needs the page's file list to tell an update.
		ask, updates, merge = s.d.SamePage(it.Game, it.Profile, it.incoming(category, s.pageFiles(ctx, c, it), ids))
	}
	return ask, updates, merge
}

// markInstalling moves an item still downloading to installing, then runs extra on it under the lock; false means it
// was cancelled or removed meanwhile.
func (s *Service) markInstalling(id string, extra func(cur *Item)) bool {
	s.mu.Lock()
	cur := s.find(id)
	if cur == nil || cur.State != StateDownloading {
		s.mu.Unlock()
		return false
	}
	cur.State, cur.Progress, cur.Speed = StateInstalling, 100, 0
	if extra != nil {
		extra(cur)
	}
	s.mu.Unlock()
	s.publish(true)
	return true
}

func (s *Service) pauseFomod(id, key string) {
	s.mu.Lock()
	if cur := s.find(id); cur != nil {
		cur.State, cur.Progress, cur.staged, cur.FomodKey = StateNeedsFomod, 0, key, key
	}
	s.mu.Unlock()
	s.publish(true)
}

func (s *Service) pauseRoot(id string, ask *profile.RemapAsk) {
	if ask == nil {
		return
	}
	s.mu.Lock()
	if cur := s.find(id); cur != nil {
		cur.State, cur.Progress, cur.staged, cur.Remap = StateNeedsRoot, 0, ask.Key, ask
	}
	s.mu.Unlock()
	s.publish(true)
}

func (s *Service) afterInstall(id string, res profile.InstallResult, err error, unverified bool) error {
	if err == nil && res.Fomod != nil {
		s.pauseFomod(id, res.Fomod.Key)
		return nil
	}
	if err == nil && res.Remap != nil {
		s.pauseRoot(id, res.Remap)
		return nil
	}
	return s.finish(id, err, unverified, res.Profile.LastChange)
}

// finish marks an item done after its install, which a mod already in the profile does not fail.
func (s *Service) finish(id string, err error, unverified bool, change string) error {
	var dup *profile.DuplicateError
	if err != nil && !errors.As(err, &dup) {
		return err
	}
	s.mu.Lock()
	var rec *Item
	if cur := s.find(id); cur != nil {
		snap := *cur
		rec = &snap
	}
	s.mu.Unlock()
	if rec == nil {
		return nil
	}
	// The batch's event is recorded before the item shows done, so a window summing up a settled batch has its id.
	if s.d.HistoryBatch != nil && rec.BatchID != "" {
		if bulk, batchErr := s.d.HistoryBatch(rec.Game, rec.Profile, rec.BatchID); batchErr != nil {
			slog.Info("queue: record profile history batch", "batch", rec.BatchID, "err", batchErr)
		} else if bulk != "" {
			change = bulk
		}
	}
	replaceHeld(rec, dup)
	// After the batch is recorded, so the removal joins the install's event.
	if rec.Replaces != "" && s.d.Remove != nil {
		if rmErr := s.d.Remove(rec.Game, rec.Profile, rec.Replaces); rmErr != nil {
			slog.Warn("queue: remove the replaced item", "replaced", rec.Replaces, "name", rec.Name, "err", rmErr)
		}
	}
	// Before the state changes, so whoever sees Done finds the download in the history.
	s.recordHistory(rec, StateDone)
	s.mu.Lock()
	if cur := s.find(id); cur != nil {
		if cur.skipMD5 {
			unverified = true
		}
		cur.State, cur.Progress, cur.key, cur.staged, cur.Unverified, cur.Change = StateDone, 100, "", "", unverified, change
	}
	s.mu.Unlock()
	// An install reported done is saved as done.
	s.publishState(true, true)
	notifyDesktopDownload(rec.Name, rec.Game, rec.Profile, true)
	if rec.Everywhere != "" && s.d.Everywhere != nil {
		if failed := s.d.Everywhere(rec.Game, rec.Everywhere); len(failed) > 0 {
			slog.Warn("queue: update did not reach other profiles", "everywhere", rec.Everywhere, "profiles", len(failed), "failed", failed)
			if s.d.Emit != nil {
				s.d.Emit(EverywhereFailedEvent, EverywhereFailed{Mod: rec.Name, Failed: failed})
			}
		}
	}
	if s.Landed != nil && rec.Profile != "" {
		s.Landed(rec.Game)
	}
	if s.d.HistoryBatch != nil && (rec.BatchID == "" || s.batchFinished(rec)) {
		if _, batchErr := s.d.HistoryBatch(rec.Game, rec.Profile, ""); batchErr != nil {
			slog.Info("queue: close profile history batch", "batch", rec.BatchID, "err", batchErr)
		}
	}
	return nil
}

func (s *Service) batchFinished(rec *Item) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, it := range s.items {
		if it == nil || it.ID == rec.ID || it.Game != rec.Game || it.Profile != rec.Profile || it.BatchID != rec.BatchID {
			continue
		}
		if !dismissable(it.State) {
			return false
		}
	}
	return true
}

func (s *Service) diskError(err error, total int64) error {
	if err != nil && safefs.IsDiskFull(err) {
		return usererr.Wrap(usererr.DiskFull, &store.DiskFullError{NeedMB: total>>20 + 1, Err: err})
	}
	return err
}

type progress struct {
	s     *Service
	id    string
	total int64
	n     int64
	from  int64
	last  time.Time
}

// set records n bytes received in all.
func (p *progress) set(n int64) {
	p.n = n
	now := p.s.d.Now()
	if now.Sub(p.last) < progressEvery {
		return
	}
	speed := int64(float64(p.n-p.from) / now.Sub(p.last).Seconds())
	p.from, p.last = p.n, now
	var tick Progress
	p.s.mu.Lock()
	it := p.s.find(p.id)
	if it != nil && it.State == StateDownloading {
		it.Speed = speed
		if p.total > 0 {
			it.Progress = float64(p.n) * 100 / float64(p.total)
			// The file list can omit a size; the transfer's own length is the real one.
			it.SizeKB = p.total >> 10
		}
		tick = Progress{ID: it.ID, Progress: it.Progress, Speed: it.Speed, SizeKB: it.SizeKB}
	}
	p.s.mu.Unlock()
	if tick.ID != "" {
		p.s.publishProgress(tick)
	}
}

// installStored adds a Nexus file the store already holds to the item's profile. It reports false, so the file is
// downloaded as usual, when the profile has an entry from the same mod page: that choice installs from the archive.
func (s *Service) installStored(ctx context.Context, c *nexusmods.Client, it Item, im nexus.Mod) (bool, error) {
	if it.Kind != KindUpdate && !it.overlay && s.d.SamePage != nil {
		_, updates, ok := s.d.SamePage(it.Game, it.Profile, it.incoming(it.Category, nil, nil))
		if ok {
			// Only a file from a page the profile already holds needs the page's file list to tell an update.
			_, updates, ok = s.d.SamePage(it.Game, it.Profile, it.incoming(it.Category, s.pageFiles(ctx, c, it), nil))
		}
		if updates > 0 {
			s.mu.Lock()
			if cur := s.find(it.ID); cur != nil {
				cur.Current = updates
			}
			s.mu.Unlock()
			it.Current = updates
		}
		if ok {
			s.mu.Lock()
			defer s.mu.Unlock()
			cur := s.find(it.ID)
			if cur == nil || s.d.Premium() || s.usable(cur) {
				return false, nil
			}
			// A free account needs the file's link to download it, so the item waits for its click.
			cur.fromStoreRefused, cur.State = true, StateQueued
			return true, nil
		}
	}
	if !s.markInstalling(it.ID, nil) {
		return true, context.Canceled
	}
	key := store.NexusKey(it.ModID, it.FileID)
	slog.Info("queue: mod file installs from the store", "mod", it.ModID, "file", it.FileID, "key", key)
	s.installMu.Lock()
	res, err := s.d.InstallStaged(it.Game, it.Profile, key, nexusSource(it, im))
	s.installMu.Unlock()
	return true, s.afterInstall(it.ID, res, err, false)
}

func detectedText(d *store.DetectedError) string {
	if d.Removed {
		return d.Error()
	}
	return "The antivirus flagged this download, so it was not installed: " + d.Error()
}

// downloadLinks asks for the file's mirrors with the nxm link's key when one is held, else as a premium account; the
// caller has already checked that one of the two applies. The player's preferred mirror comes first.
func (s *Service) downloadLinks(ctx context.Context, c *nexusmods.Client, t nexusmods.Title, it Item, key string, expires int64) ([]nexusmods.Link, error) {
	var links []nexusmods.Link
	var err error
	if key != "" {
		links, err = c.DownloadLinks(ctx, t, nexusmods.NXMLink{ModID: it.ModID, FileID: it.FileID, Key: key, Expires: expires})
	} else {
		links, err = c.PremiumDownloadLinks(ctx, t, it.ModID, it.FileID)
	}
	if err != nil {
		return nil, nexus.Worded(err)
	}
	return s.d.NexusServers.Order(links), nil
}
