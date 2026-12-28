package lan

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Rethunk-Tech/go-httpkit"
	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/archive"
	"github.com/Rethunk-Tech/mortar/internal/bytefmt"
	"github.com/Rethunk-Tech/mortar/internal/scratch"

	"github.com/Rethunk-Tech/mortar/internal/store"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
)

// peerClient talks to a paired peer, whose protocol has no redirects: one would carry the bearer token elsewhere.
// Its transport is its own: a proxy cannot reach the local network.
var peerClient = httpkit.WithRedirect(&http.Client{Transport: peerTransport()}, httpkit.NoFollow)

func peerTransport() http.RoundTripper {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return http.DefaultTransport
	}
	own := base.Clone()
	own.Proxy = nil
	return own
}

const (
	// TransferProgressEvent carries file-transfer progress to the window.
	TransferProgressEvent = "lan:transfer"

	maxTarEntries = 10000
	maxTarBytes   = int64(2 << 30)
	// maxShareBytes bounds everything one share may unpack across its items; the sender declares no sizes, so this is
	// the only total.
	maxShareBytes = int64(8 << 30)
	// minFreeBytes is the room a copy needs before it starts, as the sender declares no size to compare with.
	minFreeBytes = int64(512 << 20)
)

// TransferProgress reports one accepted share's store transfer.
type TransferProgress struct {
	ID      int    `json:"id"`
	Current int    `json:"current"`
	Total   int    `json:"total"`
	Bytes   int64  `json:"bytes"`
	Rate    int64  `json:"rate"`
	Done    bool   `json:"done"`
	Error   string `json:"error,omitempty"`
	// Skipped, on the last event, counts the files this computer lacks that the sender could not serve.
	Skipped int `json:"skipped,omitempty"`
}

type transferGrant struct {
	Game string
	// Key seals this grant's pulls and reports.
	Key     []byte
	Keys    map[string]bool
	Expires time.Time
}

type incomingTransfer struct {
	Peer    string
	Sender  string
	Game    string
	Token   string
	Key     []byte
	Items   []transferItem
	Expires time.Time
	// Copied is set once a pull has finished: the sender withdraws its grant then, so asking again is refused.
	Copied bool
}

// Transfer copies missing store entries for an accepted paired share.
func (s *Service) Transfer(ctx context.Context, id int) (err error) {
	s.mu.Lock()
	incoming, ok := s.incoming[id]
	if !ok || time.Now().After(incoming.Expires) {
		s.mu.Unlock()
		return usererr.New(usererr.NotFound, "this share has expired; ask them to send it again")
	}
	if _, running := s.active[id]; running {
		s.mu.Unlock()
		return usererr.New(usererr.Busy, "the files for this share are already being copied")
	}
	ctx, cancel := context.WithCancel(ctx)
	s.active[id] = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.active, id)
		// The window runs from the last try, so a copy that failed can be retried.
		if in, ok := s.incoming[id]; ok {
			in.Expires = time.Now().Add(transferTTL)
			s.incoming[id] = in
			time.AfterFunc(transferTTL, func() { s.expireShare(id) })
		}
		s.mu.Unlock()
	}()

	if s.deps.Store == nil {
		return errors.New("local store is unavailable")
	}
	if incoming.Copied {
		s.emitTransfer(TransferProgress{ID: id, Current: len(incoming.Items), Total: len(incoming.Items), Done: true})
		return nil
	}
	// A cancelled transfer must still tell the sender it was cancelled.
	detached := context.WithoutCancel(ctx)
	missing := make([]string, 0, len(incoming.Items))
	skipped := 0
	for _, item := range incoming.Items {
		if has, err := s.storeHas(incoming.Game, item.Key); err == nil && !has {
			missing = append(missing, item.Key)
		}
	}
	s.reportOutgoing(detached, incoming, outgoingReport{State: outgoingPlan, Keys: missing})
	started := time.Now()
	var bytes int64
	slog.Info("lan: copying files", "files", len(missing), "total", len(incoming.Items), "sender", incoming.Sender)
	defer func() {
		switch {
		case err == nil:
			slog.Info("lan: copied files", "files", len(missing), "not_served", skipped, "bytes", bytes, "sender", incoming.Sender, "took", time.Since(started).Round(time.Millisecond))
			s.reportOutgoing(detached, incoming, outgoingReport{State: OutgoingDone, Skipped: skipped})
		case errors.Is(err, context.Canceled):
			slog.Info("lan: copying files cancelled", "sender", incoming.Sender)
			s.reportOutgoing(detached, incoming, outgoingReport{State: OutgoingCancelled})
		default:
			slog.Warn("lan: copying files failed", "sender", incoming.Sender, "err", err)
			s.reportOutgoing(detached, incoming, outgoingReport{State: OutgoingFailed, Reason: err.Error()})
		}
	}()
	total := len(incoming.Items)
	for current, item := range incoming.Items {
		if err := ctx.Err(); err != nil {
			s.emitTransfer(TransferProgress{ID: id, Current: current, Total: total, Bytes: bytes, Rate: transferRate(bytes, started), Error: err.Error()})
			return err
		}
		exists, err := s.storeHas(incoming.Game, item.Key)
		if err != nil {
			s.emitTransferError(id, current, total, bytes, started, err)
			return err
		}
		if !exists {
			n, err := s.fetchEntry(ctx, incoming, item, id, current, total, bytes, started)
			// The sender has no verified copy, so the item is left to its own source.
			if refused, ok := errors.AsType[refusedError](err); ok && refused.status == http.StatusNotFound {
				skipped++
				slog.Warn("lan: the sender holds no verified copy of a file", "item", modName(item), "key", item.Key, "sender", incoming.Sender)
			} else if err != nil {
				s.emitTransferError(id, current, total, bytes, started, err)
				return err
			}
			bytes += n
		}
		s.emitTransfer(TransferProgress{
			ID: id, Current: current + 1, Total: total, Bytes: bytes, Rate: transferRate(bytes, started),
		})
	}
	s.emitTransfer(TransferProgress{
		ID: id, Current: total, Total: total, Bytes: bytes, Rate: transferRate(bytes, started), Done: true, Skipped: skipped,
	})
	s.mu.Lock()
	if in, ok := s.incoming[id]; ok {
		in.Copied = true
		s.incoming[id] = in
	}
	s.mu.Unlock()
	return nil
}

