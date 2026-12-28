package queue

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "a.zip")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestVerifyDigest(t *testing.T) {
	t.Parallel()
	sum := sha256.Sum256([]byte("abc"))
	p := writeFile(t, "abc")
	if err := verifyDigest(p, "sha256:"+hex.EncodeToString(sum[:])); err != nil {
		t.Errorf("matching digest: %v", err)
	}
	if err := verifyDigest(p, "sha256:00"); err == nil {
		t.Error("a wrong digest passed")
	}
	// SHA-1 of "abc".
	if err := verifyDigest(p, "sha1:a9993e364706816aba3e25717850c26c9cd0d89d"); err != nil {
		t.Errorf("matching sha1: %v", err)
	}
	if err := verifyDigest(p, "sha1:00"); err == nil {
		t.Error("a wrong sha1 passed")
	}
	for _, digest := range []string{"blake3:00", "sha-256:00", "00"} {
		if err := verifyDigest(p, digest); err == nil {
			t.Errorf("digest %q, which this build cannot check, passed", digest)
		}
	}
	if err := verifyDigest(p, ""); err != nil {
		t.Errorf("no digest: %v", err)
	}
}

func TestPackageHashHoldsLaterCopiesToTheFirst(t *testing.T) {
	t.Parallel()
	s := &Service{d: Deps{Dir: t.TempDir()}}
	it := Item{Package: "Me-Mod", Version: "1.0.0"}
	if err := s.checkPackageHash(it, writeFile(t, "one")); err != nil {
		t.Fatal(err)
	}
	if err := s.checkPackageHash(it, writeFile(t, "one")); err != nil {
		t.Errorf("same bytes: %v", err)
	}
	if err := s.checkPackageHash(it, writeFile(t, "two")); err == nil {
		t.Error("changed bytes passed")
	}
	it.Version = "1.0.1"
	if err := s.checkPackageHash(it, writeFile(t, "two")); err != nil {
		t.Errorf("new version: %v", err)
	}
}

func TestSourceLimitPacesStartsAndCapsConcurrency(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	l := newSourceLimit(1, 2, 1, now)
	for range 2 {
		if l.take(now) != 0 {
			t.Fatal("the burst was refused")
		}
	}
	if w := l.take(now); w != time.Second {
		t.Errorf("third start waits %v, want 1s", w)
	}
	if l.take(now.Add(time.Second)) != 0 {
		t.Error("a token did not refill")
	}
	release, err := l.acquire(t.Context(), l.downloads, func() time.Time { return now.Add(time.Hour) })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	check, err := l.acquire(ctx, l.checks, func() time.Time { return now.Add(2 * time.Hour) })
	if err != nil {
		t.Fatalf("a running download kept a check waiting: %v", err)
	}
	check()
	if _, err := l.acquire(ctx, l.downloads, time.Now); err == nil {
		t.Error("a second fetch got past the cap of one")
	}
	release()
}

func TestPackageHashesAreReadOnce(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := &Service{d: Deps{Dir: dir}}
	it := Item{Package: "Me-Mod", Version: "1.0.0"}
	if err := s.checkPackageHash(it, writeFile(t, "one")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, packageHashFile), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.checkPackageHash(it, writeFile(t, "two")); err == nil {
		t.Error("the file was read again instead of the held hashes")
	}
}

func TestFetchRefusesAPlainHTTPAddress(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	err := f.s.fetch(t.Context(), Item{ID: "x"}, "http://downloads.example/a.zip", filepath.Join(t.TempDir(), "a.zip"))
	if err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("a plain http download was fetched: %v", err)
	}
}
