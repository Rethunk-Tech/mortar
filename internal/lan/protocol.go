package lan

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"time"

	gh "github.com/Rethunk-Tech/go-github"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/share"
	"github.com/Rethunk-Tech/mortar/internal/store"
)

const protocolVersion = "8"

type nonceRecord struct {
	peer    string
	expires time.Time
	// challenge, callerID and host are what the caller sent or dialed, kept to derive the session key when the sealed
	// share arrives.
	challenge, callerID, host string
}

type helloResponse struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Nonce   string `json:"nonce"`
	// Proof answers the caller's challenge with the pairing key, so a host merely claiming a paired id is treated as
	// unpaired. An id this computer is not paired with gets a proof under a throwaway key, so the answer never says
	// which ids are paired.
	Proof string `json:"proof,omitempty"`
	// challenge is what this computer sent and host the address it dialed; neither travels back.
	challenge, host string
}

// helloProof binds a /hello answer to the caller's challenge, both ids in a fixed order (caller, then answerer) and
// the address the caller dialed, so an answer relayed from another computer fails. The caller picks the challenge,
// so the proof is keyed by a subkey of the pair key: under the pair key itself it would be a MAC of a caller's choosing.
func helloProof(key []byte, challenge, callerID, answererID, host string) string {
	sub := hmac.New(sha256.New, key)
	_, _ = sub.Write([]byte("mortar-lan-hello"))
	return hmacProof(sub.Sum(nil), challenge, "hello|"+callerID+"|"+answererID+"|"+host)
}

type shareResponse struct {
	Paired        bool     `json:"paired"`
	TransferToken string   `json:"transferToken,omitempty"`
	EntryKeys     []string `json:"entryKeys,omitempty"`
}

func hmacProof(key []byte, nonce, payload string) string {
	payloadHash := sha256.Sum256([]byte(payload))
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(nonce))
	_, _ = mac.Write(payloadHash[:])
	return hex.EncodeToString(mac.Sum(nil))
}

func randomToken() string {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // never fails since Go 1.24
	return base64.RawURLEncoding.EncodeToString(raw)
}

// transferItem is one store entry a paired receiver copies from the sender, with what the store records about
// its source.
type transferItem struct {
	Key     string
	Source  string
	Package string
	Version string
	// Asset is a GitHub item's release asset name.
	Asset string
}

// transferItems lists the store entries a share's files live under, whatever their source. A package without a
// version is the newest at the receiver, so it has no key to copy.
func transferItems(shared share.Shared) []transferItem {
	items := make([]transferItem, 0, len(shared.Entries))
	for _, ref := range shared.Entries {
		var item transferItem
		switch {
		case ref.Local != "":
			item = transferItem{Key: ref.Local, Source: profile.KindLocal, Package: ref.LocalName}
		case ref.Patreon != "", ref.Itch != "":
			// A link carries the page and no file; the receiver saves the file from the page.
			continue
		case ref.CurseForge != 0:
			project := strconv.Itoa(ref.CurseForge)
			key, _ := profile.SourceKey(profile.Source{Kind: profile.KindCurseForge, Name: project, FileID: ref.FileID})
			item = transferItem{Key: key, Source: profile.KindCurseForge, Package: project}
		case ref.VSModDB != "":
			key, _ := profile.SourceKey(profile.Source{Kind: profile.KindVSModDB, Name: ref.VSModDB, Version: ref.Version})
			item = transferItem{Key: key, Source: profile.KindVSModDB, Package: ref.VSModDB, Version: ref.Version}
		case ref.Modio != 0:
			mod := strconv.Itoa(ref.Modio)
			key, _ := profile.SourceKey(profile.Source{Kind: profile.KindModio, Name: mod, FileID: ref.FileID})
			item = transferItem{Key: key, Source: profile.KindModio, Package: mod}
		case ref.Paradox != "":
			key, _ := profile.SourceKey(profile.Source{Kind: profile.KindParadox, Name: ref.Paradox, Version: ref.Version})
			item = transferItem{Key: key, Source: profile.KindParadox, Package: ref.Paradox, Version: ref.Version}
		case ref.GitHub != "":
			repo, tag, asset := ref.GitHubParts()
			owner, name, _ := strings.Cut(repo, "/")
			item = transferItem{Key: gh.Key(owner, name, tag, asset), Source: profile.KindGitHub, Package: repo, Version: tag, Asset: asset}
		case ref.Package != "":
			if ref.Version == "" {
				continue
			}
			key, _ := profile.SourceKey(profile.Source{Kind: profile.KindThunderstore, Name: ref.Package, Version: ref.Version})
			item = transferItem{Key: key, Source: profile.KindThunderstore, Package: ref.Package, Version: ref.Version}
		default:
			key, _ := profile.SourceKey(profile.Source{Kind: profile.KindNexus, ModID: ref.ModID, FileID: ref.FileID})
			item = transferItem{Key: key}
		}
		if !slices.ContainsFunc(items, func(have transferItem) bool { return have.Key == item.Key }) {
			items = append(items, item)
		}
	}
	for _, ref := range shared.Entries {
		for _, fileID := range ref.Extras {
			items = append(items, transferItem{Key: store.NexusKey(ref.ModID, fileID)})
		}
	}
	return items
}