// reportOutgoing tells the sender how the pull stands, so its window can show it; the pull itself never depends on
// the answer. The ending is tried again if it does not arrive, as nothing else tells the sender.
func (s *Service) reportOutgoing(ctx context.Context, incoming incomingTransfer, report outgoingReport) {
	body, err := json.Marshal(report)
	if err != nil {
		return
	}
	endpoint, err := shareEndpoint(incoming.Peer, "/outgoing")
	if err != nil {
		return
	}
	attempts := 1
	if report.State != outgoingPlan {
		attempts = reportAttempts
	}
	for attempt := 1; ; attempt++ {
		err := postReport(ctx, endpoint, incoming, body)
		if err == nil {
			return
		}
		if attempt >= attempts {
			slog.Warn("lan: could not tell the sender how the copy stands", "sender", incoming.Sender, "state", report.State, "err", err)
			return
		}
		time.Sleep(time.Duration(attempt) * retryDelay)
	}
}

// reportAttempts is how many times a pull's ending is sent.
const reportAttempts = 3

func postReport(ctx context.Context, endpoint string, incoming incomingTransfer, body []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	response, err := sealedDo(ctx, http.MethodPost, endpoint, incoming.Key, tokenHandle(incoming.Token), bytes.NewReader(body), "application/json")
	if err != nil {
		return err
	}
	return response.Body.Close()
}

// CancelTransfer stops an accepted share's active file transfer.
func (s *Service) CancelTransfer(id int) {
	s.mu.RLock()
	cancel := s.active[id]
	s.mu.RUnlock()
	if cancel != nil {
		cancel()
	}
}

func (s *Service) storeHas(game, key string) (bool, error) {
	_, err := s.deps.Store.Path(game, key)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, store.ErrNotFound):
		return false, nil
	default:
		return false, err
	}
}

// fetchAttempts is how many times one store entry is tried before the pull fails.
const fetchAttempts = 3

// retryDelay is the pause after a failed attempt, growing with each one.
var retryDelay = time.Second

// refusedError is a sender's HTTP answer that is not a store stream; asking again gets the same answer.
type refusedError struct {
	sender string
	status int
}

func (e refusedError) Error() string {
	return fmt.Sprintf("%s refused to send a file (HTTP %d)", e.sender, e.status)
}

// retryable reports a failure a second try can fix: the connection dropping or stalling mid-entry.
func retryable(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	if _, refused := errors.AsType[refusedError](err); refused {
		return false
	}
	return usererr.KindOf(err) == usererr.Network
}

func (s *Service) fetchEntry(
	ctx context.Context,
	incoming incomingTransfer,
	item transferItem,
	id, current, total int,
	bytes int64,
	started time.Time,
) (int64, error) {
	var n int64
	var err error
	for attempt := 1; attempt <= fetchAttempts; attempt++ {
		if s.fetchTried != nil {
			s.fetchTried()
		}
		n, err = s.fetchOnce(ctx, incoming, item, id, current, total, bytes, started)
		if err == nil || !retryable(err) || attempt == fetchAttempts {
			return n, err
		}
		slog.Warn("lan: retrying a file", "item", modName(item), "attempt", attempt+1, "of", fetchAttempts, "err", err)
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(time.Duration(attempt) * retryDelay):
		}
	}
	return n, err
}

func modName(item transferItem) string { return cmp.Or(item.Package, "a file") }

// installError names the step and the mod a receive failure stopped at, tagged with the cause the user can act on.
func installError(step string, item transferItem, sender string, err error) error {
	kind := usererr.Damaged
	switch {
	case safefs.IsDiskFull(err):
		kind = usererr.DiskFull
	case errors.Is(err, fs.ErrPermission):
		kind = usererr.Permission
	}
	return usererr.Wrap(kind, fmt.Errorf("could not %s %s from %s: %w", step, modName(item), sender, err))
}

func (s *Service) fetchOnce(
	ctx context.Context,
	incoming incomingTransfer,
	item transferItem,
	id, current, total int,
	bytes int64,
	started time.Time,
) (int64, error) {
	key := item.Key
	endpoint, err := shareEndpoint(incoming.Peer, "/store/"+incoming.Game+"/"+key)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	idle := newIdleWatch(cmp.Or(s.receiveIdle, storeIdle), cancel)
	defer idle.stop()
	response, err := sealedDo(ctx, http.MethodGet, endpoint, incoming.Key, tokenHandle(incoming.Token), nil, "")
	if err != nil {
		if idle.stalled.Load() {
			return 0, idle.err(incoming.Sender)
		}
		if errors.Is(err, context.Canceled) {
			return 0, err
		}
		return 0, usererr.Wrap(usererr.Network, fmt.Errorf("%s went away before sending a file: %w", incoming.Sender, err))
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return 0, usererr.Wrap(usererr.Network, refusedError{sender: incoming.Sender, status: response.StatusCode})
	}
	temp, err := scratch.Dir("mortar-lan-transfer-")
	if err != nil {
		return 0, installError("prepare room for", item, incoming.Sender, err)
	}
	defer func() { _ = safefs.RemoveAll(temp) }()
	if bytes >= maxShareBytes {
		return 0, usererr.New(usererr.Damaged, fmt.Sprintf("the files from %s add up to more than %s", incoming.Sender, bytefmt.Format(maxShareBytes)))
	}
	if free, err := safefs.FreeBytes(temp); err == nil && free < minFreeBytes {
		return 0, installError("make room for", item, incoming.Sender, syscall.ENOSPC)
	}
	var received int64
	var last time.Time
	if err := extractTar(ctx, idle.reader(response.Body), temp, &received, maxShareBytes-bytes, func(n int64) {
		if now := s.clock(); now.Sub(last) >= progressEvery {
			last = now
		} else {
			return
		}
		s.emitTransfer(TransferProgress{
			ID: id, Current: current, Total: total, Bytes: bytes + n, Rate: transferRate(bytes+n, started),
		})
	}); err != nil {
		if idle.stalled.Load() {
			return 0, idle.err(incoming.Sender)
		}
		return 0, receiveError(incoming.Sender, err)
	}
	// The sender hashes each file as it streams it and ends the tar with the result, under the reply's seal.
	mark := filepath.Join(temp, store.CompleteMarker)
	sent, err := readMark(mark)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, installError("check", item, incoming.Sender, err)
	}
	if err := safefs.Remove(mark); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, installError("check", item, incoming.Sender, err)
	}
	got, err := store.HashDir(temp)
	if err != nil {
		return 0, installError("check", item, incoming.Sender, err)
	}
	if got != string(sent) {
		return 0, usererr.New(usererr.Damaged, fmt.Sprintf("%s from %s arrived damaged: it does not match what they vouched for", modName(item), incoming.Sender))
	}
	// The sender's hash proves this folder, not the key: a key names a source's file or, for a local item, the
	// archive it came from, neither of which the sender's word proves. So the item serves this share only, and the
	// real file replaces it when it is added.
	if err := s.deps.Store.AddBackupDir(ctx, incoming.Game, key, temp); err != nil {
		return 0, installError("install", item, incoming.Sender, err)
	}
	if item.Source != "" {
		if err := s.deps.Store.Describe(incoming.Game, key, item.Source, item.Package, item.Version, item.Asset); err != nil {
			return 0, installError("record", item, incoming.Sender, err)
		}
	}
	slog.Info("lan: received a file", "item", modName(item), "sender", incoming.Sender)
	return received, nil
}

// readMark reads the hash the sender ended an item's tar with.
func readMark(path string) ([]byte, error) {
	f, err := safefs.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, 128))
}

// idleWatch cancels a download whose sender goes silent: the timer restarts on every read and on the request's start.
type idleWatch struct {
	d       time.Duration
	timer   *time.Timer
	stalled atomic.Bool
}

func newIdleWatch(d time.Duration, cancel context.CancelFunc) *idleWatch {
	w := &idleWatch{d: d}
	w.timer = time.AfterFunc(d, func() { w.stalled.Store(true); cancel() })
	return w
}

func (w *idleWatch) stop() { w.timer.Stop() }

func (w *idleWatch) err(sender string) error {
	return usererr.Wrap(usererr.Network, fmt.Errorf("%s stopped sending a file: nothing arrived for %s", sender, w.d))
}

func (w *idleWatch) reader(r io.Reader) io.Reader { return idleReader{r, w} }

type idleReader struct {
	io.Reader
	w *idleWatch
}

func (r idleReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n > 0 {
		r.w.timer.Reset(r.w.d)
	}
	return n, err
}

// receiveError says what stopped a file's copy: the disk, the sender going away, or a file that cannot be unpacked.
func receiveError(sender string, err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return err
	case safefs.IsDiskFull(err):
		return usererr.Wrap(usererr.DiskFull, fmt.Errorf("there is no room left to copy files from %s: %w", sender, err))
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF), usererr.KindOf(err) == usererr.Network:
		return usererr.Wrap(usererr.Network, fmt.Errorf("%s went away while sending files: %w", sender, err))
	}
	return usererr.Wrap(usererr.Damaged, fmt.Errorf("a file from %s could not be unpacked: %w", sender, err))
}

// handleStore serves a granted item. Only a paired computer that proved its code holds a grant, so an item only a
// backup or a peer vouched for goes too: the receiver marks what it takes unverified.
func (s *Service) handleStore(w http.ResponseWriter, r *http.Request) {
	refuse := func(status int, reason string, err error) {
		slog.Warn("lan: refused a file", "path", strings.NewReplacer("\n", "", "\r", "").Replace(r.URL.Path), "reason", reason, "err", err)
		http.Error(w, reason, status)
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/store/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || strings.Contains(parts[1], `\`) {
		refuse(http.StatusBadRequest, "invalid store path", nil)
		return
	}
	game, key := parts[0], parts[1]
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" || !s.grantAllows(token, game, key) {
		refuse(http.StatusForbidden, "store transfer is not authorized", nil)
		return
	}
	if s.deps.Store == nil {
		refuse(http.StatusInternalServerError, "local store is unavailable", nil)
		return
	}
	root, err := s.deps.Store.Path(game, key)
	if err != nil {
		refuse(http.StatusNotFound, "store entry not found", err)
		return
	}
	w.Header().Set("Content-Type", "application/x-tar")
	var written int64
	counted := countingWriter{ResponseWriter: w, idle: storeIdle, add: func(n int64) {
		written += n
		s.updateOutgoing(token, func(o *OutgoingTransfer) { o.Bytes += n })
	}}
	// The grant slides while entries are being served, so a long pull outlives the first window.
	defer s.touchGrant(token)
	defer func() { _ = http.NewResponseController(w).SetWriteDeadline(time.Time{}) }()
	if err := writeTar(r.Context(), counted, root); err != nil {
		// The puller asks for this entry again, so what it did not get is not counted as sent.
		s.updateOutgoing(token, func(o *OutgoingTransfer) { o.Bytes = max(0, o.Bytes-written) })
		return
	}
	s.updateOutgoing(token, func(o *OutgoingTransfer) { o.Current++ })
}

func (s *Service) touchGrant(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if grant, ok := s.grants[token]; ok {
		grant.Expires = time.Now().Add(transferTTL)
		s.grants[token] = grant
	}
}

func (s *Service) revokeGrant(token string) {
	s.mu.Lock()
	delete(s.grants, token)
	s.mu.Unlock()
}

func (s *Service) grantAllows(token, game, key string) bool {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for value, grant := range s.grants {
		if now.After(grant.Expires) {
			delete(s.grants, value)
		}
	}
	grant, ok := s.grants[token]
	allowed := ok && grant.Game == game && grant.Keys[key]
	if allowed {
		grant.Expires = now.Add(transferTTL)
		s.grants[token] = grant
	}
	return allowed
}

func (s *Service) rememberGrant(token, game string, keys []string, key []byte) {
	if token == "" {
		return
	}
	allowed := make(map[string]bool, len(keys))
	for _, key := range keys {
		allowed[key] = true
	}
	s.mu.Lock()
	s.grants[token] = transferGrant{Game: game, Key: key, Keys: allowed, Expires: time.Now().Add(transferTTL)}
	s.mu.Unlock()
}

// progressEvery is the cadence of per-file byte progress inside one store entry, the same as the queue's.
const progressEvery = 250 * time.Millisecond

// clock is the service's time source; tests pin it to drive the progress throttle without sleeping.
func (s *Service) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *Service) emitTransfer(progress TransferProgress) {
	if s.deps.Emit != nil {
		s.deps.Emit(TransferProgressEvent, progress)
	}
}

func (s *Service) emitTransferError(id, current, total int, bytes int64, started time.Time, err error) {
	s.emitTransfer(TransferProgress{
		ID: id, Current: current, Total: total, Bytes: bytes, Rate: transferRate(bytes, started), Error: err.Error(),
	})
}

func transferRate(bytes int64, started time.Time) int64 {
	seconds := time.Since(started).Seconds()
	if seconds < 1 {
		seconds = 1
	}
	return int64(float64(bytes) / seconds)
}

type contextReader struct {
	done <-chan struct{}
	r    io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	select {
	case <-r.done:
		return 0, context.Canceled
	default:
		return r.r.Read(p)
	}
}

// extractTar unpacks a store item's tar into root under go-archive's policy, counting received bytes into total.
// budget is the most this item may unpack, what the share's total cap leaves.
func extractTar(ctx context.Context, source io.Reader, root string, total *int64, budget int64, progress func(int64)) error {
	rootHandle, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer func() { _ = rootHandle.Close() }()
	counted := &countingReader{r: contextReader{done: ctx.Done(), r: source}, total: total, progress: progress}
	// The tar name is what lets an item holding no files, only the end marker, through as an empty tar.
	return archive.ExtractReader(counted, "item.tar", rootHandle,
		archive.Options{MaxEntries: maxTarEntries, MaxEntryBytes: min(maxTarBytes, budget), MaxTotalBytes: min(maxTarBytes, budget)})
}

// countingReader adds every byte read to total and reports the running sum.
type countingReader struct {
	r        io.Reader
	total    *int64
	progress func(int64)
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		*c.total += int64(n)
		c.progress(*c.total)
	}
	return n, err
}

// writeTar streams a store entry, hashing each file as it goes. The last tar entry, under the completion marker's
// name, which no content has, carries that hash for the receiver to check what it unpacked against.
func writeTar(ctx context.Context, output io.Writer, root string) error {
	writer := tar.NewWriter(output)
	rootHandle, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer func() { _ = rootHandle.Close() }()
	var names []string
	if err := fs.WalkDir(rootHandle.FS(), ".", func(relative string, _ fs.DirEntry, walkErr error) error {
		if relative != "." && relative != store.CompleteMarker {
			names = append(names, relative)
		}
		return walkErr
	}); err != nil {
		return err
	}
	// The order store.DirHasher takes them in, which is not the walk's.
	slices.Sort(names)
	hasher := store.NewDirHasher()
	for _, relative := range names {
		info, err := rootHandle.Lstat(relative)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("store entry contains a symlink")
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return errors.New("store entry contains a special file")
		}
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		header.Name = relative
		if err := writer.WriteHeader(header); err != nil {
			return err
		}
		if !info.IsDir() {
			file, err := rootHandle.Open(relative)
			if err != nil {
				return err
			}
			copyErr := hasher.Add(relative, io.TeeReader(contextReader{done: ctx.Done(), r: file}, writer))
			if err := errors.Join(copyErr, file.Close()); err != nil {
				return err
			}
		}
	}
	sum := hasher.Key()
	if err := writer.WriteHeader(&tar.Header{Name: store.CompleteMarker, Mode: 0o600, Size: int64(len(sum))}); err != nil {
		return err
	}
	if _, err := io.WriteString(writer, sum); err != nil {
		return err
	}
	return writer.Close()
}
